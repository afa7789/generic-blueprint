package notify_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/migrations"
	"github.com/afa/blueprint/backend/pkg/notify"
)

// testPool connects to the disposable Postgres the store tests run against,
// applies migration 032 and empties the receipt table, so every test starts
// from a database that has never notified anything.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the notification store tests")
	}
	pool := dial(t, dsn)
	applyMigration(t, pool)
	if _, err := pool.Exec(context.Background(), `TRUNCATE notification_receipts`); err != nil {
		t.Fatalf("truncate notification_receipts: %v", err)
	}
	return pool
}

// dial opens a fresh pool; a second call is a second store instance, which is
// what the restart test uses to prove the marker is not process-local.
func dial(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect %s: %v", dsn, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// applyMigration runs the up migration from the embedded FS, so the schema the
// tests exercise is the shipped one, not a copy that can drift.
func applyMigration(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	up, err := migrations.FS.ReadFile("032_create_notification_receipts.up.sql")
	if err != nil {
		t.Fatalf("read migration 032: %v", err)
	}
	if _, err := pool.Exec(context.Background(), string(up)); err != nil {
		t.Fatalf("apply migration 032: %v", err)
	}
}

// recordingSender counts what was actually sent, which is the observable the
// at-most-once guarantee is about.
type recordingSender struct {
	mu    sync.Mutex
	sent  []notify.Notification
	fail  error
	calls int
}

func (s *recordingSender) Send(_ context.Context, msg notify.Notification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.sent = append(s.sent, msg)
	return s.fail
}

func (s *recordingSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func newNotifier(t *testing.T, pool *pgxpool.Pool, sender notify.Sender) *notify.Notifier {
	t.Helper()
	n, err := notify.New(notify.NewStore(pool), sender)
	if err != nil {
		t.Fatalf("notify.New: %v", err)
	}
	return n
}

func event(key string) notify.Notification {
	return notify.Notification{
		EventKey:  key,
		Topic:     "invoice.paid",
		Recipient: "user@example.com",
		Subject:   "Payment received",
		Body:      "Your invoice was paid.",
	}
}

// TestConcurrentDeliverSendsOnce is FEAT-038's first criterion: a redelivery of
// the same event produces no second notification. Eight callers race the same
// key with no coordination beyond "start now"; exactly one may send.
func TestConcurrentDeliverSendsOnce(t *testing.T) {
	pool := testPool(t)
	sender := &recordingSender{}
	n := newNotifier(t, pool, sender)

	const workers = 8
	ctx := context.Background()
	start := make(chan struct{})
	receipts := make([]notify.Receipt, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			receipts[i], errs[i] = n.Deliver(ctx, event("invoice.paid:inv_123"))
		}(i)
	}
	close(start)
	wg.Wait()

	var won, refused int
	for i, err := range errs {
		switch {
		case err == nil:
			won++
			if receipts[i].Status != notify.StatusDelivered {
				t.Errorf("winner receipt status = %q, want %q", receipts[i].Status, notify.StatusDelivered)
			}
		case errors.Is(err, notify.ErrDuplicate):
			refused++
			t.Logf("attempt %d refused: %v (receipt status %q)", i, err, receipts[i].Status)
			if receipts[i].EventKey != "invoice.paid:inv_123" {
				t.Errorf("refusal receipt key = %q, want the claimed event", receipts[i].EventKey)
			}
		default:
			t.Errorf("attempt %d failed with unexpected error: %v", i, err)
		}
	}
	if won != 1 || refused != workers-1 {
		t.Fatalf("won=%d refused=%d, want won=1 refused=%d", won, refused, workers-1)
	}
	if got := sender.count(); got != 1 {
		t.Fatalf("Sender.Send called %d times, want exactly 1", got)
	}
	t.Logf("receipt: key=%s status=%s topic=%s recipient=%s",
		receipts[0].EventKey, receipts[0].Status, receipts[0].Topic, receipts[0].Recipient)
}

// TestKeySurvivesRestart is FEAT-038's second criterion: the marker is durable,
// not process-local. A brand-new pool and store instance — a restarted worker
// with no memory of the first attempt — must still refuse the same key.
func TestKeySurvivesRestart(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the notification store tests")
	}
	ctx := context.Background()
	first := dial(t, dsn)
	applyMigration(t, first)
	if _, err := first.Exec(ctx, `TRUNCATE notification_receipts`); err != nil {
		t.Fatalf("truncate notification_receipts: %v", err)
	}

	before := &recordingSender{}
	receipt, err := newNotifier(t, first, before).Deliver(ctx, event("user.created:u_42"))
	if err != nil {
		t.Fatalf("first deliver: %v", err)
	}
	if receipt.Status != notify.StatusDelivered {
		t.Fatalf("first receipt status = %q, want delivered", receipt.Status)
	}
	first.Close()

	// A new pool is a new store instance: process state is gone, only Postgres
	// remembers the claim.
	restarted := dial(t, dsn)
	after := &recordingSender{}
	receipt, err = newNotifier(t, restarted, after).Deliver(ctx, event("user.created:u_42"))
	if !errors.Is(err, notify.ErrDuplicate) {
		t.Fatalf("after restart err = %v, want ErrDuplicate", err)
	}
	if after.count() != 0 {
		t.Fatalf("restarted sender sent %d notifications, want 0", after.count())
	}
	if receipt.Status != notify.StatusDelivered {
		t.Fatalf("restarted receipt status = %q, want the durable delivered receipt", receipt.Status)
	}
	t.Logf("after restart: refused with %v; durable receipt key=%s status=%s created_at=%s",
		err, receipt.EventKey, receipt.Status, receipt.CreatedAt.Format(time.RFC3339Nano))
}

