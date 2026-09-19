package logger

import "regexp"

// redactedPlaceholder replaces every sensitive value that would otherwise be
// written in clear.
const redactedPlaceholder = "REDACTED"

// sensitiveKeyNames lists the parameter and field names that carry credentials.
// The pattern is anchored on a preceding non-alphanumeric character rather than
// a word boundary so a suffixed name such as `storage_s3_secret_access_key`
// still matches.
const sensitiveKeyNames = `secret_access_key|client_secret|refresh_token|access_token|api_key|apikey|authorization|signature|password|passwd|secret|token|jwt`

var (
	keyedValuePattern  = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])("?)(` + sensitiveKeyNames + `)("?\s*[:=]\s*"?)([^"',&\s}]+)`)
	bearerPattern      = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9\-._~+/]+=*`)
	dsnPasswordPattern = regexp.MustCompile(`(://[^:/@\s]+:)([^@\s]+)(@)`)
)

// Redact removes credentials from a log line before it is emitted or stored:
// query strings and JSON fields named in sensitiveKeyNames, Authorization
// bearer tokens, and the password embedded in a connection URL. It is applied
// by Logger.write, so every log path inherits it.
func Redact(s string) string {
	if s == "" {
		return s
	}
	// Bearer runs first: otherwise the keyed pattern would consume the
	// "Authorization: Bearer" prefix and leave the raw token behind.
	s = bearerPattern.ReplaceAllString(s, `${1}`+redactedPlaceholder)
	s = keyedValuePattern.ReplaceAllString(s, `${1}${2}${3}${4}`+redactedPlaceholder)
	s = dsnPasswordPattern.ReplaceAllString(s, `${1}`+redactedPlaceholder+`${3}`)
	return s
}
