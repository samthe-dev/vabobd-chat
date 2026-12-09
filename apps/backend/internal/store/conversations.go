package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DirectKey builds "<smaller uuid>:<larger uuid>" (§3) so a pair of users
// can have at most one direct conversation.
func DirectKey(a, b uuid.UUID) string {
	if a.String() < b.String() {
		return a.String() + ":" + b.String()
	}
	return b.String() + ":" + a.String()
}

func (s *Store) GetConversation(ctx context.Context, id uuid.UUID) (*Conversation, error) {
	var c Conversation
	err := s.Pool.QueryRow(ctx,
		`SELECT id, direct_key, status, initiator_id, last_seq, created_at
		   FROM conversations WHERE id=$1`, id).
		Scan(&c.ID, &c.DirectKey, &c.Status, &c.InitiatorID, &c.LastSeq, &c.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

func (s *Store) GetConversationByDirectKey(ctx context.Context, key string) (*Conversation, error) {
	var c Conversation
	err := s.Pool.QueryRow(ctx,
		`SELECT id, direct_key, status, initiator_id, last_seq, created_at
		   FROM conversations WHERE direct_key=$1`, key).
		Scan(&c.ID, &c.DirectKey, &c.Status, &c.InitiatorID, &c.LastSeq, &c.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

// GetOrCreateDirect returns the (single) conversation for a pair, creating
// it as pending with initiator = a when it does not exist.
func (s *Store) GetOrCreateDirect(ctx context.Context, a, b uuid.UUID) (*Conversation, bool, error) {
	key := DirectKey(a, b)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	var c Conversation
	err = tx.QueryRow(ctx,
		`SELECT id, direct_key, status, initiator_id, last_seq, created_at
		   FROM conversations WHERE direct_key=$1`, key).
		Scan(&c.ID, &c.DirectKey, &c.Status, &c.InitiatorID, &c.LastSeq, &c.CreatedAt)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return nil, false, err
		}
		return &c, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	id := uuid.Must(uuid.NewV7())
	err = tx.QueryRow(ctx,
		`INSERT INTO conversations(id, direct_key, status, initiator_id)
		 VALUES ($1,$2,'pending',$3)
		 RETURNING id, direct_key, status, initiator_id, last_seq, created_at`,
		id, key, a).
		Scan(&c.ID, &c.DirectKey, &c.Status, &c.InitiatorID, &c.LastSeq, &c.CreatedAt)
	if err != nil {
		return nil, false, err
	}
	for _, m := range []uuid.UUID{a, b} {
		if _, err := tx.Exec(ctx,
			`INSERT INTO conversation_members(conversation_id, user_id) VALUES ($1,$2)`,
			c.ID, m); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return &c, true, nil
}

func (s *Store) IsMember(ctx context.Context, convID, userID uuid.UUID) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2)`,
		convID, userID).Scan(&ok)
	return ok, err
}

func (s *Store) GetMember(ctx context.Context, convID, userID uuid.UUID) (*Member, error) {
	var m Member
	err := s.Pool.QueryRow(ctx,
		`SELECT conversation_id, user_id, last_read_seq, last_delivered_seq
		   FROM conversation_members WHERE conversation_id=$1 AND user_id=$2`,
		convID, userID).Scan(&m.ConversationID, &m.UserID, &m.LastReadSeq, &m.LastDeliveredSeq)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &m, nil
}

// OtherMember returns the other participant of a 1:1 conversation.
func (s *Store) OtherMember(ctx context.Context, convID, userID uuid.UUID) (uuid.UUID, error) {
	var other uuid.UUID
	err := s.Pool.QueryRow(ctx,
		`SELECT user_id FROM conversation_members
		  WHERE conversation_id=$1 AND user_id <> $2 LIMIT 1`, convID, userID).Scan(&other)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrNotFound
		}
		return uuid.Nil, err
	}
	return other, nil
}

// ListConversations returns a user's conversations, newest activity first.
// Declined requests are hidden from the recipient (§5): the recipient is
// the non-initiator, so a declined conversation is only listed for its
// initiator (who keeps seeing a normal pending state).
func (s *Store) ListConversations(ctx context.Context, userID uuid.UUID) ([]Conversation, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT c.id, c.direct_key, c.status, c.initiator_id, c.last_seq, c.created_at,
		        m.user_id AS other_id, u.display_name AS other_name, u.avatar_version,
		        m.last_read_seq, m.last_delivered_seq,
		        lm.body, lm.created_at, lm.sender_id, (lm.deleted_at IS NOT NULL)
		   FROM conversations c
		   JOIN conversation_members cm ON cm.conversation_id = c.id AND cm.user_id = $1
		   JOIN conversation_members m ON m.conversation_id = c.id AND m.user_id <> $1
		   JOIN users u ON u.id = m.user_id
		   LEFT JOIN LATERAL (
		     SELECT msg.body, msg.created_at, msg.sender_id, msg.deleted_at
		       FROM messages msg WHERE msg.conversation_id = c.id
		      ORDER BY msg.seq DESC LIMIT 1
		   ) lm ON TRUE
		  WHERE NOT (c.status = 'declined' AND c.initiator_id <> $1)
		  ORDER BY COALESCE(lm.created_at, c.created_at) DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.ID, &c.DirectKey, &c.Status, &c.InitiatorID, &c.LastSeq, &c.CreatedAt,
			&c.OtherUserID, &c.OtherName, &c.OtherAvatarVersion, &c.OtherRead, &c.OtherDelivered,
			&c.LastBody, &c.LastAt, &c.LastSenderID, &c.LastDeleted); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) SetConversationStatus(ctx context.Context, convID uuid.UUID, status string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE conversations SET status=$2 WHERE id=$1`, convID, status)
	return err
}

// CountMessagesBySender counts messages a user sent in a conversation.
func (s *Store) CountMessagesBySender(ctx context.Context, convID, senderID uuid.UUID) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx,
		`SELECT count(*) FROM messages WHERE conversation_id=$1 AND sender_id=$2`,
		convID, senderID).Scan(&n)
	return n, err
}

