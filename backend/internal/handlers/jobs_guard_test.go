package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/metrics"
	kitmetrics "github.com/afa/blueprint/kit/metrics"
)

// guardExecutions records what the scheduler wrote, so a test can observe the
// executions the guard refused to start next to the ones that ran.
type guardExecutions struct {
	domain.JobExecutionRepository
	mu   sync.Mutex
	rows []*domain.JobExecution
}

func (r *guardExecutions) Create(_ context.Context, exec *domain.JobExecution) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, exec)
	return nil
}

func (r *guardExecutions) Update(_ context.Context, exec *domain.JobExecution) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, exec)
	return nil
}

// statuses returns every recorded execution status in order.
func (r *guardExecutions) statuses() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.rows))
	for _, row := range r.rows {
		out = append(out, row.Status)
	}
	return out
}

func (r *guardExecutions) hasStatus(status string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, row := range r.rows {
		if row.Status == status {
			return true
		}
	}
	return false
}

// Two overlapping triggers of the same job must not run together: the second one
// is refused while the first is in flight.
func TestJobsHandlerSkipsOverlappingExecution(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var calls int32

	registry := NewJobRegistry()
	registry.Register("slow", func(context.Context) (json.RawMessage, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			started <- struct{}{}
		}
		<-release
		return json.RawMessage(`{"ok":true}`), nil
	})

	executions := &guardExecutions{}
	h := NewJobsHandler(stubCronRepo{}, executions, registry)
	fn, _ := registry.Get("slow")

	go h.runJob("job-overlap", "slow", fn)
	<-started

	skips := testutil.ToFloat64(metrics.CronJobRunsTotal.WithLabelValues("slow", skipOverlap))
	// The overlapping trigger runs on this goroutine and must return immediately
	// without entering the handler.
	h.runJob("job-overlap", "slow", fn)

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("handler ran %d times while an execution was in flight, want 1", got)
	}
	if !executions.hasStatus(skipOverlap) {
		t.Fatalf("the refused execution was not recorded, statuses: %v", executions.statuses())
	}
	if got := testutil.ToFloat64(metrics.CronJobRunsTotal.WithLabelValues("slow", skipOverlap)); got != skips+1 {
		t.Fatalf("skipped_overlap metric is %v, want %v", got, skips+1)
	}

	close(release)
	if err := h.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

// A job that failed is not retried immediately: the next trigger inside the
// backoff window is refused, and the window grows with consecutive failures.
func TestJobsHandlerBacksOffAfterFailure(t *testing.T) {
	var calls int32
	var failing atomic.Bool
	failing.Store(true)

	registry := NewJobRegistry()
	registry.Register("flaky", func(context.Context) (json.RawMessage, error) {
		atomic.AddInt32(&calls, 1)
		if failing.Load() {
			return nil, errors.New("upstream unavailable")
		}
		return json.RawMessage(`{"ok":true}`), nil
	})

	executions := &guardExecutions{}
	h := NewJobsHandler(stubCronRepo{}, executions, registry)
	h.SetBackoff(JobBackoff{Base: 40 * time.Millisecond, Max: 80 * time.Millisecond})
	fn, _ := registry.Get("flaky")

	h.runJob("job-backoff", "flaky", fn) // fails, opens the window
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("handler calls = %d, want 1", got)
	}

	h.runJob("job-backoff", "flaky", fn) // inside the window
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("handler ran again inside the backoff window (calls = %d)", got)
	}
	if !executions.hasStatus(skipBackoff) {
		t.Fatalf("the backed-off execution was not recorded, statuses: %v", executions.statuses())
	}

	time.Sleep(80 * time.Millisecond)
	failing.Store(false)
	h.runJob("job-backoff", "flaky", fn) // window elapsed
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("handler calls = %d after the window elapsed, want 2", got)
	}

	h.runJob("job-backoff", "flaky", fn) // success reset the window
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("handler calls = %d after a success, want 3 (backoff must reset)", got)
	}
}

