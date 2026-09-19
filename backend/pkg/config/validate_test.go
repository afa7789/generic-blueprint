package config

import (
	"strings"
	"testing"
)

func productionConfig() *Config {
	return &Config{
		Env:         "production",
		JWTSecret:   strings.Repeat("a", 44),
		DBURL:       "postgres://app:s3cret@db.internal:5432/blueprint?sslmode=require",
		DBMURL:      "postgres://app:s3cret@db.internal:5432/blueprint?sslmode=require",
		FrontendURL: "https://app.example.com",
	}
}

func TestValidate_ProductionRejectsTemplateDefaults(t *testing.T) {
	cfg := productionConfig()
	cfg.JWTSecret = "change-me-in-production"
	cfg.DBURL = "postgres://blueprint:blueprint@localhost:5432/blueprint?sslmode=disable"
	cfg.FrontendURL = "http://localhost:5173"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("production with template defaults must be refused")
	}
	for _, want := range []string{"JWT_SECRET", "DATABASE_URL", "FRONTEND_URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
}

func TestValidate_ProductionRejectsShortSecret(t *testing.T) {
	cfg := productionConfig()
	cfg.JWTSecret = "short-secret"
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "at least 32") {
		t.Fatalf("short secret must be refused, got %v", err)
	}
}

func TestValidate_ProductionAcceptsHardenedConfig(t *testing.T) {
	if err := productionConfig().Validate(); err != nil {
		t.Fatalf("hardened production config refused: %v", err)
	}
}

// Stripe payments without a webhook signing secret would leave the public
// webhook validating against an empty HMAC key; the boot must refuse instead.
func TestValidate_ProductionRefusesStripeWithoutWebhookSecret(t *testing.T) {
	cfg := productionConfig()
	cfg.StripeKey = "sk_live_x"
	cfg.StripePublishableKey = "pk_live_x"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("production with Stripe but no webhook secret must be refused")
	}
	if !strings.Contains(err.Error(), "STRIPE_WEBHOOK_SECRET") {
		t.Fatalf("refusal %q does not name STRIPE_WEBHOOK_SECRET", err)
	}
}

// The secret satisfies the gate: configured Stripe with it boots.
func TestValidate_ProductionAcceptsStripeWithWebhookSecret(t *testing.T) {
	cfg := productionConfig()
	cfg.StripeKey = "sk_live_x"
	cfg.StripePublishableKey = "pk_live_x"
	cfg.StripeWebhookSecret = "whsec_x"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Stripe with a webhook secret must boot: %v", err)
	}
}

func TestValidate_DevelopmentIgnoresDefaults(t *testing.T) {
	cfg := &Config{
		Env:         "development",
		JWTSecret:   "change-me-in-production",
		DBURL:       "postgres://blueprint:blueprint@localhost:5432/blueprint?sslmode=disable",
		FrontendURL: "http://localhost:5173",
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("development boot must not be gated: %v", err)
	}
}

func TestValidate_EmptyEnvironmentIsDevelopment(t *testing.T) {
	cfg := &Config{}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero-value config must not be gated: %v", err)
	}
}
