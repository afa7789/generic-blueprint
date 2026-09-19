package email_test

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/afa/blueprint/kit/email"
)

// parseMIME reads a rendered message the way a mail client does: headers via
// textproto, body via multipart, so the assertion is on the wire format rather
// than on a byte-for-byte string.
func parseMIME(t *testing.T, raw []byte) (textproto.MIMEHeader, *multipart.Reader) {
	t.Helper()
	br := bufio.NewReader(bytes.NewReader(raw))
	header, err := textproto.NewReader(br).ReadMIMEHeader()
	if err != nil {
		t.Fatalf("read headers: %v", err)
	}
	_, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("parse content-type %q: %v", header.Get("Content-Type"), err)
	}
	return header, multipart.NewReader(br, params["boundary"])
}

func readTextPart(t *testing.T, part *multipart.Part) string {
	t.Helper()
	decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
	if err != nil {
		t.Fatalf("decode part %s: %v", part.Header.Get("Content-Type"), err)
	}
	return string(decoded)
}

func TestBuildMessage_TextHTMLAndAttachment(t *testing.T) {
	attachment := []byte("id,name\n1,blueprint\n")
	msg := email.Message{
		From:    "no-reply@blueprint.dev",
		To:      []string{"user@example.com", "second@example.com"},
		Subject: "Your receipt",
		Text:    "plain body",
		HTML:    "<p>html body</p>",
		Attachments: []email.Attachment{{
			Filename:    "report.csv",
			ContentType: "text/csv",
			Data:        attachment,
		}},
	}

	raw, err := email.BuildMessage(msg)
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	if !bytes.Contains(raw, []byte("\r\n")) {
		t.Fatal("message must use CRLF line endings")
	}

	header, outer := parseMIME(t, raw)
	if got := header.Get("Subject"); got != "Your receipt" {
		t.Errorf("Subject = %q, want %q", got, "Your receipt")
	}
	if got := header.Get("To"); got != "user@example.com, second@example.com" {
		t.Errorf("To = %q", got)
	}
	if got := header.Get("From"); got != "no-reply@blueprint.dev" {
		t.Errorf("From = %q", got)
	}
	if header.Get("Date") == "" {
		t.Error("Date header missing")
	}
	if mt, _, err := mime.ParseMediaType(header.Get("Content-Type")); err != nil || mt != "multipart/mixed" {
		t.Fatalf("top-level content-type = %q (err %v), want multipart/mixed", header.Get("Content-Type"), err)
	}

	// Part 1: the multipart/alternative carrying text + HTML.
	alt, err := outer.NextPart()
	if err != nil {
		t.Fatalf("outer part 1: %v", err)
	}
	_, altParams, err := mime.ParseMediaType(alt.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("alternative content-type: %v", err)
	}
	altBody, err := io.ReadAll(alt)
	if err != nil {
		t.Fatalf("read alternative body: %v", err)
	}
	inner := multipart.NewReader(bytes.NewReader(altBody), altParams["boundary"])

	textPart, err := inner.NextPart()
	if err != nil {
		t.Fatalf("text part: %v", err)
	}
	if got := textPart.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Errorf("first alternative part = %q, want text/plain", got)
	}
	if got := readTextPart(t, textPart); got != "plain body" {
		t.Errorf("text body = %q", got)
	}

	htmlPart, err := inner.NextPart()
	if err != nil {
		t.Fatalf("html part: %v", err)
	}
	if got := htmlPart.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("second alternative part = %q, want text/html", got)
	}
	if got := readTextPart(t, htmlPart); got != "<p>html body</p>" {
		t.Errorf("html body = %q", got)
	}

	// Part 2: the attachment.
	attPart, err := outer.NextPart()
	if err != nil {
		t.Fatalf("outer part 2: %v", err)
	}
	if got := attPart.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/csv") {
		t.Errorf("attachment content-type = %q", got)
	}
	disposition := attPart.Header.Get("Content-Disposition")
	if !strings.Contains(disposition, "attachment") || !strings.Contains(disposition, "report.csv") {
		t.Errorf("attachment disposition = %q", disposition)
	}
	gotAttachment, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, attPart))
	if err != nil {
		t.Fatalf("decode attachment: %v", err)
	}
	if !bytes.Equal(gotAttachment, attachment) {
		t.Errorf("attachment bytes = %q, want %q", gotAttachment, attachment)
	}
}

