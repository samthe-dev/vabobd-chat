package chat

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"vabobd.chat/backend/internal/store"
)

func TestValidateBody(t *testing.T) {
	if err := ValidateBody("hello", 0); err != nil {
		t.Errorf("plain body rejected: %v", err)
	}
	if err := ValidateBody("", 0); err == nil {
		t.Error("empty body with no attachments should be rejected")
	}
	if err := ValidateBody("   ", 0); err == nil {
		t.Error("whitespace-only body should be rejected")
	}
	if err := ValidateBody("", 1); err != nil {
		t.Errorf("attachment-only message rejected: %v", err)
	}
	if err := ValidateBody(strings.Repeat("x", 4000), 0); err != nil {
		t.Errorf("4000-char body rejected: %v", err)
	}
	if err := ValidateBody(strings.Repeat("x", 4001), 0); err == nil {
		t.Error("4001-char body should be rejected")
	}
	if err := ValidateBody(strings.Repeat("x", 1024), 1); err != nil {
		t.Errorf("1024-char caption rejected: %v", err)
	}
	if err := ValidateBody(strings.Repeat("x", 1025), 1); err == nil {
		t.Error("1025-char caption should be rejected")
	}
}

func TestReceiptState(t *testing.T) {
	if got := store.ReceiptState(5, 3, 2); got != "sent" {
		t.Errorf("seq 5, delivered 3, read 2: got %q want sent", got)
	}
	if got := store.ReceiptState(5, 5, 2); got != "delivered" {
		t.Errorf("got %q want delivered", got)
	}
	if got := store.ReceiptState(5, 5, 5); got != "read" {
		t.Errorf("got %q want read", got)
	}
}

func TestCanSendInConversation(t *testing.T) {
	initiator := uuid.New()
	other := uuid.New()
	pending := &store.Conversation{Status: "pending", InitiatorID: initiator}
	// Initiator: first text message allowed.
	if ok, acc, err := CanSendInConversation(pending, initiator, 0, false); !ok || acc || err != nil {
		t.Errorf("initiator first message: ok=%v acc=%v err=%v", ok, acc, err)
	}
	// Initiator: second message rejected.
	if ok, _, _ := CanSendInConversation(pending, initiator, 1, false); ok {
		t.Error("initiator second pending message should be rejected")
	}
	// Initiator: attachment in pending rejected.
	if ok, _, _ := CanSendInConversation(pending, initiator, 0, true); ok {
		t.Error("attachment in pending should be rejected")
	}
	// Non-initiator: becomes accepted.
	if ok, acc, err := CanSendInConversation(pending, other, 0, false); !ok || !acc || err != nil {
		t.Errorf("non-initiator pending send: ok=%v acc=%v err=%v", ok, acc, err)
	}
	declined := &store.Conversation{Status: "declined", InitiatorID: initiator}
	if ok, _, _ := CanSendInConversation(declined, initiator, 1, false); ok {
		t.Error("initiator send after decline should be rejected")
	}
	if ok, acc, _ := CanSendInConversation(declined, other, 0, false); !ok || !acc {
		t.Error("non-initiator send in declined should accept the conversation")
	}
	accepted := &store.Conversation{Status: "accepted", InitiatorID: initiator}
	if ok, acc, _ := CanSendInConversation(accepted, other, 0, true); !ok || acc {
		t.Error("accepted conversation should allow attachments from either side")
	}
}
