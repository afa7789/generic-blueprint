package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/afa/blueprint/backend/internal/handlers"
)

// alertsApp mounts the receiver the way the server mounts it — POST
// /internal/alerts, outside the session-guarded /api groups — so the test
// exercises the path and the guard the Alertmanager config targets.
func alertsApp(token string) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: handlers.ErrorHandler})
	cfg := testConfig()
	cfg.AlertWebhookToken = token
	app.Post("/internal/alerts", handlers.NewAlertsHandler(cfg).ReceiveAlerts)
	return app
}

// postAlert is `do` for a raw JSON body and an explicit credential: the
// receiver's contract is the payload Alertmanager sends and the header it
// presents, neither of which the map-shaped helper can express.
func postAlert(t *testing.T, app *fiber.App, authorization, body string) testResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/internal/alerts", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		req.Header.Set(fiber.HeaderAuthorization, authorization)
	}

	resp, err := app.Test(req, testTimeout)
	if err != nil {
		t.Fatalf("POST /internal/alerts: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return testResponse{StatusCode: resp.StatusCode, Header: resp.Header, Cookies: resp.Cookies(), Body: raw}
}

const firingPayload = `{
  "version": "4",
  "status": "firing",
  "receiver": "backend-critical",
  "groupKey": "{}:{alertname=\"BlueprintApiDown\"}",
  "alerts": [
    {
      "status": "firing",
      "labels": {"alertname": "BlueprintApiDown", "severity": "critical", "job": "blueprint-api", "instance": "backend:8080"},
      "annotations": {"summary": "Blueprint API is not exposing metrics"},
      "startsAt": "2026-09-19T01:00:00Z",
      "endsAt": "0001-01-01T00:00:00Z"
    },
    {
      "status": "firing",
      "labels": {"alertname": "BlueprintMatviewStale", "severity": "warning", "job": "blueprint-api", "instance": "backend:8080"},
      "annotations": {"summary": "Materialized view mv_orders_daily is stale"},
      "startsAt": "2026-09-19T01:00:00Z",
      "endsAt": "0001-01-01T00:00:00Z"
    }
  ]
}`

// A notification carrying alerts is accepted and answered with what it carried,
// which is what Alertmanager retries on.
func TestReceiveAlertsRegistersNotification(t *testing.T) {
	t.Parallel()

	resp := postAlert(t, alertsApp("dev-alert-token"), "Bearer dev-alert-token", firingPayload)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, http.StatusOK, resp.Body)
	}
	var response struct {
		Received int    `json:"received"`
		Status   string `json:"status"`
		Receiver string `json:"receiver"`
	}
	if err := json.Unmarshal(resp.Body, &response); err != nil {
		t.Fatalf("decode response %s: %v", resp.Body, err)
	}
	if response.Received != 2 {
		t.Errorf("received = %d, want 2", response.Received)
	}
	if response.Status != "firing" {
		t.Errorf("status = %q, want firing", response.Status)
	}
	if response.Receiver != "backend-critical" {
		t.Errorf("receiver = %q, want backend-critical", response.Receiver)
	}
}

// Every way of presenting the wrong credential is refused: no alert is
// registered through an unauthenticated request.
func TestReceiveAlertsRejectsUnauthenticated(t *testing.T) {
	t.Parallel()

	app := alertsApp("dev-alert-token")

	cases := []struct {
		name          string
		authorization string
	}{
		{name: "no header"},
		{name: "wrong token", authorization: "Bearer other-token"},
		{name: "token without scheme", authorization: "dev-alert-token"},
		{name: "empty bearer", authorization: "Bearer "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postAlert(t, app, tc.authorization, firingPayload)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
			}
		})
	}
}

// With no secret configured the endpoint is closed: an unconfigured receiver
// must not become an open one.
func TestReceiveAlertsFailsClosedWithoutToken(t *testing.T) {
	t.Parallel()

	resp := postAlert(t, alertsApp(""), "Bearer dev-alert-token", firingPayload)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

// A notification with nothing to register is a malformed one, not an empty
// success.
func TestReceiveAlertsRejectsEmptyAndMalformedPayload(t *testing.T) {
	t.Parallel()

	app := alertsApp("dev-alert-token")

	t.Run("no alerts", func(t *testing.T) {
		resp := postAlert(t, app, "Bearer dev-alert-token",
			`{"version":"4","status":"firing","receiver":"backend-critical","alerts":[]}`)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
		}
	})

	t.Run("not json", func(t *testing.T) {
		resp := postAlert(t, app, "Bearer dev-alert-token", `not json`)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
		}
	})
}
