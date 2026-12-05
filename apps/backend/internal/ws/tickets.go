// Package ws implements the realtime protocol (requirements §7): ticket
// auth, heartbeat, fan-out, typing and presence.
package ws

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// TicketStore issues single-use WebSocket tickets (§7: 30s TTL, GETDEL).
type TicketStore interface {
	Create(ctx context.Context, userID uuid.UUID) (string, error)
	Consume(ctx context.Context, ticket string) (uuid.UUID, bool, error)
}

type RedisTicketStore struct{ Client *redis.Client }

func (t *RedisTicketStore) Create(ctx context.Context, userID uuid.UUID) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(b)
	if err := t.Client.Set(ctx, "wsticket:"+ticket, userID.String(), 30*time.Second).Err(); err != nil {
		return "", err
	}
	return ticket, nil
}

func (t *RedisTicketStore) Consume(ctx context.Context, ticket string) (uuid.UUID, bool, error) {
	val, err := t.Client.GetDel(ctx, "wsticket:"+ticket).Result()
	if err != nil {
		if err == redis.Nil {
			return uuid.Nil, false, nil
		}
		return uuid.Nil, false, err
	}
	id, err := uuid.Parse(val)
	if err != nil {
		return uuid.Nil, false, nil
	}
	return id, true, nil
}

// MemoryTicketStore is for tests.
type MemoryTicketStore struct {
	mu      sync.Mutex
	tickets map[string]ticketEntry
}

type ticketEntry struct {
	userID uuid.UUID
	exp    time.Time
}

func NewMemoryTicketStore() *MemoryTicketStore {
	return &MemoryTicketStore{tickets: map[string]ticketEntry{}}
}

func (t *MemoryTicketStore) Create(_ context.Context, userID uuid.UUID) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(b)
	t.mu.Lock()
	t.tickets[ticket] = ticketEntry{userID: userID, exp: time.Now().Add(30 * time.Second)}
	t.mu.Unlock()
	return ticket, nil
}

func (t *MemoryTicketStore) Consume(_ context.Context, ticket string) (uuid.UUID, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.tickets[ticket]
	if !ok {
		return uuid.Nil, false, nil
	}
	delete(t.tickets, ticket)
	if time.Now().After(e.exp) {
		return uuid.Nil, false, nil
	}
	return e.userID, true, nil
}