// TestFailedSendIsRecordedAndNotRetried proves at-most-once holds when the
// transport itself fails: the failure is durable and the retry still refuses.
func TestFailedSendIsRecordedAndNotRetried(t *testing.T) {
	pool := testPool(t)
	sender := &recordingSender{fail: errors.New("smtp: connection refused")}
	n := newNotifier(t, pool, sender)
	ctx := context.Background()

	receipt, err := n.Deliver(ctx, event("invoice.paid:inv_500"))
	if err == nil {
		t.Fatal("Deliver returned nil error, want the transport failure")
	}
	if receipt.Status != notify.StatusFailed {
		t.Fatalf("receipt status = %q, want %q", receipt.Status, notify.StatusFailed)
	}

	sender.fail = nil
	if _, err := n.Deliver(ctx, event("invoice.paid:inv_500")); !errors.Is(err, notify.ErrDuplicate) {
		t.Fatalf("retry err = %v, want ErrDuplicate", err)
	}
	if got := sender.count(); got != 1 {
		t.Fatalf("Sender.Send called %d times, want exactly 1", got)
	}

	stored, err := notify.NewStore(pool).Receipt(ctx, "invoice.paid:inv_500")
	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if stored.Status != notify.StatusFailed || stored.LastError == "" {
		t.Fatalf("stored receipt = %+v, want failed with the cause kept", stored)
	}
}

// TestPendingExposesClaimWithoutOutcome is the "never a silent drop" half: a
// worker that dies between claiming and sending leaves a pending receipt, which
// the recovery scan can find.
func TestPendingExposesClaimWithoutOutcome(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := notify.NewStore(pool)

	if _, claimed, err := store.Claim(ctx, event("payout.failed:p_7")); err != nil || !claimed {
		t.Fatalf("Claim = (%v, %v), want claimed", claimed, err)
	}
	pending, err := store.Pending(ctx, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 1 || pending[0].EventKey != "payout.failed:p_7" || pending[0].Status != notify.StatusPending {
		t.Fatalf("Pending = %+v, want the one pending payout.failed:p_7", pending)
	}
}

// TestDeliverRejectsEmptyKey keeps the dedup key mandatory without needing a
// database: an empty key would collide with every other empty key.
func TestDeliverRejectsEmptyKey(t *testing.T) {
	n, err := notify.New(notify.NewStore(nil), &recordingSender{})
	if err != nil {
		t.Fatalf("notify.New: %v", err)
	}
	if _, err := n.Deliver(context.Background(), notify.Notification{}); err == nil {
		t.Fatal("Deliver accepted an empty event key")
	}
}
