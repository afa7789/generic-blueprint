package email

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"strings"
	"time"
)

// crlf is the line separator MIME mandates; net/smtp and every provider accept
// nothing else reliably.
const crlf = "\r\n"

// BuildMessage serialises msg into a complete RFC 5322 / MIME document
// (headers + body) with no network access. Text and HTML become a
// multipart/alternative; attachments wrap it in multipart/mixed. Every body
// part is base64 encoded, which keeps the payload boundary-safe.
func BuildMessage(msg Message) ([]byte, error) {
	if strings.TrimSpace(msg.From) == "" {
		return nil, errors.New("email: From is required")
	}
	if len(msg.To) == 0 {
		return nil, errors.New("email: at least one recipient is required")
	}

	outer, err := randomBoundary()
	if err != nil {
		return nil, err
	}
	inner, err := randomBoundary()
	if err != nil {
		return nil, err
	}

	var b bytes.Buffer
	writeHeader(&b, "From", msg.From)
	writeHeader(&b, "To", strings.Join(msg.To, ", "))
	if len(msg.Cc) > 0 {
		writeHeader(&b, "Cc", strings.Join(msg.Cc, ", "))
	}
	writeHeader(&b, "Subject", encodeHeader(msg.Subject))
	writeHeader(&b, "Date", time.Now().Format(time.RFC1123Z))
	writeHeader(&b, "MIME-Version", "1.0")

	if len(msg.Attachments) == 0 {
		writeHeader(&b, "Content-Type", `multipart/alternative; boundary="`+outer+`"`)
		b.WriteString(crlf)
		b.Write(alternative(msg, outer))
		return b.Bytes(), nil
	}

	writeHeader(&b, "Content-Type", `multipart/mixed; boundary="`+outer+`"`)
	b.WriteString(crlf)
	b.WriteString("--" + outer + crlf)
	writeHeader(&b, "Content-Type", `multipart/alternative; boundary="`+inner+`"`)
	b.WriteString(crlf)
	b.Write(alternative(msg, inner))
	for _, att := range msg.Attachments {
		writeAttachment(&b, outer, att)
	}
	b.WriteString("--" + outer + "--" + crlf)
	return b.Bytes(), nil
}

// alternative renders the text/HTML pair under its own boundary, closing it.
func alternative(msg Message, boundary string) []byte {
	var b bytes.Buffer
	if msg.Text != "" || msg.HTML == "" {
		writePart(&b, boundary, "text/plain; charset=utf-8", "", []byte(msg.Text))
	}
	if msg.HTML != "" {
		writePart(&b, boundary, "text/html; charset=utf-8", "", []byte(msg.HTML))
	}
	b.WriteString("--" + boundary + "--" + crlf)
	return b.Bytes()
}

func writeAttachment(b *bytes.Buffer, boundary string, att Attachment) {
	contentType := att.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	filename := sanitizeFilename(att.Filename)
	b.WriteString("--" + boundary + crlf)
	writeHeader(b, "Content-Type", mime.FormatMediaType(contentType, map[string]string{"name": filename}))
	writeHeader(b, "Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	b.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	writeBase64(b, att.Data)
	b.WriteString(crlf)
}

func writePart(b *bytes.Buffer, boundary, contentType, disposition string, data []byte) {
	b.WriteString("--" + boundary + crlf)
	writeHeader(b, "Content-Type", contentType)
	if disposition != "" {
		writeHeader(b, "Content-Disposition", disposition)
	}
	b.WriteString("Content-Transfer-Encoding: base64" + crlf + crlf)
	writeBase64(b, data)
	b.WriteString(crlf)
}

func writeHeader(b *bytes.Buffer, key, value string) {
	b.WriteString(key + ": " + value + crlf)
}

// writeBase64 emits the payload in 76-column lines, the MIME maximum.
func writeBase64(b *bytes.Buffer, data []byte) {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 76 {
		b.WriteString(encoded[:76] + crlf)
		encoded = encoded[76:]
	}
	b.WriteString(encoded + crlf)
}

// sanitizeFilename keeps a filename header-safe: no CRLF (injection) and no
// path separators (providers reject them).
func sanitizeFilename(name string) string {
	name = strings.NewReplacer("\r", "", "\n", "", "/", "_", `\`, "_").Replace(name)
	if name == "" {
		return "attachment"
	}
	return name
}

// encodeHeader strips CRLF (header injection) and RFC 2047-encodes the value
// only when it carries non-ASCII characters.
func encodeHeader(value string) string {
	value = strings.NewReplacer("\r", " ", "\n", " ").Replace(value)
	if isASCII(value) {
		return value
	}
	return mime.QEncoding.Encode("utf-8", value)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return false
		}
	}
	return true
}

func randomBoundary() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("email: boundary generation failed: %w", err)
	}
	return "bp-" + hex.EncodeToString(buf[:]), nil
}
