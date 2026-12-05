package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"vabobd.chat/backend/internal/chat"
	"vabobd.chat/backend/internal/ids"
	"vabobd.chat/backend/internal/store"
)

func (s *Server) convIDFromPath(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	convs, err := s.Store.ListConversations(r.Context(), u.ID)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if convs == nil {
		convs = []store.Conversation{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"conversations": convs})
}

type createConvReq struct {
	OtherUserID uuid.UUID `json:"other_user_id"`
}

// handleCreateConversation creates (or returns) the direct conversation.
// Either-direction block blocks creation (§5); the response is 404 so the
// caller cannot tell whether they were blocked or the user does not exist.
func (s *Server) handleCreateConversation(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	var req createConvReq
	if err := decodeJSON(r, &req); err != nil || req.OtherUserID == uuid.Nil || req.OtherUserID == u.ID {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if _, err := s.Store.GetUserByID(r.Context(), req.OtherUserID); err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if blocked, _ := s.Store.IsBlockedEither(r.Context(), u.ID, req.OtherUserID); blocked {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	conv, created, err := s.Store.GetOrCreateDirect(r.Context(), u.ID, req.OtherUserID)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if created {
		if !s.limitOr429(w, r, "new-conversations", u.ID.String(), 20, 24*time.Hour) {
			return
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"conversation": conv, "created": created})
}

func (s *Server) handleAcceptConversation(w http.ResponseWriter, r *http.Request) {
	s.handleConvStatus(w, r, "accepted")
}

func (s *Server) handleDeclineConversation(w http.ResponseWriter, r *http.Request) {
	s.handleConvStatus(w, r, "declined")
}

// handleConvStatus: only the non-initiator (recipient) can accept/decline.
// Decline is silent (§5): no event is sent to the initiator.
func (s *Server) handleConvStatus(w http.ResponseWriter, r *http.Request, status string) {
	u := s.currentUser(r)
	convID, ok := s.convIDFromPath(r)
	if !ok {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	conv, err := s.Store.GetConversation(r.Context(), convID)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if conv.InitiatorID == u.ID {
		s.writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	if ok, _ := s.Store.IsMember(r.Context(), convID, u.ID); !ok {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.SetConversationStatus(r.Context(), convID, status); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.Chat.InvalidateConvCache(r.Context(), convID)
	if status == "accepted" {
		otherID, err := s.Store.OtherMember(r.Context(), convID, u.ID)
		if err == nil {
			_ = s.Hub.Publish(r.Context(), otherID, wsMarshal("conversation.updated", map[string]any{
				"conversation_id": convID.String(), "status": status,
			}))
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	convID, ok := s.convIDFromPath(r)
	if !ok {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	afterSeq, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	msgs, err := s.Chat.History(r.Context(), u.ID, convID, afterSeq, limit)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
}

type sendMessageReq struct {
	ClientMsgID   uuid.UUID   `json:"client_msg_id"`
	Body          string      `json:"body"`
	AttachmentIDs []uuid.UUID `json:"attachment_ids"`
}

func (s *Server) handleSendMessageREST(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	convID, ok := s.convIDFromPath(r)
	if !ok {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	var req sendMessageReq
	if err := decodeJSON(r, &req); err != nil || req.ClientMsgID == uuid.Nil {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	res, err := s.Chat.Send(r.Context(), chat.SendInput{
		Sender: u, ConversationID: convID, ClientMsgID: req.ClientMsgID,
		Body: req.Body, AttachmentIDs: req.AttachmentIDs,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		s.writeErr(w, http.StatusBadRequest, "send_rejected")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"message": res.Message, "duplicate": res.Duplicate,
	})
}

// ---- blocks / reports ----

type blockReq struct {
	BlockedUserID uuid.UUID `json:"blocked_user_id"`
}

func (s *Server) handleBlock(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if !s.limitOr429(w, r, "block", u.ID.String(), 30, time.Minute) {
		return
	}
	var req blockReq
	if err := decodeJSON(r, &req); err != nil || req.BlockedUserID == uuid.Nil || req.BlockedUserID == u.ID {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	if _, err := s.Store.GetUserByID(r.Context(), req.BlockedUserID); err != nil {
		s.writeErr(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.Block(r.Context(), u.ID, req.BlockedUserID); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	// Invalidate cached conversation state for the pair.
	if conv, err := s.Store.GetConversationByDirectKey(r.Context(), store.DirectKey(u.ID, req.BlockedUserID)); err == nil {
		s.Chat.InvalidateConvCache(r.Context(), conv.ID)
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "blocked"})
}

func (s *Server) handleListBlocks(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	blocked, err := s.Store.ListBlockedBy(r.Context(), u.ID)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	if blocked == nil {
		blocked = []uuid.UUID{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"blocked_user_ids": blocked})
}

type reportReq struct {
	ReportedUserID uuid.UUID  `json:"reported_user_id"`
	MessageID      *uuid.UUID `json:"message_id"`
	Reason         string     `json:"reason"`
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	if !s.limitOr429(w, r, "report", u.ID.String(), 30, time.Minute) {
		return
	}
	var req reportReq
	if err := decodeJSON(r, &req); err != nil || req.ReportedUserID == uuid.Nil || req.Reason == "" {
		s.writeErr(w, http.StatusBadRequest, "bad_request")
		return
	}
	var snapshot string
	if req.MessageID != nil {
		m, err := s.Store.GetMessage(r.Context(), *req.MessageID)
		if err != nil {
			s.writeErr(w, http.StatusNotFound, "not_found")
			return
		}
		// Store a snapshot of the body at report time (§5) so a later
		// delete-for-everyone does not erase the evidence.
		if m.Body != nil {
			snapshot = *m.Body
		}
	}
	if err := s.Store.CreateReport(r.Context(), ids.New(), u.ID, req.ReportedUserID, req.MessageID, req.Reason, snapshot); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "internal")
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]string{"message": "report received"})
}

func wsMarshal(typ string, payload any) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "payload": payload})
	return b
}
