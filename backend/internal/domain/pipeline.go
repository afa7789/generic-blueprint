package domain

import "context"

// StageStatus is the outcome recorded for one pipeline stage.
type StageStatus string

const (
	// StageDone marks a stage whose output is recorded and reusable.
	StageDone StageStatus = "done"
	// StageFailed marks a stage whose last run errored. A failed stage is never
	// reused: the next run executes it again.
	StageFailed StageStatus = "failed"
)

// StageState is the recorded outcome of one pipeline stage, addressed by
// CacheKey — the fingerprint of the stage's definition version and its input.
//
// The cache key is the identity: two runs that reach the same stage with the
// same input and the same definition version share one record. That is what
// makes rerunning a pipeline reuse its completed stages and lets a restarted
// process resume from the last completed stage instead of redoing work.
type StageState struct {
	CacheKey string
	Stage    string
	Status   StageStatus
	// Output is the stage output, opaque to the store.
	Output []byte
	// Error is the failure the stage reported; empty for a done stage.
	Error string
}

// PipelineStageRepository persists per-stage pipeline state across restarts.
type PipelineStageRepository interface {
	// Get returns the recorded state of a stage cache key. ok is false when the
	// key was never computed.
	Get(ctx context.Context, cacheKey string) (state StageState, ok bool, err error)
	// Upsert records a stage outcome under its cache key, replacing any previous
	// record of that key: recording the same outcome twice leaves one record.
	Upsert(ctx context.Context, state StageState) error
}
