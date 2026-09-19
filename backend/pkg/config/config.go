package config

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// EnvProduction is the guard-railed environment: the dev bypass never
// activates here and Validate refuses to boot on the template defaults.
const EnvProduction = "production"

// Dev-bypass switches. They are local-development conveniences that skip the
// external integrations (auth, credits, payments); production ignores them
// whatever the value.
const (
	EnvDevBypassAuth    = "DEV_BYPASS_AUTH"
	EnvDevBypassCredits = "DEV_BYPASS_CREDITS"
	EnvDevBypassPayment = "DEV_BYPASS_PAYMENT"
)

// defaultDatabaseURL is the DSN the repository ships with. It is both the
// fallback and the value Validate rejects in production.
const defaultDatabaseURL = "postgres://blueprint:blueprint@localhost:5432/blueprint?sslmode=disable"

type Config struct {
	Port     string
	Env      string
	DBURL    string
	DBMURL   string // migration URL (may differ from pool DSN)
	RedisURL string

	JWTSecret     string
	JWTExpiry     time.Duration
	RefreshExpiry time.Duration

	StripeKey            string
	StripeWebhookSecret  string
	StripePublishableKey string

	StorageType string // local, s3 (legacy — kept for backwards compat)
	AWSBucket   string
	AWSRegion   string
	UploadDir   string

	// Pluggable storage backend (preferred over StorageType).
	// StorageBackend: "local" | "s3"
	StorageBackend           string
	StorageLocalPath         string
	StorageURLPrefix         string // URL prefix for local-storage public URLs (default "/static")
	StorageSigningKey        string // HMAC key for local presigned PUT URLs (default: JWT_SECRET)
	StorageS3Bucket          string
	StorageS3Region          string
	StorageS3AccessKeyID     string
	StorageS3SecretAccessKey string
	StorageS3Endpoint        string // optional: R2/MinIO endpoint override
	StorageS3UsePathStyle    bool   // true for MinIO
	ClamAVAddr               string // CLAMAV_ADDR; empty disables upload malware scanning (NoOp)

	OpenAIKey string

	TelegramToken  string
	TelegramChatID string

	FrontendURL string
	SMTPHost    string
	SMTPPort    string

	// Transactional e-mail (kit github.com/afa/blueprint/kit/email).
	// EmailProvider: "noop" | "smtp" | "resend"; "noop" discards messages in dev.
	EmailProvider string
	EmailFrom     string
	ResendAPIKey  string

	// Observability
	SentryDSN         string
	SentryEnvironment string
	// AlertWebhookToken is the shared secret Alertmanager presents to
	// POST /internal/alerts. Empty closes the endpoint: it fails closed rather
	// than accepting unauthenticated alerts.
	AlertWebhookToken string

	PgwebURL          string
	RedisCommanderURL string
	MinioURL          string
	GrafanaURL        string
	PrometheusURL     string

	// Rate limiting
	RateLimitAPI      int // requests per minute for general API (default 60)
	RateLimitAuth     int // requests per minute for auth endpoints (default 10)
	RateLimitRegister int // requests per hour for register (default 5)
	RateLimitForgot   int // requests per hour for forgot password (default 3)

	// Email verification
	EmailVerificationRequired bool // require email verification on register (default false)

	// Security
	MaxRequestBodyMB int // max request body in MB (default 10)
	BcryptCost       int // bcrypt cost for password hashing (default 12)

	// pprof — profiling endpoints (net/http/pprof)
	PprofEnabled bool   // enable a separate pprof HTTP server (default false)
	PprofBind    string // bind address (default "127.0.0.1"; use "0.0.0.0" in containers)
	PprofPort    string // pprof port (default "6060")

	// DevBypass holds the local-development switches. Read them through
	// BypassAuth/BypassCredits/BypassPayment, never directly: those gate the
	// switch on the environment so a flag that leaks into a production env
	// file still cannot open the door.
	DevBypass DevBypass
}

