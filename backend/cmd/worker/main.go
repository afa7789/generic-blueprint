// Command worker is the Blueprint asynchronous job runtime.
//
// It is a process of its own on purpose: the API server only publishes jobs
// (queue.Enqueue — a single XADD) and never executes heavy work inline, while
// this process owns the consumer group and runs the jobs. It reclaims at boot
// the entries a previous worker left pending when it died mid-job, runs up to
// WORKER_CONCURRENCY jobs at a time, retries a failing job and moves it to the
// dead-letter stream once it exhausts its attempts.
//
// Configuration is read here, never inside the kit: REDIS_URL (default
// redis://localhost:6379), WORKER_CONCURRENCY (clamped to 1..16) and the
// transactional-mail provider (EMAIL_PROVIDER and its provider-specific keys,
// see pkg/email). The mailer is built once at boot and every mail.send job the
// HTTP process enqueued is sent from here — the API never calls a provider.
//
// A notify.send job runs through the at-most-once notifier (pkg/notify): it
// claims a durable receipt in Postgres before the mailer is called, so a
// redelivery refuses instead of notifying twice, and a send that fails stays
// visible in the receipt table for the boot recovery scan.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	kitemail "github.com/afa/blueprint/kit/email"
	"github.com/afa/blueprint/kit/queue"

	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/database"
	bpemail "github.com/afa/blueprint/backend/pkg/email"
	"github.com/afa/blueprint/backend/pkg/notify"
)

// dialTimeout bounds the boot-time Redis handshake.
const dialTimeout = 5 * time.Second

// scanGrace is how long a notification receipt may sit without a recorded
// outcome before the boot scan treats it as a possible drop. It matches the
// queue's claim idle window: a send younger than this can still be in flight in
// another worker.
const scanGrace = time.Minute

func main() {
	if err := run(); err != nil {
		log.Fatalf("worker: %v", err)
	}
}

// run owns the worker lifecycle so the deferred signal-stop and pool close
// actually execute: a fatal exit has to happen in main, after run unwinds.
func run() error {
	// Lifecycle context — cancelled on SIGINT/SIGTERM; the consuming loop and
	// the jobs in flight take it.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := config.Load()

	rdb, err := dial(app.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	// The mailer is a boot-time decision: a provider that is named but not
	// configured ("resend" without a key) fails here, not on the first job.
	mailer, err := bpemail.New(bpemail.FromConfig(app))
	if err != nil {
		return fmt.Errorf("email provider: %w", err)
	}

	// The at-most-once marker lives in Postgres (migration 032), so the worker
	// owns a pool of its own: the Claim that makes the guarantee durable cannot
	// run without it.
	pool, err := database.NewPool(app.DBURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()

	// The notification transport is the kit's mailer, so a notification and a
	// mail.send job reach the provider through the same code.
	mailSender, err := notify.NewMailSender(mailer, app.EmailFrom)
	if err != nil {
		return fmt.Errorf("notify sender: %w", err)
	}
	store := notify.NewStore(pool)
	notifier, err := notify.New(store, mailSender)
	if err != nil {
		return fmt.Errorf("notifier: %w", err)
	}

	// Reclaim the notifications a previous worker may have dropped exactly as it
	// reclaims orphaned queue entries: a receipt older than the grace period with
	// no recorded delivery is reported here instead of staying silent.
	if receipts, err := store.Undelivered(ctx, time.Now().Add(-scanGrace)); err != nil {
		log.Printf("worker: notification recovery scan failed: %v", err)
	} else {
		for _, r := range receipts {
			log.Printf("worker: notification undelivered event=%s status=%s recipient=%s last_error=%q",
				r.EventKey, r.Status, r.Recipient, r.LastError)
		}
		if len(receipts) > 0 {
			log.Printf("worker: notification recovery scan found %d undelivered receipt(s)", len(receipts))
		}
	}

	// Only the concurrency is environment-driven; the stream names keep the
	// kit defaults so a deployment cannot accidentally boot on another queue.
	worker, err := queue.NewWorker(rdb, queue.Config{
		Concurrency: queue.ConcurrencyFromEnv(os.Getenv),
	}, handle(mailer, notifier))
	if err != nil {
		return err
	}
	cfg := worker.Config()

	if err := queue.EnsureRuntime(ctx, rdb, cfg); err != nil {
		return fmt.Errorf("ensure streams: %w", err)
	}

	log.Printf("worker: stream=%s group=%s consumer=%s dead_letter=%s slots=%d",
		cfg.Stream, cfg.Group, cfg.Consumer, cfg.DeadLetter, cfg.Concurrency)

	if err := worker.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	log.Println("worker: stopped")
	return nil
}

func dial(url string) (*redis.Client, error) {
	if url == "" {
		url = "redis://localhost:6379"
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	client := redis.NewClient(opts)

	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return client, nil
}

// handle builds the job dispatch table for a worker booted with mailer and
// notifier.
//
// Job definitions are a shell concern and still live in
// backend/internal/handlers, registered by cmd/server; the runtime ships with
// the one job the shell defines without a database (system.noop), while
// mail.send is the shell's e-mail wiring in pkg/email and notify.send is the
// at-most-once notification path, whose durable claim lives in Postgres. Any
// other name is dead-lettered by the runtime, so an unregistered job is recorded
// instead of retried forever. Point this switch at the shell registry when the
// remaining definitions move off the HTTP process.
func handle(mailer kitemail.Mailer, notifier *notify.Notifier) queue.Handler {
	sendMail := bpemail.Handler(mailer)
	deliver := notify.Handler(notifier)
	return func(ctx context.Context, job queue.Job) error {
		switch job.Name {
		case "system.noop":
			log.Printf("worker: job %q attempt=%d payload=%s", job.Name, job.Attempts, job.Payload)
			return nil
		case bpemail.JobSend:
			return sendMail(ctx, job)
		case notify.JobNotify:
			return deliver(ctx, job)
		default:
			return fmt.Errorf("worker: no handler registered for job %q", job.Name)
		}
	}
}
