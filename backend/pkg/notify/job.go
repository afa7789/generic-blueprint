package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/afa/blueprint/kit/queue"
)

// JobNotify is the queue job name the worker dispatches to a Notifier. A
// producer enqueues it through kit/queue like any other job — there is no second
// work path — and the handler below is the only consumer.
const JobNotify = "notify.send"

// Handler returns the queue handler that delivers one notification: it decodes
// the Notification the producer published and calls Notifier.Deliver.
//
// The outcome mapping is the at-most-once contract, not retry policy:
//
//   - a duplicate (ErrDuplicate) is a success: the event was already notified and
//     the entry must be acknowledged, never redelivered;
//   - a send failure is terminal: the receipt is durable, so the entry is
//     acknowledged and the failure is left to the recovery scan. Redelivering
//     would only reach the same refusal;
//   - a claim or storage failure is transient and returns an error, which is the
//     one class of failure the queue's retry can actually fix.
func Handler(notifier *Notifier) queue.Handler {
	return func(ctx context.Context, job queue.Job) error {
		if job.Name != JobNotify {
			return fmt.Errorf("notify: unknown job %q", job.Name)
		}
		var msg Notification
		if err := json.Unmarshal(job.Payload, &msg); err != nil {
			return fmt.Errorf("notify: decode job %q payload: %w", job.Name, err)
		}
		receipt, err := notifier.Deliver(ctx, msg)
		switch {
		case errors.Is(err, ErrDuplicate):
			log.Printf("notify: event %s already %s, not delivered again", msg.EventKey, receipt.Status)
			return nil
		case err != nil && receipt.Status == StatusFailed:
			log.Printf("notify: event %s to %s failed (%s); recorded and not retried",
				msg.EventKey, msg.Recipient, receipt.LastError)
			return nil
		default:
			return err
		}
	}
}
