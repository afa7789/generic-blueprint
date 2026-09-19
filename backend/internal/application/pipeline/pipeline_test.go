package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/afa/blueprint/backend/internal/application/cache"
	"github.com/afa/blueprint/backend/internal/domain"
)

// callLog records the stages that actually executed, which is what tells a
// reused stage apart from one that was re-run.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, name)
}

func (l *callLog) taken() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.calls...)
}

func (l *callLog) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = nil
}

// traceStage records its call and returns "<name>@<version>(<input>)": the
// output depends on the input and on the definition version, which is exactly
// what the stage's cache key covers.
func traceStage(log *callLog, name string) StageFunc {
	return func(_ context.Context, in []byte, def cache.Definition) ([]byte, error) {
		log.add(name)
		return []byte(fmt.Sprintf("%s@%s(%s)", name, def.Version, in)), nil
	}
}

func contentStages(log *callLog) []Stage {
	return []Stage{
		{Name: StageNormalize, Run: traceStage(log, StageNormalize)},
		{Name: StageDraft, Run: traceStage(log, StageDraft)},
		{Name: StageRender, Run: traceStage(log, StageRender)},
	}
}

func mustNew(t *testing.T, stages []Stage, catalog cache.Catalog, store domain.PipelineStageRepository) *Pipeline {
	t.Helper()
	p, err := New(stages, catalog, store)
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	return p
}

func reusedFlags(t *testing.T, res *Result) []bool {
	t.Helper()
	flags := make([]bool, 0, len(res.Stages))
	for _, stage := range res.Stages {
		flags = append(flags, stage.Reused)
	}
	return flags
}

// Rerunning the pipeline over the same input reuses every completed stage: a
// new Pipeline object over the same store executes nothing.
func TestPipelineReusesCompletedStagesOnRerun(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	log := &callLog{}
	stages := contentStages(log)

	first, err := mustNew(t, stages, StageCatalog, store).Run(ctx, []byte("brief"))
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if got := log.taken(); strings.Join(got, ",") != StageNormalize+","+StageDraft+","+StageRender {
		t.Fatalf("first run executed %v, want every stage in order", got)
	}
	if want := "render@1(draft@1(normalize@1(brief)))"; string(first.Output) != want {
		t.Fatalf("first run output = %q, want %q", first.Output, want)
	}

	log.reset()
	second, err := mustNew(t, stages, StageCatalog, store).Run(ctx, []byte("brief"))
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if got := log.taken(); len(got) != 0 {
		t.Fatalf("rerun with the same input executed %v, want no stage", got)
	}
	t.Logf("rerun executed %d of %d stages; reuse=%v", len(log.taken()), len(second.Stages), reusedFlags(t, second))
	for _, stage := range second.Stages {
		if !stage.Reused {
			t.Errorf("stage %q was not reused", stage.Stage)
		}
	}
	if string(second.Output) != string(first.Output) {
		t.Errorf("reused run output = %q, want %q", second.Output, first.Output)
	}
}

// A run interrupted midway resumes from the last completed stage: the stages
// already recorded are not executed again, only the interrupted one and what
// follows it.
func TestPipelineResumesFromLastCompletedStage(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	log := &callLog{}
	interrupted := errors.New("process died mid-render")

	stages := contentStages(log)
	stages[2].Run = func(_ context.Context, _ []byte, _ cache.Definition) ([]byte, error) {
		log.add(StageRender)
		return nil, interrupted
	}

	res, err := mustNew(t, stages, StageCatalog, store).Run(ctx, []byte("brief"))
	var stageErr *StageError
	if !errors.As(err, &stageErr) || stageErr.Stage != StageRender {
		t.Fatalf("interrupted run error = %v, want a StageError for %q", err, StageRender)
	}
	if got := log.taken(); strings.Join(got, ",") != StageNormalize+","+StageDraft+","+StageRender {
		t.Fatalf("interrupted run executed %v, want every stage up to the failure", got)
	}
	if res.Output != nil {
		t.Fatalf("interrupted run output = %q, want none", res.Output)
	}

	// The restart: a new pipeline over the same store, with the interruption
	// gone. It must continue from the last completed stage, not redo the run.
	log.reset()
	resumed := contentStages(log)
	res, err = mustNew(t, resumed, StageCatalog, store).Run(ctx, []byte("brief"))
	if err != nil {
		t.Fatalf("resumed run: %v", err)
	}
	if got := log.taken(); strings.Join(got, ",") != StageRender {
		t.Fatalf("resumed run executed %v, want only %q", got, StageRender)
	}
	t.Logf("resumed run executed %v; reuse=%v", log.taken(), reusedFlags(t, res))
	if flags := reusedFlags(t, res); len(flags) != 3 || !flags[0] || !flags[1] || flags[2] {
		t.Fatalf("resumed run reuse = %v, want the two completed stages reused", flags)
	}
	if want := "render@1(draft@1(normalize@1(brief)))"; string(res.Output) != want {
		t.Fatalf("resumed run output = %q, want %q", res.Output, want)
	}
}

