package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	applog "github.com/afa/blueprint/backend/pkg/logger"
)

// SentryConfig configures the optional error reporter. An empty DSN disables
// the integration entirely.
type SentryConfig struct {
	DSN         string
	Environment string
	Release     string
	Client      *http.Client // optional; a 5s-timeout client is used when nil
}

// Sentry is a minimal Sentry store-API client: it POSTs one event per captured
// error, tagged with the request id, without pulling the SDK into the shell.
// A nil *Sentry is a valid no-op — every method tolerates it.
type Sentry struct {
	storeURL    string
	publicKey   string
	environment string
	release     string
	client      *http.Client
}

// NewSentry parses the DSN into a store endpoint. It returns (nil, nil) when no
// DSN is configured: the caller keeps a nil reporter and every capture is a
// no-op, so the app runs normally without the integration.
func NewSentry(cfg SentryConfig) (*Sentry, error) {
	if strings.TrimSpace(cfg.DSN) == "" {
		return nil, nil
	}
	storeURL, publicKey, err := parseSentryDSN(cfg.DSN)
	if err != nil {
		return nil, err
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &Sentry{
		storeURL:    storeURL,
		publicKey:   publicKey,
		environment: cfg.Environment,
		release:     cfg.Release,
		client:      client,
	}, nil
}

// Enabled reports whether a DSN was configured.
func (s *Sentry) Enabled() bool { return s != nil }

type sentryException struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type sentryEvent struct {
	EventID     string            `json:"event_id"`
	Timestamp   string            `json:"timestamp"`
	Level       string            `json:"level"`
	Platform    string            `json:"platform"`
	Logger      string            `json:"logger"`
	Message     string            `json:"message"`
	Environment string            `json:"environment,omitempty"`
	Release     string            `json:"release,omitempty"`
	Tags        map[string]string `json:"tags,omitempty"`
	Request     map[string]string `json:"request,omitempty"`
	Exception   []sentryException `json:"exception,omitempty"`
}

// CaptureError reports err as a Sentry event. It is a no-op on a nil receiver
// or when the reporter is disabled, and never blocks longer than the client
// timeout; a failing report is dropped rather than propagated to the request.
func (s *Sentry) CaptureError(c *fiber.Ctx, err error) {
	if s == nil || err == nil {
		return
	}
	event := sentryEvent{
		EventID:     strings.ReplaceAll(uuid.NewString(), "-", ""),
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
		Level:       "error",
		Platform:    "go",
		Logger:      "blueprint.api",
		Message:     applog.Redact(err.Error()),
		Environment: s.environment,
		Release:     s.release,
		Tags:        map[string]string{},
		Exception:   []sentryException{{Type: fmt.Sprintf("%T", err), Value: applog.Redact(err.Error())}},
	}
	if id := RequestIDFrom(c); id != "" {
		event.Tags["request_id"] = id
	}
	if c != nil {
		event.Tags["http.method"] = c.Method()
		event.Request = map[string]string{
			"url":    applog.Redact(c.OriginalURL()),
			"method": c.Method(),
		}
	}

	body, err := json.Marshal(event)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, s.storeURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_client=blueprint/1.0, sentry_key="+s.publicKey)

	res, err := s.client.Do(req)
	if err != nil {
		return
	}
	_ = res.Body.Close()
}

// SentryMiddleware captures every 5xx-class error (and panic) that passes
// through it, tagging the event with the request id. A nil reporter installs a
// pass-through handler, so the wiring is unconditional.
func SentryMiddleware(s *Sentry) fiber.Handler {
	if s == nil {
		return func(c *fiber.Ctx) error { return c.Next() }
	}
	return func(c *fiber.Ctx) error {
		defer func() {
			if r := recover(); r != nil {
				s.CaptureError(c, fmt.Errorf("panic: %v", r))
				panic(r)
			}
		}()

		err := c.Next()
		if err == nil {
			return nil
		}
		var fiberErr *fiber.Error
		if errors.As(err, &fiberErr) && fiberErr.Code < fiber.StatusInternalServerError {
			return err
		}
		s.CaptureError(c, err)
		return err
	}
}

// parseSentryDSN turns "https://key@host[:port]/project[/prefix]" into the store
// endpoint and the public key. The path may carry a self-hosted prefix before
// the project id; both are preserved.
func parseSentryDSN(dsn string) (storeURL, publicKey string, err error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", "", fmt.Errorf("sentry: invalid DSN: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", "", errors.New("sentry: DSN must include scheme and host")
	}
	if u.User == nil || u.User.Username() == "" {
		return "", "", errors.New("sentry: DSN must include a public key")
	}
	path := strings.Trim(u.Path, "/")
	if path == "" {
		return "", "", errors.New("sentry: DSN must include a project id")
	}
	prefix := ""
	if i := strings.LastIndex(path, "/"); i >= 0 {
		prefix, path = path[:i+1], path[i+1:]
	}
	storeURL = fmt.Sprintf("%s://%s/%sapi/%s/store/", u.Scheme, u.Host, prefix, path)
	return storeURL, u.User.Username(), nil
}
