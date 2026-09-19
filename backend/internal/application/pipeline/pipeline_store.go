package pipeline

import (
	"context"
	"slices"
	"sync"

	"github.com/afa/blueprint/backend/internal/domain"
)

// MemoryStore keeps stage state in process memory. It is the store for a caller
// that runs a pipeline inside one process — tests and single-process consumers.
// A consumer that must resume across a restart uses a durable store instead
// (the Postgres implementation of domain.PipelineStageRepository).
type MemoryStore struct {
	mu     sync.Mutex
	states map[string]domain.StageState
}

// NewMemoryStore returns an empty in-memory stage store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{states: make(map[string]domain.StageState)}
}

// Get returns the state recorded under cacheKey, or ok=false when the key was
// never computed.
func (m *MemoryStore) Get(_ context.Context, cacheKey string) (domain.StageState, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, ok := m.states[cacheKey]
	if !ok {
		return domain.StageState{}, false, nil
	}
	return cloneStageState(state), true, nil
}

// Upsert records a stage outcome under its cache key, replacing any record of
// the same key.
func (m *MemoryStore) Upsert(_ context.Context, state domain.StageState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[state.CacheKey] = cloneStageState(state)
	return nil
}

// cloneStageState detaches the stored output from the caller's slice, so a
// stage that reuses its buffer cannot rewrite what the store recorded.
func cloneStageState(state domain.StageState) domain.StageState {
	state.Output = slices.Clone(state.Output)
	return state
}
