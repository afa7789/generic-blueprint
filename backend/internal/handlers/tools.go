package handlers

import (
	"net/http"
	"strings"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/httpx"
	"github.com/gofiber/fiber/v2"
)

type ToolsHandler struct {
	tools domain.AdminToolRepository
	cfg   *config.Config
	ping  *httpx.Client
}

func NewToolsHandler(tools domain.AdminToolRepository, cfg *config.Config) *ToolsHandler {
	return &ToolsHandler{
		tools: tools,
		cfg:   cfg,
		// No circuit breaker: a ping is a diagnostic and must always reach the
		// tool, even after a run of failures.
		ping: httpx.New(httpx.Options{Name: "admin-tool", Timeout: 3 * time.Second}),
	}
}

func (h *ToolsHandler) toolURL(tool domain.AdminTool) string {
	if tool.URL != "" {
		return tool.URL
	}
	switch tool.Name {
	case "pgweb":
		return h.cfg.PgwebURL
	case "redis-commander", "redis_commander":
		return h.cfg.RedisCommanderURL
	case "minio":
		return h.cfg.MinioURL
	case "grafana":
		return h.cfg.GrafanaURL
	case "prometheus":
		return h.cfg.PrometheusURL
	}
	return ""
}

// ListTools godoc
// @Summary     List admin tools (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/tools [get]
func (h *ToolsHandler) ListTools(c *fiber.Ctx) error {
	tools, err := h.tools.List(c.Context(), true)
	if err != nil {
		return err
	}
	// Substitute URLs from config where empty
	for i := range tools {
		if tools[i].URL == "" {
			tools[i].URL = h.toolURL(tools[i])
		}
	}
	return c.JSON(fiber.Map{"data": tools})
}

func (h *ToolsHandler) CreateTool(c *fiber.Ctx) error {
	var tool domain.AdminTool
	if err := c.BodyParser(&tool); err != nil {
		return domain.ErrInvalidInput
	}
	if err := h.tools.Create(c.Context(), &tool); err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(tool)
}

func (h *ToolsHandler) UpdateTool(c *fiber.Ctx) error {
	var tool domain.AdminTool
	if err := c.BodyParser(&tool); err != nil {
		return domain.ErrInvalidInput
	}
	tool.ID = c.Params("id")
	if err := h.tools.Update(c.Context(), &tool); err != nil {
		return err
	}
	return c.JSON(tool)
}

func (h *ToolsHandler) DeleteTool(c *fiber.Ctx) error {
	if err := h.tools.Delete(c.Context(), c.Params("id")); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// internalPingURL returns a Docker-internal URL for health checking.
// External URLs (localhost:8083) don't work from inside Docker.
func (h *ToolsHandler) internalPingURL(tool domain.AdminTool) string {
	name := strings.ToLower(tool.Name)
	switch name {
	case "pgweb":
		return "http://pgweb:8081"
	case "grafana":
		return "http://grafana:3000/grafana/login"
	case "prometheus":
		return "http://prometheus:9090/prometheus/-/healthy"
	case "redis commander", "redis-commander":
		return "" // not in compose by default
	case "minio console", "minio":
		return "" // not in compose by default
	}
	// Fall back to configured URL
	return h.toolURL(tool)
}

func (h *ToolsHandler) PingTool(c *fiber.Ctx) error {
	tools, err := h.tools.List(c.Context(), false)
	if err != nil {
		return err
	}

	id := c.Params("id")
	var target *domain.AdminTool
	for i := range tools {
		if tools[i].ID == id {
			target = &tools[i]
			break
		}
	}
	if target == nil {
		return fiber.NewError(fiber.StatusNotFound, "tool not found")
	}

	pingURL := h.internalPingURL(*target)
	if pingURL == "" {
		return c.JSON(fiber.Map{"status": "unconfigured", "latency_ms": 0})
	}

	start := time.Now()
	status := "down"
	req, err := http.NewRequestWithContext(c.Context(), http.MethodGet, pingURL, nil)
	if err == nil {
		resp, err := h.ping.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				status = "up"
			}
		}
	}
	return c.JSON(fiber.Map{"status": status, "latency_ms": time.Since(start).Milliseconds()})
}
