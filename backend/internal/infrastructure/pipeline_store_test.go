//go:build integration

package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/afa/blueprint/backend/internal/application/cache"
	"github.com/afa/blueprint/backend/internal/application/pipeline"
	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// scratchPipelineStore is the real Postgres store over a table this test owns,
// so the database-backed half of the suite never touches a shared table.
type scratchPipelineStore struct {
	domain.PipelineStageRepository
	pool  *pgxpool.Pool
	table string
}

// newScratchPipelineStore skips unless TEST_DATABASE_URL points at a throwaway
// PostgreSQL instance, and creates the migration-033 schema for this test.
func newScratchPipelineStore(t *testing.T) *scratchPipelineStore {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping the database-backed pipeline store test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		t.Skipf("Postgres is unreachable: %v", err)
	}
	t.Cleanup(pool.Close)

	table := "pipeline_scratch_" + strings.ReplaceAll(strings.ToLower(t.Name()), "/", "_")
	// Mirrors migration 033_create_pipeline_stage_states.
	schema := fmt.Sprintf(`CREATE TABLE %s (
		cache_key  CHAR(64)     PRIMARY KEY,
		stage      VARCHAR(120) NOT NULL,
		status     VARCHAR(20)  NOT NULL CHECK (status IN ('done', 'failed')),
		output     BYTEA,
		error      TEXT         NOT NULL DEFAULT '',
		updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW())`, table)
	if _, err := pool.Exec(context.Background(), "DROP TABLE IF EXISTS "+table); err != nil {
		t.Fatalf("drop %s: %v", table, err)
	}
	if _, err := pool.Exec(context.Background(), schema); err != nil {
		t.Fatalf("create %s: %v", table, err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP TABLE IF EXISTS "+table); err != nil {
			t.Errorf("drop %s: %v", table, err)
		}
	})
	return &scratchPipelineStore{
		PipelineStageRepository: &pipelineStageRepo{pool: pool, table: table},
		pool:                    pool,
		table:                   table,
	}
}

func (s *scratchPipelineStore) rows(t *testing.T) int {
	t.Helper()
	var rows int
	if err := s.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+s.table).Scan(&rows); err != nil {
		t.Fatalf("count %s: %v", s.table, err)
	}
	return rows
}

// traced returns a stage func that records its call and, when fail is set,
// reports it instead of producing an output.
func traced(ran *[]string, name string, fail error) pipeline.StageFunc {
	return func(_ context.Context, in []byte, def cache.Definition) ([]byte, error) {
		*ran = append(*ran, name)
		if fail != nil {
			return nil, fail
		}
		return []byte(fmt.Sprintf("%s@%s(%s)", name, def.Version, in)), nil
	}
}

// A pipeline whose process dies mid-run resumes from the durable store: a new
// repository instance over the same table continues from the last completed
// stage, and the completed stages are not executed again.
func TestPipelineStoreResumesAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	store := newScratchPipelineStore(t)
	broken := errors.New("worker died mid-render")

	var ran []string
	stages := []pipeline.Stage{
		{Name: pipeline.StageNormalize, Run: traced(&ran, pipeline.StageNormalize, nil)},
		{Name: pipeline.StageDraft, Run: traced(&ran, pipeline.StageDraft, nil)},
		{Name: pipeline.StageRender, Run: traced(&ran, pipeline.StageRender, broken)},
	}

	res, err := mustRunPipeline(t, stages, pipeline.StageCatalog, store, []byte("brief"))
	var stageErr *pipeline.StageError
	if !errors.As(err, &stageErr) || stageErr.Stage != pipeline.StageRender {
		t.Fatalf("interrupted run error = %v, want a StageError for %q", err, pipeline.StageRender)
	}
	if got := strings.Join(ran, ","); got != "normalize,draft,render" {
		t.Fatalf("interrupted run executed %s, want every stage up to the failure", got)
	}
	if rows := store.rows(t); rows != 3 {
		t.Fatalf("store holds %d rows after the interrupted run, want 3", rows)
	}
	failed, ok, err := store.Get(ctx, res.Stages[2].CacheKey)
	if err != nil || !ok {
		t.Fatalf("failed stage state: ok=%v err=%v", ok, err)
	}
	if failed.Status != domain.StageFailed || failed.Error != broken.Error() {
		t.Fatalf("stored failed state = %+v, want the stage error", failed)
	}

	// The restart: a new store object over the same table, with a render that
	// works. It must continue from the last completed stage.
	ran = nil
	restarted := &pipelineStageRepo{pool: store.pool, table: store.table}
	stages[2].Run = traced(&ran, pipeline.StageRender, nil)
	res, err = mustRunPipeline(t, stages, pipeline.StageCatalog, restarted, []byte("brief"))
	if err != nil {
		t.Fatalf("resumed run: %v", err)
	}
	if got := strings.Join(ran, ","); got != "render" {
		t.Fatalf("resumed run executed %s, want only render", got)
	}
	t.Logf("resumed run executed %v of %d stages", ran, len(res.Stages))
	if want := "render@1(draft@1(normalize@1(brief)))"; string(res.Output) != want {
		t.Fatalf("resumed run output = %q, want %q", res.Output, want)
	}
	if rows := store.rows(t); rows != 3 {
		t.Fatalf("store holds %d rows after the resume, want the failed row overwritten in place", rows)
	}

	// A third run over the same input executes nothing at all.
	ran = nil
	res, err = mustRunPipeline(t, stages, pipeline.StageCatalog, restarted, []byte("brief"))
	if err != nil {
		t.Fatalf("third run: %v", err)
	}
	if len(ran) != 0 {
		t.Fatalf("third run executed %v, want every stage reused", ran)
	}
	for _, stage := range res.Stages {
		if !stage.Reused {
			t.Errorf("stage %q was not reused from the store", stage.Stage)
		}
	}
}

func mustRunPipeline(t *testing.T, stages []pipeline.Stage, catalog cache.Catalog, store domain.PipelineStageRepository, in []byte) (*pipeline.Result, error) {
	t.Helper()
	p, err := pipeline.New(stages, catalog, store)
	if err != nil {
		t.Fatalf("new pipeline: %v", err)
	}
	return p.Run(context.Background(), in)
}