// A failing stage fails the pipeline, the error is attributed to that stage,
// the stages after it never run, and the stage is executed again on the next
// run instead of being served from the store.
func TestPipelineFailureIsAttributedToItsStage(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	log := &callLog{}
	unavailable := errors.New("llm unavailable")

	stages := contentStages(log)
	stages[1].Run = func(_ context.Context, _ []byte, _ cache.Definition) ([]byte, error) {
		log.add(StageDraft)
		return nil, unavailable
	}

	res, err := mustNew(t, stages, StageCatalog, store).Run(ctx, []byte("brief"))
	var stageErr *StageError
	if !errors.As(err, &stageErr) {
		t.Fatalf("run error = %v, want a StageError", err)
	}
	if stageErr.Stage != StageDraft {
		t.Errorf("failure attributed to %q, want %q", stageErr.Stage, StageDraft)
	}
	if !errors.Is(err, unavailable) {
		t.Errorf("run error = %v, want it to wrap the stage error", err)
	}
	if !strings.Contains(err.Error(), `"`+StageDraft+`"`) {
		t.Errorf("run error = %q, want it to name the failing stage", err)
	}
	t.Logf("failure attributed to %q; stages executed: %v", stageErr.Stage, log.taken())
	if got := log.taken(); strings.Join(got, ",") != StageNormalize+","+StageDraft {
		t.Errorf("run executed %v, want it to stop at the failing stage", got)
	}
	if flags := reusedFlags(t, res); len(flags) != 2 || flags[0] || flags[1] {
		t.Errorf("run reuse = %v, want the failing stage not reused", flags)
	}

	// The failure is recorded under the failed stage's key, not as a done stage.
	state, ok, err := store.Get(ctx, res.Stages[1].CacheKey)
	if err != nil || !ok {
		t.Fatalf("failed stage state: ok=%v err=%v", ok, err)
	}
	if state.Status != domain.StageFailed || state.Error != unavailable.Error() {
		t.Fatalf("recorded state = %+v, want a failed record naming the stage error", state)
	}

	log.reset()
	if _, err := mustNew(t, stages, StageCatalog, store).Run(ctx, []byte("brief")); err == nil {
		t.Fatal("the retried run succeeded, want it to fail on the same stage again")
	}
	if got := log.taken(); strings.Join(got, ",") != StageDraft {
		t.Errorf("retried run executed %v, want the failed stage executed again", got)
	}
}

// Bumping one stage's catalog version invalidates that stage and everything
// downstream of its changed output, and leaves the stages before it cached.
func TestVersionBumpInvalidatesOnlyTheAffectedStages(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	log := &callLog{}
	stages := contentStages(log)

	if _, err := mustNew(t, stages, StageCatalog, store).Run(ctx, []byte("brief")); err != nil {
		t.Fatalf("first run: %v", err)
	}

	log.reset()
	bumped := cache.Catalog{
		StageNormalize: StageCatalog[StageNormalize],
		StageDraft:     {Version: "2", Text: StageCatalog[StageDraft].Text},
		StageRender:    StageCatalog[StageRender],
	}
	res, err := mustNew(t, stages, bumped, store).Run(ctx, []byte("brief"))
	if err != nil {
		t.Fatalf("run after version bump: %v", err)
	}
	if got := log.taken(); strings.Join(got, ",") != StageDraft+","+StageRender {
		t.Fatalf("run after version bump executed %v, want %q and %q", got, StageDraft, StageRender)
	}
	if flags := reusedFlags(t, res); len(flags) != 3 || !flags[0] || flags[1] || flags[2] {
		t.Fatalf("reuse after version bump = %v, want only %q reused", flags, StageNormalize)
	}
	if !strings.Contains(string(res.Output), "draft@2") {
		t.Fatalf("output = %q, want the bumped version to have produced a new draft", res.Output)
	}
}

// A stage runs with its versioned definition from the catalog, so the prompt or
// layout text a stage sends is the text the gate pinned to the version its
// cache key is built from.
func TestStageRunsWithItsCatalogDefinition(t *testing.T) {
	var seen cache.Definition
	stage := Stage{Name: StageDraft, Run: func(_ context.Context, _ []byte, def cache.Definition) ([]byte, error) {
		seen = def
		return []byte("draft"), nil
	}}

	if _, err := mustNew(t, []Stage{stage}, StageCatalog, NewMemoryStore()).Run(context.Background(), []byte("brief")); err != nil {
		t.Fatalf("run: %v", err)
	}
	if seen != StageCatalog[StageDraft] {
		t.Fatalf("stage ran with %+v, want the catalog definition %+v", seen, StageCatalog[StageDraft])
	}
}

// A stage the catalog does not govern never runs, and neither does a pipeline
// built without one.
func TestNewRejectsStagesWithoutADefinition(t *testing.T) {
	store := NewMemoryStore()
	run := traceStage(&callLog{}, StageDraft)

	cases := []struct {
		name    string
		stages  []Stage
		catalog cache.Catalog
		want    string
	}{
		{
			name:    "no stages",
			catalog: StageCatalog,
			want:    "at least one stage",
		},
		{
			name:    "stage missing from the catalog",
			stages:  []Stage{{Name: "unknown", Run: run}},
			catalog: StageCatalog,
			want:    "not in the version catalog",
		},
		{
			name:    "duplicate stage name",
			stages:  []Stage{{Name: StageDraft, Run: run}, {Name: StageDraft, Run: run}},
			catalog: StageCatalog,
			want:    "duplicate stage",
		},
		{
			name:    "stage without a run function",
			stages:  []Stage{{Name: StageDraft}},
			catalog: StageCatalog,
			want:    "no run function",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(tc.stages, tc.catalog, store)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("New error = %v, want it to mention %q", err, tc.want)
			}
		})
	}

	if _, err := New([]Stage{{Name: StageDraft, Run: run}}, StageCatalog, nil); err == nil {
		t.Fatal("New with no store succeeded, want an error")
	}
}
