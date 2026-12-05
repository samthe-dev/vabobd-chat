package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// SendMessage persists one message in a single CTE statement: the row lock
// on conversations serializes sends per conversation and assigns a unique
// ordered seq (§6). On a duplicate (sender_id, client_msg_id) the DB unique
// constraint fires; the caller maps that to the original ack (idempotency
// backstop — Redis SET NX is the first line, see chat service).
//
// Returns the inserted message. ErrDuplicateClientMsgID is returned when
// the (sender_id, client_msg_id) unique constraint is hit.
var ErrDuplicateClientMsgID = errors.New("duplicate client_msg_id")

const sendMessageSQL = `
WITH bumped AS (
  UPDATE conversations SET last_seq = last_seq + 1 WHERE id = $1
  RETURNING last_seq
)
INSERT INTO messages(id, conversation_id, sender_id, seq, client_msg_id, body)
SELECT $2, $1, $3, bumped.last_seq, $4, $5 FROM bumped
RETURNING id, conversation_id, sender_id, seq, client_msg_id, body, created_at, deleted_at`

func (s *Store) SendMessage(ctx context.Context, id, convID, senderID, clientMsgID uuid.UUID, body *string) (*Message, error) {
	var m Message
	err := s.Pool.QueryRow(ctx, sendMessageSQL, convID, id, senderID, clientMsgID, body).
		Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.Seq, &m.ClientMsgID, &m.Body, &m.CreatedAt, &m.DeletedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrDuplicateClientMsgID
		}
		return nil, err
	}
	return &m, nil
}

// GetMessageByClientID returns the original message for a retried
// client_msg_id (duplicate ack path).
func (s *Store) GetMessageByClientID(ctx context.Context, senderID, clientMsgID uuid.UUID) (*Message, error) {
	return scanMessage(s.Pool.QueryRow(ctx,
		`SELECT id, conversation_id, sender_id, seq, client_msg_id, body, created_at, deleted_at
		   FROM messages WHERE sender_id=$1 AND client_msg_id=$2`, senderID, clientMsgID))
}

func (s *Store) GetMessage(ctx context.Context, id uuid.UUID) (*Message, error) {
	return scanMessage(s.Pool.QueryRow(ctx,
		`SELECT id, conversation_id, sender_id, seq, client_msg_id, body, created_at, deleted_at
		   FROM messages WHERE id=$1`, id))
}

func scanMessage(row pgx.Row) (*Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.Seq, &m.ClientMsgID,
		&m.Body, &m.CreatedAt, &m.DeletedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	m.Deleted = m.DeletedAt != nil
	return &m, nil
}

// GetMessagesAfter is the replay/history query (§7): everything with
// seq > known, in seq order, paginated. Rules applied in SQL:
//   - exclude messages the user deleted-for-me (message_deletions)
//   - exclude messages sent after the other user blocked the sender
//     (post-block messages are never shown to the blocker)
//   - deleted-for-everyone rows are returned as tombstones (body NULL).
//
// blockCutoff is nil when there is no block in either direction; otherwise
// messages from the blocked sender with created_at >= cutoff are hidden
// from the blocker. The caller computes the cutoff: if *I* blocked the
// other user, hide their messages sent after I blocked them.
func (s *Store) GetMessagesAfter(ctx context.Context, convID, userID uuid.UUID, afterSeq int64, limit int, blockCutoff *time.Time, blockedSender uuid.UUID) ([]Message, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT m.id, m.conversation_id, m.sender_id, m.seq, m.client_msg_id,
		        m.body, m.created_at, m.deleted_at
		   FROM messages m
		  WHERE m.conversation_id = $1 AND m.seq > $2
		    AND NOT EXISTS (SELECT 1 FROM message_deletions d
		                    WHERE d.message_id = m.id AND d.user_id = $3)
		    AND NOT ($4::timestamptz IS NOT NULL AND m.sender_id = $5
		             AND m.created_at >= $4::timestamptz)
		  ORDER BY m.seq ASC
		  LIMIT $6`, convID, afterSeq, userID, blockCutoff, blockedSender, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.SenderID, &m.Seq, &m.ClientMsgID,
			&m.Body, &m.CreatedAt, &m.DeletedAt); err != nil {
			return nil, err
		}
		m.Deleted = m.DeletedAt != nil
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteForMe records a delete-for-me (§6).
func (s *Store) DeleteForMe(ctx context.Context, messageID, userID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO message_deletions(message_id, user_id) VALUES ($1,$2)
		 ON CONFLICT DO NOTHING`, messageID, userID)
	return err
}

// DeleteForEveryone tombstones a message: sender only, within 48h (§6).
// Returns (ok, error): ok=false when the message is not the sender's or
// is older than 48h.
func (s *Store) DeleteForEveryone(ctx context.Context, messageID, senderID uuid.UUID) (bool, error) {
	ct, err := s.Pool.Exec(ctx,
		`UPDATE messages SET deleted_at=now(), body=NULL
		  WHERE id=$1 AND sender_id=$2 AND deleted_at IS NULL
		    AND created_at > now() - interval '48 hours'`,
		messageID, senderID)
	if err != nil {
		return false, err
	}
	return ct.RowsAffected() == 1, nil
}

// AttachmentsForMessage returns ready attachments of a message.
func (s *Store) AttachmentsForMessage(ctx context.Context, messageID uuid.UUID) ([]Attachment, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, uploader_id, message_id, position, staging_key, image_key, thumb_key,
		        mime, size_bytes, width, height, status, created_at
		   FROM attachments WHERE message_id=$1 ORDER BY position ASC NULLS LAST`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAttachments(rows)
}

func scanAttachments(rows pgx.Rows) ([]Attachment, error) {
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.UploaderID, &a.MessageID, &a.Position, &a.StagingKey,
			&a.ImageKey, &a.ThumbKey, &a.Mime, &a.SizeBytes, &a.Width, &a.Height,
			&a.Status, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AttachToMessage links verified attachments to a message and records
// their position (0..2). Only attachments still unattached are linked.
func (s *Store) AttachToMessage(ctx context.Context, messageID uuid.UUID, attachmentIDs []uuid.UUID) error {
	for i, aid := range attachmentIDs {
		pos := int16(i)
		ct, err := s.Pool.Exec(ctx,
			`UPDATE attachments SET message_id=$1, position=$3
			  WHERE id=$2 AND message_id IS NULL`, messageID, aid, pos)
		if err != nil {
			return err
		}
		if ct.RowsAffected() != 1 {
			return errors.New("attachment already attached or missing")
		}
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return err != nil && strings.Contains(err.Error(), "23505")
}
