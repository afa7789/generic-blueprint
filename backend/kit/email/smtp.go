package email

import (
	"context"
	"errors"
	"net"
	"net/smtp"
)

// SMTPConfig is the explicit configuration a SMTP mailer is built from. No
// value lives in package state, so the caller owns the credentials.
type SMTPConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string // default sender used when Message.From is empty
}

// SMTPMailer sends through a SMTP relay using STARTTLS, as net/smtp does
// automatically when the server advertises it.
type SMTPMailer struct {
	cfg SMTPConfig
}

// NewSMTP validates the configuration eagerly so a misconfigured deployment
// fails at construction, not on the first send.
func NewSMTP(cfg SMTPConfig) (*SMTPMailer, error) {
	if cfg.Host == "" {
		return nil, errors.New("email: SMTP host is required")
	}
	if cfg.Port == "" {
		cfg.Port = "587"
	}
	return &SMTPMailer{cfg: cfg}, nil
}

// Send renders msg as MIME and hands it to the relay.
func (m *SMTPMailer) Send(_ context.Context, msg Message) error {
	if msg.From == "" {
		msg.From = m.cfg.From
	}
	raw, err := BuildMessage(msg)
	if err != nil {
		return err
	}

	var auth smtp.Auth
	if m.cfg.Username != "" {
		auth = smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)
	}
	recipients := append(append(append([]string{}, msg.To...), msg.Cc...), msg.Bcc...)
	return smtp.SendMail(net.JoinHostPort(m.cfg.Host, m.cfg.Port), auth, msg.From, recipients, raw)
}

// String describes the mailer without exposing the credentials.
func (m *SMTPMailer) String() string {
	return "smtp://" + net.JoinHostPort(m.cfg.Host, m.cfg.Port)
}
