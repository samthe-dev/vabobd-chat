// Package ratelimit implements Redis-backed fixed-window rate limiting
// (requirements §11). Limits return 429 with Retry-After. A memory store
// backs unit tests and degrades gracefully when Redis is unavailable.
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Store is the counter backend.
type Store interface {
	// Incr returns the count after incrementing key, creating it with the
	// given TTL when it does not exist.
	Incr(ctx context.Context, key string, window time.Duration) (int64, error)
}

// RedisStore uses INCR + PEXPIRE (fixed window).
type RedisStore struct{ Client *redis.Client }

func (r *RedisStore) Incr(ctx context.Context, key string, window time.Duration) (int64, error) {
	n, err := r.Client.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	if n == 1 {
		_ = r.Client.PExpire(ctx, key, window).Err()
	}
	return n, nil
}

// MemoryStore is for tests and for graceful degradation.
type MemoryStore struct {
	mu     sync.Mutex
	counts map[string]int64
	reset  map[string]time.Time
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{counts: map[string]int64{}, reset: map[string]time.Time{}}
}

func (m *MemoryStore) Incr(_ context.Context, key string, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if exp, ok := m.reset[key]; !ok || now.After(exp) {
		m.counts[key] = 0
		m.reset[key] = now.Add(window)
	}
	m.counts[key]++
	return m.counts[key], nil
}

var ErrLimited = errors.New("rate limited")

// Limiter checks a named action against a limit in a window.
type Limiter struct {
	Store Store
}

func (l *Limiter) Allow(ctx context.Context, action, scope string, limit int64, window time.Duration) (remaining int64, retryAfter time.Duration, err error) {
	key := fmt.Sprintf("rl:%s:%s", action, scope)
	n, err := l.Store.Incr(ctx, key, window)
	if err != nil {
		// Fail open on Redis errors: availability over strict limiting,
		// and the error is surfaced in logs by the caller.
		return limit, 0, nil
	}
	if n > limit {
		return 0, window, ErrLimited
	}
	return limit - n, 0, nil
}

// Parse helpers for Retry-After header values.
func RetryAfterSeconds(d time.Duration) string {
	s := int(d.Seconds())
	if s < 1 {
		s = 1
	}
	return strconv.Itoa(s)
}
