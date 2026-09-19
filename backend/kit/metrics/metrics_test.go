package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestCatalogValidatesAndListsFamilies(t *testing.T) {
	catalog, err := NewCatalog(BlueprintFamilies())
	if err != nil {
		t.Fatalf("blueprint catalog does not validate: %v", err)
	}

	names := catalog.Names()
	if len(names) == 0 {
		t.Fatal("the blueprint catalog declares no family")
	}
	t.Logf("declared families (%d): %s", len(names), strings.Join(names, " "))
	for _, domain := range []Domain{DomainHTTP, DomainBusiness, DomainJobs, DomainDatabase, DomainSecurity} {
		if len(catalog.Domain(domain)) == 0 {
			t.Errorf("domain %q declares no family", domain)
		}
	}
	if family, ok := catalog.Family("blueprint_matview_refresh_total"); !ok || family.Type != TypeCounter {
		t.Errorf("blueprint_matview_refresh_total is not declared as a counter: %+v", family)
	}
}

func TestNewCatalogRejectsBrokenDeclarations(t *testing.T) {
	cases := map[string][]Family{
		"duplicate": {
			{Name: "a_total", Help: "h", Type: TypeCounter, Domain: DomainJobs},
			{Name: "a_total", Help: "h", Type: TypeCounter, Domain: DomainJobs},
		},
		"upper case name": {
			{Name: "A_total", Help: "h", Type: TypeCounter, Domain: DomainJobs},
		},
		"no help": {
			{Name: "a_total", Type: TypeCounter, Domain: DomainJobs},
		},
		"unknown type": {
			{Name: "a_total", Help: "h", Type: "summary", Domain: DomainJobs},
		},
		"unknown domain": {
			{Name: "a_total", Help: "h", Type: TypeCounter, Domain: "billing"},
		},
		"repeated label": {
			{Name: "a_total", Help: "h", Type: TypeCounter, Domain: DomainJobs, Labels: []string{"a", "a"}},
		},
	}
	for name, families := range cases {
		if _, err := NewCatalog(families); err == nil {
			t.Errorf("%s: NewCatalog accepted a broken declaration", name)
		}
	}
}

