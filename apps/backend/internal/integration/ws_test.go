package integration_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"vabobd.chat/backend/internal/ratelimit"
	"vabobd.chat/backend/internal/ws"
)

// startWSServer wires a real ws.Handler against the test env.
func startWSServer(t *testing.T, e *env) *httptest.Server {
	t.Helper()
	log := slog.Default()
	hub := ws.NewHub(e.rdb, log)
	go hub.Subscribe(context.Background())
	h := &ws.Handler{
		Hub: hub, Chat: e.chat, Store: e.st,
		Tickets: &ws.RedisTicketStore{Client: e.rdb},
		Limiter: &ratelimit.Limiter{Store: &ratelimit.RedisStore{Client: e.rdb}},
		Origins: []string{"https://chat.vabobd.top"},
		Log:     log,
	}
	mux := http.NewServeMux()
	mux.Handle("/ws", h)
	return httptest.NewServer(mux)
}

func dialWS(t *testing.T, url, origin, ticket string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	hdr := http.Header{}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	return d.Dial(url+"/ws?ticket="+ticket, hdr)
}

func TestWSHandshake(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	srv := startWSServer(t, e)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	u := mustUser(t, e, "ws-a@example.com")
	tickets := &ws.RedisTicketStore{Client: e.rdb}

	// Bad ticket -> 401.
	if _, resp, _ := dialWS(t, wsURL, "https://chat.vabobd.top", "bad-ticket"); resp == nil || resp.StatusCode != http.StatusUnauthorized {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("bad ticket should be 401, got %d", code)
	}
	// Wrong Origin -> 403.
	ticket, err := tickets.Create(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, resp, _ := dialWS(t, wsURL, "https://evil.example.com", ticket); resp == nil || resp.StatusCode != http.StatusForbidden {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("wrong origin should be 403, got %d", code)
	}
	// Good ticket + origin -> connect, send a message, get an ack.
	ticket2, err := tickets.Create(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := dialWS(t, wsURL, "https://chat.vabobd.top", ticket2)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	// The ticket is single-use: replaying it must fail.
	if _, resp, _ := dialWS(t, wsURL, "https://chat.vabobd.top", ticket2); resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("reused ticket should be rejected")
	}

	// Sync with no conversations returns an empty sync.result.
	if err := conn.WriteJSON(map[string]any{
		"type": "sync", "payload": map[string]any{"conversations": map[string]int64{}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var env ws.Envelope
	if err := conn.ReadJSON(&env); err != nil {
		t.Fatalf("read sync.result failed: %v", err)
	}
	if env.Type != "sync.result" {
		t.Fatalf("expected sync.result, got %q", env.Type)
	}
}

func TestWSMessageSendAndOversizeFrame(t *testing.T) {
	e := setup(t)
	defer e.cancel()
	ctx := context.Background()
	srv := startWSServer(t, e)
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	a := mustUser(t, e, "ws-send-a@example.com")
	b := mustUser(t, e, "ws-send-b@example.com")
	conv, _, err := e.st.GetOrCreateDirect(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetConversationStatus(ctx, conv.ID, "accepted"); err != nil {
		t.Fatal(err)
	}
	tickets := &ws.RedisTicketStore{Client: e.rdb}
	ticket, err := tickets.Create(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := dialWS(t, wsURL, "https://chat.vabobd.top", ticket)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	// Send a message over WS and expect message.ack.
	clientMsgID := "11111111-1111-7111-8111-111111111111"
	payload, _ := json.Marshal(map[string]any{
		"type": "message.send", "id": "req-1",
		"payload": map[string]any{
			"conversation_id": conv.ID.String(), "client_msg_id": clientMsgID, "body": "hello over ws",
		},
	})
	if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var env ws.Envelope
	if err := conn.ReadJSON(&env); err != nil {
		t.Fatalf("read ack failed: %v", err)
	}
	if env.Type != "message.ack" {
		t.Fatalf("expected message.ack, got %q", env.Type)
	}
	// Verify it persisted with seq 1.
	parsedID, err := uuid.Parse(clientMsgID)
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.st.GetMessageByClientID(ctx, a.ID, parsedID)
	if err != nil || m.Seq != 1 {
		t.Fatalf("message not persisted as seq 1: %+v err=%v", m, err)
	}
	_ = b

	// Oversize frame (>64KB) must close the connection (§7).
	oversize := make([]byte, 70<<10)
	for i := range oversize {
		oversize[i] = 'x'
	}
	_ = conn.WriteMessage(websocket.TextMessage, oversize)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err = conn.ReadMessage()
	if err == nil {
		t.Fatal("oversize frame should close the connection")
	}
}
