package metrics

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Status is the verdict of one check, and of a report as a whole.
type Status string

const (
	StatusUp       Status = "up"
	StatusDegraded Status = "degraded"
	StatusDown     Status = "down"
	StatusUnknown  Status = "unknown"
)

// CheckOutcome is what a check reports when it ran. Meta is carried into the
// report untouched: the checker has no opinion about what a caller wants to show
// next to the status.
type CheckOutcome struct {
	Status Status
	Detail string
	Meta   any
}

// Check is one health probe. Critical marks the checks whose failure takes the
// whole report down; a failing non-critical check only degrades it. A check that
// cannot determine its state reports StatusUnknown, which never decides the
// report on its own.
type Check struct {
	Name     string
	Critical bool
	Run      func(ctx context.Context) (CheckOutcome, error)
}

// CheckResult is the report entry of one check.
type CheckResult struct {
	Name       string `json:"name"`
	Critical   bool   `json:"critical"`
	Status     Status `json:"status"`
	Detail     string `json:"detail,omitempty"`
	DurationMs int64  `json:"duration_ms"`
	Meta       any    `json:"meta,omitempty"`
}

// Report is the cached verdict of a full round of checks.
type Report struct {
	Status    Status        `json:"status"`
	CheckedAt time.Time     `json:"checked_at"`
	Cached    bool          `json:"cached"`
	Checks    []CheckResult `json:"checks"`
}

// Defaults of a checker that was not configured with its own.
const (
	DefaultReportTTL    = 15 * time.Second
	DefaultCheckTimeout = 5 * time.Second
)

// CheckerConfig is the explicit configuration of a Checker.
type CheckerConfig struct {
	// Checks are the probes of this checker. They run in parallel.
	Checks []Check
	// TTL is how long a report is served before the next caller triggers a new
	// round. Zero uses DefaultReportTTL.
	TTL time.Duration
	// Timeout bounds one round. Zero uses DefaultCheckTimeout. It is a deadline
	// the checks are expected to honour through their context.
	Timeout time.Duration
	// Now is the clock, for tests. A nil clock uses time.Now.
	Now func() time.Time
	// OnError is called for every check that ended down or degraded.
	OnError func(CheckResult)
}

// Checker runs the checks in parallel and serves the result from a cached
// report: a request that arrives while the report is fresh does not run a single
// probe, and a request that arrives while a round is already running joins that
// round instead of starting a second one.
type Checker struct {
	cfg CheckerConfig

	mu         sync.Mutex
	report     Report
	hasReport  bool
	refreshing bool
	done       chan struct{} // closed when the round in flight publishes
}

// NewChecker validates the configuration and returns the checker.
func NewChecker(cfg CheckerConfig) (*Checker, error) {
	if len(cfg.Checks) == 0 {
		return nil, fmt.Errorf("metrics: a checker needs at least one check")
	}
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultReportTTL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultCheckTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	seen := make(map[string]bool, len(cfg.Checks))
	for _, check := range cfg.Checks {
		if check.Name == "" {
			return nil, fmt.Errorf("metrics: a checker has an unnamed check")
		}
		if check.Run == nil {
			return nil, fmt.Errorf("metrics: check %q has no run function", check.Name)
		}
		if seen[check.Name] {
			return nil, fmt.Errorf("metrics: check %q is declared twice", check.Name)
		}
		seen[check.Name] = true
	}
	return &Checker{cfg: cfg}, nil
}

// Report returns the cached report, refreshing it when it is older than the
// configured TTL. A round already in flight is joined rather than duplicated:
// the second caller waits for it instead of running the checks again. A caller
// that gives up before any report exists gets an unknown verdict.
func (c *Checker) Report(ctx context.Context) Report {
	if report, ok := c.freshReport(); ok {
		return report
	}
	done, started := c.startRound()
	if !started {
		return c.awaitRound(ctx, done)
	}
	report := c.run(ctx)
	c.publish(report)
	close(done)
	return report
}

// Refresh runs a round and caches it, joining a round already in flight instead
// of stacking a second one.
func (c *Checker) Refresh(ctx context.Context) Report {
	done, started := c.startRound()
	if !started {
		return c.awaitRound(ctx, done)
	}
	report := c.run(ctx)
	c.publish(report)
	close(done)
	return report
}

