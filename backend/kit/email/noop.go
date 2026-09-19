package email

import "context"

// NoOp is the development mailer: it accepts every message and sends nothing,
// so a boot without SMTP configuration never fails on a send. It is safe for
// concurrent use; the sent log is retained only when the caller asks for it.
type NoOp struct{}

// Send implements Mailer and always succeeds.
func (NoOp) Send(context.Context, Message) error { return nil }

// NoOpMailer returns a Mailer that discards messages. Provided as a named
// constructor so provider selection reads uniformly.
func NoOpMailer() Mailer { return NoOp{} }
