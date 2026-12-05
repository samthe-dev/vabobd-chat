package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"vabobd.chat/backend/internal/ids"
	"vabobd.chat/backend/internal/media"
)

var allowedMIMEs = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/webp": true,
}

type createAttachmentReq struct {
	Mime string `json:"mime"`
	Size int64  `json:"size"`
}

// handleCreateAttachment validates and returns a presigned R2 PUT URL for
// staging/<user_id>/<attachment_id> (5 min expiry, §8). Files never pass
// through the API server.
func (s *Server) handleCreateAttachment(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if s.S3 == nil {
		s.writeErr(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	if !s.limitOr429(w, r, "attachment-create", u.ID.String(), 20, time.Minute) {
		return
	}
	var req createAttachmentReq
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !allowedMIMEs[req.Mime] {
		s.writeErr(w, http.StatusBadRequest, "unsupported_mime")
		return
	}
	if req.Size <= 0 || req.Size > media.MaxUploadBytes {
		s.writeErr(w, http.StatusBadRequest, "invalid_size")
		return
	}
	id := ids.New()
	stagingKey := "staging/" + u.ID.String() + "/" + id.String()
	a, err := s.Store.CreateAttachment(r.Context(), id, u.ID, stagingKey, req.Mime, req.Size)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	uploadURL, err := s.S3.Presign(http.MethodPut, stagingKey, 5*time.Minute,
		map[string]string{"content-type": req.Mime})
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"attachment_id": a.ID.String(), "upload_url": uploadURL,
		"staging_key": stagingKey, "expires_in": 300,
	})
}

func (s *Server) handleCompleteAttachment(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	a, err := s.Store.GetAttachment(r.Context(), id)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if a.UploaderID != u.ID {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if a.Status != "uploading" {
		s.writeErr(w, http.StatusConflict, "invalid_state")
		return
	}
	if err := s.Store.SetAttachmentStatus(r.Context(), id, "processing"); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if s.Worker != nil {
		s.Worker.Enqueue(media.Job{Kind: "process", AttachmentID: id})
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "processing"})
}

// handleAttachmentURL returns short-lived presigned GET URLs (1h, §8) only
// after membership, non-deleted and no-block checks.
func (s *Server) handleAttachmentURL(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if s.S3 == nil {
		s.writeErr(w, http.StatusServiceUnavailable, "media_unavailable")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	a, err := s.Store.GetAttachment(r.Context(), id)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if a.Status != "ready" || a.ImageKey == nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if a.MessageID != nil {
		m, err := s.Store.GetMessage(r.Context(), *a.MessageID)
		if err != nil || m.DeletedAt != nil {
			s.writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		if ok, _ := s.Store.IsMember(r.Context(), m.ConversationID, u.ID); !ok {
			s.writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		otherID, err := s.Store.OtherMember(r.Context(), m.ConversationID, u.ID)
		if err == nil {
			if blocked, _ := s.Store.IsBlockedEither(r.Context(), u.ID, otherID); blocked {
				s.writeErr(w, http.StatusNotFound, "not_found")
				return
			}
		}
	} else if a.UploaderID != u.ID {
		// Unattached uploads are only visible to their uploader.
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	url, err := s.S3.Presign(http.MethodGet, *a.ImageKey, time.Hour, nil)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	var thumbURL string
	if a.ThumbKey != nil {
		thumbURL, _ = s.S3.Presign(http.MethodGet, *a.ThumbKey, time.Hour, nil)
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"url": url, "thumb_url": thumbURL})
}

// ---- push subscriptions (§9) ----

type pushSubReq struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	UserAgent string `json:"user_agent"`
}

func (s *Server) handleCreatePushSubscription(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if s.Push == nil || s.Cfg.VAPIDPublicKey == "" {
		s.writeErr(w, http.StatusServiceUnavailable, "push_unavailable")
		return
	}
	var req pushSubReq
	if err := decodeJSON(r, &req); err != nil || req.Endpoint == "" || req.Keys.P256dh == "" || req.Keys.Auth == "" {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if !strings.HasPrefix(req.Endpoint, "https://") {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	sub, err := s.Store.CreatePushSubscription(r.Context(), ids.New(), u.ID, req.Endpoint, req.Keys.P256dh, req.Keys.Auth, req.UserAgent)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]string{"subscription_id": sub.ID.String()})
}

func (s *Server) handleDeletePushSubscription(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := s.Store.DeletePushSubscription(r.Context(), id, u.ID); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "deleted"})
}
