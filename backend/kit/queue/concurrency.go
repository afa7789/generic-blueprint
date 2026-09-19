package queue

import (
	"strconv"
	"strings"
)

const (
	// MinConcurrency and MaxConcurrency bound how many jobs one worker runs at
	// the same time. The floor keeps at least one slot; the cap stops a
	// misread environment variable from flooding Redis and the database.
	MinConcurrency = 1
	MaxConcurrency = 16

	// EnvConcurrency is the environment variable ConcurrencyFromEnv reads.
	EnvConcurrency = "WORKER_CONCURRENCY"
)

// ClampConcurrency bounds n to [MinConcurrency, MaxConcurrency].
func ClampConcurrency(n int) int {
	switch {
	case n < MinConcurrency:
		return MinConcurrency
	case n > MaxConcurrency:
		return MaxConcurrency
	default:
		return n
	}
}

// ConcurrencyFromEnv resolves the worker slot count from
// getenv(EnvConcurrency), clamped to [MinConcurrency, MaxConcurrency]. An unset,
// empty or non-numeric value means MinConcurrency.
//
// getenv is injected so the caller owns process state and the package stays
// free of globals.
func ConcurrencyFromEnv(getenv func(string) string) int {
	if getenv == nil {
		return MinConcurrency
	}
	n, err := strconv.Atoi(strings.TrimSpace(getenv(EnvConcurrency)))
	if err != nil {
		return MinConcurrency
	}
	return ClampConcurrency(n)
}
