package logger_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/logger"
)

func TestRedact_QueryStringToken(t *testing.T) {
	got := logger.Redact("/api/v1/reset-password?token=super-secret-token&email=a@b.com")
	if strings.Contains(got, "super-secret-token") {
		t.Fatalf("token leaked: %q", got)
	}
	if !strings.Contains(got, "token=REDACTED") {
		t.Fatalf("token not redacted: %q", got)
	}
	if !strings.Contains(got, "email=a@b.com") {
		t.Fatalf("non-secret parameter must survive: %q", got)
	}
}

func TestRedact_JSONFields(t *testing.T) {
	got := logger.Redact(`{"password":"hunter2","api_key":"sk-live-1234","user":"ana"}`)
	for _, leaked := range []string{"hunter2", "sk-live-1234"} {
		if strings.Contains(got, leaked) {
			t.Errorf("secret %q leaked: %s", leaked, got)
		}
	}
	if !strings.Contains(got, `"password":"REDACTED"`) || !strings.Contains(got, `"api_key":"REDACTED"`) {
		t.Errorf("fields not redacted: %s", got)
	}
	if !strings.Contains(got, `"user":"ana"`) {
		t.Errorf("non-secret field must survive: %s", got)
	}
}

func TestRedact_SuffixedKeyAndBearerAndDSN(t *testing.T) {
	got := logger.Redact("storage_s3_secret_access_key=abc123 Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig")
	if strings.Contains(got, "abc123") || strings.Contains(got, "eyJhbGciOiJIUzI1NiJ9") {
		t.Fatalf("secret leaked: %q", got)
	}

	dsn := logger.Redact("postgres://blueprint:hunter2@localhost:5432/blueprint?sslmode=disable")
	if strings.Contains(dsn, "hunter2") {
		t.Fatalf("DSN password leaked: %q", dsn)
	}
}

func TestRedact_EmptyIsEmpty(t *testing.T) {
	if got := logger.Redact(""); got != "" {
		t.Fatalf("Redact(\"\") = %q", got)
	}
}

type captureRepo struct {
	entries chan *domain.AppLog
}

func (c *captureRepo) Create(_ context.Context, entry *domain.AppLog) error {
	c.entries <- entry
	return nil
}

func (c *captureRepo) List(context.Context, *string, *string, *string, *time.Time, *time.Time, int, int) ([]domain.AppLog, int, error) {
	return nil, 0, nil
}

func (c *captureRepo) LatestSince(context.Context, int64, int) ([]domain.AppLog, error) {
	return nil, nil
}

func (c *captureRepo) Cleanup(context.Context, int) (int64, error) { return 0, nil }

func TestLogger_RedactsAndCorrelatesRequestID(t *testing.T) {
	repo := &captureRepo{entries: make(chan *domain.AppLog, 1)}
	l := logger.New(repo, "test")

	ctx := logger.WithRequestID(context.Background(), "req-abc-123")
	l.Info(ctx, "GET /api/v1/auth?token=leaked-token", map[string]interface{}{
		"authorization": "Bearer eyJhbGciOiJIUzI1NiJ9.secret.sig",
	})

	select {
	case entry := <-repo.entries:
		if strings.Contains(entry.Message, "leaked-token") {
			t.Errorf("message leaked token: %q", entry.Message)
		}
		metadata := string(entry.Metadata)
		if !strings.Contains(metadata, `"request_id":"req-abc-123"`) {
			t.Errorf("request_id missing from metadata: %s", metadata)
		}
		if strings.Contains(metadata, "eyJhbGciOiJIUzI1NiJ9") {
			t.Errorf("metadata leaked token: %s", metadata)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("log entry was never persisted")
	}
}
