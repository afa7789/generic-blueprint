package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// newRedis starts an embedded Redis (miniredis) and returns a client for it,
// so every test in this package runs without an external server.
func newRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, what)
}

// readAs consumes count entries as consumer without acknowledging them, which
// is what a worker that dies mid-job leaves behind.
func readAs(t *testing.T, rdb *redis.Client, stream, group, consumer string, count int64) []redis.XMessage {
	t.Helper()
	res, err := rdb.XReadGroup(context.Background(), &redis.XReadGroupArgs{
		Group:    group,
		Consumer: consumer,
		Streams:  []string{stream, ">"},
		Count:    count,
		Block:    10 * time.Millisecond,
	}).Result()
	if err != nil {
		t.Fatalf("consumer %q read: %v", consumer, err)
	}
	var messages []redis.XMessage
	for _, read := range res {
		messages = append(messages, read.Messages...)
	}
	return messages
}

func pendingCount(t *testing.T, rdb *redis.Client, stream, group string) int64 {
	t.Helper()
	pending, err := rdb.XPending(context.Background(), stream, group).Result()
	if err != nil {
		t.Fatalf("xpending %s/%s: %v", stream, group, err)
	}
	return pending.Count
}

func TestEnsureRuntimeIsIdempotent(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{Consumer: "boot"}.withDefaults()

	for boot := 1; boot <= 2; boot++ {
		if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
			t.Fatalf("boot %d: %v", boot, err)
		}
	}

	groups, err := rdb.XInfoGroups(ctx, cfg.Stream).Result()
	if err != nil {
		t.Fatalf("xinfo groups: %v", err)
	}
	if len(groups) != 1 || groups[0].Name != cfg.Group {
		t.Fatalf("work stream groups = %+v, want exactly one named %q", groups, cfg.Group)
	}
	exists, err := rdb.Exists(ctx, cfg.Stream, cfg.DeadLetter).Result()
	if err != nil {
		t.Fatalf("exists: %v", err)
	}
	if exists != 2 {
		t.Fatalf("streams present after boot = %d, want 2 (%s and %s)", exists, cfg.Stream, cfg.DeadLetter)
	}
}

func TestEnsureGroupConcurrentBoot(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()

	const boots = 8
	errs := make([]error, boots)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = EnsureGroup(ctx, rdb, DefaultStream, DefaultGroup)
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent boot %d: %v", i, err)
		}
	}
}

func TestEnqueuePublishesSingleEntry(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()

	id, err := Enqueue(ctx, rdb, DefaultStream, Job{
		Name:    "logs.cleanup",
		Payload: json.RawMessage(`{"days":30}`),
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	length, err := rdb.XLen(ctx, DefaultStream).Result()
	if err != nil {
		t.Fatalf("xlen: %v", err)
	}
	if length != 1 {
		t.Fatalf("stream length = %d, want 1 (publishing must be one XADD)", length)
	}

	entries, err := rdb.XRange(ctx, DefaultStream, "-", "+").Result()
	if err != nil {
		t.Fatalf("xrange: %v", err)
	}
	if entries[0].ID != id {
		t.Fatalf("XADD id %q != returned id %q", entries[0].ID, id)
	}
	job, err := Message{ID: entries[0].ID, Values: entries[0].Values}.Job()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if job.Name != "logs.cleanup" || string(job.Payload) != `{"days":30}` || job.Attempts != 0 {
		t.Fatalf("decoded job = %+v", job)
	}
}

func TestReclaimOrphansEmptyPendingList(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{Consumer: "rescue"}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	claimed, err := ReclaimOrphans(ctx, rdb, cfg)
	if err != nil {
		t.Fatalf("empty pending list: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claimed %d messages from an empty pending list", len(claimed))
	}

	// An entry nobody has read yet is not pending either.
	if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: "never.read"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	claimed, err = ReclaimOrphans(ctx, rdb, cfg)
	if err != nil {
		t.Fatalf("unread stream: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claimed %d unread messages, want 0", len(claimed))
	}
}

func TestReclaimOrphansTakesOverDeadConsumer(t *testing.T) {
	mr, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{Consumer: "rescue", ClaimMinIdle: time.Minute}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: "payments.settle"}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	// A worker reads the entry and dies before ACKing it.
	readAs(t, rdb, cfg.Stream, cfg.Group, "dead", 1)
	pending, err := rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: cfg.Stream, Group: cfg.Group, Start: "-", End: "+", Count: 10,
	}).Result()
	if err != nil {
		t.Fatalf("xpending: %v", err)
	}
	if len(pending) != 1 || pending[0].Consumer != "dead" {
		t.Fatalf("pending before reclaim = %+v, want one entry owned by %q", pending, "dead")
	}

	// Enough time passes for the entry to count as orphaned.
	mr.SetTime(time.Now().Add(2 * time.Minute))

	claimed, err := ReclaimOrphans(ctx, rdb, cfg)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if len(claimed) != 1 {
		t.Fatalf("claimed %d orphans, want 1", len(claimed))
	}
	job, err := claimed[0].Job()
	if err != nil {
		t.Fatalf("decode claimed job: %v", err)
	}
	if job.Name != "payments.settle" {
		t.Fatalf("claimed job = %+v, want payments.settle", job)
	}

	owned, err := rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: cfg.Stream, Group: cfg.Group, Start: "-", End: "+", Count: 10, Consumer: cfg.Consumer,
	}).Result()
	if err != nil {
		t.Fatalf("xpending after reclaim: %v", err)
	}
	if len(owned) != 1 {
		t.Fatalf("entries owned by %q after reclaim = %d, want 1", cfg.Consumer, len(owned))
	}
}