func TestBuildMessage_NoAttachmentIsAlternative(t *testing.T) {
	raw, err := email.BuildMessage(email.Message{
		From:    "no-reply@blueprint.dev",
		To:      []string{"user@example.com"},
		Subject: "Hi",
		Text:    "text",
		HTML:    "<b>html</b>",
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	header, reader := parseMIME(t, raw)
	if mt, _, _ := mime.ParseMediaType(header.Get("Content-Type")); mt != "multipart/alternative" {
		t.Fatalf("top-level = %q, want multipart/alternative", mt)
	}
	first, err := reader.NextPart()
	if err != nil {
		t.Fatalf("first part: %v", err)
	}
	if got := readTextPart(t, first); got != "text" {
		t.Errorf("text = %q", got)
	}
}

func TestBuildMessage_RejectsMissingAddresses(t *testing.T) {
	if _, err := email.BuildMessage(email.Message{To: []string{"a@b.c"}}); err == nil {
		t.Error("missing From must be rejected")
	}
	if _, err := email.BuildMessage(email.Message{From: "a@b.c"}); err == nil {
		t.Error("missing recipient must be rejected")
	}
}

func TestBuildMessage_StripsHeaderInjection(t *testing.T) {
	raw, err := email.BuildMessage(email.Message{
		From:    "no-reply@blueprint.dev",
		To:      []string{"user@example.com"},
		Subject: "hello\r\nBcc: attacker@evil.example",
		Text:    "body",
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	header, _ := parseMIME(t, raw)
	if got := header.Get("Bcc"); got != "" {
		t.Fatalf("injected Bcc header leaked: %q", got)
	}
	if got := header.Get("Subject"); strings.ContainsAny(got, "\r\n") {
		t.Fatalf("subject kept CRLF: %q", got)
	}
}

func TestNoOp_NeverFails(t *testing.T) {
	if err := email.NoOpMailer().Send(t.Context(), email.Message{From: "a@b.c", To: []string{"d@e.f"}}); err != nil {
		t.Fatalf("NoOp send failed: %v", err)
	}
}

func TestResend_SendsProviderPayload(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	mailer, err := email.NewResend(email.ResendConfig{APIKey: "re_test", Endpoint: srv.URL, From: "no-reply@blueprint.dev"})
	if err != nil {
		t.Fatalf("NewResend: %v", err)
	}
	err = mailer.Send(t.Context(), email.Message{
		To:      []string{"user@example.com"},
		Subject: "Hi",
		HTML:    "<b>hi</b>",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotAuth != "Bearer re_test" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotPath != "/emails" {
		t.Errorf("path = %q", gotPath)
	}
	for _, want := range []string{`"from":"no-reply@blueprint.dev"`, `"to":["user@example.com"]`, `"html":"\u003cb\u003ehi\u003c/b\u003e"`} {
		if !strings.Contains(string(gotBody), want) {
			t.Errorf("payload %s missing %s", gotBody, want)
		}
	}
}

func TestResend_ErrorOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"invalid from"}`))
	}))
	defer srv.Close()

	mailer, err := email.NewResend(email.ResendConfig{APIKey: "re_test", Endpoint: srv.URL})
	if err != nil {
		t.Fatalf("NewResend: %v", err)
	}
	err = mailer.Send(t.Context(), email.Message{From: "a@b.c", To: []string{"d@e.f"}})
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("want 422 error, got %v", err)
	}
}

func TestNewSMTP_RequiresHost(t *testing.T) {
	if _, err := email.NewSMTP(email.SMTPConfig{}); err == nil {
		t.Fatal("empty host must be rejected")
	}
	m, err := email.NewSMTP(email.SMTPConfig{Host: "mailhog", From: "no-reply@blueprint.dev"})
	if err != nil {
		t.Fatalf("NewSMTP: %v", err)
	}
	if got := m.String(); got != "smtp://mailhog:587" {
		t.Errorf("String() = %q", got)
	}
}
