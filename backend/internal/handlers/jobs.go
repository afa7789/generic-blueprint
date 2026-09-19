package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/metrics"
	"github.com/afa/blueprint/backend/pkg/notify"
	kitmetrics "github.com/afa/blueprint/kit/metrics"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

// JobFunc is a function that a cron job executes.
type JobFunc func(ctx context.Context) (json.RawMessage, error)

// JobRegistry maps handler names to functions.
type JobRegistry struct {
	mu       sync.RWMutex
	handlers map[string]JobFunc
}

func NewJobRegistry() *JobRegistry {
	return &JobRegistry{handlers: make(map[string]JobFunc)}
}

func (r *JobRegistry) Register(name string, fn JobFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[name] = fn
}

func (r *JobRegistry) Get(name string) (JobFunc, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	fn, ok := r.handlers[name]
	return fn, ok
}

func (r *JobRegistry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.handlers))
	for name := range r.handlers {
		names = append(names, name)
	}
	return names
}

// JobsHandler manages cron job scheduling and execution.
type JobsHandler struct {
	jobs       domain.CronJobRepository
	executions domain.JobExecutionRepository
	registry   *JobRegistry
	scheduler  *cron.Cron
	entryMap   map[string]cron.EntryID // job ID -> cron entry ID
	ctx        context.Context         // lifecycle context for executions
	running    sync.WaitGroup          // in-flight executions, scheduled or ad-hoc
	backoff    JobBackoff              // retry schedule applied after failures
	guards     map[string]*jobGuard    // job ID -> overlap and failure state
	mu         sync.Mutex              // guards entryMap and guards

	// Reconciler: the sweep that closes executions a dead process left running.
	sweepEvery time.Duration // period between sweeps once the scheduler starts
	sweepStop  chan struct{} // closed by Stop to end the periodic sweep
	stopSweep  sync.Once     // ensures sweepStop is closed exactly once
}

// reconcileScanLimit bounds how much of a job's history one sweep scans. A run
// left running by a crash is the newest row of its job, so the limit is only
// reached by a job with an unusually long history; the next boot scans again.
const reconcileScanLimit = 500

// reconcilePageSize is how many executions one ListByJob page reads.
const reconcilePageSize = 100

// defaultSweepInterval is how often the reconciler closes stuck runs while the
// process is alive.
const defaultSweepInterval = 5 * time.Minute

// JobBackoff bounds the delay applied after a job fails. The delay doubles with
// every consecutive failure, from Base up to Max, and resets on success.
type JobBackoff struct {
	Base time.Duration
	Max  time.Duration
}

// DefaultJobBackoff is what a handler created without an explicit backoff uses:
// one minute after the first failure, doubling to a quarter of an hour.
func DefaultJobBackoff() JobBackoff {
	return JobBackoff{Base: time.Minute, Max: 15 * time.Minute}
}

// jobGuard is the per-job scheduling state: the in-flight flag that keeps two
// executions of the same job from overlapping, and the consecutive failure
// count that postpones the next run after a failure.
type jobGuard struct {
	running  bool
	failures int
	retryAt  time.Time
}

// Why a guard refused to start an execution. Both values double as the recorded
// execution status and as the metric status label.
const (
	skipOverlap = "skipped_overlap"
	skipBackoff = "skipped_backoff"
)

func normalizeSchedule(schedule string) (string, error) {
	fields := strings.Fields(schedule)
	switch len(fields) {
	case 5:
		return "0 " + strings.Join(fields, " "), nil
	case 6:
		return strings.Join(fields, " "), nil
	default:
		return "", fmt.Errorf("invalid cron schedule")
	}
}

func NewJobsHandler(jobs domain.CronJobRepository, executions domain.JobExecutionRepository, registry *JobRegistry) *JobsHandler {
	return &JobsHandler{
		jobs:       jobs,
		executions: executions,
		registry:   registry,
		scheduler:  cron.New(cron.WithSeconds()),
		entryMap:   make(map[string]cron.EntryID),
		backoff:    DefaultJobBackoff(),
		guards:     make(map[string]*jobGuard),
		ctx:        context.Background(),
		sweepEvery: defaultSweepInterval,
		sweepStop:  make(chan struct{}),
	}
}

