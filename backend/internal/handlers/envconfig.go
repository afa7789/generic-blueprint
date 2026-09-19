package handlers

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/gofiber/fiber/v2"
)

type EnvConfigHandler struct {
	settings domain.SecuritySettingRepository
	flags    domain.FeatureFlagRepository
	store    *config.Store
}

// NewEnvConfigHandler publishes cfg into a live store. The store is the only
// place the panel writes: every reader of the same store sees a panel edit at
// the next snapshot, without a restart.
func NewEnvConfigHandler(settings domain.SecuritySettingRepository, flags domain.FeatureFlagRepository, cfg *config.Config) *EnvConfigHandler {
	return &EnvConfigHandler{settings: settings, flags: flags, store: config.NewStore(cfg)}
}

// ConfigStore exposes the live configuration source so the composition root can
// hand the same store to the consumers that must observe panel edits. It is the
// explicit replacement for a package-level global.
func (h *EnvConfigHandler) ConfigStore() *config.Store { return h.store }

type envEntry struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	IsSet       bool   `json:"is_set"`
	IsSecret    bool   `json:"is_secret"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
	// Runtime marks a variable the panel can change without a restart.
	Runtime bool `json:"runtime"`
}

// knownEnvVars returns all known ENV vars with metadata
func knownEnvVars() []envEntry {
	return []envEntry{
		// Core
		{Key: "PORT", Category: "core", Description: "API server port", Required: true},
		{Key: "ENV", Category: "core", Description: "Environment (development/production)"},
		{Key: "FRONTEND_URL", Category: "core", Description: "Frontend URL for CORS"},

		// Database
		{Key: "DATABASE_URL", Category: "database", Description: "PostgreSQL connection string", Required: true, IsSecret: true},
		{Key: "DATABASE_MIGRATION_URL", Category: "database", Description: "Migration DB URL (defaults to DATABASE_URL)", IsSecret: true},
		{Key: "REDIS_URL", Category: "database", Description: "Redis connection string", IsSecret: true},

		// Auth
		{Key: "JWT_SECRET", Category: "auth", Description: "Secret for signing JWT tokens", Required: true, IsSecret: true},
		{Key: "JWT_EXPIRY", Category: "auth", Description: "Access token expiry in minutes (default: 15)"},
		{Key: "REFRESH_EXPIRY", Category: "auth", Description: "Refresh token expiry in minutes (default: 10080)"},
		{Key: "EMAIL_VERIFICATION_REQUIRED", Category: "auth", Description: "Require email verification on register (true/false)"},

		// Payments
		{Key: "STRIPE_KEY", Category: "payments", Description: "Stripe secret key", IsSecret: true},
		{Key: "STRIPE_WEBHOOK_SECRET", Category: "payments", Description: "Stripe webhook signing secret", IsSecret: true},
		{Key: "STRIPE_PUBLISHABLE_KEY", Category: "payments", Description: "Stripe publishable key"},

		// Storage
		{Key: "STORAGE_BACKEND", Category: "storage", Description: "Storage backend (local/s3)"},
		{Key: "STORAGE_TYPE", Category: "storage", Description: "Storage backend, legacy alias of STORAGE_BACKEND (local/s3)"},
		{Key: "UPLOAD_DIR", Category: "storage", Description: "Local upload directory path"},
		{Key: "AWS_BUCKET", Category: "storage", Description: "S3 bucket name"},
		{Key: "AWS_REGION", Category: "storage", Description: "AWS region"},

		// AI
		{Key: "OPENAI_KEY", Category: "ai", Description: "OpenAI API key for blog generation", IsSecret: true},

		// Notifications
		{Key: "TELEGRAM_BOT_TOKEN", Category: "notifications", Description: "Telegram bot token for alerts", IsSecret: true},
		{Key: "TELEGRAM_CHAT_ID", Category: "notifications", Description: "Telegram chat ID for alerts"},
		{Key: "EMAIL_PROVIDER", Category: "notifications", Description: "Transactional e-mail provider (noop/smtp/resend)"},
		{Key: "RESEND_API_KEY", Category: "notifications", Description: "Resend API key", IsSecret: true},
		{Key: "SMTP_HOST", Category: "notifications", Description: "SMTP server host"},
		{Key: "SMTP_PORT", Category: "notifications", Description: "SMTP server port"},

		// Tools
		{Key: "PGWEB_URL", Category: "tools", Description: "pgweb URL"},
		{Key: "REDIS_COMMANDER_URL", Category: "tools", Description: "Redis Commander URL"},
		{Key: "MINIO_URL", Category: "tools", Description: "MinIO Console URL"},
		{Key: "GRAFANA_URL", Category: "tools", Description: "Grafana URL"},
		{Key: "PROMETHEUS_URL", Category: "tools", Description: "Prometheus URL"},

		// Rate Limiting
		{Key: "RATE_LIMIT_API", Category: "security", Description: "API rate limit per minute per IP (default: 60)"},
		{Key: "RATE_LIMIT_AUTH", Category: "security", Description: "Auth rate limit per minute per email (default: 10)"},
		{Key: "RATE_LIMIT_REGISTER", Category: "security", Description: "Register rate limit per hour per email (default: 5)"},
		{Key: "RATE_LIMIT_FORGOT", Category: "security", Description: "Forgot-password rate limit per hour (default: 3)"},
		{Key: "MAX_REQUEST_BODY_MB", Category: "security", Description: "Max request body size in MB (default: 10)"},

		// Dev bypass — local development only; refused in production.
		{Key: config.EnvDevBypassAuth, Category: "dev", Description: "Skip external auth integration (development only, refused in production)"},
		{Key: config.EnvDevBypassCredits, Category: "dev", Description: "Skip credit checks (development only, refused in production)"},
		{Key: config.EnvDevBypassPayment, Category: "dev", Description: "Skip payment capture (development only, refused in production)"},
	}
}

// GetEnvStatus godoc
// @Summary     List environment variable status (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/config/env [get]
func (h *EnvConfigHandler) GetEnvStatus(c *fiber.Ctx) error {
	live := h.store.Snapshot()
	vars := knownEnvVars()
	for i := range vars {
		// Runtime-overridable keys are read from the live snapshot, so a panel
		// edit shows up here immediately. Everything else is fixed at boot and
		// still comes from the process environment.
		val, runtime := config.OverridableValue(live, vars[i].Key)
		if !runtime {
			val = os.Getenv(vars[i].Key)
		}
		vars[i].Runtime = runtime
		vars[i].IsSet = val != ""
		if vars[i].IsSecret {
			if val != "" {
				vars[i].Value = "***"
			}
		} else {
			vars[i].Value = val
		}
	}
	return c.JSON(fiber.Map{"data": vars})
}

// ExportEnv godoc
// @Summary     Export configuration as .env file (admin)
// @Tags        Admin
// @Produce     text/plain
// @Security    BearerAuth
// @Router      /admin/config/export [get]
func (h *EnvConfigHandler) ExportEnv(c *fiber.Ctx) error {
	var lines []string

	lines = append(lines, "# Blueprint Configuration Export")
	lines = append(lines, "# Generated from admin panel — DB-backed settings")
	lines = append(lines, "")

	// Security settings
	settings, err := h.settings.GetAll(c.Context())
	if err == nil && len(settings) > 0 {
		lines = append(lines, "# --- Security Settings ---")
		for _, s := range settings {
			desc := ""
			if s.Description != nil {
				desc = " # " + *s.Description
			}
			lines = append(lines, fmt.Sprintf("%s=%s%s", strings.ToUpper(s.Key), s.Value, desc))
		}
		lines = append(lines, "")
	}

	// Feature flags
	flags, err := h.flags.GetAll(c.Context())
	if err == nil && len(flags) > 0 {
		lines = append(lines, "# --- Feature Flags ---")
		for _, f := range flags {
			val := "false"
			if f.Enabled {
				val = "true"
			}
			lines = append(lines, fmt.Sprintf("FLAG_%s=%s", strings.ToUpper(f.Key), val))
		}
		lines = append(lines, "")
	}

	// ENV vars (non-secret current values). Runtime-overridable keys export
	// their live value, so an exported file round-trips into the running
	// process instead of the value it booted with.
	lines = append(lines, "# --- Environment Variables (current) ---")
	live := h.store.Snapshot()
	vars := knownEnvVars()
	sort.Slice(vars, func(i, j int) bool { return vars[i].Category < vars[j].Category })
	currentCat := ""
	for _, v := range vars {
		if v.Category != currentCat {
			currentCat = v.Category
			lines = append(lines, fmt.Sprintf("\n# [%s]", currentCat))
		}
		val, runtime := config.OverridableValue(live, v.Key)
		if !runtime {
			val = os.Getenv(v.Key)
		}
		if v.IsSecret {
			if val != "" {
				val = "CHANGE_ME"
			}
		}
		comment := ""
		if v.Description != "" {
			comment = " # " + v.Description
		}
		lines = append(lines, fmt.Sprintf("%s=%s%s", v.Key, val, comment))
	}

	c.Set("Content-Type", "text/plain")
	c.Set("Content-Disposition", "attachment; filename=blueprint.env")
	return c.SendString(strings.Join(lines, "\n") + "\n")
}

// ImportEnv godoc
// @Summary     Import configuration from .env format (admin)
// @Tags        Admin
// @Accept      text/plain
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/config/import [post]
func (h *EnvConfigHandler) ImportEnv(c *fiber.Ctx) error {
	body := string(c.Body())
	lines := strings.Split(body, "\n")

	updated := 0
	skipped := 0
	hotApplied := 0
	var errors []string

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		// Strip inline comments
		if idx := strings.Index(value, " #"); idx > 0 {
			value = strings.TrimSpace(value[:idx])
		}

		// Feature flags: FLAG_xxx=true/false
		if strings.HasPrefix(key, "FLAG_") {
			flagKey := strings.ToLower(strings.TrimPrefix(key, "FLAG_"))
			enabled := value == "true"
			if err := h.flags.Set(c.Context(), flagKey, enabled); err != nil {
				errors = append(errors, fmt.Sprintf("flag %s: %v", flagKey, err))
			} else {
				updated++
			}
			continue
		}

		// Runtime-overridable ENV vars are published to the live config
		// snapshot, so they take effect without a restart. Checked before the
		// security settings: an ENV key is an ENV key, even when a setting
		// happens to share its lowercase name. A refusal (a dev bypass in
		// production, an unknown provider) leaves the previous snapshot live
		// and is reported back to the panel.
		if config.RuntimeOverridable(key) {
			if _, err := h.store.Apply(key, value); err != nil {
				errors = append(errors, err.Error())
			} else {
				updated++
				hotApplied++
			}
			continue
		}

		// Security settings: lowercase keys
		lowerKey := strings.ToLower(key)
		if _, err := h.settings.GetByKey(c.Context(), lowerKey); err == nil {
			if err := h.settings.Update(c.Context(), lowerKey, value); err != nil {
				errors = append(errors, fmt.Sprintf("setting %s: %v", lowerKey, err))
			} else {
				updated++
			}
			continue
		}

		// ENV vars can't be updated at runtime
		skipped++
	}

	result := fiber.Map{
		"updated": updated,
		"skipped": skipped,
		"message": fmt.Sprintf("%d settings updated (%d applied without restart), %d ENV vars skipped (require restart)", updated, hotApplied, skipped),
	}
	if len(errors) > 0 {
		result["errors"] = errors
	}

	return c.JSON(result)
}
