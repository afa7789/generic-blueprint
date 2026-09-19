// Package email is the Blueprint transactional-mail kit: one Mailer interface
// with pluggable providers (SMTP, Resend) and a deterministic MIME builder, so
// a message can be composed and asserted without an SMTP server.
//
// It is a standalone Go module (github.com/afa/blueprint/kit/email) released
// under the tag email/vX.Y.Z. Providers are configured through an explicit
// struct passed to the constructor — there is no package-level state, so two
// mailers can coexist in one process. It never imports backend/internal/**;
// the boundary is enforced by backend/kit/check-boundary.sh, not by review.
package email
