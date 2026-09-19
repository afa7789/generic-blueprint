package email

import (
	"context"
	"encoding/json"
	"fmt"

	kitemail "github.com/afa/blueprint/kit/email"
	"github.com/afa/blueprint/kit/queue"
	"github.com/redis/go-redis/v9"
)

// Notifier schedules transactional mail for asynchronous delivery. It is what
// an HTTP handler holds: Send marshals the message and appends one entry to the
// job stream (a single XADD) and returns. The provider is never called on the
// request path, so a slow or failing provider cannot delay the response or
// change its status.
//
// A nil *Notifier, or one built without a client, is a valid no-op: nothing is
// scheduled and Send returns nil. Development processes and tests run without
// Redis by passing nil — the handler never has to guard the call.
type Notifier struct {
	rdb    redis.UniversalClient
	stream string
}

// NewNotifier returns a Notifier publishing to the queue's default work stream,
// which cmd/worker consumes. A nil client yields the no-op notifier.
func NewNotifier(rdb redis.UniversalClient) *Notifier {
	return &Notifier{rdb: rdb, stream: queue.DefaultStream}
}

// Send schedules msg. The returned error is diagnostic: the caller may log it,
// but must not let it change the HTTP status — the request has already done its
// work, and the queue is allowed to be absent.
func (n *Notifier) Send(ctx context.Context, msg kitemail.Message) error {
	if n == nil || n.rdb == nil {
		return nil
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("email: encode message to %v: %w", msg.To, err)
	}
	if _, err := queue.Enqueue(ctx, n.rdb, n.stream, queue.Job{Name: JobSend, Payload: payload}); err != nil {
		return fmt.Errorf("email: schedule message to %v: %w", msg.To, err)
	}
	return nil
}
