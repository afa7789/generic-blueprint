package httpx_test

import (
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/httpx"
)

func TestBreaker_OpensAfterConsecutiveFailures(t *testing.T) {
	b := httpx.NewBreaker(httpx.BreakerConfig{FailureThreshold: 3, OpenTimeout: time.Hour})

	for i := 0; i < 2; i++ {
		if !b.Allow() {
			t.Fatalf("call %d: circuit opened before reaching the threshold", i+1)
		}
		b.Failure()
	}
	if !b.Allow() {
		t.Fatal("circuit opened before reaching the threshold")
	}
	b.Failure()

	if b.Allow() {
		t.Fatal("circuit did not open after 3 consecutive failures")
	}
	if got := b.Stats().State; got != httpx.StateOpen {
		t.Fatalf("state = %v, want open", got)
	}
	if got := b.Stats().Health(); got != 0 {
		t.Fatalf("health = %v, want 0 while open", got)
	}
}

func TestBreaker_SuccessResetsFailureCount(t *testing.T) {
	b := httpx.NewBreaker(httpx.BreakerConfig{FailureThreshold: 2, OpenTimeout: time.Hour})

	b.Failure()
	b.Success()
	b.Failure()

	if !b.Allow() {
		t.Fatal("circuit opened although the failures were not consecutive")
	}
}

func TestBreaker_HalfOpenAdmitsSingleProbe(t *testing.T) {
	b := httpx.NewBreaker(httpx.BreakerConfig{FailureThreshold: 1, OpenTimeout: 30 * time.Millisecond})
	b.Failure()

	if b.Allow() {
		t.Fatal("circuit let a call through before the open timeout elapsed")
	}

	time.Sleep(40 * time.Millisecond)
	if !b.Allow() {
		t.Fatal("circuit did not half-open after the open timeout")
	}
	if b.Allow() {
		t.Fatal("half-open circuit admitted a second probe while the first was in flight")
	}
	if got := b.Stats().State; got != httpx.StateHalfOpen {
		t.Fatalf("state = %v, want half-open", got)
	}

	b.Success()
	if got := b.Stats().State; got != httpx.StateClosed {
		t.Fatalf("state after a successful probe = %v, want closed", got)
	}
	if !b.Allow() {
		t.Fatal("closed circuit refused a call")
	}
}

func TestBreaker_FailedProbeReopens(t *testing.T) {
	b := httpx.NewBreaker(httpx.BreakerConfig{FailureThreshold: 1, OpenTimeout: 20 * time.Millisecond})
	b.Failure()

	time.Sleep(30 * time.Millisecond)
	if !b.Allow() {
		t.Fatal("circuit did not half-open after the open timeout")
	}
	b.Failure()

	if b.Allow() {
		t.Fatal("circuit stayed closed after a failed probe")
	}
}

func TestBreaker_DisabledTracksNothing(t *testing.T) {
	b := httpx.NewBreaker(httpx.BreakerConfig{})

	for i := 0; i < 10; i++ {
		if !b.Allow() {
			t.Fatalf("call %d refused with the breaker disabled", i+1)
		}
		b.Failure()
	}
	stats := b.Stats()
	if stats.State != httpx.StateClosed || stats.Failures != 0 {
		t.Fatalf("disabled breaker tracked state: %+v", stats)
	}
}

func TestBreakerStats_Health(t *testing.T) {
	b := httpx.NewBreaker(httpx.BreakerConfig{FailureThreshold: 10, OpenTimeout: time.Hour})
	if got := b.Stats().Health(); got != 1 {
		t.Fatalf("health before any call = %v, want 1", got)
	}

	b.Success()
	b.Success()
	b.Failure()

	if got := b.Stats().Health(); got != 2.0/3.0 {
		t.Fatalf("health = %v, want 2/3", got)
	}
}
