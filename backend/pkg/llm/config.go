package llm

import (
	"context"
	"sync"
)

// FeatureConfig is the resolved LLM configuration of one feature.
type FeatureConfig struct {
	Feature      string
	Provider     string
	Model        string
	SystemPrompt string
	Temperature  float64
	MaxTokens    int
}

// ConfigStore reads the database overrides of the feature configs.
type ConfigStore interface {
	// FeatureConfigs returns every override row keyed by feature.
	FeatureConfigs(ctx context.Context) (map[string]FeatureConfig, error)
}

// ConfigManager resolves a feature's config: the in-code default, overridden by
// the database row when one exists. The resolved set is cached; Reload replaces
// the cache without a restart, which is what makes a panel edit take effect
// immediately.
type ConfigManager struct {
	mu       sync.RWMutex
	defaults map[string]FeatureConfig
	store    ConfigStore
	cache    map[string]FeatureConfig
}

// NewConfigManager builds a manager from the code defaults and loads the stored
// overrides up front, so a Get straight after construction already resolves
// them: a panel row stored before boot is live without a Reload call. A nil
// store means no overrides and Get always returns the default.
//
// A store failure leaves the code defaults in place and is returned for the
// caller to log — a config read that failed must not make the manager
// unbuildable. Reload stays the refresh path for an edit made while running.
func NewConfigManager(ctx context.Context, defaults map[string]FeatureConfig, store ConfigStore) (*ConfigManager, error) {
	m := &ConfigManager{
		defaults: make(map[string]FeatureConfig, len(defaults)),
		store:    store,
		cache:    map[string]FeatureConfig{},
	}
	for k, v := range defaults {
		v.Feature = k
		m.defaults[k] = v
	}
	if err := m.Reload(ctx); err != nil {
		return m, err
	}
	return m, nil
}

// Get returns the resolved config of feature. Without an override the in-code
// default is used; an unknown feature returns a zero config with its name set.
func (m *ConfigManager) Get(feature string) FeatureConfig {
	m.mu.RLock()
	cfg, ok := m.cache[feature]
	m.mu.RUnlock()
	if ok {
		return cfg
	}
	if def, ok := m.defaults[feature]; ok {
		return def
	}
	return FeatureConfig{Feature: feature}
}

// Reload re-reads the overrides and swaps the cache. It never fails on a store
// error that leaves the previous cache usable.
func (m *ConfigManager) Reload(ctx context.Context) error {
	if m.store == nil {
		return nil
	}
	overrides, err := m.store.FeatureConfigs(ctx)
	if err != nil {
		return err
	}
	merged := make(map[string]FeatureConfig, len(m.defaults)+len(overrides))
	for k, v := range m.defaults {
		merged[k] = v
	}
	for k, v := range overrides {
		v.Feature = k
		merged[k] = v
	}
	m.mu.Lock()
	m.cache = merged
	m.mu.Unlock()
	return nil
}
