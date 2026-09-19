package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// startWorker runs a worker until the returned cancel is called and reports the
// run's error on the returned channel.
func startWorker(t *testing.T, rdb *redis.Client, cfg Config, handler Handler) (context.CancelFunc, <-chan error) {
	t.Helper()
	worker, err := NewWorker(rdb, cfg, handler)
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	return cancel, done
}

func TestWorkerReclaimsOrphanAtBoot(t *testing.T) {
	mr, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{
		Consumer:     "fresh",
		ClaimMinIdle: time.Minute,
		Concurrency:  1,
		Batch:        1,
		Block:        10 * time.Millisecond,
	}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: "system.noop"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	// The previous worker reads the job and dies before ACKing it.
	readAs(t, rdb, cfg.Stream, cfg.Group, "dead", 1)
	if got := pendingCount(t, rdb, cfg.Stream, cfg.Group); got != 1 {
		t.Fatalf("pending before boot = %d, want 1", got)
	}
	mr.SetTime(time.Now().Add(2 * time.Minute))

	handled := make(chan Job, 4)
	cancel, done := startWorker(t, rdb, cfg, func(_ context.Context, job Job) error {
		handled <- job
		return nil
	})

	select {
	case job := <-handled:
		if job.Name != "system.noop" {
			t.Fatalf("reclaimed job = %+v, want system.noop", job)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("orphan of the dead consumer was not reclaimed and processed at boot")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context.Canceled", err)
	}
	if got := pendingCount(t, rdb, cfg.Stream, cfg.Group); got != 0 {
		t.Fatalf("pending after processing = %d, want 0", got)
	}
}

func TestWorkersShareStreamWithoutDuplicates(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()

	const jobs = 8
	base := Config{
		Group:         DefaultGroup,
		Concurrency:   1,
		Batch:         1,
		Block:         10 * time.Millisecond,
		MaxDeliveries: 3,
	}.withDefaults()
	if err := EnsureRuntime(ctx, rdb, base); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	var mu sync.Mutex
	seen := map[string]int{}
	allDone := make(chan struct{})
	handler := func(_ context.Context, job Job) error {
		mu.Lock()
		seen[job.Name]++
		if len(seen) == jobs {
			close(allDone)
		}
		mu.Unlock()
		return nil
	}

	cancelA, doneA := startWorker(t, rdb, Config{
		Consumer: "worker-a", Concurrency: 1, Batch: 1, Block: 10 * time.Millisecond,
	}.withDefaults(), handler)
	cancelB, doneB := startWorker(t, rdb, Config{
		Consumer: "worker-b", Concurrency: 1, Batch: 1, Block: 10 * time.Millisecond,
	}.withDefaults(), handler)

	for i := 0; i < jobs; i++ {
		if _, err := Enqueue(ctx, rdb, base.Stream, Job{Name: fmt.Sprintf("job-%d", i)}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	select {
	case <-allDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the two consumers did not drain the stream")
	}
	cancelA()
	cancelB()
	<-doneA
	<-doneB

	mu.Lock()
	defer mu.Unlock()
	for i := 0; i < jobs; i++ {
		name := fmt.Sprintf("job-%d", i)
		if seen[name] != 1 {
			t.Fatalf("job %s processed %d times, want exactly 1 (seen=%v)", name, seen[name], seen)
		}
	}
	if got := pendingCount(t, rdb, base.Stream, base.Group); got != 0 {
		t.Fatalf("pending after processing = %d, want 0", got)
	}
}

func TestWorkerDeadLettersPoisonPill(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{
		Consumer:      "poison",
		MaxDeliveries: 3,
		Concurrency:   1,
		Batch:         1,
		Block:         10 * time.Millisecond,
		ClaimMinIdle:  time.Hour,
	}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: "always.fails"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	var calls atomic.Int64
	cancel, done := startWorker(t, rdb, cfg, func(context.Context, Job) error {
		calls.Add(1)
		return errors.New("boom")
	})

	waitFor(t, "one dead-letter entry", 5*time.Second, func() bool {
		length, err := rdb.XLen(ctx, cfg.DeadLetter).Result()
		return err == nil && length == 1
	})
	// A job that kept circulating would keep calling the handler here.
	time.Sleep(150 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context.Canceled", err)
	}

	if got := calls.Load(); got != cfg.MaxDeliveries {
		t.Fatalf("handler ran %d times, want %d (MaxDeliveries)", got, cfg.MaxDeliveries)
	}
	if got := pendingCount(t, rdb, cfg.Stream, cfg.Group); got != 0 {
		t.Fatalf("work stream pending = %d, want 0 after dead-lettering", got)
	}

	entries, err := rdb.XRange(ctx, cfg.DeadLetter, "-", "+").Result()
	if err != nil {
		t.Fatalf("xrange dead letter: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("dead-letter entries = %d, want 1", len(entries))
	}
	letter := Message{ID: entries[0].ID, Values: entries[0].Values}
	job, err := letter.Job()
	if err != nil {
		t.Fatalf("decode dead letter: %v", err)
	}
	if job.Name != "always.fails" || job.Attempts != cfg.MaxDeliveries {
		t.Fatalf("dead-letter job = %+v, want always.fails with %d attempts", job, cfg.MaxDeliveries)
	}
	if reason, _ := entries[0].Values["error"].(string); reason != "boom" {
		t.Fatalf("dead-letter reason = %q, want %q", reason, "boom")
	}
	if source, _ := entries[0].Values["source_id"].(string); source == "" {
		t.Fatal("dead-letter entry does not name the entry it came from")
	}
}

func TestWorkerDeadLettersUndecodableEntry(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{
		Consumer: "malformed", Concurrency: 1, Batch: 1,
		Block: 10 * time.Millisecond, ClaimMinIdle: time.Hour,
	}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: cfg.Stream,
		Values: map[string]any{"something_else": "not a job envelope"},
	}).Result(); err != nil {
		t.Fatalf("xadd: %v", err)
	}

	var calls atomic.Int64
	cancel, done := startWorker(t, rdb, cfg, func(context.Context, Job) error {
		calls.Add(1)
		return nil
	})

	waitFor(t, "dead-lettered malformed entry", 5*time.Second, func() bool {
		length, err := rdb.XLen(ctx, cfg.DeadLetter).Result()
		return err == nil && length == 1
	})
	cancel()
	<-done

	if got := calls.Load(); got != 0 {
		t.Fatalf("handler ran %d times for an undecodable entry, want 0", got)
	}
	if got := pendingCount(t, rdb, cfg.Stream, cfg.Group); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
}

func TestWorkerConcurrencyBoundsInFlight(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()

	const slots = 2
	const jobs = 6
	cfg := Config{
		Consumer:     "bounded",
		Concurrency:  slots,
		Batch:        jobs,
		Block:        10 * time.Millisecond,
		ClaimMinIdle: time.Hour,
	}.withDefaults()
	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	var inFlight, peak, handled atomic.Int64
	full := make(chan struct{})
	var fullOnce sync.Once
	drained := make(chan struct{})
	handler := func(context.Context, Job) error {
		now := inFlight.Add(1)
		for {
			seen := peak.Load()
			if now <= seen || peak.CompareAndSwap(seen, now) {
				break
			}
		}
		if now == slots {
			fullOnce.Do(func() { close(full) })
		}
		// Hold the slot until every slot is occupied, so a worker that
		// ignored its ceiling would show up as a higher peak.
		<-full
		inFlight.Add(-1)
		if handled.Add(1) == jobs {
			close(drained)
		}
		return nil
	}

	cancel, done := startWorker(t, rdb, cfg, handler)
	for i := 0; i < jobs; i++ {
		if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: fmt.Sprintf("job-%d", i)}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatalf("only %d of %d jobs ran", handled.Load(), jobs)
	}
	cancel()
	<-done

	if got := peak.Load(); got != slots {
		t.Fatalf("peak jobs in flight = %d, want %d", got, slots)
	}
}

func TestWorkerStopsWithoutExplicitBlock(t *testing.T) {
	_, rdb := newRedis(t)

	// Only the consumer is set: every other field falls back to a usable
	// default, and the read must stay finite. A zero Block would be sent as
	// BLOCK 0, the read would wait forever and the worker would ignore the
	// cancellation that stops it.
	worker, err := NewWorker(rdb, Config{Consumer: "defaults"}, func(context.Context, Job) error { return nil })
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}
	if got := worker.Config().Block; got != DefaultBlock {
		t.Fatalf("effective Block = %s, want %s", got, DefaultBlock)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	if err := EnsureRuntime(runCtx, rdb, worker.Config()); err != nil {
		t.Fatalf("ensure runtime: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- worker.Run(runCtx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run error = %v, want context.Canceled", err)
		}
	case <-time.After(DefaultBlock + 2*time.Second):
		t.Fatal("worker did not stop: the read is waiting forever instead of a finite block")
	}
}

func TestWorkerLeavesInterruptedJobPendingForReclaim(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{
		Consumer: "slow", Concurrency: 1, Batch: 1,
		Block: 10 * time.Millisecond, ClaimMinIdle: time.Hour,
	}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: "slow.job"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	started := make(chan struct{})
	cancel, done := startWorker(t, rdb, cfg, func(jobCtx context.Context, _ Job) error {
		close(started)
		<-jobCtx.Done()
		return jobCtx.Err()
	})

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("job never started")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context.Canceled", err)
	}

	// Work interrupted by the shutdown must stay pending: the next boot
	// reclaims it instead of the job being lost or duplicated now.
	if got := pendingCount(t, rdb, cfg.Stream, cfg.Group); got != 1 {
		t.Fatalf("pending after interrupted shutdown = %d, want 1", got)
	}
}