// SetBackoff replaces the retry schedule applied after consecutive failures.
func (h *JobsHandler) SetBackoff(backoff JobBackoff) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.backoff = backoff
}

// StartScheduler loads all active jobs from the DB and starts the cron scheduler.
// The context becomes the lifecycle of every execution this handler runs; the
// process cancels it on shutdown and then calls Stop to drain.
func (h *JobsHandler) StartScheduler(ctx context.Context) error {
	h.ctx = ctx
	jobs, err := h.jobs.List(ctx)
	if err != nil {
		return fmt.Errorf("failed to load jobs: %w", err)
	}
	for _, job := range jobs {
		if !job.IsActive {
			continue
		}
		if err := h.scheduleJob(job); err != nil {
			// Log but don't abort — other jobs should still start.
			_ = err
		}
	}
	h.scheduler.Start()

	// Reconcile what a previous process left open, then keep sweeping so a run
	// that dies later is closed without waiting for the next boot.
	h.reconcileOrLog(ctx)
	go h.sweepLoop()
	return nil
}

// reconcileOrLog runs one reconcile pass and reports it on the process log,
// which is where a scheduler problem is visible when no HTTP request is.
func (h *JobsHandler) reconcileOrLog(ctx context.Context) {
	closed, err := h.reconcileRunning(ctx)
	switch {
	case err != nil:
		log.Printf("job reconciler: %v", err)
	case closed > 0:
		log.Printf("job reconciler: closed %d execution(s) left running by a previous process", closed)
	}
}

// sweepLoop reconciles on a fixed period until Stop is called or the lifecycle
// context ends.
func (h *JobsHandler) sweepLoop() {
	ticker := time.NewTicker(h.sweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-h.sweepStop:
			return
		case <-h.ctx.Done():
			return
		case <-ticker.C:
			h.reconcileOrLog(h.ctx)
		}
	}
}

// reconcileRunning closes executions left in "running". This process owns no
// execution when it boots, so every such row belongs to a run whose process
// died mid-flight and will never be updated again; the sweep closes it as
// failed rather than leaving it running forever. A job whose execution is in
// flight here is skipped — that row is live, not stuck.
//
// It returns how many executions it closed.
func (h *JobsHandler) reconcileRunning(ctx context.Context) (int, error) {
	jobs, err := h.jobs.List(ctx)
	if err != nil {
		return 0, fmt.Errorf("list jobs: %w", err)
	}
	closed := 0
	for _, job := range jobs {
		if h.inFlight(job.ID) {
			continue
		}
		n, err := h.closeRunningExecutions(ctx, job.ID)
		if err != nil {
			return closed, err
		}
		closed += n
	}
	return closed, nil
}

// inFlight reports whether an execution of jobID is running in this process.
func (h *JobsHandler) inFlight(jobID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	guard, ok := h.guards[jobID]
	return ok && guard.running
}

// closeRunningExecutions pages a job's history newest-first and closes every
// running execution it finds. The scan is bounded by reconcileScanLimit, which
// the newest-first order makes generous: a crash leaves the stuck row as the
// job's most recent execution.
func (h *JobsHandler) closeRunningExecutions(ctx context.Context, jobID string) (int, error) {
	reason := "reconciled: the process exited while this execution was running"
	closed := 0
	for offset := 0; offset < reconcileScanLimit; offset += reconcilePageSize {
		executions, total, err := h.executions.ListByJob(ctx, jobID, offset, reconcilePageSize)
		if err != nil {
			return closed, fmt.Errorf("list executions for job %s: %w", jobID, err)
		}
		for _, exec := range executions {
			if exec.Status != "running" {
				continue
			}
			now := time.Now()
			duration := int(now.Sub(exec.StartedAt).Milliseconds())
			exec.Status = "failed"
			exec.FinishedAt = &now
			exec.DurationMs = &duration
			exec.Error = &reason
			if err := h.executions.Update(ctx, &exec); err != nil {
				return closed, fmt.Errorf("close execution %s: %w", exec.ID, err)
			}
			closed++
		}
		if offset+len(executions) >= total || len(executions) == 0 {
			break
		}
	}
	return closed, nil
}

