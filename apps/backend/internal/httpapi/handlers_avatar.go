package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"vabobd.chat/backend/internal/media"
)

// handleAvatarUpload accepts the raw image bytes as the request body
// (Content-Type: the file's MIME), compresses them to WebP on the server
// (libvips in production, stdlib JPEG fallback where libvips is absent)
// and stores the result in R2 under avatar/<user_id>/<version>.<ext>.
func (s *Server) handleAvatarUpload(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if s.S3 == nil {
		s.writeErr(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	if !s.limitOr429(w, r, "avatar-upload", u.ID.String(), 10, time.Minute) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, media.MaxUploadBytes+1)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
			return
		}
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	res, err := media.ProcessAvatar(data, r.Header.Get("Content-Type"))
	if err != nil {
		switch {
		case errors.Is(err, media.ErrTooLarge):
			s.writeErr(w, http.StatusRequestEntityTooLarge, "too_large")
		case errors.Is(err, media.ErrBadType), errors.Is(err, media.ErrWrongMIME):
			s.writeErr(w, http.StatusBadRequest, "unsupported_mime")
		case errors.Is(err, media.ErrTooManyPx):
			s.writeErr(w, http.StatusBadRequest, "too_many_pixels")
		default:
			s.writeErr(w, http.StatusBadRequest, "invalid_image")
		}
		return
	}
	version := time.Now().UnixMilli()
	ext := "webp"
	if res.Format != "webp" {
		ext = "jpg"
	}
	key := fmt.Sprintf("avatar/%s/%d.%s", u.ID.String(), version, ext)
	if err := s.S3.Put(r.Context(), key, res.MIME, res.Image); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	// Best-effort cleanup of the previous avatar object.
	if u.AvatarKey != nil && *u.AvatarKey != key {
		_ = s.S3.Delete(r.Context(), *u.AvatarKey)
	}
	if err := s.Store.SetAvatar(r.Context(), u.ID, key, version); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	u.AvatarKey = &key
	u.AvatarVersion = &version
	s.writeJSON(w, http.StatusOK, meView(u))
}

// handleAvatarURL returns a presigned GET URL (1h) for any user's avatar.
// Avatars are visible to every authenticated user, not just contacts.
func (s *Server) handleAvatarURL(w http.ResponseWriter, r *http.Request) {
	if s.S3 == nil {
		s.writeErr(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	target, err := s.Store.GetUserByID(r.Context(), id)
	if err != nil || target.AvatarKey == nil || target.AvatarVersion == nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	url, err := s.S3.Presign(http.MethodGet, *target.AvatarKey, time.Hour, nil)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"url": url, "version": *target.AvatarVersion,
	})
}
