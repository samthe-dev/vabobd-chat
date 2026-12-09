package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("not found")

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.EmailVerifiedAt, &u.PasswordHash,
		&u.DisplayName, &u.Username, &u.UsernameChangedAt, &u.ShowPresence,
		&u.LastSeenAt, &u.CreatedAt, &u.AvatarKey, &u.AvatarVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

const userCols = `id, email, email_verified_at, password_hash, display_name,
	username, username_changed_at, show_presence, last_seen_at, created_at,
	avatar_key, avatar_version`

func (s *Store) CreateUser(ctx context.Context, id uuid.UUID, email, passwordHash, displayName string) (*User, error) {
	row := s.Pool.QueryRow(ctx,
		`INSERT INTO users(id, email, password_hash, display_name) VALUES ($1,$2,$3,$4)
		 RETURNING `+userCols, id, email, passwordHash, displayName)
	return scanUser(row)
}

func (s *Store) GetUserByID(ctx context.Context, id uuid.UUID) (*User, error) {
	return scanUser(s.Pool.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE id=$1`, id))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.Pool.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE email=$1`, email))
}

// GetUserByLoginID looks up by email or username (login identifier, §4).
func (s *Store) GetUserByLoginID(ctx context.Context, identifier string) (*User, error) {
	return scanUser(s.Pool.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE email=$1 OR username=$1`, identifier))
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.Pool.QueryRow(ctx,
		`SELECT `+userCols+` FROM users WHERE username=$1`, username))
}

func (s *Store) UpdateDisplayName(ctx context.Context, id uuid.UUID, displayName string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET display_name=$2 WHERE id=$1`, id, displayName)
	return err
}

func (s *Store) SetShowPresence(ctx context.Context, id uuid.UUID, show bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET show_presence=$2 WHERE id=$1`, id, show)
	return err
}

// SetAvatar records the R2 key and version of the processed avatar image.
func (s *Store) SetAvatar(ctx context.Context, id uuid.UUID, key string, version int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET avatar_key=$2, avatar_version=$3 WHERE id=$1`, id, key, version)
	return err
}

func (s *Store) SetLastSeen(ctx context.Context, id uuid.UUID, at time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET last_seen_at=$2 WHERE id=$1`, id, at)
	return err
}

func (s *Store) MarkEmailVerified(ctx context.Context, id uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET email_verified_at=now() WHERE id=$1`, id)
	return err
}

func (s *Store) UpdatePassword(ctx context.Context, id uuid.UUID, hash string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET password_hash=$2 WHERE id=$1`, id, hash)
	return err
}

// SetUsername enforces the 14-day change cooldown in SQL: the update only
// applies when username_changed_at is null or older than 14 days, unless
// the user has never had a username. Returns (ok, error).
func (s *Store) SetUsername(ctx context.Context, id uuid.UUID, username string) (bool, error) {
	ct, err := s.Pool.Exec(ctx,
		`UPDATE users SET username=$2, username_changed_at=now() WHERE id=$1
		  AND (username_changed_at IS NULL OR username_changed_at < now() - interval '14 days'
		       OR username IS NULL)`,
		id, username)
	if err != nil {
		return false, err
	}
	return ct.RowsAffected() == 1, nil
}

// ---- email tokens (verification + password reset) ----

func hashToken(raw string) []byte {
	h := sha256.Sum256([]byte(raw))
	return h[:]
}

// CreateEmailToken stores only the hash of the raw token.
func (s *Store) CreateEmailToken(ctx context.Context, id, userID uuid.UUID, kind, raw string, expires time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO email_tokens(id, user_id, kind, token_hash, expires_at)
		 VALUES ($1,$2,$3,$4,$5)`, id, userID, kind, hashToken(raw), expires)
	return err
}

// ConsumeEmailToken validates a raw token (single use, unexpired) and marks
// it used. Returns the user id.
func (s *Store) ConsumeEmailToken(ctx context.Context, kind, raw string) (uuid.UUID, error) {
	var userID uuid.UUID
	err := s.Pool.QueryRow(ctx,
		`UPDATE email_tokens SET used_at=now()
		  WHERE kind=$1 AND token_hash=$2 AND used_at IS NULL AND expires_at > now()
		  RETURNING user_id`, kind, hashToken(raw)).Scan(&userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrNotFound
		}
		return uuid.Nil, err
	}
	return userID, nil
}

// ---- refresh tokens ----

func (s *Store) CreateRefreshToken(ctx context.Context, id, userID, familyID uuid.UUID, raw string, expires time.Time, userAgent string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO refresh_tokens(id, user_id, family_id, token_hash, expires_at, user_agent)
		 VALUES ($1,$2,$3,$4,$5,$6)`, id, userID, familyID, hashToken(raw), expires, userAgent)
	return err
}

// RefreshTokenRow is the stored row for one refresh token.
type RefreshTokenRow struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	FamilyID  uuid.UUID
	ExpiresAt time.Time
	RevokedAt *time.Time
}

func (s *Store) GetRefreshToken(ctx context.Context, raw string) (*RefreshTokenRow, error) {
	var r RefreshTokenRow
	err := s.Pool.QueryRow(ctx,
		`SELECT id, user_id, family_id, expires_at, revoked_at
		   FROM refresh_tokens WHERE token_hash=$1`, hashToken(raw)).
		Scan(&r.ID, &r.UserID, &r.FamilyID, &r.ExpiresAt, &r.RevokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &r, nil
}

func (s *Store) RevokeRefreshFamily(ctx context.Context, familyID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at=now()
		  WHERE family_id=$1 AND revoked_at IS NULL`, familyID)
	return err
}

func (s *Store) RevokeAllRefreshTokens(ctx context.Context, userID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at=now()
		  WHERE user_id=$1 AND revoked_at IS NULL`, userID)
	return err
}

func (s *Store) RevokeRefreshToken(ctx context.Context, id uuid.UUID) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at=now() WHERE id=$1`, id)
	return err
}
