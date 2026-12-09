package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"vabobd.chat/backend/internal/chat"
	"vabobd.chat/backend/internal/ratelimit"
	"vabobd.chat/backend/internal/store"
)

const (
	maxFrameBytes   = 64 << 10 // 64 KB max inbound frame (§7)
	pingInterval    = 25 * time.Second
	pongWait        = 60 * time.Second
	maxConnsPerUser = 5
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// Origin is checked explicitly before upgrade (§7).
	CheckOrigin: func(r *http.Request) bool { return true },
}

// Handler serves /ws.
type Handler struct {
	Hub     *Hub
	Chat    *chat.Service
	Store   *store.Store
	Tickets TicketStore
	Limiter *ratelimit.Limiter
	Origins []string
	Log     *slog.Logger
}

// ServeHTTP upgrades the connection after ticket + Origin checks.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	allowed := false
	for _, o := range h.Origins {
		if origin == o {
			allowed = true
			break
		}
	}
	if !allowed {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	ticket := r.URL.Query().Get("ticket")
	if ticket == "" {
		http.Error(w, "missing ticket", http.StatusUnauthorized)
		return
	}
	userID, ok, err := h.Tickets.Consume(r.Context(), ticket)
	if err != nil || !ok {
		http.Error(w, "invalid or expired ticket", http.StatusUnauthorized)
		return
	}
	if h.Hub.ConnectionCount(userID) >= maxConnsPerUser {
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &Conn{UserID: userID, WS: ws, Send: make(chan []byte, 64), hub: h.Hub}
	h.Hub.Add(c)
	defer func() {
		h.Hub.Remove(c)
		ws.Close()
	}()
	go c.writePump()
	c.readPump(h)
}

func (c *Conn) writePump() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-c.Send:
			if !ok {
				_ = c.WS.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			_ = c.WS.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.WS.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.WS.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.WS.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
			c.hub.RefreshPresence(c)
		}
	}
}

func (c *Conn) readPump(h *Handler) {
	c.WS.SetReadLimit(maxFrameBytes)
	_ = c.WS.SetReadDeadline(time.Now().Add(pongWait))
	c.WS.SetPongHandler(func(string) error {
		_ = c.WS.SetReadDeadline(time.Now().Add(pongWait))
		h.Hub.RefreshPresence(c)
		return nil
	})
	for {
		_, data, err := c.WS.ReadMessage()
		if err != nil {
			return // includes missed heartbeat (deadline) and oversize frame
		}
		h.handleMessage(c, data)
	}
}

func (h *Handler) sendError(c *Conn, reqID, code string) {
	c.Send <- MarshalEvent("error", map[string]any{"code": code, "ref": reqID})
}

func (h *Handler) handleMessage(c *Conn, data []byte) {
	var env Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		h.sendError(c, env.ID, "bad_envelope")
		return
	}
	ctx := context.Background()
	switch env.Type {
	case "message.send":
		h.onMessageSend(ctx, c, env)
	case "message.delete":
		h.onMessageDelete(ctx, c, env)
	case "delivered.ack":
		h.onReceipt(ctx, c, env, false)
	case "read":
		h.onReceipt(ctx, c, env, true)
	case "typing":
		h.onTyping(ctx, c, env)
	case "sync":
		h.onSync(ctx, c, env)
	default:
		h.sendError(c, env.ID, "unknown_type")
	}
}

type sendPayload struct {
	ConversationID uuid.UUID   `json:"conversation_id"`
	ClientMsgID    uuid.UUID   `json:"client_msg_id"`
	Body           string      `json:"body"`
	AttachmentIDs  []uuid.UUID `json:"attachment_ids"`
}

func (h *Handler) onMessageSend(ctx context.Context, c *Conn, env Envelope) {
	var p sendPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		h.sendError(c, env.ID, "bad_payload")
		return
	}
	// message.send rate limit: 60/min per user (§11).
	if h.Limiter != nil {
		if _, _, err := h.Limiter.Allow(ctx, "message.send", c.UserID.String(), 60, time.Minute); err != nil {
			h.sendError(c, env.ID, "rate_limited")
			return
		}
	}
	sender, err := h.Store.GetUserByID(ctx, c.UserID)
	if err != nil {
		h.sendError(c, env.ID, "internal")
		return
	}
	res, err := h.Chat.Send(ctx, chat.SendInput{
		Sender: sender, ConversationID: p.ConversationID,
		ClientMsgID: p.ClientMsgID, Body: p.Body, AttachmentIDs: p.AttachmentIDs,
	})
	if err != nil {
		h.Log.Warn("ws message.send rejected", "err", err)
		h.sendError(c, env.ID, "send_rejected")
		return
	}
	c.Send <- MarshalEvent("message.ack", map[string]any{
		"id": res.Message.ID.String(), "seq": res.Message.Seq,
		"created_at": res.Message.CreatedAt, "request_id": env.ID,
	})
}

