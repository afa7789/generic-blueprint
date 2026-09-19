package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Defaults applied to a zero Config field. They are exported so a process can
// name the stream it booted with without repeating the literals.
const (
	DefaultStream        = "blueprint:jobs"
	DefaultGroup         = "blueprint:workers"
	DefaultDeadLetter    = "blueprint:jobs:dead"
	DefaultMaxDeliveries = 5
	DefaultBatch         = 16
	DefaultBlock         = 5 * time.Second
	DefaultClaimMinIdle  = time.Minute
)

// jobField is the stream field carrying the JSON envelope. Using one field
// keeps the entry contract stable as Job grows.
const jobField = "job"

// Config is the explicit configuration of a queue runtime. Every field is a
// value the caller owns: the package holds no global state and reads no
// environment variable itself (see ConcurrencyFromEnv).
//
// A zero Config is usable: each field falls back to its Default constant.
type Config struct {
	// Stream is the Redis stream that carries jobs. Default DefaultStream.
	Stream string
	// Group is the consumer group shared by every worker of a deployment.
	// Default DefaultGroup.
	Group string
	// Consumer is this worker's name inside Group. Default "worker-<pid>",
	// which is unique per process so a restart never inherits the dead
	// process's pending entries implicitly.
	Consumer string
	// DeadLetter is the stream that receives jobs which exhausted
	// MaxDeliveries. Default DefaultDeadLetter.
	DeadLetter string
	// MaxDeliveries is how many attempts a job gets before it is
	// dead-lettered. Default DefaultMaxDeliveries.
	MaxDeliveries int64
	// ClaimMinIdle is how long an entry must sit unacknowledged in another
	// consumer's pending list before this worker reclaims it. Default
	// DefaultClaimMinIdle.
	ClaimMinIdle time.Duration
	// Batch is the maximum number of entries read or reclaimed per call.
	// Default DefaultBatch.
	Batch int64
	// Block is how long a read waits for new entries before returning empty.
	// Default DefaultBlock.
	Block time.Duration
	// Concurrency is how many jobs this worker runs at the same time. Values
	// outside [MinConcurrency, MaxConcurrency] are clamped. Default
	// MinConcurrency.
	Concurrency int
}

// withDefaults completes every unset field and clamps Concurrency. It never
// returns an error: every value has a safe fallback.
func (c Config) withDefaults() Config {
	if c.Stream == "" {
		c.Stream = DefaultStream
	}
	if c.Group == "" {
		c.Group = DefaultGroup
	}
	if c.Consumer == "" {
		c.Consumer = "worker-" + strconv.Itoa(os.Getpid())
	}
	if c.DeadLetter == "" {
		c.DeadLetter = DefaultDeadLetter
	}
	if c.MaxDeliveries < 1 {
		c.MaxDeliveries = DefaultMaxDeliveries
	}
	if c.ClaimMinIdle <= 0 {
		c.ClaimMinIdle = DefaultClaimMinIdle
	}
	if c.Batch < 1 {
		c.Batch = DefaultBatch
	}
	if c.Block <= 0 {
		// A zero Block is not "do not block": the client sends BLOCK 0, which
		// waits forever and makes the read ignore a cancelled context. The
		// zero value means DefaultBlock so a worker can always be stopped.
		c.Block = DefaultBlock
	}
	c.Concurrency = ClampConcurrency(c.Concurrency)
	return c
}

// ConfigError names the Config field or argument that cannot be used. It is a
// type, not a package-level sentinel, so the package keeps no global state.
type ConfigError struct{ Field string }

func (e ConfigError) Error() string { return "queue: invalid " + e.Field }