// A refresh stores what the read returned, and a read that fails keeps the value
// that was there before instead of clearing it.
func TestCollectorRefreshKeepsLastValueOnFailure(t *testing.T) {
	var broken atomic.Bool
	registry := prometheus.NewRegistry()
	collector, err := NewCollector(CollectorConfig{
		Registerer: registry,
		Gauges: []Gauge{{
			Name:   "blueprint_test_orders_total",
			Help:   "Orders the test reads",
			Domain: DomainDatabase,
			Read: func(context.Context) ([]Sample, error) {
				if broken.Load() {
					return nil, errors.New("database is gone")
				}
				return []Sample{{Value: 42}}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}

	report := collector.Refresh(context.Background())
	if report.Failed() != 0 {
		t.Fatalf("first refresh failed: %+v", report)
	}
	if got := gathered(t, registry, "blueprint_test_orders_total"); got != "blueprint_test_orders_total 42" {
		t.Fatalf("scrape shows %q after the refresh", got)
	}

	broken.Store(true)
	report = collector.Refresh(context.Background())
	if report.Failed() != 1 {
		t.Fatalf("the failing read is not reported: %+v", report)
	}
	if got := gathered(t, registry, "blueprint_test_orders_total"); got != "blueprint_test_orders_total 42" {
		t.Fatalf("a failed read changed the exposed value to %q", got)
	}
}

// Labeled gauges carry the samples of every label combination they read.
func TestCollectorRefreshStoresLabeledSamples(t *testing.T) {
	registry := prometheus.NewRegistry()
	collector, err := NewCollector(CollectorConfig{
		Registerer: registry,
		Gauges: []Gauge{{
			Name:   "blueprint_test_pool_connections",
			Help:   "Pool connections the test reads",
			Domain: DomainDatabase,
			Labels: []string{"state"},
			Read: func(context.Context) ([]Sample, error) {
				return []Sample{{Labels: []string{"idle"}, Value: 3}, {Labels: []string{"in_use"}, Value: 5}}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}
	collector.Refresh(context.Background())

	if got := testutil.ToFloat64(collector.gauges[0].metric.WithLabelValues("in_use")); got != 5 {
		t.Fatalf("in_use = %v, want 5", got)
	}
	if got := testutil.ToFloat64(collector.gauges[0].metric.WithLabelValues("idle")); got != 3 {
		t.Fatalf("idle = %v, want 3", got)
	}
}

// The report is the payload of a job execution record: it has to survive the
// round trip through JSON, failure included.
func TestRefreshReportRoundTripsThroughJSON(t *testing.T) {
	collector, err := NewCollector(CollectorConfig{
		Gauges: []Gauge{{
			Name: "blueprint_test_round_trip",
			Help: "Gauge whose read fails",
			Read: func(context.Context) ([]Sample, error) { return nil, errors.New("database is gone") },
		}},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}

	encoded, err := json.Marshal(collector.Refresh(context.Background()))
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	if !strings.Contains(string(encoded), "database is gone") {
		t.Fatalf("the failure is not in the encoded report: %s", encoded)
	}

	var decoded RefreshReport
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	if decoded.Failed() != 1 || decoded.Gauges[0].Family.Name != "blueprint_test_round_trip" {
		t.Fatalf("decoded report = %+v", decoded.Gauges)
	}
}

// A read that returns the wrong number of label values fails the gauge instead
// of producing a metric the caller cannot match to a family.
func TestCollectorRejectsMismatchedLabels(t *testing.T) {
	collector, err := NewCollector(CollectorConfig{
		Gauges: []Gauge{{
			Name:   "blueprint_test_mismatch",
			Help:   "Gauge with one label",
			Labels: []string{"state"},
			Read: func(context.Context) ([]Sample, error) {
				return []Sample{{Value: 1}}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}
	report := collector.Refresh(context.Background())
	if report.Failed() != 1 || !strings.Contains(report.Gauges[0].Err.Error(), "declares 1 labels") {
		t.Fatalf("mismatched labels are not reported: %+v", report.Gauges[0])
	}
}

// A check that cannot run honours the round deadline instead of hanging the
// report.
func TestCollectorRefreshHonoursTimeout(t *testing.T) {
	collector, err := NewCollector(CollectorConfig{
		Timeout: 20 * time.Millisecond,
		Gauges: []Gauge{{
			Name: "blueprint_test_slow",
			Help: "Gauge that waits for the deadline",
			Read: func(ctx context.Context) ([]Sample, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}
	report := collector.Refresh(context.Background())
	if report.Failed() != 1 || !errors.Is(report.Gauges[0].Err, context.DeadlineExceeded) {
		t.Fatalf("the deadline was not reported: %+v", report.Gauges[0])
	}
}

// The collector exposes the families it materializes, so a caller can declare
// them next to its own without a name being written down twice.
func TestCollectorFamiliesAreGaugeDeclarations(t *testing.T) {
	collector, err := NewCollector(CollectorConfig{
		Gauges: []Gauge{{
			Name: "blueprint_test_declared",
			Help: "Gauge the test declares",
			Read: func(context.Context) ([]Sample, error) { return nil, nil },
		}},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}
	families := collector.Families()
	if len(families) != 1 {
		t.Fatalf("families = %+v", families)
	}
	if families[0].Type != TypeGauge || families[0].Domain != DomainBusiness {
		t.Fatalf("family = %+v, want a business gauge", families[0])
	}
	if _, err := NewCatalog(append(BlueprintFamilies(), families...)); err != nil {
		t.Fatalf("the collector's declaration does not join the catalog: %v", err)
	}
}

// The point of the cache: a request that arrives while the report is fresh does
// not run a single probe.
func TestCheckerServesCachedReport(t *testing.T) {
	var runs atomic.Int32
	checker, err := NewChecker(CheckerConfig{
		TTL: time.Minute,
		Checks: []Check{{
			Name:     "always up",
			Critical: true,
			Run: func(context.Context) (CheckOutcome, error) {
				runs.Add(1)
				return CheckOutcome{Status: StatusUp, Detail: "fine"}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}

	first := checker.Report(context.Background())
	if first.Cached {
		t.Error("the first report is marked cached")
	}
	for i := 0; i < 3; i++ {
		if report := checker.Report(context.Background()); !report.Cached {
			t.Fatalf("call %d re-ran the checks instead of serving the cache", i+2)
		}
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("checks ran %d times, want 1", got)
	}
}

// A report older than the TTL is refreshed.
func TestCheckerRefreshesAfterTTL(t *testing.T) {
	var now time.Time
	var runs atomic.Int32
	checker, err := NewChecker(CheckerConfig{
		TTL: 10 * time.Second,
		Now: func() time.Time { return now },
		Checks: []Check{{
			Name: "clock",
			Run: func(context.Context) (CheckOutcome, error) {
				runs.Add(1)
				return CheckOutcome{Status: StatusUp}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}
	checker.Report(context.Background())
	now = now.Add(11 * time.Second)

	if report := checker.Report(context.Background()); report.Cached {
		t.Fatal("a stale report was served from the cache")
	}
	if got := runs.Load(); got != 2 {
		t.Fatalf("checks ran %d times, want 2", got)
	}
}

// Checks run in parallel, and one critical failure decides the report.
func TestCheckerRunsChecksInParallelAndAggregates(t *testing.T) {
	release := make(chan struct{})
	checker, err := NewChecker(CheckerConfig{
		Timeout: 2 * time.Second,
		Checks: []Check{
			{
				Name:     "critical",
				Critical: true,
				Run: func(context.Context) (CheckOutcome, error) {
					<-release
					return CheckOutcome{Status: StatusDown, Detail: "database down"}, nil
				},
			},
			{
				Name: "optional",
				Run: func(context.Context) (CheckOutcome, error) {
					// Returns only once the critical check has been released,
					// which it can only be after both are running.
					close(release)
					return CheckOutcome{Status: StatusUp}, nil
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}

	done := make(chan Report, 1)
	go func() { done <- checker.Report(context.Background()) }()

	select {
	case report := <-done:
		if report.Status != StatusDown {
			t.Fatalf("status = %q, want down", report.Status)
		}
		if len(report.Checks) != 2 {
			t.Fatalf("checks = %+v", report.Checks)
		}
		if report.Checks[0].Detail != "database down" || report.Checks[0].DurationMs < 0 {
			t.Fatalf("critical check result = %+v", report.Checks[0])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the checks did not run in parallel")
	}
}

// A probe that fails to execute is reported down with its error, and a probe
// that cannot determine its state does not decide the report.
func TestCheckerReportsProbeErrorsAndUnknowns(t *testing.T) {
	checker, err := NewChecker(CheckerConfig{
		Checks: []Check{
			{
				Name:     "execution fails",
				Critical: true,
				Run: func(context.Context) (CheckOutcome, error) {
					return CheckOutcome{}, errors.New("dial tcp: connection refused")
				},
			},
			{
				Name: "cannot tell",
				Run: func(context.Context) (CheckOutcome, error) {
					return CheckOutcome{Status: StatusUnknown}, nil
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}
	report := checker.Refresh(context.Background())
	if report.Status != StatusDown {
		t.Fatalf("status = %q, want down", report.Status)
	}
	if report.Checks[0].Detail != "dial tcp: connection refused" {
		t.Fatalf("detail = %q", report.Checks[0].Detail)
	}
	if report.Checks[1].Status != StatusUnknown {
		t.Fatalf("unknown check status = %q", report.Checks[1].Status)
	}
}

// A probe that ignores the round deadline cannot hold the report: the round
// answers without it, and says so.
func TestCheckerBoundsAProbeThatIgnoresTheDeadline(t *testing.T) {
	blocked := make(chan struct{})
	defer close(blocked)

	checker, err := NewChecker(CheckerConfig{
		Timeout: 30 * time.Millisecond,
		Checks: []Check{{
			Name:     "deaf probe",
			Critical: true,
			Run: func(context.Context) (CheckOutcome, error) {
				<-blocked // ignores the context it was given
				return CheckOutcome{Status: StatusUp}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}

	report := checker.Report(context.Background())
	if report.Checks[0].Status != StatusUnknown {
		t.Fatalf("the probe that missed the deadline is reported as %q", report.Checks[0].Status)
	}
	if !strings.Contains(report.Checks[0].Detail, "round deadline") {
		t.Fatalf("detail = %q", report.Checks[0].Detail)
	}
	if report.Status != StatusUp {
		t.Fatalf("an unanswered non-deciding check made the report %q", report.Status)
	}
}

// A reader that arrives while a round is running waits for that round and gets
// its report: it is never answered with an empty one, and the checks still run
// exactly once.
func TestCheckerWaitsForTheRoundInFlight(t *testing.T) {
	release := make(chan struct{})
	var runs atomic.Int32
	checker, err := NewChecker(CheckerConfig{
		Checks: []Check{{
			Name: "probe",
			Run: func(context.Context) (CheckOutcome, error) {
				runs.Add(1)
				<-release
				return CheckOutcome{Status: StatusUp, Detail: "checked"}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}

	first := make(chan Report, 1)
	go func() { first <- checker.Report(context.Background()) }()

	second := make(chan Report, 1)
	go func() { second <- checker.Report(context.Background()) }()

	select {
	case report := <-second:
		t.Fatalf("a reader was answered while the round was still running: %+v", report)
	case <-time.After(30 * time.Millisecond):
	}

	close(release)
	firstReport := <-first
	secondReport := <-second

	if got := runs.Load(); got != 1 {
		t.Fatalf("checks ran %d times, want 1", got)
	}
	// startRound elects whichever reader reaches the lock first, so either
	// report may be the one that ran the round (not cached) and the other the
	// one that joined it (cached). Which goroutine leads is scheduling, not
	// contract: the contract is that both readers are answered with the same
	// single round.
	if firstReport.Cached == secondReport.Cached {
		t.Fatalf("want exactly one cached report, got first.Cached=%v second.Cached=%v", firstReport.Cached, secondReport.Cached)
	}
	if len(firstReport.Checks) != 1 || firstReport.Checks[0].Detail != "checked" ||
		len(secondReport.Checks) != 1 || secondReport.Checks[0].Detail != "checked" {
		t.Fatalf("the readers did not get the round's report: %+v and %+v", firstReport, secondReport)
	}
	if !firstReport.CheckedAt.Equal(secondReport.CheckedAt) {
		t.Fatalf("the two readers were told different rounds: %s and %s", firstReport.CheckedAt, secondReport.CheckedAt)
	}
}

// Concurrent readers hitting a stale report start one round, not one each.
func TestCheckerRefreshesOnceUnderConcurrency(t *testing.T) {
	var runs atomic.Int32
	release := make(chan struct{})
	checker, err := NewChecker(CheckerConfig{
		TTL: time.Minute,
		Checks: []Check{{
			Name: "slow",
			Run: func(context.Context) (CheckOutcome, error) {
				runs.Add(1)
				<-release
				return CheckOutcome{Status: StatusUp}, nil
			},
		}},
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checker.Report(context.Background())
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := runs.Load(); got != 1 {
		t.Fatalf("checks ran %d times, want 1", got)
	}
}

// gathered renders the scraped samples of one metric family.
func gathered(t *testing.T, gatherer prometheus.Gatherer, name string) string {
	t.Helper()
	families, err := gatherer.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		parts := make([]string, 0, len(family.GetMetric()))
		for _, metric := range family.GetMetric() {
			parts = append(parts, fmt.Sprintf("%s %v", name, metric.GetGauge().GetValue()))
		}
		return strings.Join(parts, "\n")
	}
	return "<" + name + " is not exposed>"
}
