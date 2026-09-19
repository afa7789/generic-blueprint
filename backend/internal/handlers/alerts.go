package handlers

import (
	"crypto/subtle"
	"log"
	"strings"
	"time"

	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/gofiber/fiber/v2"
)

// AlertmanagerWebhook is the Alertmanager v4 webhook payload: one grouped
// notification and the alerts it carries.
type AlertmanagerWebhook struct {
	Version   string              `json:"version"`
	Status    string              `json:"status"` // firing | resolved
	Receiver  string              `json:"receiver"`
	GroupKey  string              `json:"groupKey"`
	Alerts    []AlertmanagerAlert `json:"alerts"`
	Truncated int                 `json:"truncatedAlerts"`
}

// AlertmanagerAlert is one alert inside a webhook payload.
type AlertmanagerAlert struct {
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
}

// Label returns one alert label value, or "" when the alert does not carry it.
func (a AlertmanagerAlert) Label(name string) string { return a.Labels[name] }

// AlertsHandler receives Alertmanager notifications: the Prometheus rules in
// scripts/prometheus/rules send every severity to this endpoint, which
// registers each alert with the severity, the target and the rule's summary.
// The endpoint is internal — like /metrics and /healthz it is registered
// outside the /api groups and is not part of the documented public API — and it
// authenticates the shared secret Alertmanager presents. With no secret
// configured it refuses every request rather than accepting them unauthenticated.
type AlertsHandler struct {
	token string
}

// NewAlertsHandler builds the receiver from the configured shared secret
// (ALERT_WEBHOOK_TOKEN).
func NewAlertsHandler(cfg *config.Config) *AlertsHandler {
	return &AlertsHandler{token: cfg.AlertWebhookToken}
}

// ReceiveAlerts handles POST /internal/alerts.
func (h *AlertsHandler) ReceiveAlerts(c *fiber.Ctx) error {
	if h.token == "" {
		return fiber.NewError(fiber.StatusServiceUnavailable, "alert webhook is not configured")
	}
	if !h.authenticated(c.Get(fiber.HeaderAuthorization)) {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid alert webhook credentials")
	}

	var payload AlertmanagerWebhook
	if err := c.BodyParser(&payload); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid alert payload")
	}
	if len(payload.Alerts) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "alert payload carries no alerts")
	}

	for _, alert := range payload.Alerts {
		log.Printf("alert received: name=%s severity=%s status=%s receiver=%s instance=%s summary=%q",
			alert.Label("alertname"),
			alert.Label("severity"),
			alert.Status,
			payload.Receiver,
			alert.Label("instance"),
			alert.Annotations["summary"],
		)
	}

	return c.JSON(fiber.Map{
		"received": len(payload.Alerts),
		"status":   payload.Status,
		"receiver": payload.Receiver,
	})
}

// authenticated reports whether the Authorization header carries the shared
// secret, as `Bearer <token>`. The comparison is constant time, so a wrong
// token leaks nothing through timing, and the scheme is required: a bare token
// is not accepted.
func (h *AlertsHandler) authenticated(header string) bool {
	const scheme = "bearer "
	if len(header) < len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(header[len(scheme):]), []byte(h.token)) == 1
}
