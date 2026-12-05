// Package chat implements the message domain: sending (with idempotency
// and seq assignment), sync/replay, receipts, delete, and the conversation
// state rules from requirements §5-§7.
//
// v1 has no group logic: every conversation is exactly two members.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"vabobd.chat/backend/internal/ids"
	"vabobd.chat/backend/internal/media"
	"vabobd.chat/backend/internal/push"
	"vabobd.chat/backend/internal/store"
)

const (
	MaxBodyChars    = 4000
	MaxCaptionChars = 1024
	MaxAttachments  = 3
	SyncPageLimit   = 200
)

// Fanout publishes a realtime event to one user (Redis pub/sub channel
// user:<id> in production; see ws.Hub).
type Fanout interface {
	Publish(ctx context.Context, userID uuid.UUID, event []byte) error
}

// URLSigner returns short-lived presigned GET URLs for an attachment.
type URLSigner func(ctx context.Context, a store.Attachment) (url, thumbURL string, err error)

type Service struct {
	Store  *store.Store
	Redis  *redis.Client
	Fanout Fanout
	Push   *push.Sender
	// MediaJobs receives "delete-r2" jobs after delete-for-everyone.
	MediaJobs chan<- media.Job
	// SignURLs, when set, attaches presigned media URLs to messages.
	SignURLs URLSigner

	mu          sync.Mutex
	lastReceipt map[string]time.Time
}

func NewService(st *store.Store, rdb *redis.Client, fanout Fanout, p *push.Sender, mediaJobs chan<- media.Job) *Service {
	return &Service{Store: st, Redis: rdb, Fanout: fanout, Push: p, MediaJobs: mediaJobs, lastReceipt: map[string]time.Time{}}
}

// ---- validation helpers (pure, unit-tested) ----

// ValidateBody checks the body/caption limits (§6). A message must have a
// body or at least one attachment.
func ValidateBody(body string, attachmentCount int) error {
	if attachmentCount > 0 {
		if utf8.RuneCountInString(body) > MaxCaptionChars {
			return fmt.Errorf("caption exceeds %d characters", MaxCaptionChars)
		}
		return nil
	}
	if stringsTrim(body) == "" {
		return errors.New("message must have a body or at least one attachment")
	}
	if utf8.RuneCountInString(body) > MaxBodyChars {
		return fmt.Errorf("body exceeds %d characters", MaxBodyChars)
	}
	return nil
}