type deletePayload struct {
	MessageID uuid.UUID `json:"message_id"`
	Scope     string    `json:"scope"` // "me" | "everyone"
}

func (h *Handler) onMessageDelete(ctx context.Context, c *Conn, env Envelope) {
	var p deletePayload
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		h.sendError(c, env.ID, "bad_payload")
		return
	}
	switch p.Scope {
	case "me":
		if err := h.Chat.DeleteForMe(ctx, c.UserID, p.MessageID); err != nil {
			h.sendError(c, env.ID, "delete_rejected")
			return
		}
	case "everyone":
		ok, err := h.Chat.DeleteForEveryone(ctx, c.UserID, p.MessageID)
		if err != nil || !ok {
			h.sendError(c, env.ID, "delete_rejected")
			return
		}
		// The other member already got message.deleted via fan-out; echo
		// to the sender too.
		c.Send <- MarshalEvent("message.deleted", map[string]any{
			"id": p.MessageID.String(), "deleted": true,
		})
	default:
		h.sendError(c, env.ID, "bad_payload")
	}
}

type receiptPayload struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	UpToSeq        int64     `json:"up_to_seq"`
}

func (h *Handler) onReceipt(ctx context.Context, c *Conn, env Envelope, isRead bool) {
	var p receiptPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		h.sendError(c, env.ID, "bad_payload")
		return
	}
	conv, err := h.Store.GetConversation(ctx, p.ConversationID)
	if err != nil {
		h.sendError(c, env.ID, "not_found")
		return
	}
	if ok, _ := h.Store.IsMember(ctx, p.ConversationID, c.UserID); !ok {
		h.sendError(c, env.ID, "not_found")
		return
	}
	// No receipts in pending/declined conversations (§5).
	if conv.Status != "accepted" {
		return
	}
	if isRead {
		_ = h.Chat.MarkRead(ctx, p.ConversationID, c.UserID, p.UpToSeq)
	} else {
		_ = h.Chat.MarkDelivered(ctx, p.ConversationID, c.UserID, p.UpToSeq)
	}
	otherID, err := h.Store.OtherMember(ctx, p.ConversationID, c.UserID)
	if err != nil {
		return
	}
	typ := "receipt.delivered"
	if isRead {
		typ = "receipt.read"
	}
	_ = h.Hub.Publish(ctx, otherID, MarshalEvent(typ, map[string]any{
		"conversation_id": p.ConversationID.String(), "up_to_seq": p.UpToSeq,
		"user_id": c.UserID.String(),
	}))
}

type typingPayload struct {
	ConversationID uuid.UUID `json:"conversation_id"`
}

func (h *Handler) onTyping(ctx context.Context, c *Conn, env Envelope) {
	var p typingPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		h.sendError(c, env.ID, "bad_payload")
		return
	}
	// Server-side typing rate limit: 1 per 2s per conversation (§11).
	if h.Limiter != nil {
		scope := c.UserID.String() + ":" + p.ConversationID.String()
		if _, _, err := h.Limiter.Allow(ctx, "typing", scope, 1, 2*time.Second); err != nil {
			return // silently drop, never crash the connection (§7)
		}
	}
	conv, err := h.Store.GetConversation(ctx, p.ConversationID)
	if err != nil || conv.Status != "accepted" {
		return
	}
	otherID, err := h.Store.OtherMember(ctx, p.ConversationID, c.UserID)
	if err != nil {
		return
	}
	if blocked, _ := h.Store.IsBlockedEither(ctx, c.UserID, otherID); blocked {
		return
	}
	_ = h.Hub.Publish(ctx, otherID, MarshalEvent("typing", map[string]any{
		"conversation_id": p.ConversationID.String(), "user_id": c.UserID.String(),
	}))
}

type syncPayload struct {
	Conversations map[string]int64 `json:"conversations"` // conv id -> last known seq
}

func (h *Handler) onSync(ctx context.Context, c *Conn, env Envelope) {
	var p syncPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		h.sendError(c, env.ID, "bad_payload")
		return
	}
	known := map[uuid.UUID]int64{}
	for k, v := range p.Conversations {
		if id, err := uuid.Parse(k); err == nil {
			known[id] = v
		}
	}
	msgs, convs, err := h.Chat.Sync(ctx, c.UserID, known)
	if err != nil {
		h.sendError(c, env.ID, "internal")
		return
	}
	c.Send <- MarshalEvent("sync.result", map[string]any{
		"conversations": convs,
		"messages":      msgs,
	})
}
