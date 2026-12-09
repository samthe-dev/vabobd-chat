// Package httpapi is the REST surface (requirements §4, §5, §8, §9, §10).
// Every conversation-scoped route checks membership; identity comes only
// from the verified access token, never from a user_id parameter.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"vabobd.chat/backend/internal/auth"
	"vabobd.chat/backend/internal/chat"
	"vabobd.chat/backend/internal/config"
	"vabobd.chat/backend/internal/ids"
	"vabobd.chat/backend/internal/mailer"
	"vabobd.chat/backend/internal/media"
	"vabobd.chat/backend/internal/push"
	"vabobd.chat/backend/internal/ratelimit"
	"vabobd.chat/backend/internal/s3"
	"vabobd.chat/backend/internal/store"
	"vabobd.chat/backend/internal/ws"
)

type ctxKey string

const userCtxKey ctxKey = "user"

type Server struct {
	Cfg     config.Config
	Store   *store.Store
	Redis   *redis.Client
	Hub     *ws.Hub
	Chat    *chat.Service
	Tickets ws.TicketStore
	Limiter *ratelimit.Limiter
	Mailer  mailer.Mailer
	S3      *s3.Client
	Worker  *media.Worker
	Push    *push.Sender
	Log     *slog.Logger
	mux     *http.ServeMux
}

func New(cfg config.Config, st *store.Store, rdb *redis.Client, hub *ws.Hub,
	chatSvc *chat.Service, tickets ws.TicketStore, limiter *ratelimit.Limiter,
	m mailer.Mailer, s3c *s3.Client, worker *media.Worker, p *push.Sender, log *slog.Logger) *Server {
	s := &Server{Cfg: cfg, Store: st, Redis: rdb, Hub: hub, Chat: chatSvc,
		Tickets: tickets, Limiter: limiter, Mailer: m, S3: s3c, Worker: worker, Push: p, Log: log}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// CORS: only the frontend origin, with credentials (§4).
	origin := r.Header.Get("Origin")
	if s.originAllowed(origin) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Requested-With, X-CSRF-Token")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		w.Header().Set("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	reqID := r.Header.Get("X-Request-ID")
	if reqID == "" {
		reqID = ids.NewString()
	}
	w.Header().Set("X-Request-ID", reqID)
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", s.handleHealth)
	m.HandleFunc("GET /readyz", s.handleReady)

	// Auth (§4)
	m.HandleFunc("POST /v1/auth/register", s.handleRegister)
	m.HandleFunc("POST /v1/auth/login", s.handleLogin)
	m.HandleFunc("POST /v1/auth/refresh", s.handleRefresh)
	m.HandleFunc("POST /v1/auth/logout", s.handleLogout)
	m.HandleFunc("POST /v1/auth/verify-email", s.handleVerifyEmail)
	m.HandleFunc("POST /v1/auth/request-password-reset", s.handleRequestReset)
	m.HandleFunc("POST /v1/auth/reset-password", s.handleResetPassword)
	m.HandleFunc("POST /v1/auth/resend-verification", s.authRequired(s.handleResendVerification))

	// Me / username (§4)
	m.HandleFunc("GET /v1/me", s.authRequired(s.handleMe))
	m.HandleFunc("PATCH /v1/me", s.authRequired(s.handleUpdateMe))
	m.HandleFunc("POST /v1/me/username", s.authRequired(s.handleSetUsername))
	m.HandleFunc("POST /v1/me/avatar", s.authRequired(s.handleAvatarUpload))
	m.HandleFunc("GET /v1/users/{id}/avatar", s.authRequired(s.handleAvatarURL))
	m.HandleFunc("GET /v1/users/search", s.authRequired(s.handleUserSearch))

	// WebSocket ticket (§7)
	m.HandleFunc("POST /v1/ws-ticket", s.authRequired(s.handleWSTicket))

	// Conversations / messages (§5, §6)
	m.HandleFunc("GET /v1/conversations", s.authRequired(s.handleListConversations))
	m.HandleFunc("POST /v1/conversations", s.authRequired(s.handleCreateConversation))
	m.HandleFunc("POST /v1/conversations/{id}/accept", s.authRequired(s.handleAcceptConversation))
	m.HandleFunc("POST /v1/conversations/{id}/decline", s.authRequired(s.handleDeclineConversation))
	m.HandleFunc("GET /v1/conversations/{id}/messages", s.authRequired(s.handleListMessages))
	m.HandleFunc("POST /v1/conversations/{id}/messages", s.authRequired(s.handleSendMessageREST))

	// Blocks / reports (§5)
	m.HandleFunc("POST /v1/blocks", s.authRequired(s.handleBlock))
	m.HandleFunc("GET /v1/blocks", s.authRequired(s.handleListBlocks))
	m.HandleFunc("POST /v1/reports", s.authRequired(s.handleReport))

	// Media (§8)
	m.HandleFunc("POST /v1/attachments", s.authRequired(s.handleCreateAttachment))
	m.HandleFunc("POST /v1/attachments/{id}/complete", s.authRequired(s.handleCompleteAttachment))
	m.HandleFunc("GET /v1/attachments/{id}/url", s.authRequired(s.handleAttachmentURL))

	// Push (§9)
	m.HandleFunc("POST /v1/push/subscriptions", s.authRequired(s.handleCreatePushSubscription))
	m.HandleFunc("DELETE /v1/push/subscriptions/{id}", s.authRequired(s.handleDeletePushSubscription))

	s.mux = m
}

