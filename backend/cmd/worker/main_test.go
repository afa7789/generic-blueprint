//go:build integration

package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	kitemail "github.com/afa/blueprint/kit/email"
	"github.com/afa/blueprint/kit/queue"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/notify"
)

// testPool connects to the disposable Postgres the notification tests run
// against and brings migration 032 to a known empty state, so the worker test
// exercises the shipped schema rather than a copy of it.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the worker notification test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect %s: %v", dsn, err)
	}
	t.Cleanup(pool.Close)

	up, err := migrations.FS.ReadFile("032_create_notification_receipts.up.sql")
	if err != nil {
		t.Fatalf("read migration 032: %v", err)
	}
	if _, err := pool.Exec(context.Background(), string(up)); err != nil {
		t.Fatalf("apply migration 032: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `TRUNCATE notification_receipts`); err != nil {
		t.Fatalf("truncate notification_receipts: %v", err)
	}
	return pool
}

// recordingMailer counts the messages that reached the kit transport.
type recordingMailer struct {
	mu   sync.Mutex
	sent []kitemail.Message
}

func (m *recordingMailer) Send(_ context.Context, msg kitemail.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return nil
}

func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

// TestHandleDispatchesNotifyJob is the registration proof: the worker's own
// dispatch table routes a notify.send job to the at-most-once notifier, so a
// redelivered job produces one message instead of two. A unit test on the
// handler would pass whether or not it is mounted here.
func TestHandleDispatchesNotifyJob(t *testing.T) {
	pool := testPool(t)
	mailer := &recordingMailer{}
	sender, err := notify.NewMailSender(mailer, "no-reply@example.com")
	if err != nil {
		t.Fatalf("NewMailSender: %v", err)
	}
	notifier, err := notify.New(notify.NewStore(pool), sender)
	if err != nil {
		t.Fatalf("notify.New: %v", err)
	}
	dispatch := handle(kitemail.NoOpMailer(), notifier)

	payload, err := json.Marshal(notify.Notification{
		EventKey:  "invoice.paid:inv_1",
		Topic:     "invoice.paid",
		Recipient: "user@example.com",
		Subject:   "Payment received",
		Body:      "Your invoice was paid.",
	})
	if err != nil {
		t.Fatalf("marshal notification: %v", err)
	}
	job := queue.Job{Name: notify.JobNotify, Payload: payload}
	ctx := context.Background()

	if err := dispatch(ctx, job); err != nil {
		t.Fatalf("first notify.send: %v", err)
	}
	if err := dispatch(ctx, job); err != nil {
		t.Fatalf("redelivered notify.send: %v", err)
	}
	if got := mailer.count(); got != 1 {
		t.Fatalf("provider called %d times, want exactly 1", got)
	}

	if err := dispatch(ctx, queue.Job{Name: "unregistered.job"}); err == nil {
		t.Fatal("dispatch accepted an unregistered job name")
	}
}
