package httpx

import (
	"sync"
	"time"
)

// Window is a period during which a provider is known to be unavailable
// (planned maintenance, provider holiday, contractual blackout). From is
// inclusive, To is exclusive.
type Window struct {
	From   time.Time
	To     time.Time
	Reason string
}

// Calendar holds the announced unavailability windows of one provider. The
// zero value never reports the provider as unavailable.
type Calendar struct {
	mu      sync.RWMutex
	windows []Window
}

// NewCalendar builds a Calendar from the given windows.
func NewCalendar(windows ...Window) *Calendar {
	return &Calendar{windows: windows}
}

// Add appends an unavailability window. It is safe to call while requests are
// in flight.
func (c *Calendar) Add(w Window) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.windows = append(c.windows, w)
}

// UnavailableAt returns the first window containing t. A nil Calendar is
// always available.
func (c *Calendar) UnavailableAt(t time.Time) (Window, bool) {
	if c == nil {
		return Window{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, w := range c.windows {
		if !t.Before(w.From) && t.Before(w.To) {
			return w, true
		}
	}
	return Window{}, false
}