// DevBypass carries one switch per external integration the template can talk
// to (auth, credits, payments).
type DevBypass struct {
	Auth    bool
	Credits bool
	Payment bool
}

// Any reports whether the panel was asked to bypass anything. It says nothing
// about whether the bypass is in effect — the environment decides that, see
// BypassAuth.
func (b DevBypass) Any() bool { return b.Auth || b.Credits || b.Payment }

// BypassAuth reports whether external auth is skipped. Always false in
// production.
func (c *Config) BypassAuth() bool { return c.bypass(c.DevBypass.Auth) }

// BypassCredits reports whether credit checks are skipped. Always false in
// production.
func (c *Config) BypassCredits() bool { return c.bypass(c.DevBypass.Credits) }

// BypassPayment reports whether payment capture is skipped. Always false in
// production.
func (c *Config) BypassPayment() bool { return c.bypass(c.DevBypass.Payment) }

// bypass is the single guard: the environment, not the flag, decides. A
// production boot that asks for a bypass is refused by Validate before it
// reaches this point, and a runtime edit is refused by Store.Apply.
func (c *Config) bypass(want bool) bool { return want && c.Env != EnvProduction }

// bypassProblems names every dev-bypass switch that must be off in production.
// Validate folds it into the same refusal it already raises for the template
// secrets, so one boot message covers the whole insecure configuration.
func (c *Config) bypassProblems() []string {
	var set []string
	if c.DevBypass.Auth {
		set = append(set, EnvDevBypassAuth)
	}
	if c.DevBypass.Credits {
		set = append(set, EnvDevBypassCredits)
	}
	if c.DevBypass.Payment {
		set = append(set, EnvDevBypassPayment)
	}
	if len(set) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s must be off in production (the dev bypass never activates there)", strings.Join(set, ", "))}
}

