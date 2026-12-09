// Package store is the Postgres data layer. Postgres is the single source
// of truth (requirements §2). All SQL is parameterized; no query is built
// by string-concatenating user input.
package store

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type Store struct {
	Pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	// Small pool: long-lived home server, Postgres overseas (Supabase, §2).
	// Keep hot-path
	// round trips minimal; the pool is deliberately small.
	cfg.MaxConns = 10
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) Close() { s.Pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.Pool.Ping(ctx) }

// Migrate applies forward-only embedded migrations in version order,
// recording each applied version in schema_migrations.
func (s *Store) Migrate(ctx context.Context) error {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		b, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		var version int64
		if _, err := fmt.Sscanf(name, "%d_", &version); err != nil {
			return fmt.Errorf("migration %s: bad version prefix: %w", name, err)
		}
		// The migration file itself creates schema_migrations if needed
		// (0001 does); run the SQL, then record the version idempotently.
		if _, err := s.Pool.Exec(ctx, string(b)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := s.Pool.Exec(ctx,
			`INSERT INTO schema_migrations(version) VALUES ($1) ON CONFLICT DO NOTHING`, version); err != nil {
			return fmt.Errorf("migration %s record: %w", name, err)
		}
	}
	return nil
}

// ---- shared types ----

type User struct {
	ID                uuid.UUID
	Email             string
	EmailVerifiedAt   *time.Time
	PasswordHash      string
	DisplayName       string
	Username          *string
	UsernameChangedAt *time.Time
	ShowPresence      bool
	LastSeenAt        *time.Time
	CreatedAt         time.Time
	AvatarKey         *string
	AvatarVersion     *int64
}

// PublicUser is what other users may see: never contains email (§4).
type PublicUser struct {
	UserID      uuid.UUID `json:"user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
}

type Conversation struct {
	ID           uuid.UUID  `json:"id"`
	DirectKey    string     `json:"-"`
	Status       string     `json:"status"`
	InitiatorID  uuid.UUID  `json:"initiator_id"`
	LastSeq      int64      `json:"last_seq"`
	CreatedAt    time.Time  `json:"created_at"`
	OtherUserID  uuid.UUID  `json:"other_user_id,omitempty"`
	OtherName    string     `json:"other_name,omitempty"`
	// Other member's avatar version (nil = no avatar); clients use it to
	// fetch and cache the presigned avatar URL.
	OtherAvatarVersion *int64 `json:"other_avatar_version,omitempty"`
	// Other member's read counters, so clients can derive sent/delivered/read
	// on load without waiting for live receipt events (§6).
	OtherRead      int64      `json:"other_read_seq"`
	OtherDelivered int64      `json:"other_delivered_seq"`
	LastBody       *string    `json:"last_body,omitempty"`
	LastAt       *time.Time `json:"last_at,omitempty"`
	LastSenderID *uuid.UUID `json:"last_sender_id,omitempty"`
	LastDeleted  bool       `json:"last_deleted,omitempty"`
}

type Member struct {
	ConversationID   uuid.UUID
	UserID           uuid.UUID
	LastReadSeq      int64
	LastDeliveredSeq int64
}

type Message struct {
	ID             uuid.UUID    `json:"id"`
	ConversationID uuid.UUID    `json:"conversation_id"`
	SenderID       uuid.UUID    `json:"sender_id"`
	Seq            int64        `json:"seq"`
	ClientMsgID    uuid.UUID    `json:"client_msg_id"`
	Body           *string      `json:"body"`
	CreatedAt      time.Time    `json:"created_at"`
	DeletedAt      *time.Time   `json:"deleted_at,omitempty"`
	Deleted        bool         `json:"deleted,omitempty"`
	Attachments    []Attachment `json:"attachments,omitempty"`
}

type Attachment struct {
	ID         uuid.UUID  `json:"id"`
	UploaderID uuid.UUID  `json:"-"`
	MessageID  *uuid.UUID `json:"-"`
	Position   *int16     `json:"position,omitempty"`
	StagingKey *string    `json:"-"`
	ImageKey   *string    `json:"-"`
	ThumbKey   *string    `json:"-"`
	Mime       *string    `json:"mime,omitempty"`
	SizeBytes  *int64     `json:"size_bytes,omitempty"`
	Width      *int       `json:"width,omitempty"`
	Height     *int       `json:"height,omitempty"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	URL        string     `json:"url,omitempty"`
	ThumbURL   string     `json:"thumb_url,omitempty"`
}

type Report struct {
	ID              uuid.UUID
	ReporterID      uuid.UUID
	ReportedUserID  uuid.UUID
	MessageID       *uuid.UUID
	Reason          string
	MessageSnapshot *string
	CreatedAt       time.Time
}

type PushSubscription struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Endpoint  string
	P256dh    string
	Auth      string
	UserAgent *string
	CreatedAt time.Time
}
