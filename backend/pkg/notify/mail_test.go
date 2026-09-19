package notify_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	kitemail "github.com/afa/blueprint/kit/email"

	"github.com/afa/blueprint/backend/pkg/notify"
)

// errSentinel stands in for a provider failure (a refused SMTP connection).
var errSentinel = errors.New("smtp: connection refused")

// recordingMailer captures what the notification transport handed to the kit,
// which is the observable the e-mail mapping is about. fail makes the next send
// a transport failure without changing the call site.
type recordingMailer struct {
	mu   sync.Mutex
	sent []kitemail.Message
	fail error
}

func (m *recordingMailer) Send(_ context.Context, msg kitemail.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return m.fail
}

func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func (m *recordingMailer) last() kitemail.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		return kitemail.Message{}
	}
	return m.sent[len(m.sent)-1]
}

// TestMailSenderMapsNotificationToMessage proves the notification reaches the
// kit as the message the recipient would actually receive.
func TestMailSenderMapsNotificationToMessage(t *testing.T) {
	mailer := &recordingMailer{}
	sender, err := notify.NewMailSender(mailer, "no-reply@example.com")
	if err != nil {
		t.Fatalf("NewMailSender: %v", err)
	}
	ctx := context.Background()
	msg := event("invoice.paid:inv_1")

	if err := sender.Send(ctx, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	got := mailer.last()
	if got.From != "no-reply@example.com" {
		t.Errorf("From = %q, want the configured sender", got.From)
	}
	if len(got.To) != 1 || got.To[0] != msg.Recipient {
		t.Errorf("To = %v, want [%s]", got.To, msg.Recipient)
	}
	if got.Subject != msg.Subject || got.Text != msg.Body {
		t.Errorf("Subject/Text = %q/%q, want %q/%q", got.Subject, got.Text, msg.Subject, msg.Body)
	}
}

// TestMailSenderRefusesUnaddressableNotification keeps a notification that
// cannot be addressed from reaching the provider: the refusal is the event's
// recorded failure, not a silent success.
func TestMailSenderRefusesUnaddressableNotification(t *testing.T) {
	mailer := &recordingMailer{}
	sender, err := notify.NewMailSender(mailer, "no-reply@example.com")
	if err != nil {
		t.Fatalf("NewMailSender: %v", err)
	}
	ctx := context.Background()

	if err := sender.Send(ctx, notify.Notification{EventKey: "e:1", Subject: "Hi"}); err == nil {
		t.Error("Send accepted a notification with no recipient")
	}
	if err := sender.Send(ctx, notify.Notification{EventKey: "e:2", Recipient: "   "}); err == nil {
		t.Error("Send accepted a blank recipient")
	}
	if got := mailer.count(); got != 0 {
		t.Fatalf("provider called %d times, want 0", got)
	}
}

// TestNewMailSenderRejectsMissingConfig fails at construction, where a blank
// EMAIL_FROM is a boot error instead of a per-event send failure.
func TestNewMailSenderRejectsMissingConfig(t *testing.T) {
	if _, err := notify.NewMailSender(nil, "no-reply@example.com"); err == nil {
		t.Error("NewMailSender accepted a nil mailer")
	}
	if _, err := notify.NewMailSender(&recordingMailer{}, "  "); err == nil {
		t.Error("NewMailSender accepted a blank sender address")
	}
}

// TestMailSenderSurfacesProviderFailure keeps the transport error wrapped in the
// failure the notifier records, so the receipt names the provider cause.
func TestMailSenderSurfacesProviderFailure(t *testing.T) {
	mailer := &recordingMailer{fail: errSentinel}
	sender, err := notify.NewMailSender(mailer, "no-reply@example.com")
	if err != nil {
		t.Fatalf("NewMailSender: %v", err)
	}
	err = sender.Send(context.Background(), event("invoice.paid:inv_2"))
	if err == nil || !strings.Contains(err.Error(), errSentinel.Error()) {
		t.Fatalf("Send err = %v, want it to wrap %v", err, errSentinel)
	}
}