func TestReclaimOrphansCoversEveryConsumer(t *testing.T) {
	mr, rdb := newRedis(t)
	ctx := context.Background()
	cfg := Config{Consumer: "rescue", ClaimMinIdle: time.Minute}.withDefaults()

	if err := EnsureRuntime(ctx, rdb, cfg); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := Enqueue(ctx, rdb, cfg.Stream, Job{Name: fmt.Sprintf("job-%d", i)}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	// Two consumers take two entries each and never acknowledge them.
	for _, consumer := range []string{"worker-a", "worker-b"} {
		if got := readAs(t, rdb, cfg.Stream, cfg.Group, consumer, 2); len(got) != 2 {
			t.Fatalf("consumer %q read %d entries, want 2", consumer, len(got))
		}
	}
	mr.SetTime(time.Now().Add(2 * time.Minute))

	claimed, err := ReclaimOrphans(ctx, rdb, cfg)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if len(claimed) != 4 {
		t.Fatalf("claimed %d orphans, want 4 (both consumers' pending lists)", len(claimed))
	}
	names := map[string]bool{}
	for _, msg := range claimed {
		job, err := msg.Job()
		if err != nil {
			t.Fatalf("decode %s: %v", msg.ID, err)
		}
		if names[job.Name] {
			t.Fatalf("job %q claimed twice", job.Name)
		}
		names[job.Name] = true
	}
	for i := 0; i < 4; i++ {
		if !names[fmt.Sprintf("job-%d", i)] {
			t.Fatalf("job-%d was not reclaimed; got %v", i, names)
		}
	}

	// Every entry now belongs to the rescuing consumer.
	for _, consumer := range []string{"worker-a", "worker-b"} {
		owned, err := rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
			Stream: cfg.Stream, Group: cfg.Group, Start: "-", End: "+", Count: 10, Consumer: consumer,
		}).Result()
		if err != nil {
			t.Fatalf("xpending %s: %v", consumer, err)
		}
		if len(owned) != 0 {
			t.Fatalf("consumer %q still owns %d entries after reclaim", consumer, len(owned))
		}
	}
}

func TestClampConcurrency(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{-5, MinConcurrency},
		{0, MinConcurrency},
		{1, 1},
		{8, 8},
		{16, 16},
		{17, MaxConcurrency},
		{1000, MaxConcurrency},
	}
	for _, tc := range cases {
		if got := ClampConcurrency(tc.in); got != tc.want {
			t.Errorf("ClampConcurrency(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestConcurrencyFromEnv(t *testing.T) {
	cases := []struct {
		env  string
		want int
	}{
		{"", MinConcurrency},
		{"0", MinConcurrency},
		{"-3", MinConcurrency},
		{"1", 1},
		{"4", 4},
		{"16", MaxConcurrency},
		{"17", MaxConcurrency},
		{"99", MaxConcurrency},
		{"not-a-number", MinConcurrency},
		{" 8 ", 8},
	}
	for _, tc := range cases {
		getenv := func(string) string { return tc.env }
		if got := ConcurrencyFromEnv(getenv); got != tc.want {
			t.Errorf("ConcurrencyFromEnv(%q) = %d, want %d", tc.env, got, tc.want)
		}
	}
	if got := ConcurrencyFromEnv(nil); got != MinConcurrency {
		t.Errorf("ConcurrencyFromEnv(nil) = %d, want %d", got, MinConcurrency)
	}
}

func TestConfigDefaultsDoNotExceedConcurrencyCeiling(t *testing.T) {
	_, rdb := newRedis(t)
	for _, in := range []int{-1, 0, 99} {
		worker, err := NewWorker(rdb, Config{Concurrency: in}, func(context.Context, Job) error { return nil })
		if err != nil {
			t.Fatalf("NewWorker(Concurrency=%d): %v", in, err)
		}
		got := worker.Config().Concurrency
		if got < MinConcurrency || got > MaxConcurrency {
			t.Fatalf("effective concurrency for %d = %d, outside [%d,%d]", in, got, MinConcurrency, MaxConcurrency)
		}
		if in > 0 && got != ClampConcurrency(in) {
			t.Fatalf("effective concurrency for %d = %d, want %d", in, got, ClampConcurrency(in))
		}
	}
}

func TestWorkerRejectsInvalidArguments(t *testing.T) {
	_, rdb := newRedis(t)
	if _, err := NewWorker(nil, Config{}, func(context.Context, Job) error { return nil }); err == nil {
		t.Fatal("NewWorker with a nil client returned no error")
	}
	if _, err := NewWorker(rdb, Config{}, nil); err == nil {
		t.Fatal("NewWorker with a nil handler returned no error")
	}
	if err := EnsureGroup(context.Background(), nil, DefaultStream, DefaultGroup); err == nil {
		t.Fatal("EnsureGroup with a nil client returned no error")
	}
	if _, err := Enqueue(context.Background(), rdb, "", Job{}); err == nil {
		t.Fatal("Enqueue with an empty stream returned no error")
	}
}
