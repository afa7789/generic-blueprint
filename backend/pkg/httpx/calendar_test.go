package httpx_test

import (
	"testing"
	"time"

	"github.com/afa/blueprint/backend/pkg/httpx"
)

func TestCalendar_WindowBoundaries(t *testing.T) {
	from := time.Date(2026, 3, 1, 3, 0, 0, 0, time.UTC)
	to := from.Add(2 * time.Hour)
	cal := httpx.NewCalendar(httpx.Window{From: from, To: to, Reason: "provider holiday"})

	if _, ok := cal.UnavailableAt(from.Add(-time.Second)); ok {
		t.Fatal("reported unavailable before the window")
	}
	if w, ok := cal.UnavailableAt(from); !ok || w.Reason != "provider holiday" {
		t.Fatalf("reported available at the window start: %+v, %v", w, ok)
	}
	if _, ok := cal.UnavailableAt(to.Add(-time.Second)); !ok {
		t.Fatal("reported available inside the window")
	}
	if _, ok := cal.UnavailableAt(to); ok {
		t.Fatal("reported unavailable at the exclusive window end")
	}
}

func TestCalendar_NilIsAlwaysAvailable(t *testing.T) {
	var cal *httpx.Calendar

	if _, ok := cal.UnavailableAt(time.Now()); ok {
		t.Fatal("nil calendar reported the provider as unavailable")
	}
}

func TestCalendar_Add(t *testing.T) {
	cal := httpx.NewCalendar()
	now := time.Now()
	cal.Add(httpx.Window{From: now.Add(-time.Minute), To: now.Add(time.Minute), Reason: "added"})

	if w, ok := cal.UnavailableAt(now); !ok || w.Reason != "added" {
		t.Fatalf("window added after construction was not honored: %+v, %v", w, ok)
	}
}
