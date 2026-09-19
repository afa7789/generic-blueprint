// Package queue is the Blueprint asynchronous job runtime: a Redis Streams
// consumer with consumer groups, orphan reclaim and a dead-letter policy.
//
// It is a standalone Go module (github.com/afa/blueprint/kit/queue) released
// under the tag queue/vX.Y.Z. It never imports backend/internal/** — the
// boundary is enforced by backend/kit/check-boundary.sh, not by review.
//
// The runtime is split so the HTTP process never does heavy work inline: an
// API handler publishes a Job with Enqueue (one XADD) and returns; a separate
// worker process owns the consumer group and executes the jobs.
//
// # Boot contract
//
// EnsureRuntime creates the work stream, its consumer group and the
// dead-letter stream idempotently, so a restart that finds them in place is a
// no-op. Worker.Run then reclaims the entries left pending by workers that
// died mid-job (XPENDING + XCLAIM) before it starts reading.
//
// # Delivery contract
//
// Every handled entry is ACKed whatever the outcome. A failing job is
// republished with its attempt count raised and only the exhausted job — one
// that reached Config.MaxDeliveries — is moved to the dead-letter stream, so a
// poison pill is recorded and stops circulating instead of looping forever.
// An entry whose job runs when the process is shutting down is left pending on
// purpose: the next boot reclaims it.
//
// # Configuration
//
// Everything is a value on Config; the package holds no global state. Nothing
// is read from the environment here either — ConcurrencyFromEnv is the single
// place that turns an environment variable into a slot count, and the caller
// injects the getter.
package queue