func Load() *Config {
	return &Config{
		Port:     envString("PORT", "8080"),
		Env:      envString("ENV", "development"),
		DBURL:    envString("DATABASE_URL", defaultDatabaseURL),
		DBMURL:   envString("DATABASE_MIGRATION_URL", defaultDatabaseURL, "DATABASE_URL"),
		RedisURL: envString("REDIS_URL", "redis://localhost:6379"),

		JWTSecret:     envString("JWT_SECRET", "change-me-in-production"),
		JWTExpiry:     envDuration("JWT_EXPIRY", 15*time.Minute),
		RefreshExpiry: envDuration("REFRESH_EXPIRY", 7*24*time.Hour),

		StripeKey:            envString("STRIPE_KEY", ""),
		StripeWebhookSecret:  envString("STRIPE_WEBHOOK_SECRET", ""),
		StripePublishableKey: envString("STRIPE_PUBLISHABLE_KEY", ""),

		StorageType: envString("STORAGE_TYPE", "local"),
		AWSBucket:   envString("AWS_BUCKET", ""),
		AWSRegion:   envString("AWS_REGION", "us-east-1"),
		UploadDir:   envString("UPLOAD_DIR", "./uploads"),

		StorageBackend:   envString("STORAGE_BACKEND", "local", "STORAGE_TYPE"),
		StorageLocalPath: envString("STORAGE_LOCAL_PATH", ""),
		StorageURLPrefix: envString("STORAGE_URL_PREFIX", "/static"),
		// STORAGE_SIGNING_KEY falls back to JWT_SECRET so an install that never
		// set it keeps the URLs it already signed.
		StorageSigningKey:        envString("STORAGE_SIGNING_KEY", "change-me-in-production", "JWT_SECRET"),
		StorageS3Bucket:          envString("STORAGE_S3_BUCKET", "", "AWS_BUCKET"),
		StorageS3Region:          envString("STORAGE_S3_REGION", "us-east-1", "AWS_REGION"),
		StorageS3AccessKeyID:     envString("STORAGE_S3_ACCESS_KEY_ID", "", "AWS_ACCESS_KEY_ID"),
		StorageS3SecretAccessKey: envString("STORAGE_S3_SECRET_ACCESS_KEY", "", "AWS_SECRET_ACCESS_KEY"),
		StorageS3Endpoint:        envString("STORAGE_S3_ENDPOINT", ""),
		StorageS3UsePathStyle:    envBool("STORAGE_S3_USE_PATH_STYLE"),
		ClamAVAddr:               envString("CLAMAV_ADDR", ""),

		OpenAIKey: envString("OPENAI_KEY", ""),

		TelegramToken:  envString("TELEGRAM_BOT_TOKEN", ""),
		TelegramChatID: envString("TELEGRAM_CHAT_ID", ""),

		FrontendURL: envString("FRONTEND_URL", "http://localhost:5173"),
		SMTPHost:    envString("SMTP_HOST", "localhost"),
		SMTPPort:    envString("SMTP_PORT", "587"),

		EmailProvider: envString("EMAIL_PROVIDER", "noop"),
		EmailFrom:     envString("EMAIL_FROM", ""),
		ResendAPIKey:  envString("RESEND_API_KEY", ""),

		SentryDSN:         envString("SENTRY_DSN", ""),
		SentryEnvironment: envString("SENTRY_ENVIRONMENT", "development", "ENV"),
		AlertWebhookToken: envString("ALERT_WEBHOOK_TOKEN", ""),

		PgwebURL:          envString("PGWEB_URL", ""),
		RedisCommanderURL: envString("REDIS_COMMANDER_URL", ""),
		MinioURL:          envString("MINIO_URL", ""),
		GrafanaURL:        envString("GRAFANA_URL", ""),
		PrometheusURL:     envString("PROMETHEUS_URL", ""),

		RateLimitAPI:              envInt("RATE_LIMIT_API", 60, 1, 0),
		RateLimitAuth:             envInt("RATE_LIMIT_AUTH", 10, 1, 0),
		RateLimitRegister:         envInt("RATE_LIMIT_REGISTER", 5, 1, 0),
		RateLimitForgot:           envInt("RATE_LIMIT_FORGOT", 3, 1, 0),
		EmailVerificationRequired: envBool("EMAIL_VERIFICATION_REQUIRED"),
		MaxRequestBodyMB:          envInt("MAX_REQUEST_BODY_MB", 10, 1, 0),
		BcryptCost:                envInt("BCRYPT_COST", 12, bcrypt.MinCost, bcrypt.MaxCost),

		PprofEnabled: envBool("PPROF_ENABLED"),
		PprofBind:    envString("PPROF_BIND", "127.0.0.1"),
		PprofPort:    envString("PPROF_PORT", "6060"),

		DevBypass: DevBypass{
			Auth:    envBool(EnvDevBypassAuth),
			Credits: envBool(EnvDevBypassCredits),
			Payment: envBool(EnvDevBypassPayment),
		},
	}
}

// envRaw returns the first non-empty value among key and its legacy aliases,
// or "" when none is set. Aliases are the backwards-compatible names an older
// install may still export (STORAGE_TYPE for STORAGE_BACKEND, AWS_BUCKET for
// STORAGE_S3_BUCKET, ...).
func envRaw(key string, aliases ...string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	for _, alias := range aliases {
		if value := os.Getenv(alias); value != "" {
			return value
		}
	}
	return ""
}

// envString reads a string variable, falling back to def when neither it nor
// any alias is set.
func envString(key, def string, aliases ...string) string {
	if value := envRaw(key, aliases...); value != "" {
		return value
	}
	return def
}

