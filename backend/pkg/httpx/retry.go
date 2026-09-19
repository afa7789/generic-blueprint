package httpx

import (
	"net/http"
	"strconv"
	"time"
)

// RetryPolicy controls the single retry the envelope performs for HTTP 429.
type RetryPolicy struct {
	// BaseDelay is the backoff used when the provider sends no Retry-After header.
	BaseDelay time.Duration
	// MaxDelay caps the provider-provided Retry-After so a hostile or
	// misconfigured header cannot park a request. Zero means the default cap.
	MaxDelay time.Duration
}

// RateLimitError reports that the provider answered 429 on the attempt and on
// the single retry that follows it. RetryAfter is the backoff the envelope
// waited before the retrying attempt.
type RateLimitError struct {
	Provider   string
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return "httpx: provider " + e.Provider + " answered 429; retry after " + e.RetryAfter.String()
}

// retryAfter reads the 429 backoff from the response, using the Retry-After
// header (delta-seconds or HTTP-date) and falling back to base. limit caps the
// result; a non-positive limit means no cap.
func retryAfter(resp *http.Response, base, limit time.Duration) time.Duration {
	d := base
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
			d = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(v); err == nil {
			if delta := time.Until(t); delta > 0 {
				d = delta
			} else {
				d = 0
			}
		}
	}
	if limit > 0 && d > limit {
		d = limit
	}
	return d
}
