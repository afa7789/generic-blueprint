package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
)

// stubCronRepo and stubExecutionRepo implement just enough of the job
// repositories for the shutdown tests; the embedded interfaces make the unused
// methods panic if a test ever reaches them.
type stubCronRepo struct {
	domain.CronJobRepository
	jobs []domain.CronJob
}

func (s stubCronRepo) List(context.Context) ([]domain.CronJob, error) { return s.jobs, nil }

func (stubCronRepo) UpdateLastRun(context.Context, string, time.Time, *time.Time) error { return nil }

func (stubCronRepo) Update(context.Context, *domain.CronJob) error { return nil }

type stubExecutionRepo struct {
	domain.JobExecutionRepository
}

func (stubExecutionRepo) Create(context.Context, *domain.JobExecution) error { return nil }
func (stubExecutionRepo) Update(context.Context, *domain.JobExecution) error { return nil }

func blockingJob(started chan<- struct{}, release <-chan struct{}) JobFunc {
	return func(context.Context) (json.RawMessage, error) {
		close(started)
		<-release
		return json.RawMessage(`{}`), nil
	}
}

func TestJobsHandlerStopWaitsForRunningJob(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	registry := NewJobRegistry()
	registry.Register("slow", blockingJob(started, release))
	h := NewJobsHandler(stubCronRepo{}, stubExecutionRepo{}, registry)
	if err := h.StartScheduler(context.Background()); err != nil {
		t.Fatalf("start scheduler: %v", err)
	}

	fn, _ := registry.Get("slow")
	go h.runJob("job-1", "test", fn)
	<-started

	stopped := make(chan error, 1)
	go func() { stopped <- h.Stop(context.Background()) }()

	select {
	case err := <-stopped:
		t.Fatalf("Stop returned while a job was still running (err=%v)", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("stop after the job finished: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return after the running job finished")
	}
}

func TestJobsHandlerStopRespectsDeadline(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	registry := NewJobRegistry()
	registry.Register("stuck", blockingJob(started, release))
	h := NewJobsHandler(stubCronRepo{}, stubExecutionRepo{}, registry)
	if err := h.StartScheduler(context.Background()); err != nil {
		t.Fatalf("start scheduler: %v", err)
	}

	fn, _ := registry.Get("stuck")
	go h.runJob("job-1", "test", fn)
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := h.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop with an elapsed deadline: got %v, want context.DeadlineExceeded", err)
	}
}

func TestJobsHandlerExecutionsUseLifecycleContext(t *testing.T) {
	jobCtx := make(chan context.Context, 1)
	registry := NewJobRegistry()
	registry.Register("observe", func(ctx context.Context) (json.RawMessage, error) {
		jobCtx <- ctx
		return json.RawMessage(`{}`), nil
	})

	lifecycle, cancel := context.WithCancel(context.Background())
	h := NewJobsHandler(stubCronRepo{}, stubExecutionRepo{}, registry)
	if err := h.StartScheduler(lifecycle); err != nil {
		t.Fatalf("start scheduler: %v", err)
	}

	fn, _ := registry.Get("observe")
	go h.runJob("job-1", "test", fn)

	select {
	case got := <-jobCtx:
		cancel()
		select {
		case <-got.Done():
		case <-time.After(time.Second):
			t.Fatal("job context was not cancelled together with the lifecycle context")
		}
	case <-time.After(time.Second):
		t.Fatal("job did not run")
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
}