// Stop stops the scheduler and waits for in-flight executions — scheduled or
// started on demand — to finish, giving up when ctx is done.
func (h *JobsHandler) Stop(ctx context.Context) error {
	h.stopSweep.Do(func() { close(h.sweepStop) })
	h.scheduler.Stop()
	done := make(chan struct{})
	go func() {
		h.running.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runJob executes a job off the request path, tracked so Stop can wait for it.
// Every path that runs a job — scheduled, RunNow, retry — goes through the
// guard, so an overlap or a backoff can be skipped from any of them.
func (h *JobsHandler) runJob(jobID, handler string, fn JobFunc) {
	h.running.Add(1)
	defer h.running.Done()

	if skip := h.admit(jobID); skip != "" {
		h.recordSkip(jobID, handler, skip)
		return
	}

	startedAt := time.Now()
	err := h.executeJob(h.ctx, jobID, fn)
	h.release(jobID, err)

	status := "success"
	if err != nil {
		status = "failed"
	}
	metrics.CronJobRunsTotal.WithLabelValues(handler, status).Inc()
	metrics.CronJobDuration.WithLabelValues(handler).Observe(time.Since(startedAt).Seconds())
}

// admit decides whether a new execution of jobID may start and, when it may,
// marks the job in flight. It returns the reason for a refusal, or "" when the
// execution is admitted.
func (h *JobsHandler) admit(jobID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()

	guard := h.guards[jobID]
	if guard == nil {
		guard = &jobGuard{}
		h.guards[jobID] = guard
	}
	switch {
	case guard.running:
		return skipOverlap
	case time.Now().Before(guard.retryAt):
		return skipBackoff
	}
	guard.running = true
	return ""
}

// release clears the in-flight mark and applies the outcome: a failure counts up
// and postpones the next run, a success resets the count.
func (h *JobsHandler) release(jobID string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	guard, ok := h.guards[jobID]
	if !ok {
		return
	}
	guard.running = false
	if err == nil {
		guard.failures = 0
		guard.retryAt = time.Time{}
		return
	}
	guard.failures++
	guard.retryAt = time.Now().Add(backoffFor(h.backoff, guard.failures))
}

// backoffFor doubles Base with every consecutive failure, capped at Max.
func backoffFor(backoff JobBackoff, failures int) time.Duration {
	delay := backoff.Base
	for i := 1; i < failures && delay < backoff.Max; i++ {
		delay *= 2
	}
	if delay > backoff.Max {
		delay = backoff.Max
	}
	return delay
}

// recordSkip persists the execution the guard refused to start, so the reason a
// job did not run is visible next to the runs that did.
func (h *JobsHandler) recordSkip(jobID, handler, reason string) {
	now := time.Now()
	zero := 0
	exec := &domain.JobExecution{
		ID:         uuid.NewString(),
		JobID:      jobID,
		Status:     reason,
		StartedAt:  now,
		FinishedAt: &now,
		DurationMs: &zero,
		Error:      &reason,
	}
	_ = h.executions.Create(h.ctx, exec)
	metrics.CronJobRunsTotal.WithLabelValues(handler, reason).Inc()
}

// scheduleJob adds a single job to the cron scheduler.
func (h *JobsHandler) scheduleJob(job domain.CronJob) error {
	fn, ok := h.registry.Get(job.Handler)
	if !ok {
		return fmt.Errorf("handler %q not registered", job.Handler)
	}

	jobID := job.ID
	schedule, err := normalizeSchedule(job.Schedule)
	if err != nil {
		return err
	}

	entryID, err := h.scheduler.AddFunc(schedule, func() {
		h.runJob(jobID, job.Handler, fn)
	})
	if err != nil {
		return err
	}

	h.mu.Lock()
	h.entryMap[jobID] = entryID
	h.mu.Unlock()
	return nil
}

// executeJob runs a job and persists the execution record. It returns the error
// the job reported, which is what the failure backoff counts.
func (h *JobsHandler) executeJob(ctx context.Context, jobID string, fn JobFunc) error {
	exec := &domain.JobExecution{
		ID:        uuid.NewString(),
		JobID:     jobID,
		Status:    "running",
		StartedAt: time.Now(),
	}
	_ = h.executions.Create(ctx, exec)

	output, err := fn(ctx)

	now := time.Now()
	duration := int(now.Sub(exec.StartedAt).Milliseconds())
	exec.FinishedAt = &now
	exec.DurationMs = &duration
	exec.Output = output

	if err != nil {
		exec.Status = "failed"
		errStr := err.Error()
		exec.Error = &errStr
	} else {
		exec.Status = "success"
	}

	_ = h.executions.Update(ctx, exec)
	_ = h.jobs.UpdateLastRun(ctx, jobID, now, nil)
	return err
}

// ViewRefreshFunc refreshes one materialized view and returns the verdict the
// database reported: "refreshed", "fresh" (inside minInterval) or "locked"
// (another refresh already holds the view).
type ViewRefreshFunc func(ctx context.Context, view string, minInterval time.Duration) (string, error)

// MaterializedViewRefreshJob returns the scheduled job that keeps the reporting
// views fresh. refresh performs the SQL work — it calls the
// refresh_materialized_view function that migration 025 installs, which
// refreshes CONCURRENTLY: readers keep the previous snapshot while the new one
// is built, and a failure leaves that snapshot in place.
//
// Every view is attempted even when an earlier one fails, so one broken view
// does not hide the state of the others; the job then fails as a whole, which is
// what makes the scheduler back off.
func MaterializedViewRefreshJob(refresh ViewRefreshFunc, views []string, minInterval time.Duration) JobFunc {
	return func(ctx context.Context) (json.RawMessage, error) {
		verdicts := make(map[string]string, len(views))
		var failed []string

		for _, view := range views {
			startedAt := time.Now()
			verdict, err := refresh(ctx, view, minInterval)
			metrics.MatviewRefreshDuration.WithLabelValues(view).Observe(time.Since(startedAt).Seconds())

			if err != nil {
				verdict = "failed"
				failed = append(failed, fmt.Sprintf("%s: %v", view, err))
			} else if verdict == "refreshed" {
				metrics.MatviewLastSuccess.WithLabelValues(view).SetToCurrentTime()
			}
			verdicts[view] = verdict
			metrics.MatviewRefreshTotal.WithLabelValues(view, verdict).Inc()
		}

		output, _ := json.Marshal(map[string]interface{}{"views": verdicts})
		if len(failed) > 0 {
			return output, fmt.Errorf("materialized view refresh failed for %s", strings.Join(failed, "; "))
		}
		return output, nil
	}
}

// MetricsCollectorJob returns the periodic job that materializes the derived
// gauges: the collector reads them from SQL and Redis and stores what it read on
// the metrics the /metrics endpoint exposes.
//
// The job fails when a gauge could not be read — the report it returns names the
// ones that failed — so a broken query reaches the scheduler's backoff and the
// execution history instead of only the process log.
func MetricsCollectorJob(collector *kitmetrics.Collector) JobFunc {
	return func(ctx context.Context) (json.RawMessage, error) {
		report := collector.Refresh(ctx)
		output, _ := json.Marshal(report)
		if failed := report.Failed(); failed > 0 {
			return output, fmt.Errorf("%d of %d derived gauges failed to refresh", failed, len(report.Gauges))
		}
		return output, nil
	}
}

// StorageGCSweep runs one object-storage garbage-collection pass and reports
// how many objects it removed and how many it kept.
type StorageGCSweep func(ctx context.Context) (deleted, kept int, err error)

// StorageGCJob returns the retention job that purges expired objects from the
// object-storage namespaces it was wired with. The counts are recorded in the
// execution output, so the job history carries how much every run deleted; a
// failing pass fails the execution, which is what makes the scheduler back off.
func StorageGCJob(sweep StorageGCSweep) JobFunc {
	return func(ctx context.Context) (json.RawMessage, error) {
		deleted, kept, err := sweep(ctx)
		output, _ := json.Marshal(map[string]int{"deleted": deleted, "kept": kept})
		return output, err
	}
}

// NotificationRecoveryJob returns the scheduled job that reports the
// notifications which never delivered: the pending claims a dead worker may have
// dropped and the sends that failed. The receipts are the durable record; this
// sweep is what reads them back, so a drop reaches the job history instead of
// staying silent. It only reads — a notification is never re-sent here, because
// at-most-once records a failure rather than retrying the send.
//
// The scan looks past olderThan so a claim a live worker is still sending is not
// reported; a failing scan fails the execution, which is what makes the
// scheduler back off.
func NotificationRecoveryJob(store *notify.Store, olderThan time.Duration) JobFunc {
	return func(ctx context.Context) (json.RawMessage, error) {
		receipts, err := store.Undelivered(ctx, time.Now().Add(-olderThan))
		if err != nil {
			return nil, err
		}
		events := make([]map[string]string, len(receipts))
		for i, r := range receipts {
			events[i] = map[string]string{
				"event_key":  r.EventKey,
				"status":     string(r.Status),
				"recipient":  r.Recipient,
				"last_error": r.LastError,
			}
		}
		for _, r := range receipts {
			log.Printf("notify: undelivered event=%s status=%s recipient=%s last_error=%q",
				r.EventKey, r.Status, r.Recipient, r.LastError)
		}
		output, _ := json.Marshal(map[string]any{"undelivered": len(receipts), "events": events})
		return output, nil
	}
}

// unscheduleJob removes a job from the scheduler by its job ID.
func (h *JobsHandler) unscheduleJob(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if entryID, ok := h.entryMap[jobID]; ok {
		h.scheduler.Remove(entryID)
		delete(h.entryMap, jobID)
	}
}

// ---- HTTP handlers ----

// ListJobs godoc
// @Summary     List all cron jobs (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs [get]
func (h *JobsHandler) ListJobs(c *fiber.Ctx) error {
	jobs, err := h.jobs.List(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{
		"jobs":     jobs,
		"handlers": h.registry.List(),
	})
}

// CreateJob godoc
// @Summary     Create a cron job (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs [post]
func (h *JobsHandler) CreateJob(c *fiber.Ctx) error {
	var req struct {
		Name     string `json:"name"`
		Schedule string `json:"schedule"`
		Handler  string `json:"handler"`
		IsActive bool   `json:"is_active"`
	}
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}
	if req.Name == "" || req.Schedule == "" || req.Handler == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name, schedule, and handler are required")
	}
	schedule, err := normalizeSchedule(req.Schedule)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if _, ok := h.registry.Get(req.Handler); !ok {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("handler %q is not registered", req.Handler))
	}

	job := &domain.CronJob{
		ID:       uuid.NewString(),
		Name:     req.Name,
		Schedule: schedule,
		Handler:  req.Handler,
		IsActive: req.IsActive,
	}
	if err := h.jobs.Create(c.Context(), job); err != nil {
		return err
	}

	if req.IsActive {
		if err := h.scheduleJob(*job); err != nil {
			// Non-fatal: job is persisted, scheduling failed.
			return c.Status(201).JSON(fiber.Map{"job": job, "warning": err.Error()})
		}
	}
	return c.Status(201).JSON(fiber.Map{"job": job})
}

