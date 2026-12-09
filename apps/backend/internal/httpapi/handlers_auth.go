package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"vabobd.chat/backend/internal/auth"
	"vabobd.chat/backend/internal/config"
	"vabobd.chat/backend/internal/ids"
	"vabobd.chat/backend/internal/store"
)

type registerReq struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

// handleRegister creates an account. The response is identical whether
// or not the email already exists (§4, no email enumeration): on an
// existing email the owner gets a "someone tried to register" email.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.limitOr429(w, r, "register", clientIP(r), 5, time.Hour) {
		return
	}
	var req registerReq
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if !strings.Contains(req.Email, "@") || len(req.Password) < 8 || len(req.Password) > 128 || strings.TrimSpace(req.DisplayName) == "" {
		s.writeErr(w, http.StatusBadRequest, "invalid_input")
		return
	}
	existing, err := s.Store.GetUserByEmail(r.Context(), req.Email)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if existing != nil {
		// Do not reveal the account exists; notify the owner instead.
		_ = s.Mailer.Send(r.Context(), req.Email, "Someone tried to register with your email",
			"Someone tried to create a vabobd chat account with this email address. If this was not you, you can ignore this message.",
			"<p>Someone tried to create a vabobd chat account with this email address. If this was not you, you can ignore this message.</p>")
		s.writeJSON(w, http.StatusCreated, map[string]string{"message": "check your email to verify your account"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	u, err := s.Store.CreateUser(r.Context(), ids.New(), req.Email, hash, strings.TrimSpace(req.DisplayName))
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.sendVerificationEmail(r, u)
	s.writeJSON(w, http.StatusCreated, map[string]string{"message": "check your email to verify your account"})
}

func (s *Server) sendVerificationEmail(r *http.Request, u *store.User) {
	raw, err := auth.NewOpaqueToken()
	if err != nil {
		return
	}
	if err := s.Store.CreateEmailToken(r.Context(), ids.New(), u.ID, "verify", raw, time.Now().Add(config.VerifyTokenTTL)); err != nil {
		return
	}
	link := s.Cfg.AllowedOrigin + "/verify?token=" + raw
	_ = s.Mailer.Send(r.Context(), u.Email, "Verify your vabobd chat account",
		"Verify your account: "+link+" (expires in 24 hours)",
		`<p>Verify your vabobd chat account: <a href="`+link+`">`+link+`</a> (expires in 24 hours)</p>`)
}

type loginReq struct {
	Identifier string `json:"identifier"` // email or username
	Password   string `json:"password"`
}

// handleLogin: generic error for any failure (§4).
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	scope := clientIP(r) + ":" + strings.ToLower(strings.TrimSpace(req.Identifier))
	if !s.limitOr429(w, r, "login", scope, 5, time.Minute) {
		return
	}
	u, err := s.Store.GetUserByLoginID(r.Context(), strings.TrimSpace(req.Identifier))
	if err != nil {
		s.writeErr(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	ok, err := auth.VerifyPassword(req.Password, u.PasswordHash)
	if err != nil || !ok {
		s.writeErr(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	access, err := s.issueTokens(w, r, u.ID)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer",
		"expires_in": int(config.AccessTokenTTL.Seconds()),
		"user":       meView(u),
	})
}

func meView(u *store.User) map[string]any {
	return map[string]any{
		"user_id": u.ID.String(), "email": u.Email,
		"display_name": u.DisplayName, "username": u.Username,
		"email_verified": u.EmailVerifiedAt != nil,
		"show_presence":  u.ShowPresence,
		"avatar_version": u.AvatarVersion,
	}
}

// handleRefresh rotates the refresh token. Presenting an already-rotated
// (revoked) token is reuse: the whole family is revoked (§4).
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	cookie, err := r.Cookie("refresh_token")
	if err != nil || cookie.Value == "" {
		s.writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	row, err := s.Store.GetRefreshToken(r.Context(), cookie.Value)
	if err != nil {
		s.writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if row.RevokedAt != nil {
		// Reuse of a rotated token: revoke the whole family (§4).
		_ = s.Store.RevokeRefreshFamily(r.Context(), row.FamilyID)
		s.clearRefreshCookie(w)
		s.writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if time.Now().After(row.ExpiresAt) {
		s.writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// Rotate: revoke the presented token, issue a new one in the same family.
	if err := s.Store.RevokeRefreshToken(r.Context(), row.ID); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	raw, err := auth.NewOpaqueToken()
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := s.Store.CreateRefreshToken(r.Context(), ids.New(), row.UserID, row.FamilyID, raw,
		time.Now().Add(config.RefreshTokenTTL), r.UserAgent()); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.setRefreshCookie(w, raw)
	access, err := auth.NewAccessToken(s.Cfg.JWTSecret, row.UserID.String(), config.AccessTokenTTL)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer",
		"expires_in": int(config.AccessTokenTTL.Seconds()),
	})
}

// handleLogout revokes the refresh-token family.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if cookie, err := r.Cookie("refresh_token"); err == nil && cookie.Value != "" {
		if row, err := s.Store.GetRefreshToken(r.Context(), cookie.Value); err == nil {
			_ = s.Store.RevokeRefreshFamily(r.Context(), row.FamilyID)
		}
	}
	s.clearRefreshCookie(w)
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "logged out"})
}