// Job is one unit of asynchronous work: the name of the task and its opaque
// JSON payload. Attempts travels inside the entry, so a job republished after
// a failure keeps its count and eventually stops being retried.
type Job struct {
	Name     string          `json:"name"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	Attempts int64           `json:"attempts,omitempty"`
}

// Message is one stream entry: the ID Redis assigned and the raw field map.
// Job decodes the envelope this package writes.
type Message struct {
	ID     string
	Values map[string]any
}

// Job decodes the queue envelope. An entry that carries no "job" field, or
// carries one that is not a JSON object, returns an error; the worker
// dead-letters such an entry instead of failing on it forever.
func (m Message) Job() (Job, error) {
	raw, ok := m.Values[jobField]
	if !ok {
		return Job{}, fmt.Errorf("queue: entry %s has no %q field", m.ID, jobField)
	}
	body, ok := raw.(string)
	if !ok {
		return Job{}, fmt.Errorf("queue: entry %s: %q is %T, want string", m.ID, jobField, raw)
	}
	var job Job
	if err := json.Unmarshal([]byte(body), &job); err != nil {
		return Job{}, fmt.Errorf("queue: entry %s: decode job: %w", m.ID, err)
	}
	return job, nil
}

// EnsureGroup creates stream and group when they are missing and does nothing
// when both already exist, so booting twice — or two processes booting at once
// — never fails on the BUSYGROUP reply.
func EnsureGroup(ctx context.Context, rdb redis.UniversalClient, stream, group string) error {
	if rdb == nil {
		return ConfigError{Field: "client"}
	}
	if stream == "" {
		return ConfigError{Field: "stream"}
	}
	if group == "" {
		return ConfigError{Field: "group"}
	}
	err := rdb.XGroupCreateMkStream(ctx, stream, group, "$").Err()
	if err != nil && !redis.HasErrorPrefix(err, "BUSYGROUP") {
		return fmt.Errorf("queue: create group %q on %q: %w", group, stream, err)
	}
	return nil
}

// EnsureRuntime creates the work stream with its consumer group and the
// dead-letter stream, both idempotently. Call it at process boot: a restart
// that finds the streams in place returns nil.
func EnsureRuntime(ctx context.Context, rdb redis.UniversalClient, cfg Config) error {
	cfg = cfg.withDefaults()
	if err := EnsureGroup(ctx, rdb, cfg.Stream, cfg.Group); err != nil {
		return err
	}
	// The dead-letter stream carries the same group so it exists — and is
	// readable with XREADGROUP — before the first failure rather than being
	// created as a side effect of one.
	return EnsureGroup(ctx, rdb, cfg.DeadLetter, cfg.Group)
}

// Enqueue appends job to stream and returns the assigned entry ID. This is the
// whole synchronous cost the publishing process pays: one XADD, no execution.
func Enqueue(ctx context.Context, rdb redis.UniversalClient, stream string, job Job) (string, error) {
	if rdb == nil {
		return "", ConfigError{Field: "client"}
	}
	if stream == "" {
		return "", ConfigError{Field: "stream"}
	}
	body, err := json.Marshal(job)
	if err != nil {
		return "", fmt.Errorf("queue: encode job %q: %w", job.Name, err)
	}
	id, err := rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: stream,
		Values: map[string]any{jobField: body},
	}).Result()
	if err != nil {
		return "", fmt.Errorf("queue: enqueue job %q: %w", job.Name, err)
	}
	return id, nil
}

// ReclaimOrphans takes ownership of every entry that has been pending in
// cfg.Group for at least cfg.ClaimMinIdle — the leftovers of a worker that
// died before it could ACK — and returns them for processing. XPENDING
// discovers the entries, XCLAIM moves them to cfg.Consumer.
//
// An empty pending list is not an error: the call returns no messages and nil.
func ReclaimOrphans(ctx context.Context, rdb redis.UniversalClient, cfg Config) ([]Message, error) {
	if rdb == nil {
		return nil, ConfigError{Field: "client"}
	}
	cfg = cfg.withDefaults()

	pending, err := rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: cfg.Stream,
		Group:  cfg.Group,
		Start:  "-",
		End:    "+",
		Count:  cfg.Batch,
		Idle:   cfg.ClaimMinIdle,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("queue: pending list of group %q: %w", cfg.Group, err)
	}
	if len(pending) == 0 {
		return nil, nil
	}

	ids := make([]string, len(pending))
	for i, entry := range pending {
		ids[i] = entry.ID
	}

	claimed, err := rdb.XClaim(ctx, &redis.XClaimArgs{
		Stream:   cfg.Stream,
		Group:    cfg.Group,
		Consumer: cfg.Consumer,
		MinIdle:  cfg.ClaimMinIdle,
		Messages: ids,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("queue: claim %d orphan(s) in group %q: %w", len(ids), cfg.Group, err)
	}

	messages := make([]Message, 0, len(claimed))
	for _, entry := range claimed {
		messages = append(messages, Message{ID: entry.ID, Values: entry.Values})
	}
	return messages, nil
}
