package handlers

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/internal/domain"
)

type SecurityHandler struct {
	settings domain.SecuritySettingRepository
}

func NewSecurityHandler(settings domain.SecuritySettingRepository) *SecurityHandler {
	return &SecurityHandler{settings: settings}
}

// SecurityPolicy is the effective security policy configured through the admin
// panel. Values come from security_settings; a missing or unparseable row
// falls back to DefaultSecurityPolicy.
type SecurityPolicy struct {
	MaxLoginAttempts  int
	LoginLockDuration time.Duration
	PasswordMinLength int
	SessionMaxAge     time.Duration
}

// DefaultSecurityPolicy mirrors the rows seeded by migration 015, so the
// enforcement still applies when the table is unreachable or empty.
func DefaultSecurityPolicy() SecurityPolicy {
	return SecurityPolicy{
		MaxLoginAttempts:  5,
		LoginLockDuration: 15 * time.Minute,
		PasswordMinLength: 6,
		SessionMaxAge:     168 * time.Hour,
	}
}

// LoadSecurityPolicy resolves the policy for the current request from the
// security_settings repository the caller was wired with. Handlers hold the
// repository explicitly, so two apps in one process (the server and the test
// harness) never share policy state and a change made in the admin panel takes
// effect without a restart.
func LoadSecurityPolicy(ctx context.Context, settings domain.SecuritySettingRepository) SecurityPolicy {
	policy := DefaultSecurityPolicy()
	if settings == nil {
		return policy
	}
	rows, err := settings.GetAll(ctx)
	if err != nil {
		return policy
	}
	for _, row := range rows {
		value, err := strconv.Atoi(strings.TrimSpace(row.Value))
		if err != nil || value <= 0 {
			continue
		}
		switch row.Key {
		case "max_login_attempts":
			policy.MaxLoginAttempts = value
		case "login_lock_duration":
			policy.LoginLockDuration = time.Duration(value) * time.Minute
		case "password_min_length":
			policy.PasswordMinLength = value
		case "session_max_age":
			policy.SessionMaxAge = time.Duration(value) * time.Hour
		}
	}
	return policy
}

// ValidatePassword reports whether password satisfies password_min_length.
// Counting runes, not bytes, keeps the rule meaningful for non-ASCII input.
func (p SecurityPolicy) ValidatePassword(password string) error {
	if utf8.RuneCountInString(password) < p.PasswordMinLength {
		return fmt.Errorf("password must be at least %d characters", p.PasswordMinLength)
	}
	return nil
}

// CheckPasswordPolicy validates a password against the configured policy. It
// is exported so every password-setting path (register, change, reset) applies
// the same rule.
func CheckPasswordPolicy(ctx context.Context, settings domain.SecuritySettingRepository, password string) error {
	return LoadSecurityPolicy(ctx, settings).ValidatePassword(password)
}

// ListSettings godoc
// @Summary     List security settings (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/security [get]
func (h *SecurityHandler) ListSettings(c *fiber.Ctx) error {
	settings, err := h.settings.GetAll(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"data": settings})
}

type SecurityUpdateRequest struct {
	Value string `json:"value"`
}

// UpdateSetting godoc
// @Summary     Update a security setting (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Param       key path string true "Setting key"
// @Param       body body SecurityUpdateRequest true "New value"
// @Success     200 {object} map[string]interface{}
// @Security    BearerAuth
// @Router      /admin/security/{key} [put]
func (h *SecurityHandler) UpdateSetting(c *fiber.Ctx) error {
	key := c.Params("key")
	var req SecurityUpdateRequest
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	if err := h.settings.Update(c.Context(), key, req.Value); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"key": key, "value": req.Value})
}
