package email

import "context"

// Attachment is a file carried by a Message. ContentType defaults to
// application/octet-stream when empty.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// Message is a fully composed transactional e-mail. From is required and every
// address is expected to be a bare RFC 5322 mailbox ("user@example.com") or a
// display-name form ("User <user@example.com>").
type Message struct {
	From        string
	To          []string
	Cc          []string
	Bcc         []string // envelope only — never written to the headers
	Subject     string
	Text        string
	HTML        string
	Attachments []Attachment
}

// Mailer sends a Message. Send is the single call site every provider shares;
// a NoOp satisfies it in development and tests.
type Mailer interface {
	Send(ctx context.Context, msg Message) error
}