type tokenReq struct {
	Token string `json:"token"`
}

func (s *Server) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req tokenReq
	if err := decodeJSON(r, &req); err != nil || req.Token == "" {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	userID, err := s.Store.ConsumeEmailToken(r.Context(), "verify", req.Token)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid_token")
		return
	}
	if err := s.Store.MarkEmailVerified(r.Context(), userID); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "email verified"})
}

type emailReq struct {
	Email string `json:"email"`
}

func (s *Server) handleRequestReset(w http.ResponseWriter, r *http.Request) {
	var req emailReq
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !s.limitOr429(w, r, "reset-email", email, 3, time.Hour) {
		return
	}
	// Identical response whether or not the email is registered (§4).
	u, err := s.Store.GetUserByEmail(r.Context(), email)
	if err == nil {
		raw, err := auth.NewOpaqueToken()
		if err == nil {
			_ = s.Store.CreateEmailToken(r.Context(), ids.New(), u.ID, "reset", raw, time.Now().Add(config.ResetTokenTTL))
			link := s.Cfg.AllowedOrigin + "/reset-password?token=" + raw
			_ = s.Mailer.Send(r.Context(), email, "Reset your vabobd chat password",
				"Reset your password: "+link+" (expires in 1 hour)",
				`<p>Reset your vabobd chat password: <a href="`+link+`">`+link+`</a> (expires in 1 hour)</p>`)
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "if the email is registered, a reset link was sent"})
}

type resetReq struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetReq
	if err := decodeJSON(r, &req); err != nil || req.Token == "" || len(req.Password) < 8 || len(req.Password) > 128 {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	userID, err := s.Store.ConsumeEmailToken(r.Context(), "reset", req.Token)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid_token")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := s.Store.UpdatePassword(r.Context(), userID, hash); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	// A successful reset revokes all refresh tokens (§4).
	_ = s.Store.RevokeAllRefreshTokens(r.Context(), userID)
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "password reset"})
}

func (s *Server) handleResendVerification(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if !s.limitOr429(w, r, "resend-verification", u.ID.String(), 3, time.Hour) {
		return
	}
	if u.EmailVerifiedAt != nil {
		s.writeJSON(w, http.StatusOK, map[string]string{"message": "already verified"})
		return
	}
	s.sendVerificationEmail(r, u)
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "verification email sent"})
}

// ---- me / username ----

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, meView(s.currentUser(r)))
}

type updateMeReq struct {
	DisplayName  *string `json:"display_name"`
	ShowPresence *bool   `json:"show_presence"`
}

func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	var req updateMeReq
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if req.DisplayName != nil {
		if strings.TrimSpace(*req.DisplayName) == "" {
			s.writeErr(w, http.StatusBadRequest, "invalid_input")
			return
		}
		if err := s.Store.UpdateDisplayName(r.Context(), u.ID, strings.TrimSpace(*req.DisplayName)); err != nil {
			s.writeErr(w, http.StatusInternalServerError, "internal")
			return
		}
		u.DisplayName = strings.TrimSpace(*req.DisplayName)
	}
	if req.ShowPresence != nil {
		if err := s.Store.SetShowPresence(r.Context(), u.ID, *req.ShowPresence); err != nil {
			s.writeErr(w, http.StatusInternalServerError, "internal")
			return
		}
		u.ShowPresence = *req.ShowPresence
	}
	s.writeJSON(w, http.StatusOK, meView(u))
}

type usernameReq struct {
	Username string `json:"username"`
}

func (s *Server) handleSetUsername(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	var req usernameReq
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	username, err := auth.ValidateUsername(req.Username)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid_username")
		return
	}
	ok, err := s.Store.SetUsername(r.Context(), u.ID, username)
	if err != nil {
		// Unique violation (citext) means the username is taken.
		s.writeErr(w, http.StatusConflict, "username_taken")
		return
	}
	if !ok {
		// 14-day cooldown (§4).
		s.writeErr(w, http.StatusConflict, "username_change_cooldown")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"username": username})
}

func (s *Server) handleUserSearch(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if !s.requireVerified(u) {
		s.writeErr(w, http.StatusForbidden, "email_not_verified")
		return
	}
	username := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("username")))
	if username == "" {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !s.limitOr429(w, r, "username-search", u.ID.String(), 20, time.Minute) {
		return
	}
	target, err := s.Store.GetUserByUsername(r.Context(), username)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	// Return 404 if the target has blocked the searcher (§4).
	if blocked, _ := s.Store.BlockedAt(r.Context(), target.ID, u.ID); blocked != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	s.writeJSON(w, http.StatusOK, store.PublicUser{
		UserID: target.ID, Username: deref(target.Username), DisplayName: target.DisplayName,
	})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Server) handleWSTicket(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if !s.limitOr429(w, r, "ws-handshake", clientIP(r), 30, time.Minute) {
		return
	}
	ticket, err := s.Tickets.Create(r.Context(), u.ID)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"ticket": ticket})
}