// freshReport returns the cached report while it is still inside its TTL.
func (c *Checker) freshReport() (Report, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.hasReport || !c.cfg.Now().Before(c.report.CheckedAt.Add(c.cfg.TTL)) {
		return Report{}, false
	}
	report := c.report
	report.Cached = true
	return report, true
}

// startRound claims the right to run a round, or hands back the round already in
// flight. Deciding both under one lock is what makes two concurrent readers
// start exactly one round.
func (c *Checker) startRound() (done chan struct{}, started bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.refreshing {
		return c.done, false
	}
	done = make(chan struct{})
	c.done, c.refreshing = done, true
	return done, true
}

// awaitRound waits for the round in flight and returns what it published.
func (c *Checker) awaitRound(ctx context.Context, done chan struct{}) Report {
	select {
	case <-done:
		return c.cachedReport()
	case <-ctx.Done():
		// The caller will not wait for the round, and no earlier report exists
		// to answer with: an unknown verdict is the honest answer.
		return Report{Status: StatusUnknown, CheckedAt: c.cfg.Now(), Cached: true}
	}
}

// publish stores the report a round produced and marks the round finished.
func (c *Checker) publish(report Report) {
	c.mu.Lock()
	c.report, c.hasReport, c.refreshing = report, true, false
	c.mu.Unlock()
}

// cachedReport returns the last published report, marked cached.
func (c *Checker) cachedReport() Report {
	c.mu.Lock()
	defer c.mu.Unlock()
	report := c.report
	report.Cached = true
	return report
}

// run executes every check in parallel and aggregates the verdict.
func (c *Checker) run(ctx context.Context) Report {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	results := make([]CheckResult, len(c.cfg.Checks))
	var wg sync.WaitGroup
	for i, check := range c.cfg.Checks {
		wg.Add(1)
		go func(i int, check Check) {
			defer wg.Done()
			results[i] = runCheck(ctx, check)
		}(i, check)
	}
	wg.Wait()

	report := Report{Status: aggregate(results), CheckedAt: c.cfg.Now(), Checks: results}
	if c.cfg.OnError != nil {
		for _, result := range results {
			if result.Status == StatusDown || result.Status == StatusDegraded {
				c.cfg.OnError(result)
			}
		}
	}
	return report
}

// runCheck executes one check and turns its outcome into a report entry. A probe
// that ignores the round deadline - a read without a deadline of its own, for
// instance - is reported as unknown instead of holding the whole report: the
// deadline is enforced here, not only offered through the context.
func runCheck(ctx context.Context, check Check) CheckResult {
	startedAt := time.Now()
	result := CheckResult{Name: check.Name, Critical: check.Critical}

	type outcome struct {
		value CheckOutcome
		err   error
	}
	answered := make(chan outcome, 1)
	go func() {
		value, err := check.Run(ctx)
		answered <- outcome{value: value, err: err}
	}()

	var got outcome
	select {
	case got = <-answered:
	case <-ctx.Done():
		result.DurationMs = time.Since(startedAt).Milliseconds()
		result.Status = StatusUnknown
		result.Detail = "the check did not answer before the round deadline"
		return result
	}

	result.DurationMs = time.Since(startedAt).Milliseconds()
	result.Detail = got.value.Detail
	result.Meta = got.value.Meta

	switch {
	case got.err != nil:
		result.Status = StatusDown
		if result.Detail == "" {
			result.Detail = got.err.Error()
		}
	case got.value.Status == "":
		result.Status = StatusUp
	default:
		result.Status = got.value.Status
	}
	return result
}

// aggregate is the verdict of a round: one critical check that is down takes the
// report down, any other down or degraded check degrades it, and a check that
// could not determine its state decides nothing.
func aggregate(checks []CheckResult) Status {
	status := StatusUp
	for _, check := range checks {
		switch {
		case check.Status == StatusDown && check.Critical:
			return StatusDown
		case check.Status == StatusDown, check.Status == StatusDegraded:
			status = StatusDegraded
		}
	}
	return status
}
