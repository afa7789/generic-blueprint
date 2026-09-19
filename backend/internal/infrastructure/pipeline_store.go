package infrastructure

import (
	"context"
	"errors"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ---- Pipeline stage state ----

type pipelineStageRepo struct {
	pool  *pgxpool.Pool
	table string
}

// NewPipelineStageRepo returns the durable per-stage pipeline store: the stage
// state a pipeline resumes from after the process that started it restarted
// (migration 033).
func NewPipelineStageRepo(pool *pgxpool.Pool) domain.PipelineStageRepository {
	return &pipelineStageRepo{pool: pool, table: "pipeline_stage_states"}
}

func (r *pipelineStageRepo) Get(ctx context.Context, cacheKey string) (domain.StageState, bool, error) {
	state := domain.StageState{}
	err := r.pool.QueryRow(ctx,
		`SELECT cache_key,stage,status,output,error FROM `+r.table+` WHERE cache_key=$1`, cacheKey).
		Scan(&state.CacheKey, &state.Stage, &state.Status, &state.Output, &state.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StageState{}, false, nil
	}
	if err != nil {
		return domain.StageState{}, false, err
	}
	return state, true, nil
}

func (r *pipelineStageRepo) Upsert(ctx context.Context, state domain.StageState) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO `+r.table+`(cache_key,stage,status,output,error)
		 VALUES($1,$2,$3,$4,$5)
		 ON CONFLICT (cache_key) DO UPDATE SET
		   stage=$2,status=$3,output=$4,error=$5,updated_at=NOW()`,
		state.CacheKey, state.Stage, state.Status, state.Output, state.Error)
	return err
}
