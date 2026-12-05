// Package push sends Web Push notifications (requirements §9).
//
// Payloads NEVER contain message text. Accepted chats get the sender's
// display name + generic "New message"; message requests get a generic
// "You have a new message request" with no name and no text. No push is
// sent for blocked senders, or when the recipient has a live WebSocket
// connection (avoids duplicates). Sending is async (queue) so it never
// blocks message delivery. A 404/410 from the push service deletes the
// subscription.
package push

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"vabobd.chat/backend/internal/store"
)

type Sender struct {
	Store        *store.Store
	VAPIDPublic  string
	VAPIDPrivate string
	Subject      string
	HasLiveWS    func(userID uuid.UUID) bool
	Log          *slog.Logger
	queue        chan pushJob
}

type pushJob struct {
	RecipientID uuid.UUID
	Title       string // sender display name, or "" for requests
	Body        string // generic text only
	IsRequest   bool
}

func NewSender(st *store.Store, pub, priv, subject string, log *slog.Logger) *Sender {
	s := &Sender{Store: st, VAPIDPublic: pub, VAPIDPrivate: priv, Subject: subject, Log: log, queue: make(chan pushJob, 256)}
	go s.loop()
	return s
}

// NotifyAccepted queues a push for a new message in an accepted chat.
func (s *Sender) NotifyAccepted(recipientID uuid.UUID, senderDisplayName string) {
	s.queue <- pushJob{RecipientID: recipientID, Title: senderDisplayName, Body: "New message"}
}

// NotifyRequest queues a push for a message request (no name, no text).
func (s *Sender) NotifyRequest(recipientID uuid.UUID) {
	s.queue <- pushJob{RecipientID: recipientID, Body: "You have a new message request", IsRequest: true}
}

func (s *Sender) loop() {
	for j := range s.queue {
		s.send(context.Background(), j)
	}
}

func (s *Sender) send(ctx context.Context, j pushJob) {
	if s.HasLiveWS != nil && s.HasLiveWS(j.RecipientID) {
		return // live WebSocket: skip to avoid duplicates (§9)
	}
	subs, err := s.Store.ListPushSubscriptions(ctx, j.RecipientID)
	if err != nil {
		s.Log.Error("push: list subscriptions failed", "err", err)
		return
	}
	payload, _ := json.Marshal(map[string]string{
		"title": j.Title,
		"body":  j.Body,
	})
	for _, sub := range subs {
		resp, err := webpush.SendNotification(payload, &webpush.Subscription{
			Endpoint: sub.Endpoint,
			Keys:     webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth},
		}, &webpush.Options{
			Subscriber:      s.Subject,
			VAPIDPublicKey:  s.VAPIDPublic,
			VAPIDPrivateKey: s.VAPIDPrivate,
			TTL:             24 * 3600,
		})
		if err != nil {
			s.Log.Warn("push: send failed", "err", err)
			continue
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case 404, 410:
			// Subscription is gone: delete it (§9).
			_ = s.Store.DeletePushSubscriptionByEndpoint(ctx, sub.Endpoint)
		default:
			_ = s.Store.TouchPushSubscription(ctx, sub.ID)
		}
	}
}
