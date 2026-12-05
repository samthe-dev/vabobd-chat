// Package ids centralises UUIDv7 generation (requirements §3: UUIDv7 PKs).
package ids

import (
	"github.com/google/uuid"
)

// New returns a fresh UUIDv7. It panics only if the system clock is broken
// (uuid.NewV7 returns an error only for unsupported / monotonic issues),
// which should never happen on a healthy host.
func New() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		panic(err)
	}
	return id
}

// NewString is New rendered as text.
func NewString() string { return New().String() }
