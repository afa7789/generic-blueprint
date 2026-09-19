package email

import (
	"context"
	"encoding/json"
	"fmt"

	kitemail "github.com/afa/blueprint/kit/email"
	"github.com/afa/blueprint/kit/queue"
)

// JobSend is the job name the worker dispatches to the mailer, and the name
// Notifier publishes under. Both sides read it from here, so the wire contract
// has one definition.
const JobSend = "mail.send"

// Handler returns the queue handler that executes a scheduled message: it
// decodes the payload Notifier published and hands it to mailer. Register it in
// cmd/worker under JobSend.
//
// A provider failure comes back as an error, which is what makes the queue
// runtime retry the job and, once the attempts run out, move it to the
// dead-letter stream. A payload the producer did not write is dead-lettered the
// same way instead of failing on the job forever.
func Handler(mailer kitemail.Mailer) queue.Handler {
	return func(ctx context.Context, job queue.Job) error {
		if job.Name != JobSend {
			return fmt.Errorf("email: unknown job %q", job.Name)
		}
		var msg kitemail.Message
		if err := json.Unmarshal(job.Payload, &msg); err != nil {
			return fmt.Errorf("email: decode job %q payload: %w", job.Name, err)
		}
		if err := mailer.Send(ctx, msg); err != nil {
			return fmt.Errorf("email: send to %v: %w", msg.To, err)
		}
		return nil
	}
}
