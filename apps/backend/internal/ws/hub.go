package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

// Hub tracks live connections per user and fans events out. Fan-out uses
// Redis pub/sub channels user:<id> (§7) so a second backend instance can
// be added later without redesign; each instance subscribes once and
// delivers only to users connected to it.
type Hub struct {
	Redis *redis.Client
	Log   *slog.Logger

	mu    sync.RWMutex
	conns map[uuid.UUID]map[*Conn]struct{}

	// OnPresenceChange, when set, is called when a user goes online/offline
	// (first connection / last connection closed).
	OnPresenceChange func(userID uuid.UUID, online bool)
}

func NewHub(rdb *redis.Client, log *slog.Logger) *Hub {
	return &Hub{Redis: rdb, Log: log, conns: map[uuid.UUID]map[*Conn]struct{}{}}
}

type Conn struct {
	UserID uuid.UUID
	WS     *websocket.Conn
	Send   chan []byte
	hub    *Hub
	once   sync.Once
}

// HasConnections reports whether the user has a live WebSocket (§9: push
// is skipped when one exists).
func (h *Hub) HasConnections(userID uuid.UUID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns[userID]) > 0
}

// ConnectionCount enforces max 5 concurrent connections per user (§7).
func (h *Hub) ConnectionCount(userID uuid.UUID) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns[userID])
}

func (h *Hub) Add(c *Conn) {
	h.mu.Lock()
	m, ok := h.conns[c.UserID]
	wasOffline := !ok || len(m) == 0
	if !ok {
		m = map[*Conn]struct{}{}
		h.conns[c.UserID] = m
	}
	m[c] = struct{}{}
	h.mu.Unlock()
	if wasOffline && h.OnPresenceChange != nil {
		h.OnPresenceChange(c.UserID, true)
	}
	// Presence key with TTL, refreshed by the heartbeat (§7).
	if h.Redis != nil {
		_ = h.Redis.Set(context.Background(),
			"presence:"+c.UserID.String()+":"+c.id(), "1", 45*time.Second).Err()
	}
}

func (h *Hub) Remove(c *Conn) {
	h.mu.Lock()
	m := h.conns[c.UserID]
	delete(m, c)
	empty := len(m) == 0
	if empty {
		delete(h.conns, c.UserID)
	}
	h.mu.Unlock()
	if h.Redis != nil {
		_ = h.Redis.Del(context.Background(), "presence:"+c.UserID.String()+":"+c.id()).Err()
	}
	if empty && h.OnPresenceChange != nil {
		h.OnPresenceChange(c.UserID, false)
	}
}

// RefreshPresence renews the per-connection presence TTL.
func (h *Hub) RefreshPresence(c *Conn) {
	if h.Redis != nil {
		_ = h.Redis.Set(context.Background(),
			"presence:"+c.UserID.String()+":"+c.id(), "1", 45*time.Second).Err()
	}
}

func (c *Conn) id() string {
	return c.WS.RemoteAddr().String() + "/" + c.WS.LocalAddr().String()
}

// Publish delivers to local connections and to other instances via Redis.
func (h *Hub) Publish(ctx context.Context, userID uuid.UUID, event []byte) error {
	h.deliverLocal(userID, event)
	if h.Redis != nil {
		return h.Redis.Publish(ctx, "user:"+userID.String(), event).Err()
	}
	return nil
}

func (h *Hub) deliverLocal(userID uuid.UUID, event []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.conns[userID] {
		select {
		case c.Send <- event:
		default:
			// Slow consumer: drop (client will resync on reconnect).
		}
	}
}

// Subscribe starts the Redis pub/sub loop for this instance. It must run
// in a goroutine; it returns only on context cancellation.
func (h *Hub) Subscribe(ctx context.Context) {
	if h.Redis == nil {
		return
	}
	sub := h.Redis.PSubscribe(ctx, "user:*")
	defer sub.Close()
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			// Channel name is user:<uuid>.
			idStr := msg.Channel[len("user:"):]
			id, err := uuid.Parse(idStr)
			if err != nil {
				continue
			}
			h.deliverLocal(id, []byte(msg.Payload))
		}
	}
}

// Envelope is the JSON frame format (§7).
type Envelope struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

func MarshalEvent(typ string, payload any) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "payload": payload})
	return b
}
