// Package notify delivers event notifications at most once.
//
// The deduplication key is durable and lives in Postgres (migration 032), not
// in memory and not behind a TTL: a retried job, a duplicate request and a
// second worker all resolve against the same row, so a restart of the worker
// changes nothing about what has already been notified.
//
// The claim of an event key is the transactional boundary of the notification
// decision. It is a single INSERT ... ON CONFLICT DO NOTHING that commits
// before the transport is called, which gives the guarantee its name:
//
//   - at most once: two claimers cannot both win, so the event is sent once;
//   - never a silent drop: if the process dies between the winning claim and
//     the send, the pending row survives and Pending exposes it.
package notify

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrDuplicate is returned when an event key was already claimed. The event was
// delivered, failed, or is still in flight; in no case may it be sent again.
var ErrDuplicate = errors.New("notify: event already notified")

// Status is the lifecycle state of one durable receipt.
type Status string

const (
	// StatusPending means the event was claimed and the outcome of the send is
	// unknown: the worker may still be running or may have died mid-send.
	StatusPending Status = "pending"
	// StatusDelivered means the send returned success.
	StatusDelivered Status = "delivered"
	// StatusFailed means the send returned an error. The claim is kept, so a
	// retry still refuses: at-most-once records a failure instead of resending.
	StatusFailed Status = "failed"
)

// Notification is one message emitted for one event. EventKey is the dedup key
// and must be stable across retries and unique per event (for example
// "invoice.paid:inv_123").
type Notification struct {
	EventKey  string
	Topic     string
	Recipient string
	Subject   string
	Body      string
}

// Receipt is the durable record of the single notification decision made for an
// event. Inspecting it is how a caller proves an event was claimed.
type Receipt struct {
	EventKey  string
	Topic     string
	Recipient string
	Status    Status
	LastError string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Sender delivers one notification over one transport (e-mail, Telegram, a
// webhook). An error from Send is final for at-most-once: the notifier records
// the failure and never retries the send itself.
type Sender interface {
	Send(ctx context.Context, msg Notification) error
}

// Notifier delivers each event at most once. It owns no global state and is
// safe for concurrent use: the claim is a single atomic statement.
type Notifier struct {
	store  *Store
	sender Sender
}

// New builds a notifier over a store and a transport. Both are required.
func New(store *Store, sender Sender) (*Notifier, error) {
	if store == nil {
		return nil, errors.New("notify: nil store")
	}
	if sender == nil {
		return nil, errors.New("notify: nil sender")
	}
	return &Notifier{store: store, sender: sender}, nil
}

// Deliver claims msg.EventKey and, only when this call won the claim, sends the
// notification.
//
// The claim is one atomic INSERT ... ON CONFLICT, so two workers — or a retry
// racing its own first attempt — cannot both win. A loser gets the existing
// receipt and ErrDuplicate, and Sender is never called.
//
// The winning claim commits before Send. A process that dies in between leaves
// a pending receipt behind: the event stays claimed, the retry refuses, and a
// recovery scan can see it. That is at-most-once — never a duplicate, never a
// silent drop.
func (n *Notifier) Deliver(ctx context.Context, msg Notification) (Receipt, error) {
	if msg.EventKey == "" {
		return Receipt{}, errors.New("notify: empty event key")
	}
	receipt, claimed, err := n.store.Claim(ctx, msg)
	if err != nil {
		return Receipt{}, err
	}
	if !claimed {
		return receipt, fmt.Errorf("notify: event %s: %w", msg.EventKey, ErrDuplicate)
	}
	sendErr := n.sender.Send(ctx, msg)
	if err := n.store.Complete(ctx, msg.EventKey, sendErr); err != nil {
		return receipt, err
	}
	receipt.Status = StatusDelivered
	if sendErr != nil {
		receipt.Status = StatusFailed
		receipt.LastError = sendErr.Error()
	}
	receipt.UpdatedAt = time.Now()
	return receipt, sendErr
}
