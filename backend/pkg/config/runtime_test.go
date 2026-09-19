package config

import (
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// clearEnv empties the variables a test asserts on, so a value exported by the
// developer's shell cannot make the declared default look wrong.
func clearEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		t.Setenv(key, "")
	}
}

func TestLoad_UsesDeclaredDefaultsWhenUnset(t *testing.T) {
	clearEnv(t,
		"PORT", "ENV", "JWT_EXPIRY", "DATABASE_MIGRATION_URL",
		"RATE_LIMIT_API", "MAX_REQUEST_BODY_MB", "BCRYPT_COST",
		"EMAIL_PROVIDER", "STORAGE_BACKEND", "STORAGE_TYPE",
		EnvDevBypassAuth, EnvDevBypassCredits, EnvDevBypassPayment,
	)

	cfg := Load()

	if cfg.Port != "8080" {
		t.Errorf("PORT default = %q, want 8080", cfg.Port)
	}
	if cfg.Env != "development" {
		t.Errorf("ENV default = %q, want development", cfg.Env)
	}
	if cfg.DBMURL != defaultDatabaseURL {
		t.Errorf("DATABASE_MIGRATION_URL default = %q, want the pool DSN", cfg.DBMURL)
	}
	if cfg.JWTExpiry != 15*time.Minute {
		t.Errorf("JWT_EXPIRY default = %v, want 15m", cfg.JWTExpiry)
	}
	if cfg.RateLimitAPI != 60 {
		t.Errorf("RATE_LIMIT_API default = %d, want 60", cfg.RateLimitAPI)
	}
	if cfg.MaxRequestBodyMB != 10 {
		t.Errorf("MAX_REQUEST_BODY_MB default = %d, want 10", cfg.MaxRequestBodyMB)
	}
	if cfg.BcryptCost != 12 {
		t.Errorf("BCRYPT_COST default = %d, want 12", cfg.BcryptCost)
	}
	if cfg.EmailProvider != "noop" {
		t.Errorf("EMAIL_PROVIDER default = %q, want noop", cfg.EmailProvider)
	}
	if cfg.StorageBackend != "local" {
		t.Errorf("STORAGE_BACKEND default = %q, want local", cfg.StorageBackend)
	}
	if cfg.DevBypass.Any() {
		t.Errorf("dev bypass must default to off, got %+v", cfg.DevBypass)
	}
}

func TestLoad_ClampsOutOfRangeValues(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		raw   string
		read  func(*Config) int
		want  int
		notIn int
	}{
		{"bcrypt above max", "BCRYPT_COST", "99", func(c *Config) int { return c.BcryptCost }, bcrypt.MaxCost, 0},
		{"bcrypt below min", "BCRYPT_COST", "1", func(c *Config) int { return c.BcryptCost }, bcrypt.MinCost, 0},
		{"body size zero clamps up", "MAX_REQUEST_BODY_MB", "0", func(c *Config) int { return c.MaxRequestBodyMB }, 1, 0},
		{"rate limit negative clamps up", "RATE_LIMIT_API", "-5", func(c *Config) int { return c.RateLimitAPI }, 1, -5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.raw)
			got := tc.read(Load())
			if got != tc.want {
				t.Fatalf("%s=%s clamped to %d, want %d", tc.key, tc.raw, got, tc.want)
			}
			if tc.notIn != 0 && got == tc.notIn {
				t.Fatalf("%s=%s was not clamped: kept %d", tc.key, tc.raw, got)
			}
		})
	}

	// An in-range value is kept as written, and an unparseable one keeps the
	// declared default rather than becoming zero.
	t.Setenv("BCRYPT_COST", "14")
	if got := Load().BcryptCost; got != 14 {
		t.Fatalf("in-range BCRYPT_COST = %d, want 14", got)
	}
	t.Setenv("BCRYPT_COST", "not-a-number")
	if got := Load().BcryptCost; got != 12 {
		t.Fatalf("unparseable BCRYPT_COST = %d, want the default 12", got)
	}
}

