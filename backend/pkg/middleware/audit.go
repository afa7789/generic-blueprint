package middleware

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	applog "github.com/afa/blueprint/backend/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

func AuditLog(repo domain.AuditLogRepository) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Execute the handler first
		err := c.Next()

		// Only log mutating actions (POST, PUT, DELETE)
		method := c.Method()
		if method == "GET" {
			return err
		}

		userID, _ := c.Locals("user_id").(string)

		// Parse action from method + path
		path := c.Path()
		action := method + " " + path

		// Extract resource and resource ID from path
		// e.g., /api/v1/admin/users/123 → resource="users", resource_id="123"
		parts := strings.Split(strings.Trim(path, "/"), "/")
		var resource, resourceID *string
		if len(parts) >= 4 {
			r := parts[3] // after api/v1/admin/
			resource = &r
		}
		if len(parts) >= 5 {
			rid := parts[4]
			resourceID = &rid
		}

		// Build details
		details := map[string]interface{}{
			"status_code": c.Response().StatusCode(),
		}
		if len(c.Body()) > 0 && len(c.Body()) < 10000 {
			var body interface{}
			if json.Unmarshal(c.Body(), &body) == nil {
				details["request_body"] = body
			}
		}
		// Redact the encoded details so the audit sink inherits the same
		// credential-stripping contract as the app log and Sentry sinks.
		detailsJSON, _ := json.Marshal(details)
		detailsJSON = []byte(applog.Redact(string(detailsJSON)))

		ip := c.IP()
		entry := &domain.AuditLog{
			UserID:     &userID,
			Action:     action,
			Resource:   resource,
			ResourceID: resourceID,
			Details:    detailsJSON,
			IPAddress:  &ip,
		}

		// Non-blocking
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = repo.Create(ctx, entry)
		}()

		return err
	}
}