// UpdateJob godoc
// @Summary     Update a cron job (admin)
// @Tags        Admin
// @Accept      json
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/{id} [put]
func (h *JobsHandler) UpdateJob(c *fiber.Ctx) error {
	id := c.Params("id")
	job, err := h.jobs.FindByID(c.Context(), id)
	if err != nil {
		return domain.ErrNotFound
	}

	var req struct {
		Name     *string `json:"name"`
		Schedule *string `json:"schedule"`
		Handler  *string `json:"handler"`
		IsActive *bool   `json:"is_active"`
	}
	if err := c.BodyParser(&req); err != nil {
		return domain.ErrInvalidInput
	}

	if req.Handler != nil {
		if _, ok := h.registry.Get(*req.Handler); !ok {
			return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("handler %q is not registered", *req.Handler))
		}
		job.Handler = *req.Handler
	}

	reschedule := false
	if req.Name != nil {
		job.Name = *req.Name
	}
	if req.Schedule != nil {
		schedule, err := normalizeSchedule(*req.Schedule)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		job.Schedule = schedule
		reschedule = true
	}
	if req.IsActive != nil {
		job.IsActive = *req.IsActive
		reschedule = true
	}

	if err := h.jobs.Update(c.Context(), job); err != nil {
		return err
	}

	if reschedule {
		h.unscheduleJob(job.ID)
		if job.IsActive {
			if err := h.scheduleJob(*job); err != nil {
				return c.JSON(fiber.Map{"job": job, "warning": err.Error()})
			}
		}
	}
	return c.JSON(fiber.Map{"job": job})
}