// ---- helpers ----

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) writeErr(w http.ResponseWriter, status int, code string) {
	s.writeJSON(w, status, map[string]string{"error": code})
}

func decodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(userCtxKey).(*store.User)
	return u
}

func (s *Server) requireVerified(u *store.User) bool { return u.EmailVerifiedAt != nil }

// limitOr429 applies a rate limit; on limit it writes 429 + Retry-After.
func (s *Server) limitOr429(w http.ResponseWriter, r *http.Request, action, scope string, limit int64, window time.Duration) bool {
	if s.Limiter == nil {
		return true
	}
	_, retryAfter, err := s.Limiter.Allow(r.Context(), action, scope, limit, window)
	if err != nil {
		if errors.Is(err, ratelimit.ErrLimited) {
			w.Header().Set("Retry-After", ratelimit.RetryAfterSeconds(retryAfter))
			s.writeErr(w, http.StatusTooManyRequests, "rate_limited")
			return false
		}
		s.Log.Warn("rate limiter error", "action", action, "err", err)
	}
	return true
}

func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		return strings.Split(fwd, ",")[0]
	}
	// RemoteAddr is host:port; rate-limit scopes must key on the host only,
	// or every keep-alive connection gets its own bucket.
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// authRequired validates the Bearer access token and loads the user.
func (s *Server) authRequired(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "" || token == r.Header.Get("Authorization") {
			s.writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		userID, err := auth.ParseAccessToken(s.Cfg.JWTSecret, token)
		if err != nil {
			s.writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		u, err := s.Store.GetUserByID(r.Context(), userID)
		if err != nil {
			s.writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next(w, r.WithContext(ctx))
	}
}

// issueTokens creates a fresh access token + rotating refresh token and
// sets the refresh cookie (HttpOnly, Secure, SameSite=Lax, §4).
func (s *Server) issueTokens(w http.ResponseWriter, r *http.Request, userID uuid.UUID) (string, error) {
	access, err := auth.NewAccessToken(s.Cfg.JWTSecret, userID.String(), config.AccessTokenTTL)
	if err != nil {
		return "", err
	}
	raw, err := auth.NewOpaqueToken()
	if err != nil {
		return "", err
	}
	familyID := ids.New()
	if err := s.Store.CreateRefreshToken(r.Context(), ids.New(), userID, familyID, raw,
		time.Now().Add(config.RefreshTokenTTL), r.UserAgent()); err != nil {
		return "", err
	}
	s.setRefreshCookie(w, raw)
	return access, nil
}

func (s *Server) setRefreshCookie(w http.ResponseWriter, raw string) {
	c := &http.Cookie{
		Name:     "refresh_token",
		Value:    raw,
		Path:     "/v1/auth",
		MaxAge:   int(config.RefreshTokenTTL.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	}
	if s.Cfg.Env == "prod" {
		c.Domain = "chat-connection.vabobd.top"
	}
	http.SetCookie(w, c)
}

func (s *Server) clearRefreshCookie(w http.ResponseWriter) {
	c := &http.Cookie{Name: "refresh_token", Value: "", Path: "/v1/auth", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	if s.Cfg.Env == "prod" {
		c.Domain = "chat-connection.vabobd.top"
	}
	http.SetCookie(w, c)
}

// originAllowed reports whether the request Origin is in the allowed list.
func (s *Server) originAllowed(origin string) bool {
	for _, allowed := range s.Cfg.AllowedOrigins {
		if origin == allowed {
			return true
		}
	}
	return false
}

// checkCSRF enforces the Origin header + custom header on cookie-auth
// endpoints (§4 CSRF defense).
func (s *Server) checkCSRF(w http.ResponseWriter, r *http.Request) bool {
	if !s.originAllowed(r.Header.Get("Origin")) {
		s.writeErr(w, http.StatusForbidden, "bad_origin")
		return false
	}
	if r.Header.Get("X-Requested-With") == "" {
		s.writeErr(w, http.StatusForbidden, "csrf_header_required")
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := s.Store.Ping(ctx); err != nil {
		s.writeErr(w, http.StatusServiceUnavailable, "db_unavailable")
		return
	}
	if s.Redis != nil {
		if err := s.Redis.Ping(ctx).Err(); err != nil {
			s.writeErr(w, http.StatusServiceUnavailable, "redis_unavailable")
			return
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