// The collector job materializes the derived gauges, reports each one in its
// output, and fails when a read failed so the scheduler backs off.
func TestMetricsCollectorJobRefreshesGauges(t *testing.T) {
	registry := prometheus.NewRegistry()
	collector, err := kitmetrics.NewCollector(kitmetrics.CollectorConfig{
		Registerer: registry,
		Gauges: []kitmetrics.Gauge{
			{
				Name: "blueprint_test_collector_readable",
				Help: "Gauge the test can read",
				Read: func(context.Context) ([]kitmetrics.Sample, error) {
					return []kitmetrics.Sample{{Value: 7}}, nil
				},
			},
			{
				Name: "blueprint_test_collector_broken",
				Help: "Gauge whose query fails",
				Read: func(context.Context) ([]kitmetrics.Sample, error) {
					return nil, errors.New("relation \"orders\" does not exist")
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("new collector: %v", err)
	}

	output, err := MetricsCollectorJob(collector)(context.Background())
	if err == nil {
		t.Fatal("a gauge that failed to read must fail the job")
	}
	if !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("error %q does not say how many gauges failed", err)
	}

	var report kitmetrics.RefreshReport
	if err := json.Unmarshal(output, &report); err != nil {
		t.Fatalf("unmarshal output %s: %v", output, err)
	}
	if report.Failed() != 1 {
		t.Fatalf("the report does not carry the failed gauge: %+v", report.Gauges)
	}
	if got := scrapedGauge(t, registry, "blueprint_test_collector_readable"); got != 7 {
		t.Fatalf("the gauge was not updated by the job, scrape shows %v", got)
	}
}

// A refresh that fails backs the job off: the next trigger inside the window is
// refused, and both outcomes are visible in the execution history.
func TestMaterializedViewRefreshJobBacksOffAfterFailure(t *testing.T) {
	registry := NewJobRegistry()
	registry.Register("views.refresh", MaterializedViewRefreshJob(
		func(context.Context, string, time.Duration) (string, error) {
			return "", errors.New("could not refresh the view")
		},
		[]string{"mv_orders_daily"},
		time.Minute,
	))

	executions := &guardExecutions{}
	h := NewJobsHandler(stubCronRepo{}, executions, registry)
	h.SetBackoff(JobBackoff{Base: 50 * time.Millisecond, Max: 50 * time.Millisecond})
	fn, _ := registry.Get("views.refresh")

	h.runJob("job-refresh", "views.refresh", fn)
	if !executions.hasStatus("failed") {
		t.Fatalf("the failed refresh was not recorded, statuses: %v", executions.statuses())
	}

	h.runJob("job-refresh", "views.refresh", fn)
	if !executions.hasStatus(skipBackoff) {
		t.Fatalf("the refresh was not backed off, statuses: %v", executions.statuses())
	}
}

// scrapedGauge returns the value of one unlabeled gauge in a registry.
func scrapedGauge(t *testing.T, gatherer prometheus.Gatherer, name string) float64 {
	t.Helper()
	families, err := gatherer.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		if samples := family.GetMetric(); len(samples) == 1 {
			return samples[0].GetGauge().GetValue()
		}
	}
	t.Fatalf("gauge %s is not exposed", name)
	return 0
}

// The refresh job reports the verdict of every view, counts it, and fails as a
// whole so the scheduler backs off — while a failing view keeps its previous
// snapshot (the loop still attempts the remaining views).
func TestMaterializedViewRefreshJobReportsPerViewOutcome(t *testing.T) {
	views := []string{"guard_mv_ok", "guard_mv_fresh", "guard_mv_locked", "guard_mv_broken"}
	refresh := func(_ context.Context, view string, minInterval time.Duration) (string, error) {
		if minInterval != time.Minute {
			t.Errorf("refresh called with minInterval %s, want 1m", minInterval)
		}
		switch view {
		case "guard_mv_broken":
			return "", errors.New("relation \"guard_mv_broken\" does not exist")
		case "guard_mv_fresh":
			return "fresh", nil
		case "guard_mv_locked":
			return "locked", nil
		default:
			return "refreshed", nil
		}
	}

	refreshedBefore := testutil.ToFloat64(metrics.MatviewRefreshTotal.WithLabelValues("guard_mv_ok", "refreshed"))
	failedBefore := testutil.ToFloat64(metrics.MatviewRefreshTotal.WithLabelValues("guard_mv_broken", "failed"))

	output, err := MaterializedViewRefreshJob(refresh, views, time.Minute)(context.Background())
	if err == nil {
		t.Fatal("a failed view must fail the job so the scheduler applies the backoff")
	}
	if !strings.Contains(err.Error(), "guard_mv_broken") {
		t.Fatalf("error %q does not name the failing view", err)
	}

	var report struct {
		Views map[string]string `json:"views"`
	}
	if err := json.Unmarshal(output, &report); err != nil {
		t.Fatalf("unmarshal output %s: %v", output, err)
	}
	for view, want := range map[string]string{
		"guard_mv_ok":     "refreshed",
		"guard_mv_fresh":  "fresh",
		"guard_mv_locked": "locked",
		"guard_mv_broken": "failed",
	} {
		if report.Views[view] != want {
			t.Errorf("view %s reported %q, want %q", view, report.Views[view], want)
		}
	}

	if got := testutil.ToFloat64(metrics.MatviewRefreshTotal.WithLabelValues("guard_mv_ok", "refreshed")); got != refreshedBefore+1 {
		t.Errorf("refreshed metric is %v, want %v", got, refreshedBefore+1)
	}
	if got := testutil.ToFloat64(metrics.MatviewRefreshTotal.WithLabelValues("guard_mv_broken", "failed")); got != failedBefore+1 {
		t.Errorf("failed metric is %v, want %v", got, failedBefore+1)
	}
	if got := testutil.ToFloat64(metrics.MatviewLastSuccess.WithLabelValues("guard_mv_ok")); got == 0 {
		t.Error("the last-success timestamp of a refreshed view was not set")
	}
	if got := testutil.ToFloat64(metrics.MatviewLastSuccess.WithLabelValues("guard_mv_fresh")); got != 0 {
		t.Errorf("a skip updated the last-success timestamp (%v)", got)
	}
}
