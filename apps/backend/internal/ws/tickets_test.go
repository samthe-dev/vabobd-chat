package ws

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestMemoryTicketSingleUse(t *testing.T) {
	ts := NewMemoryTicketStore()
	ctx := context.Background()
	userID := uuid.New()
	ticket, err := ts.Create(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := ts.Consume(ctx, ticket)
	if err != nil || !ok || got != userID {
		t.Fatalf("first consume failed: got=%v ok=%v err=%v", got, ok, err)
	}
	// Second consume must fail: single use (§7).
	if _, ok, _ := ts.Consume(ctx, ticket); ok {
		t.Fatal("ticket was reusable")
	}
	// Unknown ticket rejected.
	if _, ok, _ := ts.Consume(ctx, "does-not-exist"); ok {
		t.Fatal("unknown ticket accepted")
	}
}
