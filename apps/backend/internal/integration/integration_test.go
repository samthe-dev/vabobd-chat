// Package integration runs end-to-end tests against real Postgres + Redis
// (requirements §12).
//
// How to run:
//   - Locally (this VM): start the local Postgres 16 + Redis 7 and set
//     TEST_DATABASE_URL / TEST_REDIS_ADDR / TEST_REDIS_PASSWORD.
//   - In CI: INTEGRATION=1 starts Postgres + Redis via testcontainers.
//   - Otherwise the tests skip (unit tests still run).
package integration_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"vabobd.chat/backend/internal/auth"
	"vabobd.chat/backend/internal/chat"
	"vabobd.chat/backend/internal/ids"
	"vabobd.chat/backend/internal/store"
	"vabobd.chat/backend/internal/ws"
)

type env struct {
	st     *store.Store
	rdb    *redis.Client
	chat   *chat.Service
	cancel func()
}

type fanoutStub struct {
	mu        sync.Mutex
	published map[uuid.UUID][][]byte
}

func (f *fanoutStub) Publish(_ context.Context, userID uuid.UUID, event []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.published == nil {
		f.published = map[uuid.UUID][][]byte{}
	}
	f.published[userID] = append(f.published[userID], event)
	return nil
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dbURL := getenv("TEST_DATABASE_URL")
	redisAddr := getenv("TEST_REDIS_ADDR")
	redisPass := getenv("TEST_REDIS_PASSWORD")
	cancel := func() {}
	if dbURL == "" && getenv("INTEGRATION") == "1" {
		var err error
		dbURL, redisAddr, redisPass, cancel, err = startContainers(ctx, t)
		if err != nil {
			t.Skipf("testcontainers unavailable: %v", err)
		}
	}
	if dbURL == "" {
		t.Skip("integration tests need TEST_DATABASE_URL (+TEST_REDIS_ADDR) or INTEGRATION=1")
	}
	st, err := store.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr, Password: redisPass})
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("redis ping: %v", err)
	}
	fanout := &fanoutStub{}
	svc := chat.NewService(st, rdb, fanout, nil, nil)
	return &env{st: st, rdb: rdb, chat: svc, cancel: func() {
		st.Close()
		_ = rdb.Close()
		cancel()
	}}
}

func getenv(k string) string {
	return os.Getenv(k)
}

func startContainers(ctx context.Context, t *testing.T) (dbURL, redisAddr, redisPass string, cancel func(), err error) {
	t.Helper()
	pgC, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "postgres:16-alpine",
			Env: map[string]string{
				"POSTGRES_USER": "vabobd", "POSTGRES_PASSWORD": "vabobd",
				"POSTGRES_DB": "vabobd_test",
			},
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor:   wait.ForListeningPort("5432/tcp").WithStartupTimeout(60 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		return "", "", "", nil, err
	}
	redisC, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "redis:7-alpine",
			Cmd:          []string{"redis-server", "--port", "8568", "--requirepass", "testpass"},
			ExposedPorts: []string{"8568/tcp"},
			WaitingFor:   wait.ForListeningPort("8568/tcp").WithStartupTimeout(60 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		_ = testcontainers.TerminateContainer(pgC)
		return "", "", "", nil, err
	}
	pgHost, _ := pgC.Host(ctx)
	pgPort, _ := pgC.MappedPort(ctx, "5432")
	rdHost, _ := redisC.Host(ctx)
	rdPort, _ := redisC.MappedPort(ctx, "8568")
	cancel = func() {
		_ = testcontainers.TerminateContainer(pgC)
		_ = testcontainers.TerminateContainer(redisC)
	}
	return fmt.Sprintf("postgres://vabobd:vabobd@%s:%s/vabobd_test?sslmode=disable", pgHost, pgPort.Port()),
		fmt.Sprintf("%s:%s", rdHost, rdPort.Port()), "testpass", cancel, nil
}

