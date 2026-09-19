package llm

import (
	"errors"
	"fmt"
)

// ErrNoProvider is returned when every provider was skipped or exhausted.
var ErrNoProvider = errors.New("llm: no provider available")

// ErrBlocked is returned when moderation rejects content. The rejected content
// is never persisted.
var ErrBlocked = errors.New("llm: content blocked by moderation")

// ErrInvalidToolArgs is returned when a tool call's arguments do not match the
// tool schema. The handler is not executed.
var ErrInvalidToolArgs = errors.New("llm: invalid tool arguments")

// BlockedError describes a moderation rejection.
type BlockedError struct {
	Reason string
}

func (e *BlockedError) Error() string { return "llm: content blocked: " + e.Reason }
func (e *BlockedError) Is(target error) bool {
	return target == ErrBlocked
}

// ProviderError wraps a failure from one named provider during fallback.
type ProviderError struct {
	Provider string
	Err      error
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("llm: provider %s: %v", e.Provider, e.Err)
}

func (e *ProviderError) Unwrap() error { return e.Err }
