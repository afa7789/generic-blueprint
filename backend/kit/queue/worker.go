package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Handler processes one job. Returning an error schedules another attempt,
// until the job reaches Config.MaxDeliveries and is dead-lettered instead.
type Handler func(ctx context.Context, job Job) error

// opTimeout bounds the Redis calls a worker makes to finish a job (ACK or
// dead-letter) and is deliberately independent of the consuming context, so a
// shutdown cannot leave a completed job unacknowledged.
const opTimeout = 5 * time.Second

// Worker consumes one stream as one consumer of a consumer group. Construct it
// with NewWorker; it owns no global state and reads nothing from the process.
type Worker struct {
	rdb     redis.UniversalClient
	cfg     Config
	handler Handler

	// slots bounds the jobs in flight: dispatch takes a slot before starting a
	// goroutine, so a burst of entries cannot spawn unbounded work.
	slots   chan struct{}
	running sync.WaitGroup
}

// NewWorker builds a worker for cfg. handler must not be nil. A nil error
// guarantees the returned worker has a complete, clamped configuration.
func NewWorker(rdb redis.UniversalClient, cfg Config, handler Handler) (*Worker, error) {
	if rdb == nil {
		return nil, ConfigError{Field: "client"}
	}
	if handler == nil {
		return nil, ConfigError{Field: "handler"}
	}
	cfg = cfg.withDefaults()
	return &Worker{
		rdb:     rdb,
		cfg:     cfg,
		handler: handler,
		slots:   make(chan struct{}, cfg.Concurrency),
	}, nil
}

// Config reports the configuration the worker actually runs with: defaults
// filled in and Concurrency clamped. It exists so a process can log the stream
// and slot count it booted with instead of guessing them.
func (w *Worker) Config() Config { return w.cfg }

// Run reclaims the entries orphaned by dead workers and then consumes the
// stream until ctx is cancelled.
//
// A blocking read is not itself interrupted by cancellation, so Run returns
// within Config.Block of the cancelled context, after finishing the jobs in
// flight. A read failure that is not a cancellation ends the run with that
// error; a cancellation ends it with ctx.Err().
func (w *Worker) Run(ctx context.Context) error {
	orphans, err := ReclaimOrphans(ctx, w.rdb, w.cfg)
	if err != nil {
		return err
	}
	for _, msg := range orphans {
		w.dispatch(ctx, msg)
	}

	streams := []string{w.cfg.Stream, ">"}
	for ctx.Err() == nil {
		batch, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    w.cfg.Group,
			Consumer: w.cfg.Consumer,
			Streams:  streams,
			Count:    w.cfg.Batch,
			Block:    w.cfg.Block,
		}).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				// The block window elapsed with no entries.
				continue
			}
			if ctx.Err() != nil {
				break
			}
			w.running.Wait()
			return fmt.Errorf("queue: read group %q: %w", w.cfg.Group, err)
		}
		for _, read := range batch {
			for _, entry := range read.Messages {
				w.dispatch(ctx, Message{ID: entry.ID, Values: entry.Values})
			}
		}
	}

	w.running.Wait()
	return ctx.Err()
}

// dispatch acquires a concurrency slot before handing the entry to a goroutine.
func (w *Worker) dispatch(ctx context.Context, msg Message) {
	w.slots <- struct{}{}
	w.running.Add(1)
	go func() {
		defer w.running.Done()
		defer func() { <-w.slots }()
		w.process(ctx, msg)
	}()
}

// process runs one entry and always finishes it: every path that returns
// normally leaves the entry ACKed, republished, or dead-lettered.
func (w *Worker) process(ctx context.Context, msg Message) {
	job, err := msg.Job()
	if err != nil {
		// Not a queue envelope, so it can never succeed: record it as a
		// dead-letter instead of retrying a decoding failure.
		w.deadLetter(ctx, msg, Job{}, err)
		return
	}
	if err := w.handler(ctx, job); err != nil {
		if ctx.Err() != nil {
			// Shutting down: leave the entry pending so the next boot
			// reclaims it rather than duplicating the work now.
			return
		}
		w.retry(ctx, msg, job, err)
		return
	}
	w.ack(ctx, msg.ID)
}

// retry republishes a failed job with its attempt count raised, then ACKs the
// entry it replaces. At MaxDeliveries the job goes to the dead-letter stream
// instead of back to the work stream, so a poison pill is recorded once and
// stops circulating.
func (w *Worker) retry(ctx context.Context, msg Message, job Job, cause error) {
	job.Attempts++
	if job.Attempts >= w.cfg.MaxDeliveries {
		w.deadLetter(ctx, msg, job, cause)
		return
	}
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opTimeout)
	defer cancel()
	if _, err := Enqueue(opCtx, w.rdb, w.cfg.Stream, job); err != nil {
		// Nothing was published: leave the entry pending so the next boot
		// reclaims it rather than losing the job.
		return
	}
	w.ack(ctx, msg.ID)
}

// deadLetter appends the failed job to the dead-letter stream, with the reason
// and the entry it came from, and ACKs that entry.
func (w *Worker) deadLetter(ctx context.Context, msg Message, job Job, cause error) {
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opTimeout)
	defer cancel()

	body, err := json.Marshal(job)
	if err != nil {
		// The payload was not valid JSON; keep the record without it.
		job.Payload = nil
		body, _ = json.Marshal(job)
	}
	_, err = w.rdb.XAdd(opCtx, &redis.XAddArgs{
		Stream: w.cfg.DeadLetter,
		Values: map[string]any{
			jobField:    body,
			"source_id": msg.ID,
			"error":     cause.Error(),
		},
	}).Result()
	if err != nil {
		// Nothing was recorded: leave the entry pending for the next boot.
		return
	}
	w.ack(ctx, msg.ID)
}

// ack removes the entry from the group's pending list. Failures are not fatal:
// an entry that stays pending is reclaimed by the next boot.
func (w *Worker) ack(ctx context.Context, id string) {
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opTimeout)
	defer cancel()
	_ = w.rdb.XAck(opCtx, w.cfg.Stream, w.cfg.Group, id).Err()
}
