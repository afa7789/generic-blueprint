package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"

	kitemail "github.com/afa/blueprint/kit/email"
)

// MailSender delivers a Notification as transactional e-mail over a
// kit/email.Mailer — the same transport pkg/email uses for the mail.send job.
// The notifier is transport-agnostic; this adapter is what makes a notification
// an e-mail, so the at-most-once decision is enforced above the provider instead
// of being delegated to it.
type MailSender struct {
	mailer kitemail.Mailer
	from   string
}

// NewMailSender builds the e-mail Sender that sends from the configured address.
// from is required: every provider rejects a message without a sender, so a
// missing EMAIL_FROM is a boot failure rather than a per-event send failure.
func NewMailSender(mailer kitemail.Mailer, from string) (*MailSender, error) {
	if mailer == nil {
		return nil, errors.New("notify: nil mailer")
	}
	if strings.TrimSpace(from) == "" {
		return nil, errors.New("notify: empty sender address")
	}
	return &MailSender{mailer: mailer, from: from}, nil
}

// Send delivers msg to msg.Recipient. A notification without a recipient is not
// deliverable mail, so Send refuses it before the provider is called; the
// notifier records that refusal as the event's failed outcome, which is what
// keeps the mistake visible instead of silently dropped. Every other field is
// passed through as the producer set it.
func (s *MailSender) Send(ctx context.Context, msg Notification) error {
	if strings.TrimSpace(msg.Recipient) == "" {
		return fmt.Errorf("notify: event %s has no recipient", msg.EventKey)
	}
	if err := s.mailer.Send(ctx, kitemail.Message{
		From:    s.from,
		To:      []string{msg.Recipient},
		Subject: msg.Subject,
		Text:    msg.Body,
	}); err != nil {
		return fmt.Errorf("notify: send %s to %s: %w", msg.EventKey, msg.Recipient, err)
	}
	return nil
}
