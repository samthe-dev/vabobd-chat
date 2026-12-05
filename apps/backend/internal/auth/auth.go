// Package auth implements password hashing (Argon2id), JWT access tokens,
// refresh-token helpers, and username rules (requirements §4).
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

// Argon2id parameters tuned to roughly 100-250ms on the home server (§4).
// time=3, memory=64MiB, threads=4, key length 32.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

// HashPassword returns a PHC-style string: $argon2id$v=19$m=...,t=...,p=...$salt$hash
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads, b64(salt), b64(hash)), nil
}

func VerifyPassword(password, encoded string) (bool, error) {
	var m, t, p uint32
	var saltB64, hashB64 string
	if _, err := fmt.Sscanf(encoded, "$argon2id$v=19$m=%d,t=%d,p=%d$",
		&m, &t, &p); err != nil {
		return false, fmt.Errorf("bad password hash format: %w", err)
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		return false, errors.New("bad password hash format")
	}
	saltB64, hashB64 = parts[4], parts[5]
	salt, err := base64.RawStdEncoding.DecodeString(saltB64)
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(hashB64)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, t, m, uint8(p), uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// ---- JWT access tokens (15 min, §4) ----

type AccessClaims struct {
	UserID uuid.UUID `json:"sub"`
	jwt.RegisteredClaims
}

func NewAccessToken(secret, userID string, ttl time.Duration) (string, error) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := AccessClaims{
		UserID: uid,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).
		SignedString([]byte(secret))
}

func ParseAccessToken(secret, token string) (uuid.UUID, error) {
	var claims AccessClaims
	parsed, err := jwt.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method %v", t.Header["alg"])
		}
		return []byte(secret), nil
	})
	if err != nil || !parsed.Valid {
		return uuid.Nil, errors.New("invalid access token")
	}
	return claims.UserID, nil
}

// NewOpaqueToken returns a 32-byte random token, base64url-encoded, for
// refresh tokens and email tokens (stored hashed in the DB).
func NewOpaqueToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ---- usernames (§4) ----

var usernameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{2,29}$`)

var reservedUsernames = map[string]bool{
	"admin": true, "support": true, "system": true, "vabobd": true,
	"help": true, "root": true, "official": true, "moderator": true,
	"owner": true, "staff": true, "security": true, "info": true,
	"contact": true, "team": true, "chat": true, "null": true,
	"anonymous": true, "deleted": true, "bot": true, "service": true,
}

// ValidateUsername checks format, lower-casing, and the reserved list.
// Returns the normalised (lowercase) username.
func ValidateUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if !usernameRe.MatchString(u) {
		return "", errors.New("username must match ^[a-z][a-z0-9_]{2,29}$")
	}
	if reservedUsernames[u] {
		return "", errors.New("username is reserved")
	}
	return u, nil
}