// PauseJob godoc
// @Summary     Pause a cron job (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/{id}/pause [put]
func (h *JobsHandler) PauseJob(c *fiber.Ctx) error {
	id := c.Params("id")
	job, err := h.jobs.FindByID(c.Context(), id)
	if err != nil {
		return domain.ErrNotFound
	}

	job.IsActive = false
	if err := h.jobs.Update(c.Context(), job); err != nil {
		return err
	}

	h.unscheduleJob(id)
	return c.JSON(fiber.Map{"job": job})
}

// ResumeJob godoc
// @Summary     Resume a cron job (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/{id}/resume [put]
func (h *JobsHandler) ResumeJob(c *fiber.Ctx) error {
	id := c.Params("id")
	job, err := h.jobs.FindByID(c.Context(), id)
	if err != nil {
		return domain.ErrNotFound
	}

	job.IsActive = true
	if err := h.jobs.Update(c.Context(), job); err != nil {
		return err
	}

	if err := h.scheduleJob(*job); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"job": job})
}

// RunNow godoc
// @Summary     Trigger a job immediately (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/{id}/run [post]
func (h *JobsHandler) RunNow(c *fiber.Ctx) error {
	id := c.Params("id")
	job, err := h.jobs.FindByID(c.Context(), id)
	if err != nil {
		return domain.ErrNotFound
	}

	fn, ok := h.registry.Get(job.Handler)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("handler %q is not registered", job.Handler))
	}

	go h.runJob(job.ID, job.Handler, fn)
	return c.JSON(fiber.Map{"message": "job triggered"})
}

