package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ---- attachments ----

func (s *Store) CreateAttachment(ctx context.Context, id, uploaderID uuid.UUID, stagingKey, mime string, sizeBytes int64) (*Attachment, error) {
	var a Attachment
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO attachments(id, uploader_id, staging_key, mime, size_bytes, status)
		 VALUES ($1,$2,$3,$4,$5,'uploading')
		 RETURNING id, uploader_id, message_id, position, staging_key, image_key, thumb_key,
		           mime, size_bytes, width, height, status, created_at`,
		id, uploaderID, stagingKey, mime, sizeBytes).
		Scan(&a.ID, &a.UploaderID, &a.MessageID, &a.Position, &a.StagingKey, &a.ImageKey,
			&a.ThumbKey, &a.Mime, &a.SizeBytes, &a.Width, &a.Height, &a.Status, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) GetAttachment(ctx context.Context, id uuid.UUID) (*Attachment, error) {
	var a Attachment
	err := s.Pool.QueryRow(ctx,
		`SELECT id, uploader_id, message_id, position, staging_key, image_key, thumb_key,
		        mime, size_bytes, width, height, status, created_at
		   FROM attachments WHERE id=$1`, id).
		Scan(&a.ID, &a.UploaderID, &a.MessageID, &a.Position, &a.StagingKey, &a.ImageKey,
			&a.ThumbKey, &a.Mime, &a.SizeBytes, &a.Width, &a.Height, &a.Status, &a.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &a, nil
}

func (s *Store) SetAttachmentStatus(ctx context.Context, id uuid.UUID, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE attachments SET status=$2 WHERE id=$1`, id, status)
	return err
}

func (s *Store) SetAttachmentReady(ctx context.Context, id uuid.UUID, imageKey, thumbKey string, width, height int, sizeBytes int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE attachments SET status='ready', image_key=$2, thumb_key=$3,
		        width=$4, height=$5, size_bytes=$6 WHERE id=$1`,
		id, imageKey, thumbKey, width, height, sizeBytes)
	return err
}

func (s *Store) MarkAttachmentDeleted(ctx context.Context, id uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE attachments SET status='deleted' WHERE id=$1`, id)
	return err
}

// VerifyAttachmentsForSend checks every id: uploaded by sender, status
// ready, not already attached. Returns the attachments in order.
func (s *Store) VerifyAttachmentsForSend(ctx context.Context, senderID uuid.UUID, ids []uuid.UUID) ([]Attachment, error) {
	out := make([]Attachment, 0, len(ids))
	for _, id := range ids {
		a, err := s.GetAttachment(ctx, id)
		if err != nil {
			return nil, err
		}
		if a.UploaderID != senderID || a.Status != "ready" || a.MessageID != nil {
			return nil, errors.New("attachment not available for send")
		}
		out = append(out, *a)
	}
	return out, nil
}

// ---- push subscriptions ----

func (s *Store) CreatePushSubscription(ctx context.Context, id, userID uuid.UUID, endpoint, p256dh, auth, userAgent string) (*PushSubscription, error) {
	var p PushSubscription
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO push_subscriptions(id, user_id, endpoint, p256dh, auth, user_agent)
		 VALUES ($1,$2,$3,$4,$5,$6)
		 ON CONFLICT (endpoint) DO UPDATE SET user_id=EXCLUDED.user_id, p256dh=EXCLUDED.p256dh,
		       auth=EXCLUDED.auth, user_agent=EXCLUDED.user_agent
		 RETURNING id, user_id, endpoint, p256dh, auth, user_agent, created_at`,
		id, userID, endpoint, p256dh, auth, userAgent).
		Scan(&p.ID, &p.UserID, &p.Endpoint, &p.P256dh, &p.Auth, &p.UserAgent, &p.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) DeletePushSubscription(ctx context.Context, id, userID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM push_subscriptions WHERE id=$1 AND user_id=$2`, id, userID)
	return err
}

func (s *Store) DeletePushSubscriptionByEndpoint(ctx context.Context, endpoint string) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM push_subscriptions WHERE endpoint=$1`, endpoint)
	return err
}

func (s *Store) ListPushSubscriptions(ctx context.Context, userID uuid.UUID) ([]PushSubscription, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, user_id, endpoint, p256dh, auth, user_agent, created_at
		   FROM push_subscriptions WHERE user_id=$1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushSubscription
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.ID, &p.UserID, &p.Endpoint, &p.P256dh, &p.Auth, &p.UserAgent, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) TouchPushSubscription(ctx context.Context, id uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE push_subscriptions SET last_success_at=now() WHERE id=$1`, id)
	return err
}
