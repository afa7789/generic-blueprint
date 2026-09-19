package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
)

// reconcileExecutions serves a per-job history to the reconciler, newest first,
// and records the rows it closed.
type reconcileExecutions struct {
	domain.JobExecutionRepository
	byJob   map[string][]domain.JobExecution
	updates map[string]*domain.JobExecution
}

func (r *reconcileExecutions) ListByJob(_ context.Context, jobID string, offset, limit int) ([]domain.JobExecution, int, error) {
	rows := r.byJob[jobID]
	total := len(rows)
	if offset >= total {
		return nil, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return rows[offset:end], total, nil
}

func (r *reconcileExecutions) Update(_ context.Context, exec *domain.JobExecution) error {
	if r.updates == nil {
		r.updates = make(map[string]*domain.JobExecution)
	}
	r.updates[exec.ID] = exec
	return nil
}

func (r *reconcileExecutions) updated(id string) (*domain.JobExecution, bool) {
	exec, ok := r.updates[id]
	return exec, ok
}

// A run left in "running" by the process that died mid-flight is closed by the
// reconciler, and closed as failed — not left running forever.
func TestJobsHandlerReconcilesRunLeftRunning(t *testing.T) {
	executions := &reconcileExecutions{byJob: map[string][]domain.JobExecution{
		"job-1": {
			{ID: "stuck", JobID: "job-1", Status: "running", StartedAt: time.Now().Add(-time.Hour)},
			{ID: "finished", JobID: "job-1", Status: "success"},
		},
	}}
	h := NewJobsHandler(stubCronRepo{jobs: []domain.CronJob{{ID: "job-1", Handler: "noop"}}}, executions, NewJobRegistry())

	closed, err := h.reconcileRunning(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if closed != 1 {
		t.Fatalf("reconcile closed %d executions, want 1", closed)
	}
	stuck, ok := executions.updated("stuck")
	if !ok {
		t.Fatal("the run left running was not reconciled")
	}
	if stuck.Status == "running" {
		t.Fatal("the reconciled run is still reported as running")
	}
	if stuck.Status != "failed" || stuck.FinishedAt == nil || stuck.DurationMs == nil || stuck.Error == nil {
		t.Fatalf("reconciled run is not a complete failed record: %+v", stuck)
	}
	if _, ok := executions.updated("finished"); ok {
		t.Fatal("a finished execution was rewritten")
	}
}

// The reconciliation happens at boot, without an admin action: starting the
// scheduler is what closes the run and removes it from the running set.
func TestJobsHandlerStartSchedulerReconcilesRunLeftRunning(t *testing.T) {
	executions := &reconcileExecutions{byJob: map[string][]domain.JobExecution{
		"job-1": {{ID: "stuck", JobID: "job-1", Status: "running", StartedAt: time.Now().Add(-time.Minute)}},
	}}
	registry := NewJobRegistry()
	registry.Register("noop", func(context.Context) (json.RawMessage, error) { return json.RawMessage(`{}`), nil })
	h := NewJobsHandler(
		stubCronRepo{jobs: []domain.CronJob{{ID: "job-1", Handler: "noop", Schedule: "*/5 * * * *", IsActive: true}}},
		executions, registry,
	)

	if err := h.StartScheduler(context.Background()); err != nil {
		t.Fatalf("start scheduler: %v", err)
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}

	stuck, ok := executions.updated("stuck")
	if !ok || stuck.Status == "running" {
		t.Fatalf("boot did not reconcile the run: updated=%+v ok=%v", stuck, ok)
	}
}

// The sweep never closes a job whose execution is in flight in this process:
// that row is live, not stuck.
func TestJobsHandlerReconcileSkipsInFlightJob(t *testing.T) {
	executions := &reconcileExecutions{byJob: map[string][]domain.JobExecution{
		"job-1": {{ID: "live", JobID: "job-1", Status: "running"}},
	}}
	h := NewJobsHandler(stubCronRepo{jobs: []domain.CronJob{{ID: "job-1", Handler: "noop"}}}, executions, NewJobRegistry())
	h.guards["job-1"] = &jobGuard{running: true}

	closed, err := h.reconcileRunning(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if closed != 0 {
		t.Fatalf("reconcile closed %d in-flight executions, want 0", closed)
	}
	if _, ok := executions.updated("live"); ok {
		t.Fatal("an in-flight execution was closed")
	}
}

// The retention job records the per-run counts and fails the execution when the
// sweep failed, so the backoff and the history see it.
func TestStorageGCJobRecordsCountsAndFailsOnError(t *testing.T) {
	output, err := StorageGCJob(func(context.Context) (int, int, error) { return 3, 7, nil })(context.Background())
	if err != nil {
		t.Fatalf("clean sweep: %v", err)
	}
	var counts map[string]int
	if err := json.Unmarshal(output, &counts); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if counts["deleted"] != 3 || counts["kept"] != 7 {
		t.Fatalf("recorded counts = %v, want deleted=3 kept=7", counts)
	}

	output, err = StorageGCJob(func(context.Context) (int, int, error) { return 1, 0, errors.New("unreachable") })(context.Background())
	if err == nil {
		t.Fatal("a failing sweep must fail the execution")
	}
	counts = nil
	if err := json.Unmarshal(output, &counts); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if counts["deleted"] != 1 {
		t.Fatalf("counts from the failing sweep were dropped: %v", counts)
	}
}
