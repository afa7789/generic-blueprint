// Package pipeline runs an ordered list of stages where each stage's output is
// addressed by a versioned fingerprint. A stage whose key already has a
// recorded outcome is not run again: rerunning the same input reuses the
// completed stages, and a process that restarts mid-run picks up from the last
// completed stage.
package pipeline

import (
	"context"
	"errors"
	"fmt"

	"github.com/afa/blueprint/backend/internal/application/cache"
	"github.com/afa/blueprint/backend/internal/domain"
)

// StageFunc runs one stage. It receives the stage input — the run input for the
// first stage, the previous stage's output for every later one — and the
// stage's versioned definition from the catalog.
//
// Run must be a deterministic function of (in, def): the pipeline records its
// output under the key of that pair and reuses it instead of calling Run again.
type StageFunc func(ctx context.Context, in []byte, def cache.Definition) ([]byte, error)

// Stage is one ordered unit of a Pipeline. Name must be unique in the pipeline
// and governed by the version catalog the pipeline runs with.
type Stage struct {
	Name string
	Run  StageFunc
}

// Pipeline runs a fixed list of stages in order, reusing the recorded output of
// every stage whose cache key is unchanged. A pipeline holds no run state of
// its own: everything that survives a restart lives in its store, so a new
// Pipeline over the same store resumes where the previous one stopped.
type Pipeline struct {
	stages  []Stage
	catalog cache.Catalog
	store   domain.PipelineStageRepository
}

// New builds a pipeline from ordered stages, the catalog that pins each stage's
// definition version, and the store that keeps per-stage state.
func New(stages []Stage, catalog cache.Catalog, store domain.PipelineStageRepository) (*Pipeline, error) {
	if len(stages) == 0 {
		return nil, errors.New("pipeline: at least one stage is required")
	}
	if store == nil {
		return nil, errors.New("pipeline: a stage store is required")
	}
	seen := make(map[string]bool, len(stages))
	for _, stage := range stages {
		if stage.Name == "" {
			return nil, errors.New("pipeline: a stage has no name")
		}
		if seen[stage.Name] {
			return nil, fmt.Errorf("pipeline: duplicate stage %q", stage.Name)
		}
		seen[stage.Name] = true
		if stage.Run == nil {
			return nil, fmt.Errorf("pipeline: stage %q has no run function", stage.Name)
		}
		if _, ok := catalog[stage.Name]; !ok {
			return nil, fmt.Errorf("pipeline: stage %q is not in the version catalog", stage.Name)
		}
	}
	return &Pipeline{stages: stages, catalog: catalog, store: store}, nil
}

// Result is what a run reports: every stage it reached, in order, and the
// pipeline output.
type Result struct {
	Stages []StageResult
	// Output is the output of the last stage. It is nil when a stage failed.
	Output []byte
}

// StageResult is the outcome of one stage of a run. Reused reports whether the
// stage was served from the store instead of being executed; a reused stage
// carries the recorded output and the same cache key an execution would have.
type StageResult struct {
	Stage    string
	CacheKey string
	Reused   bool
	Output   []byte
}

// StageError attributes a pipeline failure to the stage that produced it: the
// failing stage is Stage, and Unwrap reaches the error that stage reported.
type StageError struct {
	Stage string
	Err   error
}

func (e *StageError) Error() string {
	return fmt.Sprintf("pipeline stage %q: %v", e.Stage, e.Err)
}

// Unwrap exposes the error the stage reported, so errors.Is/As answer for it.
func (e *StageError) Unwrap() error { return e.Err }

// Run executes the pipeline over input and returns its output. Every stage
// whose cache key already holds a done outcome is reused; the rest execute in
// order. A failing stage ends the run — later stages do not run — and the
// returned error is a *StageError naming it. The Result holds the stages that
// completed before the failure.
//
// Two runs that race on the same stage key both execute it; the store keeps the
// last write, which is the same outcome because Run is deterministic.
func (p *Pipeline) Run(ctx context.Context, input []byte) (*Result, error) {
	res := &Result{}
	current := input
	for _, stage := range p.stages {
		def := p.catalog[stage.Name]
		key := cache.Fingerprint(def.Version, stage.Name, string(current))

		state, ok, err := p.store.Get(ctx, key)
		if err != nil {
			return res, fmt.Errorf("pipeline: read stage %q from the store: %w", stage.Name, err)
		}
		if ok && state.Status == domain.StageDone {
			res.Stages = append(res.Stages, StageResult{
				Stage: stage.Name, CacheKey: key, Reused: true, Output: state.Output,
			})
			current = state.Output
			continue
		}

		out, err := stage.Run(ctx, current, def)
		if err != nil {
			stageErr := &StageError{Stage: stage.Name, Err: err}
			if saveErr := p.store.Upsert(ctx, domain.StageState{
				CacheKey: key,
				Stage:    stage.Name,
				Status:   domain.StageFailed,
				Error:    err.Error(),
			}); saveErr != nil {
				return res, errors.Join(stageErr, fmt.Errorf("pipeline: record failure of stage %q: %w", stage.Name, saveErr))
			}
			res.Stages = append(res.Stages, StageResult{Stage: stage.Name, CacheKey: key})
			return res, stageErr
		}
		if err := p.store.Upsert(ctx, domain.StageState{
			CacheKey: key,
			Stage:    stage.Name,
			Status:   domain.StageDone,
			Output:   out,
		}); err != nil {
			return res, fmt.Errorf("pipeline: record stage %q: %w", stage.Name, err)
		}
		res.Stages = append(res.Stages, StageResult{Stage: stage.Name, CacheKey: key, Output: out})
		current = out
	}
	res.Output = current
	return res, nil
}
