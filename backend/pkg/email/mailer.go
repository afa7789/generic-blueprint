// Package email is the shell wiring around the transactional-mail kit
// (github.com/afa/blueprint/kit/email). It owns no provider and no MIME
// builder: it turns the process configuration into the kit Mailer the async
// worker sends with, and defines the mail.send job — the publisher an HTTP
// handler calls to schedule a message without sending it inline, and the
// handler the worker registers to execute it.
//
// Nothing here holds package-level state, so two processes (and two mailers)
// can coexist; the provider is chosen per Config.
package email

import (
	"fmt"
	"strings"

	kitemail "github.com/afa/blueprint/kit/email"

	"github.com/afa/blueprint/backend/pkg/config"
)

// Provider names Config.Provider accepts.
const (
	ProviderNoOp   = "noop"
	ProviderSMTP   = "smtp"
	ProviderResend = "resend"
)

// Config is the explicit configuration the shell's mailer is built from. The
// worker fills it from the process config with FromConfig — the kit itself
// reads no environment variable and holds no credentials in package state.
//
// ponytail: only the fields pkg/config exposes; a relay that needs SMTP auth
// (SMTP_USER/SMTP_PASS) waits for those config fields, and the kit's
// SMTPConfig already accepts them.
type Config struct {
	Provider string
	From     string

	SMTPHost string
	SMTPPort string

	ResendAPIKey string
}

// FromConfig adapts the process configuration to the mailer config, so the
// environment keeps a single definition (pkg/config) instead of a second set of
// variable names here. A nil config yields the noop default.
func FromConfig(c *config.Config) Config {
	if c == nil {
		return Config{}
	}
	return Config{
		Provider:     c.EmailProvider,
		From:         c.EmailFrom,
		SMTPHost:     c.SMTPHost,
		SMTPPort:     c.SMTPPort,
		ResendAPIKey: c.ResendAPIKey,
	}
}

// New builds the Mailer cfg.Provider selects. An empty provider is noop, so a
// process without e-mail configured still boots and simply discards messages
// instead of failing on a missing provider.
func New(cfg Config) (kitemail.Mailer, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "", ProviderNoOp:
		return kitemail.NoOpMailer(), nil
	case ProviderSMTP:
		return kitemail.NewSMTP(kitemail.SMTPConfig{
			Host: cfg.SMTPHost,
			Port: cfg.SMTPPort,
			From: cfg.From,
		})
	case ProviderResend:
		return kitemail.NewResend(kitemail.ResendConfig{
			APIKey: cfg.ResendAPIKey,
			From:   cfg.From,
		})
	default:
		return nil, fmt.Errorf("email: unknown provider %q", cfg.Provider)
	}
}