// ListExecutions godoc
// @Summary     List job execution history (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/{id}/executions [get]
func (h *JobsHandler) ListExecutions(c *fiber.Ctx) error {
	id := c.Params("id")
	page, limit, offset := paginate(c)

	executions, total, err := h.executions.ListByJob(c.Context(), id, offset, limit)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{
		"executions": executions,
		"total":      total,
		"page":       page,
		"limit":      limit,
	})
}

// RetryExecution godoc
// @Summary     Retry a failed job execution (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/{id}/executions/{eid}/retry [post]
func (h *JobsHandler) RetryExecution(c *fiber.Ctx) error {
	jobID := c.Params("id")
	eid := c.Params("eid")

	_, err := h.executions.FindByID(c.Context(), eid)
	if err != nil {
		return domain.ErrNotFound
	}

	job, err := h.jobs.FindByID(c.Context(), jobID)
	if err != nil {
		return domain.ErrNotFound
	}

	fn, ok := h.registry.Get(job.Handler)
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("handler %q is not registered", job.Handler))
	}

	go h.runJob(job.ID, job.Handler, fn)
	return c.JSON(fiber.Map{"message": "retry triggered"})
}

// DeleteJob godoc
// @Summary     Delete a cron job (admin)
// @Tags        Admin
// @Security    BearerAuth
// @Router      /admin/jobs/{id} [delete]
func (h *JobsHandler) DeleteJob(c *fiber.Ctx) error {
	id := c.Params("id")

	h.unscheduleJob(id)

	if err := h.jobs.Delete(c.Context(), id); err != nil {
		return err
	}
	return c.SendStatus(204)
}

// ListHandlers godoc
// @Summary     List registered job handlers (admin)
// @Tags        Admin
// @Produce     json
// @Security    BearerAuth
// @Router      /admin/jobs/handlers [get]
func (h *JobsHandler) ListHandlers(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"handlers": h.registry.List()})
}
