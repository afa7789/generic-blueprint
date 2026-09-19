package middleware

import (
	"fmt"
	"strings"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	applog "github.com/afa/blueprint/backend/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

func AppLog(repo domain.AppLogRepository) fiber.Handler {
	if repo == nil {
		return func(c *fiber.Ctx) error {
			return c.Next()
		}
	}

	logger := applog.New(repo, "http")

	return func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()

		path := c.Path()
		if path == "/healthz" || path == "/metrics" || strings.HasPrefix(path, "/api/v1/admin/logs/stream") {
			return err
		}

		status := c.Response().StatusCode()
		requestID := RequestIDFrom(c)
		meta := map[string]interface{}{
			"method":      c.Method(),
			"path":        path,
			"status_code": status,
			"duration_ms": time.Since(start).Milliseconds(),
			"request_id":  requestID,
		}
		ctx := applog.WithRequestID(c.UserContext(), requestID)

		message := fmt.Sprintf("%s %s", c.Method(), path)
		switch {
		case status >= fiber.StatusInternalServerError:
			logger.Error(ctx, message, meta)
		case status >= fiber.StatusBadRequest:
			logger.Warn(ctx, message, meta)
		case c.Method() != fiber.MethodGet:
			logger.Info(ctx, message, meta)
		}

		return err
	}
}
