package middleware_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// capturingAuditRepo records the audit entry the middleware persists so the
// test can inspect the stored details.
type capturingAuditRepo struct {
	entries chan *domain.AuditLog
}

func (r *capturingAuditRepo) Create(_ context.Context, entry *domain.AuditLog) error {
	r.entries <- entry
	return nil
}

func (r *capturingAuditRepo) List(context.Context, *string, *string, *string, *time.Time, *time.Time, int, int) ([]domain.AuditLog, int, error) {
	return nil, 0, nil
}

func TestAuditLog_RedactsRequestBody(t *testing.T) {
	repo := &capturingAuditRepo{entries: make(chan *domain.AuditLog, 1)}
	app := fiber.New()
	app.Use(middleware.AuditLog(repo))
	app.Post("/api/v1/admin/things", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusCreated)
	})

	body := `{"name":"widget","api_key":"sk-live-1234567890"}`
	req := httptest.NewRequest("POST", "/api/v1/admin/things", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	var entry *domain.AuditLog
	select {
	case entry = <-repo.entries:
	case <-time.After(2 * time.Second):
		t.Fatal("audit entry was not persisted")
	}

	stored := string(entry.Details)
	if strings.Contains(stored, "sk-live-1234567890") {
		t.Fatalf("secret leaked into stored details: %s", stored)
	}
	if !strings.Contains(stored, "REDACTED") {
		t.Fatalf("secret was not replaced by the redactor placeholder: %s", stored)
	}

	var details map[string]interface{}
	if err := json.Unmarshal(entry.Details, &details); err != nil {
		t.Fatalf("stored details are not valid JSON: %v", err)
	}
	requestBody, ok := details["request_body"].(map[string]interface{})
	if !ok {
		t.Fatalf("request_body missing from stored details: %s", stored)
	}
	if requestBody["name"] != "widget" {
		t.Fatalf("non-secret field was lost: got %v, want %q", requestBody["name"], "widget")
	}
}