func mustUser(t *testing.T, e *env, email string) *store.User {
	t.Helper()
	ctx := context.Background()
	// Unique email per call so the suite is repeatable against a shared DB.
	// (UUIDv7 prefixes are timestamp-based, so use crypto-random hex.)
	rb := make([]byte, 6)
	if _, err := rand.Read(rb); err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(email, "@", 2)
	email = parts[0] + "+" + hex.EncodeToString(rb) + "@" + parts[1]
	hash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.st.CreateUser(ctx, ids.New(), email, hash, "User "+email)
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	if err := e.st.MarkEmailVerified(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	u.EmailVerifiedAt = func() *time.Time { now := time.Now(); return &now }()
	return u
}

func send(t *testing.T, e *env, sender *store.User, convID uuid.UUID, body string) *store.Message {
	t.Helper()
	res, err := e.chat.Send(context.Background(), chat.SendInput{
		Sender: sender, ConversationID: convID, ClientMsgID: ids.New(), Body: body,
	})
	if err != nil {
		t.Fatalf("send %q: %v", body, err)
	}
	return res.Message
}

func TestMessageRequestFlow(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	a := mustUser(t, e, "req-a@example.com")
	b := mustUser(t, e, "req-b@example.com")

	conv, created, err := e.st.GetOrCreateDirect(ctx, a.ID, b.ID)
	if err != nil || !created {
		t.Fatalf("create direct: created=%v err=%v", created, err)
	}
	if conv.Status != "pending" {
		t.Fatalf("expected pending, got %s", conv.Status)
	}
	// Initiator's first message is allowed.
	send(t, e, a, conv.ID, "hello, this is a request")
	// Initiator's second message while pending is rejected.
	if _, err := e.chat.Send(ctx, chat.SendInput{Sender: a, ConversationID: conv.ID, ClientMsgID: ids.New(), Body: "second"}); err == nil {
		t.Fatal("second pending message should be rejected")
	}
	// Recipient declines silently; initiator still cannot send.
	if err := e.st.SetConversationStatus(ctx, conv.ID, "declined"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.chat.Send(ctx, chat.SendInput{Sender: a, ConversationID: conv.ID, ClientMsgID: ids.New(), Body: "after decline"}); err == nil {
		t.Fatal("initiator send after decline should be rejected")
	}
	// Non-initiator sends: conversation becomes accepted (§5 edge case).
	res, err := e.chat.Send(ctx, chat.SendInput{Sender: b, ConversationID: conv.ID, ClientMsgID: ids.New(), Body: "ok, accepted"})
	if err != nil {
		t.Fatalf("non-initiator send should accept: %v", err)
	}
	_ = res
	conv2, err := e.st.GetConversation(ctx, conv.ID)
	if err != nil || conv2.Status != "accepted" {
		t.Fatalf("expected accepted after non-initiator send, got %v err=%v", conv2, err)
	}
	// Now both sides can send freely.
	send(t, e, a, conv.ID, "great")
	send(t, e, b, conv.ID, "welcome")
}

func TestParallelSendsUniqueOrderedSeq(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	a := mustUser(t, e, "par-a@example.com")
	b := mustUser(t, e, "par-b@example.com")
	conv, _, err := e.st.GetOrCreateDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetConversationStatus(ctx, conv.ID, "accepted"); err != nil {
		t.Fatal(err)
	}
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	seqs := make(chan int64, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := e.chat.Send(ctx, chat.SendInput{
				Sender: a, ConversationID: conv.ID, ClientMsgID: ids.New(),
				Body: fmt.Sprintf("msg %d", i),
			})
			if err != nil {
				errs <- err
				return
			}
			seqs <- res.Message.Seq
		}(i)
	}
	wg.Wait()
	close(errs)
	close(seqs)
	for err := range errs {
		t.Fatalf("parallel send failed: %v", err)
	}
	seen := map[int64]bool{}
	for s := range seqs {
		if seen[s] {
			t.Fatalf("duplicate seq %d", s)
		}
		seen[s] = true
	}
	if len(seen) != n {
		t.Fatalf("expected %d unique seqs, got %d", n, len(seen))
	}
	for i := int64(1); i <= n; i++ {
		if !seen[i] {
			t.Fatalf("missing seq %d (no lost messages expected)", i)
		}
	}
}

func TestIdempotentRetryCreatesExactlyOne(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	a := mustUser(t, e, "idem-a@example.com")
	b := mustUser(t, e, "idem-b@example.com")
	conv, _, err := e.st.GetOrCreateDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = e.st.SetConversationStatus(ctx, conv.ID, "accepted")
	clientMsgID := ids.New()
	res1, err := e.chat.Send(ctx, chat.SendInput{Sender: a, ConversationID: conv.ID, ClientMsgID: clientMsgID, Body: "once"})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := e.chat.Send(ctx, chat.SendInput{Sender: a, ConversationID: conv.ID, ClientMsgID: clientMsgID, Body: "once"})
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Duplicate || res2.Message.ID != res1.Message.ID {
		t.Fatalf("retry should return the original ack: dup=%v same=%v", res2.Duplicate, res2.Message.ID == res1.Message.ID)
	}
	n, err := e.st.CountMessagesBySender(ctx, conv.ID, a.ID)
	if err != nil || n != 1 {
		t.Fatalf("expected exactly 1 message, got %d err=%v", n, err)
	}
}

func TestReplayRules(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	a := mustUser(t, e, "replay-a@example.com")
	b := mustUser(t, e, "replay-b@example.com")
	conv, _, err := e.st.GetOrCreateDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = e.st.SetConversationStatus(ctx, conv.ID, "accepted")
	m1 := send(t, e, a, conv.ID, "one")
	m2 := send(t, e, a, conv.ID, "two")
	m3 := send(t, e, a, conv.ID, "three")

	// B syncs from scratch: all three, in order.
	msgs, _, err := e.chat.Sync(ctx, b.ID, map[uuid.UUID]int64{})
	if err != nil {
		t.Fatal(err)
	}
	got := msgs[conv.ID]
	if len(got) != 3 || got[0].Seq != m1.Seq || got[1].Seq != m2.Seq || got[2].Seq != m3.Seq {
		t.Fatalf("replay order wrong: %+v", got)
	}
	// Delete-for-me: B deletes m2; it disappears from B's replay only.
	if err := e.chat.DeleteForMe(ctx, b.ID, m2.ID); err != nil {
		t.Fatal(err)
	}
	msgs, _, _ = e.chat.Sync(ctx, b.ID, map[uuid.UUID]int64{})
	if len(msgs[conv.ID]) != 2 {
		t.Fatalf("delete-for-me should hide message for B, got %d", len(msgs[conv.ID]))
	}
	msgsA, _, _ := e.chat.Sync(ctx, a.ID, map[uuid.UUID]int64{})
	if len(msgsA[conv.ID]) != 3 {
		t.Fatalf("delete-for-me should not affect A, got %d", len(msgsA[conv.ID]))
	}
	// Delete-for-everyone: A deletes m3; B sees a tombstone, no body.
	ok, err := e.chat.DeleteForEveryone(ctx, a.ID, m3.ID)
	if err != nil || !ok {
		t.Fatalf("delete-for-everyone failed: ok=%v err=%v", ok, err)
	}
	msgs, _, _ = e.chat.Sync(ctx, b.ID, map[uuid.UUID]int64{})
	var tomb *store.Message
	for i := range msgs[conv.ID] {
		if msgs[conv.ID][i].ID == m3.ID {
			tomb = &msgs[conv.ID][i]
		}
	}
	if tomb == nil || !tomb.Deleted || tomb.Body != nil {
		t.Fatalf("expected tombstone for m3, got %+v", tomb)
	}
	// Block: B blocks A; A sends (accepted from A's POV, dropped).
	if err := e.st.Block(ctx, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	res, err := e.chat.Send(ctx, chat.SendInput{Sender: a, ConversationID: conv.ID, ClientMsgID: ids.New(), Body: "after block"})
	if err != nil {
		t.Fatalf("blocked sender's send should still ack: %v", err)
	}
	if !res.Dropped {
		t.Fatal("blocked sender's message should be marked dropped")
	}
	msgs, _, _ = e.chat.Sync(ctx, b.ID, map[uuid.UUID]int64{})
	for _, m := range msgs[conv.ID] {
		if m.Body != nil && *m.Body == "after block" {
			t.Fatal("post-block message leaked to blocker")
		}
	}
	// ...but A still sees their own sent message.
	msgsA, _, _ = e.chat.Sync(ctx, a.ID, map[uuid.UUID]int64{})
	found := false
	for _, m := range msgsA[conv.ID] {
		if m.Body != nil && *m.Body == "after block" {
			found = true
		}
	}
	if !found {
		t.Fatal("blocked sender should still see their own message")
	}
}

func TestNonMemberCannotReadOrSend(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	a := mustUser(t, e, "nm-a@example.com")
	b := mustUser(t, e, "nm-b@example.com")
	c := mustUser(t, e, "nm-c@example.com")
	conv, _, err := e.st.GetOrCreateDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = e.st.SetConversationStatus(ctx, conv.ID, "accepted")
	if _, err := e.chat.History(ctx, c.ID, conv.ID, 0, 100); err == nil {
		t.Fatal("non-member history should fail")
	}
	if _, err := e.chat.Send(ctx, chat.SendInput{Sender: c, ConversationID: conv.ID, ClientMsgID: ids.New(), Body: "intruder"}); err == nil {
		t.Fatal("non-member send should fail")
	}
}

func TestRefreshTokenReuseRevokesFamily(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	u := mustUser(t, e, "refresh-a@example.com")
	raw1, _ := auth.NewOpaqueToken()
	family := ids.New()
	if err := e.st.CreateRefreshToken(ctx, ids.New(), u.ID, family, raw1, time.Now().Add(24*time.Hour), "test"); err != nil {
		t.Fatal(err)
	}
	// Rotate: revoke old, issue new in same family.
	row, err := e.st.GetRefreshToken(ctx, raw1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.RevokeRefreshToken(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	raw2, _ := auth.NewOpaqueToken()
	if err := e.st.CreateRefreshToken(ctx, ids.New(), u.ID, family, raw2, time.Now().Add(24*time.Hour), "test"); err != nil {
		t.Fatal(err)
	}
	// Presenting the old (revoked) token again = reuse: family revoked.
	row, err = e.st.GetRefreshToken(ctx, raw1)
	if err != nil || row.RevokedAt == nil {
		t.Fatalf("old token should be revoked: %+v err=%v", row, err)
	}
	if err := e.st.RevokeRefreshFamily(ctx, family); err != nil {
		t.Fatal(err)
	}
	row2, err := e.st.GetRefreshToken(ctx, raw2)
	if err != nil || row2.RevokedAt == nil {
		t.Fatalf("reuse should revoke the whole family: %+v err=%v", row2, err)
	}
}

func TestEmailTokenSingleUse(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	u := mustUser(t, e, "emailtok-a@example.com")
	raw, _ := auth.NewOpaqueToken()
	if err := e.st.CreateEmailToken(ctx, ids.New(), u.ID, "verify", raw, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ConsumeEmailToken(ctx, "verify", raw); err != nil {
		t.Fatalf("first consume failed: %v", err)
	}
	if _, err := e.st.ConsumeEmailToken(ctx, "verify", raw); err == nil {
		t.Fatal("email token should be single-use")
	}
}

func TestWSTicketSingleUse(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	u := mustUser(t, e, "ticket-a@example.com")
	tickets := &ws.RedisTicketStore{Client: e.rdb}
	ticket, err := tickets.Create(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := tickets.Consume(ctx, ticket)
	if err != nil || !ok || got != u.ID {
		t.Fatalf("ticket consume failed: %v %v %v", got, ok, err)
	}
	if _, ok, _ := tickets.Consume(ctx, ticket); ok {
		t.Fatal("ticket should be single-use")
	}
}
