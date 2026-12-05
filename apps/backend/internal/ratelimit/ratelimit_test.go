package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryLimiter(t *testing.T) {
	l := &Limiter{Store: NewMemoryStore()}
	ctx := context.Background()
	for i := int64(0); i < 5; i++ {
		if _, _, err := l.Allow(ctx, "login", "1.2.3.4:user", 5, time.Minute); err != nil {
			t.Fatalf("request %d should be allowed: %v", i, err)
		}
	}
	_, _, err := l.Allow(ctx, "login", "1.2.3.4:user", 5, time.Minute)
	if !errors.Is(err, ErrLimited) {
		t.Fatalf("6th request should be limited, got %v", err)
	}
	// A different scope is unaffected.
	if _, _, err := l.Allow(ctx, "login", "1.2.3.4:other", 5, time.Minute); err != nil {
		t.Fatalf("different scope should be allowed: %v", err)
	}
}

func TestMemoryLimiterWindowReset(t *testing.T) {
	l := &Limiter{Store: NewMemoryStore()}
	ctx := context.Background()
	_, _, err := l.Allow(ctx, "x", "s", 1, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Allow(ctx, "x", "s", 1, 50*time.Millisecond); !errors.Is(err, ErrLimited) {
		t.Fatalf("expected limited, got %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if _, _, err := l.Allow(ctx, "x", "s", 1, 50*time.Millisecond); err != nil {
		t.Fatalf("expected allowed after window reset: %v", err)
	}
}
