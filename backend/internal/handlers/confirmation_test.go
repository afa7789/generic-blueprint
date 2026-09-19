package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func TestConfirmationStoreTokenIsOneShot(t *testing.T) {
	store := NewConfirmationStore(time.Minute)
	op := PendingOp{Operation: "delete_user", ResourceID: "u_1", RequestedBy: "admin_1"}

	token, expiresAt, err := store.Issue(op)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if token == "" {
		t.Fatal("expected a non-empty token")
	}
	if !expiresAt.After(time.Now()) {
		t.Fatalf("expected a future expiry, got %v", expiresAt)
	}

	got, expired, ok := store.Consume(token)
	if !ok || expired {
		t.Fatalf("first consume: ok=%v expired=%v, want ok", ok, expired)
	}
	if got != op {
		t.Fatalf("consume returned %+v, want %+v", got, op)
	}

	if _, expired, ok := store.Consume(token); ok || expired {
		t.Fatalf("second consume of the same token: ok=%v expired=%v, want neither", ok, expired)
	}
}

func TestConfirmationStoreExpiresToken(t *testing.T) {
	store := NewConfirmationStore(20 * time.Millisecond)
	token, _, err := store.Issue(PendingOp{Operation: "delete_user"})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	time.Sleep(40 * time.Millisecond)

	_, expired, ok := store.Consume(token)
	if ok {
		t.Fatal("expired token was accepted")
	}
	if !expired {
		t.Fatal("expected the expired token to be reported as expired")
	}
}

func TestConfirmationStoreConcurrentConsumeSucceedsOnce(t *testing.T) {
	store := NewConfirmationStore(time.Minute)
	token, _, err := store.Issue(PendingOp{Operation: "delete_user"})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	const attempts = 64
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		wins  int
		start = make(chan struct{})
	)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, _, ok := store.Consume(token); ok {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()

	if wins != 1 {
		t.Fatalf("expected exactly one successful consume, got %d", wins)
	}
}

func TestConfirmationStoreKeepsTokensPerInstanceOnly(t *testing.T) {
	first := NewConfirmationStore(time.Minute)
	token, _, err := first.Issue(PendingOp{Operation: "delete_user"})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	second := NewConfirmationStore(time.Minute)
	if _, _, ok := second.Consume(token); ok {
		t.Fatal("a token issued by one store was accepted by another; state must be memory-only and per-instance")
	}
}

func TestConfirmationHandlerIssueThenConsume(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: ErrorHandler})
	h := NewConfirmationHandler(NewConfirmationStore(time.Minute))
	app.Post("/confirmations", h.Issue)
	app.Post("/confirmations/:token", h.Consume)

	status, body := doPost(t, app, "/confirmations", `{"operation":"delete_user","resource_id":"u_1"}`)
	if status != http.StatusCreated {
		t.Fatalf("issue: got status %d (%s)", status, body)
	}
	var issued struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(body), &issued); err != nil {
		t.Fatalf("decode issue response %q: %v", body, err)
	}
	if issued.Token == "" || !issued.ExpiresAt.After(time.Now()) {
		t.Fatalf("issue response %q lacks a live token", body)
	}

	status, body = doPost(t, app, "/confirmations/"+issued.Token, "")
	if status != http.StatusOK {
		t.Fatalf("consume: got status %d (%s)", status, body)
	}
	var op PendingOp
	if err := json.Unmarshal([]byte(body), &op); err != nil {
		t.Fatalf("decode consume response %q: %v", body, err)
	}
	if op.Operation != "delete_user" || op.ResourceID != "u_1" {
		t.Fatalf("consume returned %+v", op)
	}

	if status, body := doPost(t, app, "/confirmations/"+issued.Token, ""); status != http.StatusNotFound {
		t.Fatalf("re-consume: got status %d (%s), want the token to be rejected", status, body)
	}
	if status, body := doPost(t, app, "/confirmations", `{"resource_id":"u_1"}`); status != http.StatusBadRequest {
		t.Fatalf("issue without operation: got status %d (%s), want 400", status, body)
	}
}

func doPost(t *testing.T, app *fiber.App, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}