func TestLoad_HonoursLegacyAliases(t *testing.T) {
	clearEnv(t, "STORAGE_BACKEND", "STORAGE_S3_BUCKET", "STORAGE_SIGNING_KEY", "STORAGE_S3_REGION")
	t.Setenv("STORAGE_TYPE", "s3")
	t.Setenv("AWS_BUCKET", "legacy-bucket")
	t.Setenv("AWS_REGION", "sa-east-1")
	t.Setenv("JWT_SECRET", "legacy-signing-secret")

	cfg := Load()

	if cfg.StorageBackend != "s3" {
		t.Errorf("STORAGE_TYPE alias not honoured: StorageBackend = %q", cfg.StorageBackend)
	}
	if cfg.StorageS3Bucket != "legacy-bucket" {
		t.Errorf("AWS_BUCKET alias not honoured: StorageS3Bucket = %q", cfg.StorageS3Bucket)
	}
	if cfg.StorageS3Region != "sa-east-1" {
		t.Errorf("AWS_REGION alias not honoured: StorageS3Region = %q", cfg.StorageS3Region)
	}
	if cfg.StorageSigningKey != "legacy-signing-secret" {
		t.Errorf("JWT_SECRET fallback not honoured: StorageSigningKey = %q", cfg.StorageSigningKey)
	}
}

func TestLoad_CanonicalKeyWinsOverAlias(t *testing.T) {
	t.Setenv("STORAGE_BACKEND", "local")
	t.Setenv("STORAGE_TYPE", "s3")

	if got := Load().StorageBackend; got != "local" {
		t.Fatalf("STORAGE_BACKEND must win over its alias, got %q", got)
	}
}

func TestBypass_WorksInDevelopmentAndIsInertInProduction(t *testing.T) {
	switches := DevBypass{Auth: true, Credits: true, Payment: true}

	dev := &Config{Env: "development", DevBypass: switches}
	if !dev.BypassAuth() || !dev.BypassCredits() || !dev.BypassPayment() {
		t.Fatal("every bypass switch must be active in development")
	}

	prod := &Config{Env: EnvProduction, DevBypass: switches}
	if prod.BypassAuth() || prod.BypassCredits() || prod.BypassPayment() {
		t.Fatal("no bypass switch may activate in production")
	}
	if !prod.DevBypass.Any() {
		t.Fatal("Any reports the request, the environment decides activation")
	}
}

func TestValidate_RefusesDevBypassInProduction(t *testing.T) {
	cfg := productionConfig()
	cfg.DevBypass.Payment = true

	err := cfg.Validate()

	if err == nil {
		t.Fatal("production boot with a dev bypass must be refused")
	}
	if !strings.Contains(err.Error(), EnvDevBypassPayment) {
		t.Fatalf("refusal %q does not name %s", err, EnvDevBypassPayment)
	}
}

func TestValidate_DevelopmentAcceptsDevBypass(t *testing.T) {
	cfg := &Config{Env: "development", DevBypass: DevBypass{Auth: true, Credits: true, Payment: true}}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("development boot must accept the bypass: %v", err)
	}
}

func TestStoreApply_PublishesANewSnapshotWithoutTouchingTheOld(t *testing.T) {
	boot := &Config{Env: "development", OpenAIKey: "sk-old"}
	store := NewStore(boot)
	inFlight := store.Snapshot()

	got, err := store.Apply("OPENAI_KEY", "sk-new")
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got.OpenAIKey != "sk-new" {
		t.Fatalf("published snapshot has %q, want sk-new", got.OpenAIKey)
	}
	if store.Snapshot().OpenAIKey != "sk-new" {
		t.Fatal("the live snapshot did not change")
	}
	if inFlight.OpenAIKey != "sk-old" {
		t.Fatal("the snapshot an in-flight request holds must stay read-only")
	}
	if boot.OpenAIKey != "sk-old" {
		t.Fatal("the boot config must not be mutated in place")
	}
}

