// Package config loads server configuration from the environment.
// Secrets are never logged and never committed; see .env.example.
package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port          string
	DatabaseURL   string
	RedisAddr     string
	RedisPassword string
	JWTSecret       string
	// AllowedOrigins is ALLOWED_ORIGIN split on commas; AllowedOrigin is
	// the canonical (first) origin used to build email links.
	AllowedOrigin  string
	AllowedOrigins []string
	// R2 (Cloudflare) — empty means media storage is disabled and the
	// attachment endpoints return 503 with a clear error.
	R2AccountID       string
	R2AccessKeyID     string
	R2SecretAccessKey string
	R2Bucket          string
	// Brevo — empty BREVO_API_KEY means the log-only mailer is used.
	BrevoAPIKey string
	BrevoSender string
	// VAPID for Web Push — empty means push endpoints return 503.
	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string
	// Media worker pool size (default 2 per requirements §8).
	MediaWorkers int
	// Env is "dev" or "prod"; affects cookie Secure flag handling.
	Env string
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// splitOrigins parses a comma-separated ALLOWED_ORIGIN value. Trailing
// slashes are stripped: browsers send origins without one (https://x.com),
// and the checks are exact string matches.
func splitOrigins(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimRight(strings.TrimSpace(p), "/")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func Load() Config {
	workers, _ := strconv.Atoi(env("MEDIA_WORKERS", "2"))
	if workers < 1 {
		workers = 1
	}
	origins := splitOrigins(env("ALLOWED_ORIGIN", "https://chat.vabobd.top"))
	if len(origins) == 0 {
		origins = []string{"https://chat.vabobd.top"}
	}
	return Config{
		Port:              env("PORT", "8567"),
		DatabaseURL:       env("DATABASE_URL", ""),
		RedisAddr:         env("REDIS_ADDR", "vabobd-chat-redis:8568"),
		RedisPassword:     env("REDIS_PASSWORD", ""),
		JWTSecret:         env("JWT_SECRET", ""),
		AllowedOrigin:     origins[0],
		AllowedOrigins:    origins,
		R2AccountID:       env("R2_ACCOUNT_ID", ""),
		R2AccessKeyID:     env("R2_ACCESS_KEY_ID", ""),
		R2SecretAccessKey: env("R2_SECRET_ACCESS_KEY", ""),
		R2Bucket:          env("R2_BUCKET", ""),
		BrevoAPIKey:       env("BREVO_API_KEY", ""),
		BrevoSender:       env("BREVO_SENDER", "noreply@vabobd.top"),
		VAPIDPublicKey:    env("VAPID_PUBLIC_KEY", ""),
		VAPIDPrivateKey:   env("VAPID_PRIVATE_KEY", ""),
		VAPIDSubject:      env("VAPID_SUBJECT", "mailto:admin@vabobd.top"),
		MediaWorkers:      workers,
		Env:               env("ENV", "prod"),
	}
}

// AccessTokenTTL is 15 minutes; refresh tokens live 30 days (§4).
const (
	AccessTokenTTL  = 15 * time.Minute
	RefreshTokenTTL = 30 * 24 * time.Hour
	WSTicketTTL     = 30 * time.Second
	VerifyTokenTTL  = 24 * time.Hour
	ResetTokenTTL   = time.Hour
)
