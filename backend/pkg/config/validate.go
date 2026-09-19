package config

import (
	"fmt"
	"strings"
)

// minJWTSecretLen is the shortest signing key accepted in production. HS256
// needs at least 256 bits of entropy; 32 characters of a generated secret is
// the template's own floor (scripts/setup-vps.sh uses `openssl rand -base64 32`).
const minJWTSecretLen = 32

// insecureJWTSecrets are the placeholder values that ship in templates and dev
// compose files. Any of them in production means the signing key is public.
var insecureJWTSecrets = []string{
	"change-me-in-production",
	"dev-secret-change-in-production",
	"change-me",
	"changeme",
	"secret",
	"supersecret",
	"jwt-secret",
	"your-secret-key",
	"test-secret-key",
}

// Validate reports configuration that must never serve production traffic.
// Outside ENV=production it is a no-op, so development and CI boot on the
// template defaults. The returned error names every problem, so one boot tells
// an operator everything to fix.
func (c *Config) Validate() error {
	if c.Env != "production" {
		return nil
	}

	var problems []string

	secret := strings.TrimSpace(c.JWTSecret)
	switch {
	case secret == "":
		problems = append(problems, "JWT_SECRET is empty")
	case isInsecureJWTSecret(secret):
		problems = append(problems, fmt.Sprintf("JWT_SECRET is a template default (%q)", secret))
	case len(secret) < minJWTSecretLen:
		problems = append(problems, fmt.Sprintf("JWT_SECRET must be at least %d characters (got %d)", minJWTSecretLen, len(secret)))
	}

	if isTemplateDatabaseURL(c.DBURL) {
		problems = append(problems, "DATABASE_URL still uses the template credentials (blueprint:blueprint)")
	}
	if isTemplateDatabaseURL(c.DBMURL) {
		problems = append(problems, "DATABASE_MIGRATION_URL still uses the template credentials (blueprint:blueprint)")
	}
	if !strings.HasPrefix(strings.ToLower(c.FrontendURL), "https://") {
		problems = append(problems, "FRONTEND_URL must be https:// in production (secure cookies and CORS origin)")
	}

	// A deployment that takes Stripe payments must be able to authenticate the
	// webhook that reports them: without the signing secret the public route
	// validates against an empty HMAC key, which anyone can compute.
	if stripeConfigured(c) && strings.TrimSpace(c.StripeWebhookSecret) == "" {
		problems = append(problems, "STRIPE_WEBHOOK_SECRET is empty while Stripe is configured (the webhook would accept forged events)")
	}

	problems = append(problems, c.bypassProblems()...)

	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("refusing to boot in production: %s", strings.Join(problems, "; "))
}

// stripeConfigured reports whether the deployment holds any Stripe credential:
// either key means Stripe is intended to be used, so the webhook secret must be
// present too. An empty StripeKey and StripePublishableKey leaves Stripe off.
func stripeConfigured(c *Config) bool {
	return strings.TrimSpace(c.StripeKey) != "" || strings.TrimSpace(c.StripePublishableKey) != ""
}

func isInsecureJWTSecret(secret string) bool {
	for _, insecure := range insecureJWTSecrets {
		if strings.EqualFold(secret, insecure) {
			return true
		}
	}
	return false
}

// isTemplateDatabaseURL matches the DSN the repository ships with; it is the
// one credential pair that is published in docker-compose.yml and the docs.
func isTemplateDatabaseURL(url string) bool {
	return strings.Contains(url, "blueprint:blueprint@")
}