// envInt reads an integer variable. A value outside [min, max] is clamped into
// range; a zero bound means "not bounded on that side". Missing or unparseable
// input keeps the default. No int variable in the template has a legacy alias;
// when one appears, take it through envString and parse here.
func envInt(key string, def, min, max int) int {
	raw := envRaw(key)
	if raw == "" {
		return def
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return clampInt(value, min, max)
}

// envBool parses common truthy/falsy strings (1, t, true, yes, on,
// case-insensitive) via strconv.ParseBool. Missing or unparseable input is
// false, the declared default of every switch in the template.
func envBool(key string) bool {
	raw := envRaw(key)
	if raw == "" {
		return false
	}
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return value
}

// envDuration reads a duration expressed in minutes, the unit every expiry in
// this template uses. Missing or unparseable input keeps the default.
func envDuration(key string, def time.Duration, aliases ...string) time.Duration {
	raw := envRaw(key, aliases...)
	if raw == "" {
		return def
	}
	minutes, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return time.Duration(minutes) * time.Minute
}

// clampInt pins value into [min, max]. A zero bound means the value is not
// bounded on that side.
func clampInt(value, min, max int) int {
	if min != 0 && value < min {
		return min
	}
	if max != 0 && value > max {
		return max
	}
	return value
}

// Store holds the live configuration behind an atomic pointer. A swap
// publishes a whole new immutable snapshot, so a reader that already took a
// pointer keeps a consistent view for the whole request while the next request
// sees the new value: a panel edit applies without a restart and without a
// torn read.
//
// There is deliberately no package-level instance. The composition root builds
// one Store and hands it to the panel and to the consumers that must observe
// runtime edits, which keeps the dependency explicit and the package free of
// mutable global state.
type Store struct {
	current atomic.Pointer[Config]
}

// NewStore publishes the initial snapshot. A nil config becomes an empty one so
// a Store is always readable.
func NewStore(cfg *Config) *Store {
	store := &Store{}
	store.Swap(cfg)
	return store
}

// Snapshot returns the live configuration. Treat the result as read-only:
// mutations go through Swap or Apply, which publish a new snapshot.
func (s *Store) Snapshot() *Config {
	if cfg := s.current.Load(); cfg != nil {
		return cfg
	}
	return &Config{}
}

// Swap publishes next and returns it. A nil config becomes an empty one.
func (s *Store) Swap(next *Config) *Config {
	if next == nil {
		next = &Config{}
	}
	s.current.Store(next)
	return next
}

// Apply publishes a copy of the live snapshot with the runtime-overridable key
// set to value. It fails — leaving the previous snapshot live — when key is not
// runtime-overridable, or when the environment forbids the value (a dev bypass
// in production). The swap is a compare-and-swap retried against the snapshot
// it was built from, so two concurrent edits cannot lose each other's change.
func (s *Store) Apply(key, value string) (*Config, error) {
	field, ok := runtimeFieldFor(key)
	if !ok {
		return nil, fmt.Errorf("%s is not runtime-overridable: restart required", key)
	}
	for {
		current := s.Snapshot()
		next := *current
		if err := field.set(&next, value); err != nil {
			return nil, err
		}
		if s.current.CompareAndSwap(current, &next) {
			return &next, nil
		}
	}
}

// RuntimeOverridable reports whether key can be changed at runtime through the
// config panel without a restart.
func RuntimeOverridable(key string) bool {
	_, ok := runtimeFieldFor(key)
	return ok
}

// OverridableValue returns the live value of a runtime-overridable key read out
// of cfg, and whether the key is runtime-overridable at all. Keys that are not
// overridable have to be read from the process environment: their value is
// fixed at boot.
func OverridableValue(cfg *Config, key string) (value string, ok bool) {
	field, ok := runtimeFieldFor(key)
	if !ok {
		return "", false
	}
	return field.get(cfg), true
}

// runtimeField is one runtime-overridable env var: how to read it out of a
// config snapshot and how to write it into a copy. The table is the single
// source of truth shared by the panel's status endpoint and its import
// endpoint, so the two cannot drift apart.
type runtimeField struct {
	key string
	get func(*Config) string
	set func(*Config, string) error
}

// runtimeFields are the credentials and providers the panel may replace in a
// running process, plus the dev-bypass switches (which carry their own
// production guard).
var runtimeFields = []runtimeField{
	{
		key: "OPENAI_KEY",
		get: func(c *Config) string { return c.OpenAIKey },
		set: func(c *Config, value string) error { c.OpenAIKey = value; return nil },
	},
	{
		key: "STRIPE_KEY",
		get: func(c *Config) string { return c.StripeKey },
		set: func(c *Config, value string) error { c.StripeKey = value; return nil },
	},
	{
		key: "STRIPE_PUBLISHABLE_KEY",
		get: func(c *Config) string { return c.StripePublishableKey },
		set: func(c *Config, value string) error { c.StripePublishableKey = value; return nil },
	},
	{
		key: "STRIPE_WEBHOOK_SECRET",
		get: func(c *Config) string { return c.StripeWebhookSecret },
		set: func(c *Config, value string) error { c.StripeWebhookSecret = value; return nil },
	},
	{
		key: "RESEND_API_KEY",
		get: func(c *Config) string { return c.ResendAPIKey },
		set: func(c *Config, value string) error { c.ResendAPIKey = value; return nil },
	},
	{
		key: "EMAIL_PROVIDER",
		get: func(c *Config) string { return c.EmailProvider },
		set: func(c *Config, value string) error {
			return setEnum("EMAIL_PROVIDER", value, emailProviders, &c.EmailProvider)
		},
	},
	{
		key: "STORAGE_BACKEND",
		get: func(c *Config) string { return c.StorageBackend },
		set: func(c *Config, value string) error {
			return setEnum("STORAGE_BACKEND", value, storageBackends, &c.StorageBackend)
		},
	},
	{
		key: EnvDevBypassAuth,
		get: func(c *Config) string { return strconv.FormatBool(c.DevBypass.Auth) },
		set: func(c *Config, value string) error {
			return setDevBypass(c, EnvDevBypassAuth, value, &c.DevBypass.Auth)
		},
	},
	{
		key: EnvDevBypassCredits,
		get: func(c *Config) string { return strconv.FormatBool(c.DevBypass.Credits) },
		set: func(c *Config, value string) error {
			return setDevBypass(c, EnvDevBypassCredits, value, &c.DevBypass.Credits)
		},
	},
	{
		key: EnvDevBypassPayment,
		get: func(c *Config) string { return strconv.FormatBool(c.DevBypass.Payment) },
		set: func(c *Config, value string) error {
			return setDevBypass(c, EnvDevBypassPayment, value, &c.DevBypass.Payment)
		},
	},
}

// emailProviders and storageBackends are the accepted values of the two
// provider keys. An unknown provider is refused rather than silently kept, so a
// typo in the panel cannot leave the app pointing at the wrong backend.
var (
	emailProviders  = []string{"noop", "smtp", "resend"}
	storageBackends = []string{"local", "s3"}
)

func runtimeFieldFor(key string) (runtimeField, bool) {
	for _, field := range runtimeFields {
		if field.key == key {
			return field, true
		}
	}
	return runtimeField{}, false
}

// setEnum writes a provider name, refusing anything outside allowed.
func setEnum(key, raw string, allowed []string, dst *string) error {
	value := strings.TrimSpace(raw)
	if !slices.Contains(allowed, value) {
		return fmt.Errorf("%s must be one of %s, got %q", key, strings.Join(allowed, ", "), raw)
	}
	*dst = value
	return nil
}

// setDevBypass writes a bypass switch, refusing to enable it in production
// whatever the panel asks. The refusal is the guard: disabling a bypass stays
// possible everywhere.
func setDevBypass(c *Config, key, raw string, dst *bool) error {
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%s expects a boolean, got %q", key, raw)
	}
	if value && c.Env == EnvProduction {
		return fmt.Errorf("%s refused: the dev bypass never activates in production", key)
	}
	*dst = value
	return nil
}