// ---- blocks ----

func (s *Store) IsBlockedEither(ctx context.Context, a, b uuid.UUID) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM blocks
		  WHERE (blocker_id=$1 AND blocked_id=$2) OR (blocker_id=$2 AND blocked_id=$1))`,
		a, b).Scan(&ok)
	return ok, err
}

// BlockedAt returns when `blocker` blocked `blocked`, or nil.
func (s *Store) BlockedAt(ctx context.Context, blocker, blocked uuid.UUID) (*time.Time, error) {
	var at *time.Time
	err := s.Pool.QueryRow(ctx,
		`SELECT created_at FROM blocks WHERE blocker_id=$1 AND blocked_id=$2`,
		blocker, blocked).Scan(&at)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return at, nil
}

func (s *Store) Block(ctx context.Context, blocker, blocked uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO blocks(blocker_id, blocked_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`,
		blocker, blocked)
	return err
}

func (s *Store) ListBlockedBy(ctx context.Context, blocker uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT blocked_id FROM blocks WHERE blocker_id=$1 ORDER BY created_at DESC`, blocker)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---- reports ----

func (s *Store) CreateReport(ctx context.Context, id, reporter, reported uuid.UUID, messageID *uuid.UUID, reason, snapshot string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO reports(id, reporter_id, reported_user_id, message_id, reason, message_snapshot)
		 VALUES ($1,$2,$3,$4,$5,$6)`, id, reporter, reported, messageID, reason, snapshot)
	return err
}

// ---- receipts: GREATEST so counters only move forward (§6) ----

func (s *Store) MarkDelivered(ctx context.Context, convID, userID uuid.UUID, upTo int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE conversation_members
		    SET last_delivered_seq = GREATEST(last_delivered_seq, $3)
		  WHERE conversation_id=$1 AND user_id=$2`, convID, userID, upTo)
	return err
}

func (s *Store) MarkRead(ctx context.Context, convID, userID uuid.UUID, upTo int64) error {
	// Read implies delivered (§6).
	_, err := s.Pool.Exec(ctx,
		`UPDATE conversation_members
		    SET last_read_seq = GREATEST(last_read_seq, $3),
		        last_delivered_seq = GREATEST(last_delivered_seq, $3)
		  WHERE conversation_id=$1 AND user_id=$2`, convID, userID, upTo)
	return err
}

// ReceiptState derives sent/delivered/read for the caller's own messages
// from the other member's counters (§6). No per-message receipt table.
func ReceiptState(mySeq, otherDelivered, otherRead int64) string {
	switch {
	case mySeq <= otherRead:
		return "read"
	case mySeq <= otherDelivered:
		return "delivered"
	default:
		return "sent"
	}
}
