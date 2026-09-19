package email

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	kitemail "github.com/afa/blueprint/kit/email"
	"github.com/afa/blueprint/kit/queue"

	"github.com/afa/blueprint/backend/pkg/config"
)

// fakeMailer records what it was asked to send, so a test asserts the message
// the handler decoded rather than the handler's internals.
type fakeMailer struct {
	sent []kitemail.Message
	err  error
}

func (m *fakeMailer) Send(_ context.Context, msg kitemail.Message) error {
	m.sent = append(m.sent, msg)
	return m.err
}

func TestNew_SelectsConfiguredProvider(t *testing.T) {
	// An empty provider is the noop default: a process without e-mail
	// configured must still boot and discard.
	mailer, err := New(Config{})
	if err != nil {
		t.Fatalf("default provider: %v", err)
	}
	if err := mailer.Send(t.Context(), kitemail.Message{From: "a@b.c", To: []string{"d@e.f"}}); err != nil {
		t.Fatalf("noop send: %v", err)
	}

	if _, err := New(Config{Provider: "sendgrid"}); err == nil {
		t.Error("unknown provider must be rejected")
	}
	if _, err := New(Config{Provider: ProviderSMTP}); err == nil {
		t.Error("smtp without a host must be rejected")
	}
	if _, err := New(Config{Provider: ProviderResend}); err == nil {
		t.Error("resend without an API key must be rejected")
	}
}

func TestFromConfig_AdaptsProcessConfig(t *testing.T) {
	app := &config.Config{
		EmailProvider: "smtp",
		EmailFrom:     "no-reply@blueprint.dev",
		SMTPHost:      "mailhog",
		SMTPPort:      "1025",
	}
	cfg := FromConfig(app)
	if cfg.Provider != "smtp" || cfg.From != "no-reply@blueprint.dev" {
		t.Fatalf("provider/from = %q/%q", cfg.Provider, cfg.From)
	}
	if cfg.SMTPHost != "mailhog" || cfg.SMTPPort != "1025" {
		t.Errorf("smtp = %s:%s", cfg.SMTPHost, cfg.SMTPPort)
	}
}

func TestHandler_SendsDecodedPayload(t *testing.T) {
	mailer := &fakeMailer{}
	raw, err := json.Marshal(kitemail.Message{
		To:      []string{"user@example.com"},
		Subject: "Reset your password",
		Text:    "click here",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := Handler(mailer)(t.Context(), queue.Job{Name: JobSend, Payload: raw}); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("mailer called %d times", len(mailer.sent))
	}
	got := mailer.sent[0]
	if got.Subject != "Reset your password" || got.Text != "click here" {
		t.Errorf("decoded %+v", got)
	}
	if len(got.To) != 1 || got.To[0] != "user@example.com" {
		t.Errorf("recipient = %v", got.To)
	}
}

// A provider failure must come back as an error: that is the signal the queue
// runtime retries on and dead-letters after, so swallowing it would lose the
// message silently.
func TestHandler_ProviderFailureIsReturned(t *testing.T) {
	mailer := &fakeMailer{err: errors.New("provider down")}
	raw, _ := json.Marshal(kitemail.Message{To: []string{"user@example.com"}})

	err := Handler(mailer)(t.Context(), queue.Job{Name: JobSend, Payload: raw})
	if err == nil || !strings.Contains(err.Error(), "provider down") {
		t.Fatalf("want the provider error, got %v", err)
	}
}

func TestHandler_RejectsForeignJobAndPayload(t *testing.T) {
	mailer := &fakeMailer{}
	if err := Handler(mailer)(t.Context(), queue.Job{Name: "logs.cleanup"}); err == nil {
		t.Error("a job name this handler does not own must be an error")
	}
	if err := Handler(mailer)(t.Context(), queue.Job{Name: JobSend, Payload: []byte("not json")}); err == nil {
		t.Error("an undecodable payload must be an error")
	}
	if len(mailer.sent) != 0 {
		t.Errorf("mailer called for a job it must not handle: %d", len(mailer.sent))
	}
}

func TestNotifier_NilIsNoOp(t *testing.T) {
	var n *Notifier
	if err := n.Send(t.Context(), kitemail.Message{To: []string{"a@b.c"}}); err != nil {
		t.Fatalf("nil notifier: %v", err)
	}
	if err := NewNotifier(nil).Send(t.Context(), kitemail.Message{To: []string{"a@b.c"}}); err != nil {
		t.Fatalf("notifier without a client: %v", err)
	}
}