func TestStoreApply_RefusesBootOnlyAndUnknownKeys(t *testing.T) {
	store := NewStore(&Config{Env: "development"})

	for _, key := range []string{"JWT_SECRET", "NOT_A_KEY"} {
		if RuntimeOverridable(key) {
			t.Fatalf("%s must not be reported as runtime-overridable", key)
		}
		if _, err := store.Apply(key, "value"); err == nil {
			t.Fatalf("%s must be refused: it is fixed at boot", key)
		}
	}
}

func TestStoreApply_RefusesDevBypassInProduction(t *testing.T) {
	store := NewStore(&Config{Env: EnvProduction})

	_, err := store.Apply(EnvDevBypassAuth, "true")
	if err == nil {
		t.Fatal("the panel must not be able to enable a dev bypass in production")
	}
	if !strings.Contains(err.Error(), "refused") {
		t.Fatalf("refusal %q does not read as a refusal", err)
	}
	if store.Snapshot().DevBypass.Auth {
		t.Fatal("a refused edit must leave the live snapshot untouched")
	}

	// Turning a bypass off is always allowed, production included.
	if _, err := store.Apply(EnvDevBypassAuth, "false"); err != nil {
		t.Fatalf("disabling a bypass must be accepted: %v", err)
	}
	if got := store.Snapshot().DevBypass.Auth; got {
		t.Fatalf("bypass still active after being disabled: %v", got)
	}
}

func TestStoreApply_EnablesDevBypassInDevelopment(t *testing.T) {
	store := NewStore(&Config{Env: "development"})

	if _, err := store.Apply(EnvDevBypassAuth, "true"); err != nil {
		t.Fatalf("Apply in development: %v", err)
	}
	live := store.Snapshot()
	if !live.DevBypass.Auth || !live.BypassAuth() {
		t.Fatalf("bypass not active in development: %+v", live.DevBypass)
	}
}

func TestStoreApply_RefusesUnknownProvider(t *testing.T) {
	store := NewStore(&Config{Env: "development"})

	if _, err := store.Apply("EMAIL_PROVIDER", "sendgrid"); err == nil {
		t.Fatal("an unknown provider must be refused, not silently stored")
	}
	if store.Snapshot().EmailProvider != "" {
		t.Fatal("a refused provider must leave the snapshot untouched")
	}
	if _, err := store.Apply("EMAIL_PROVIDER", "resend"); err != nil {
		t.Fatalf("known provider refused: %v", err)
	}
	if got := store.Snapshot().EmailProvider; got != "resend" {
		t.Fatalf("EmailProvider = %q, want resend", got)
	}
}

func TestOverridableValue_ReadsOnlyRuntimeKeys(t *testing.T) {
	cfg := &Config{OpenAIKey: "sk-live", EmailProvider: "smtp"}

	if got, ok := OverridableValue(cfg, "OPENAI_KEY"); !ok || got != "sk-live" {
		t.Fatalf("OPENAI_KEY = %q/%v, want sk-live/true", got, ok)
	}
	if _, ok := OverridableValue(cfg, "JWT_SECRET"); ok {
		t.Fatal("JWT_SECRET must not be reported as runtime-overridable")
	}
}

func TestStoreApply_ConcurrentEditsNeitherLoseChangesNorTearReads(t *testing.T) {
	store := NewStore(&Config{Env: "development"})

	const rounds = 200
	var wg sync.WaitGroup
	for i := 0; i < rounds; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			if _, err := store.Apply("OPENAI_KEY", "sk-a"); err != nil {
				t.Errorf("apply OPENAI_KEY: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := store.Apply("STRIPE_KEY", "sk-b"); err != nil {
				t.Errorf("apply STRIPE_KEY: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			// An in-flight request reading concurrently must never see a
			// half-written snapshot.
			live := store.Snapshot()
			_ = live.OpenAIKey
			_ = live.StripeKey
		}()
	}
	wg.Wait()

	live := store.Snapshot()
	if live.OpenAIKey != "sk-a" {
		t.Fatalf("concurrent edits lost OPENAI_KEY: %q", live.OpenAIKey)
	}
	if live.StripeKey != "sk-b" {
		t.Fatalf("concurrent edits lost STRIPE_KEY: %q", live.StripeKey)
	}
}
