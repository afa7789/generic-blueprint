package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/afa/blueprint/kit/queue"

	"github.com/afa/blueprint/backend/pkg/notify"
)

// notifyJob is one notify.send envelope, exactly as a producer would publish it
// and the worker's dispatch table would hand to the handler.
func notifyJob(t *testing.T, msg notify.Notification) queue.Job {
	t.Helper()
	payload, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal notification: %v", err)
	}
	return queue.Job{Name: notify.JobNotify, Payload: payload}
}

// TestJobHandlerDeliversOnce is the end-to-end path the task wires: a job goes
// through notify.Handler to the notifier, the kit mailer is called exactly once
// even when the job is delivered twice, and the second delivery is an
// acknowledged refusal backed by a durable receipt.
func TestJobHandlerDeliversOnce(t *testing.T) {
	pool := testPool(t)
	mailer := &recordingMailer{}
	sender, err := notify.NewMailSender(mailer, "no-reply@example.com")
	if err != nil {
		t.Fatalf("NewMailSender: %v", err)
	}
	n := newNotifier(t, pool, sender)
	deliver := notify.Handler(n)
	job := notifyJob(t, event("invoice.paid:inv_900"))
	ctx := context.Background()

	if err := deliver(ctx, job); err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	if err := deliver(ctx, job); err != nil {
		t.Fatalf("second delivery: %v, want it acknowledged as a duplicate", err)
	}
	if got := mailer.count(); got != 1 {
		t.Fatalf("provider called %d times, want exactly 1", got)
	}

	// The refusal itself, and the receipt that proves the single decision.
	receipt, err := n.Deliver(ctx, event("invoice.paid:inv_900"))
	if !errors.Is(err, notify.ErrDuplicate) {
		t.Fatalf("direct redelivery err = %v, want ErrDuplicate", err)
	}
	if receipt.Status != notify.StatusDelivered {
		t.Fatalf("receipt status = %q, want delivered", receipt.Status)
	}
	stored, err := notify.NewStore(pool).Receipt(ctx, "invoice.paid:inv_900")
	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	t.Logf("receipt: key=%s status=%s recipient=%s updated_at=%s; second delivery refused with %v",
		stored.EventKey, stored.Status, stored.Recipient, stored.UpdatedAt.Format(time.RFC3339), err)
	if got := mailer.count(); got != 1 {
		t.Fatalf("provider called %d times after the refusal, want exactly 1", got)
	}
}

// TestJobHandlerRecordsFailedSendForRecoveryScan proves a send that fails is not
// redriven (at-most-once) and stays visible: the acknowledged job leaves a
// failed receipt that the recovery scan reports.
func TestJobHandlerRecordsFailedSendForRecoveryScan(t *testing.T) {
	pool := testPool(t)
	mailer := &recordingMailer{fail: errSentinel}
	sender, err := notify.NewMailSender(mailer, "no-reply@example.com")
	if err != nil {
		t.Fatalf("NewMailSender: %v", err)
	}
	n := newNotifier(t, pool, sender)
	ctx := context.Background()

	if err := notify.Handler(n)(ctx, notifyJob(t, event("payout.failed:p_7"))); err != nil {
		t.Fatalf("handler err = %v, want nil: a recorded send failure is terminal, not retried", err)
	}

	store := notify.NewStore(pool)
	stored, err := store.Receipt(ctx, "payout.failed:p_7")
	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if stored.Status != notify.StatusFailed || !strings.Contains(stored.LastError, errSentinel.Error()) {
		t.Fatalf("receipt = %+v, want failed with the provider cause kept", stored)
	}

	undelivered, err := store.Undelivered(ctx, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("Undelivered: %v", err)
	}
	if len(undelivered) != 1 || undelivered[0].EventKey != "payout.failed:p_7" {
		t.Fatalf("recovery scan = %+v, want the failed payout.failed:p_7", undelivered)
	}
	if got := mailer.count(); got != 1 {
		t.Fatalf("provider called %d times, want exactly 1", got)
	}
}
