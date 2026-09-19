package testutil

// MockStripeBackend is an in-process Stripe REST stand-in. It swaps the
// stripe-go package backend for a local httptest server, the seam
// handlers/payment_test.go already relies on, so payment flows never leave the
// process. It records the form values posted to each endpoint so tests can
// assert what the handler sent.
//
// The stripe-go backend and global key are process-wide: tests that install a
// mock must not run in parallel with each other.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	stripe "github.com/stripe/stripe-go/v82"
)

type MockStripeBackend struct {
	mu             sync.Mutex
	server         *httptest.Server
	Customers      []url.Values
	PaymentIntents []url.Values
}

// NewMockStripeBackend starts the stub server and points stripe-go at it. The
// original backend is restored when the test finishes.
func NewMockStripeBackend(tb testing.TB) *MockStripeBackend {
	tb.Helper()

	m := &MockStripeBackend{}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		m.mu.Lock()
		defer m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/customers":
			m.Customers = append(m.Customers, r.PostForm)
			_, _ = w.Write([]byte(`{"id":"cus_test_1","object":"customer","email":"customer@example.com"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/payment_intents":
			m.PaymentIntents = append(m.PaymentIntents, r.PostForm)
			_, _ = w.Write([]byte(`{"id":"pi_test_1","object":"payment_intent","client_secret":"pi_test_1_secret","status":"requires_payment_method"}`))
		default:
			http.Error(w, "stripe mock: unexpected "+r.Method+" "+r.URL.Path, http.StatusNotImplemented)
		}
	}))

	origAPI := stripe.GetBackend(stripe.APIBackend)
	origKey := stripe.Key
	url := m.server.URL
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{URL: &url}))
	tb.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, origAPI)
		stripe.Key = origKey
		m.server.Close()
	})
	return m
}

// LastPosts returns a copy of the form values recorded for the most recent
// call to path, and whether any call was recorded.
func (m *MockStripeBackend) LastPosts(path string) (url.Values, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var recorded []url.Values
	switch path {
	case "/v1/customers":
		recorded = m.Customers
	case "/v1/payment_intents":
		recorded = m.PaymentIntents
	default:
		return nil, false
	}
	if len(recorded) == 0 {
		return nil, false
	}
	return recorded[len(recorded)-1], true
}