func stringsTrim(s string) string {
	// Avoid importing strings just for TrimSpace in this hot path file is
	// fine — use a tiny local trim of ASCII whitespace.
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// CanSendInConversation encodes the §5 status rules. Returns (allowed,
// becomeAccepted, error). becomeAccepted is true for the edge case where
// the non-initiator sends in a pending/declined conversation.
func CanSendInConversation(conv *store.Conversation, senderID uuid.UUID, sentBySender int, hasAttachments bool) (bool, bool, error) {
	switch conv.Status {
	case "accepted":
		return true, false, nil
	case "pending":
		if conv.InitiatorID == senderID {
			if sentBySender >= 1 {
				return false, false, errors.New("only one message is allowed while the request is pending")
			}
			if hasAttachments {
				return false, false, errors.New("attachments are not allowed in a pending message request")
			}
			return true, false, nil
		}
		// Non-initiator sends: conversation becomes accepted (§5).
		return true, true, nil
	case "declined":
		if conv.InitiatorID == senderID {
			return false, false, errors.New("request was declined")
		}
		return true, true, nil
	default:
		return false, false, fmt.Errorf("unknown conversation status %q", conv.Status)
	}
}

// ---- sending ----

type SendInput struct {
	Sender         *store.User
	ConversationID uuid.UUID
	ClientMsgID    uuid.UUID
	Body           string
	AttachmentIDs  []uuid.UUID
}

type SendResult struct {
	Message   *store.Message
	Duplicate bool
	Dropped   bool // accepted from sender's POV but never delivered (blocked)
}

// Send validates, dedupes, persists and fans a message out (§6).
func (s *Service) Send(ctx context.Context, in SendInput) (*SendResult, error) {
	if in.Sender.EmailVerifiedAt == nil {
		return nil, errors.New("email must be verified before sending messages")
	}
	if err := ValidateBody(in.Body, len(in.AttachmentIDs)); err != nil {
		return nil, err
	}
	if len(in.AttachmentIDs) > MaxAttachments {
		return nil, fmt.Errorf("at most %d attachments per message", MaxAttachments)
	}
	conv, err := s.Store.GetConversation(ctx, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if ok, err := s.Store.IsMember(ctx, conv.ID, in.Sender.ID); err != nil {
		return nil, err
	} else if !ok {
		return nil, store.ErrNotFound // non-member: same 404 as missing (§10)
	}
	otherID, err := s.Store.OtherMember(ctx, conv.ID, in.Sender.ID)
	if err != nil {
		return nil, err
	}
	// Block rules (§5). Either direction blocks effective delivery.
	// - If the recipient blocked the sender: the send is accepted from the
	//   sender's point of view (ack + persist) but never shown, synced or
	//   pushed to the blocker. The blocked user is not told.
	// - If the sender blocked the recipient: sending is rejected outright.
	blockedByRecipient, err := s.Store.BlockedAt(ctx, otherID, in.Sender.ID)
	if err != nil {
		return nil, err
	}
	if blockedByRecipient == nil {
		// No block from the recipient: check whether the sender blocked
		// the recipient (either-direction block on sending, §5).
		if blocked, err := s.Store.IsBlockedEither(ctx, in.Sender.ID, otherID); err != nil {
			return nil, err
		} else if blocked {
			return nil, errors.New("cannot send to a user you have blocked")
		}
	}
	dropped := blockedByRecipient != nil

	sentCount, err := s.Store.CountMessagesBySender(ctx, conv.ID, in.Sender.ID)
	if err != nil {
		return nil, err
	}
	allowed, becomeAccepted, err := CanSendInConversation(conv, in.Sender.ID, sentCount, len(in.AttachmentIDs) > 0)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, errors.New("cannot send in this conversation")
	}
	if becomeAccepted {
		if err := s.Store.SetConversationStatus(ctx, conv.ID, "accepted"); err != nil {
			return nil, err
		}
		conv.Status = "accepted"
		s.invalidateConvCache(ctx, conv.ID)
	}

	var atts []store.Attachment
	if len(in.AttachmentIDs) > 0 {
		atts, err = s.Store.VerifyAttachmentsForSend(ctx, in.Sender.ID, in.AttachmentIDs)
		if err != nil {
			return nil, err
		}
	}

	// Idempotency: Redis SET NX first, DB unique constraint as backstop (§6).
	if s.Redis != nil {
		key := fmt.Sprintf("idem:%s:%s", in.Sender.ID, in.ClientMsgID)
		ok, err := s.Redis.SetNX(ctx, key, "1", time.Hour).Result()
		if err == nil && !ok {
			if orig, err := s.Store.GetMessageByClientID(ctx, in.Sender.ID, in.ClientMsgID); err == nil {
				return &SendResult{Message: orig, Duplicate: true, Dropped: dropped}, nil
			}
		}
	}

	var body *string
	if in.Body != "" {
		body = &in.Body
	}
	msg, err := s.Store.SendMessage(ctx, ids.New(), conv.ID, in.Sender.ID, in.ClientMsgID, body)
	if err != nil {
		if errors.Is(err, store.ErrDuplicateClientMsgID) {
			if orig, ferr := s.Store.GetMessageByClientID(ctx, in.Sender.ID, in.ClientMsgID); ferr == nil {
				return &SendResult{Message: orig, Duplicate: true, Dropped: dropped}, nil
			}
		}
		return nil, err
	}
	if len(atts) > 0 {
		if err := s.Store.AttachToMessage(ctx, msg.ID, in.AttachmentIDs); err != nil {
			return nil, err
		}
		msg.Attachments = atts
	}
	s.attachURLs(ctx, msg)

	if dropped {
		// Accepted from the sender's POV, never delivered (§5).
		return &SendResult{Message: msg, Dropped: true}, nil
	}

	// Fan-out to the recipient + push (async queue, never blocks delivery).
	s.publishMessageNew(ctx, otherID, msg, conv)
	if conv.Status == "accepted" {
		if s.Push != nil {
			s.Push.NotifyAccepted(otherID, in.Sender.DisplayName)
		}
	} else if conv.Status == "pending" {
		if s.Push != nil {
			s.Push.NotifyRequest(otherID)
		}
	}
	return &SendResult{Message: msg}, nil
}

func (s *Service) publishMessageNew(ctx context.Context, recipient uuid.UUID, msg *store.Message, conv *store.Conversation) {
	if s.Fanout == nil {
		return
	}
	ev, _ := json.Marshal(map[string]any{
		"type": "message.new",
		"payload": map[string]any{
			"message":      msg,
			"conversation": conv,
		},
	})
	_ = s.Fanout.Publish(ctx, recipient, ev)
}

func (s *Service) attachURLs(ctx context.Context, msg *store.Message) {
	if s.SignURLs == nil {
		return
	}
	for i := range msg.Attachments {
		u, t, err := s.SignURLs(ctx, msg.Attachments[i])
		if err == nil {
			msg.Attachments[i].URL = u
			msg.Attachments[i].ThumbURL = t
		}
	}
}

// History returns one conversation's messages after a seq (REST history,
// same replay rules as Sync).
func (s *Service) History(ctx context.Context, userID, convID uuid.UUID, afterSeq int64, limit int) ([]store.Message, error) {
	c, err := s.Store.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	if ok, err := s.Store.IsMember(ctx, convID, userID); err != nil {
		return nil, err
	} else if !ok {
		return nil, store.ErrNotFound
	}
	otherID, err := s.Store.OtherMember(ctx, convID, userID)
	if err != nil {
		return nil, err
	}
	var cutoff *time.Time
	var blockedSender uuid.UUID
	if at, err := s.Store.BlockedAt(ctx, userID, otherID); err == nil && at != nil {
		cutoff = at
		blockedSender = otherID
	}
	msgs, err := s.Store.GetMessagesAfter(ctx, convID, userID, afterSeq, limit, cutoff, blockedSender)
	if err != nil {
		return nil, err
	}
	_ = c
	for i := range msgs {
		if msgs[i].Deleted {
			msgs[i].Body = nil
			continue
		}
		atts, err := s.Store.AttachmentsForMessage(ctx, msgs[i].ID)
		if err == nil {
			msgs[i].Attachments = atts
			s.attachURLs(ctx, &msgs[i])
		}
	}
	return msgs, nil
}

// ---- sync / replay (§7) ----

// Sync returns, for every conversation of the user, the messages with
// seq > known[convID], in seq order, plus the conversation list (so
// brand-new conversations are discovered too).
func (s *Service) Sync(ctx context.Context, userID uuid.UUID, known map[uuid.UUID]int64) (map[uuid.UUID][]store.Message, []store.Conversation, error) {
	convs, err := s.Store.ListConversations(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[uuid.UUID][]store.Message, len(convs))
	for _, c := range convs {
		msgs, err := s.replayFor(ctx, c, userID, known[c.ID])
		if err != nil {
			return nil, nil, err
		}
		out[c.ID] = msgs
	}
	return out, convs, nil
}

func (s *Service) replayFor(ctx context.Context, c store.Conversation, userID uuid.UUID, afterSeq int64) ([]store.Message, error) {
	otherID, err := s.Store.OtherMember(ctx, c.ID, userID)
	if err != nil {
		return nil, err
	}
	// If *I* blocked the other user, hide their messages sent after I
	// blocked them (§7 replay rule).
	var cutoff *time.Time
	var blockedSender uuid.UUID
	if at, err := s.Store.BlockedAt(ctx, userID, otherID); err == nil && at != nil {
		cutoff = at
		blockedSender = otherID
	}
	msgs, err := s.Store.GetMessagesAfter(ctx, c.ID, userID, afterSeq, SyncPageLimit, cutoff, blockedSender)
	if err != nil {
		return nil, err
	}
	for i := range msgs {
		if msgs[i].Deleted {
			msgs[i].Body = nil // tombstone: never return original content (§6)
			continue
		}
		atts, err := s.Store.AttachmentsForMessage(ctx, msgs[i].ID)
		if err == nil {
			msgs[i].Attachments = atts
			s.attachURLs(ctx, &msgs[i])
		}
	}
	return msgs, nil
}

// ---- receipts (§6) ----

func (s *Service) MarkDelivered(ctx context.Context, convID, userID uuid.UUID, upTo int64) error {
	if !s.debounce("delivered", convID, userID) {
		return nil
	}
	return s.Store.MarkDelivered(ctx, convID, userID, upTo)
}

func (s *Service) MarkRead(ctx context.Context, convID, userID uuid.UUID, upTo int64) error {
	if !s.debounce("read", convID, userID) {
		return nil
	}
	return s.Store.MarkRead(ctx, convID, userID, upTo)
}

// debounce collapses rapid counter writes (500ms window per key).
func (s *Service) debounce(kind string, convID, userID uuid.UUID) bool {
	key := kind + ":" + convID.String() + ":" + userID.String()
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.lastReceipt[key]; ok && time.Since(last) < 500*time.Millisecond {
		return false
	}
	s.lastReceipt[key] = time.Now()
	return true
}

// ---- delete (§6) ----

func (s *Service) DeleteForMe(ctx context.Context, userID, messageID uuid.UUID) error {
	m, err := s.Store.GetMessage(ctx, messageID)
	if err != nil {
		return err
	}
	if ok, err := s.Store.IsMember(ctx, m.ConversationID, userID); err != nil {
		return err
	} else if !ok {
		return store.ErrNotFound
	}
	return s.Store.DeleteForMe(ctx, messageID, userID)
}

// DeleteForEveryone tombstones the message (sender only, 48h), enqueues
// R2 deletion of its attachments and publishes message.deleted.
func (s *Service) DeleteForEveryone(ctx context.Context, userID, messageID uuid.UUID) (bool, error) {
	m, err := s.Store.GetMessage(ctx, messageID)
	if err != nil {
		return false, err
	}
	ok, err := s.Store.DeleteForEveryone(ctx, messageID, userID)
	if err != nil || !ok {
		return ok, err
	}
	atts, _ := s.Store.AttachmentsForMessage(ctx, messageID)
	for _, a := range atts {
		if s.MediaJobs != nil {
			select {
			case s.MediaJobs <- media.Job{Kind: "delete-r2", AttachmentID: a.ID}:
			default:
			}
		}
	}
	otherID, err := s.Store.OtherMember(ctx, m.ConversationID, userID)
	if err == nil && s.Fanout != nil {
		ev, _ := json.Marshal(map[string]any{
			"type": "message.deleted",
			"payload": map[string]any{
				"id": messageID.String(), "conversation_id": m.ConversationID.String(),
				"seq": m.Seq, "deleted": true,
			},
		})
		_ = s.Fanout.Publish(ctx, otherID, ev)
	}
	return true, nil
}

// InvalidateConvCache drops the cached conversation state (called when
// status or blocks change).
func (s *Service) InvalidateConvCache(ctx context.Context, convID uuid.UUID) {
	s.invalidateConvCache(ctx, convID)
}

func (s *Service) invalidateConvCache(ctx context.Context, convID uuid.UUID) {
	if s.Redis == nil {
		return
	}
	_ = s.Redis.Del(ctx, "convcache:"+convID.String()).Err()
}
