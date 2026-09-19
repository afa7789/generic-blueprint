package llm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/afa/blueprint/backend/pkg/llm"
)

// mutableConfigStore is the fake database behind the config manager; flipping
// its map is what a panel edit does.
type mutableConfigStore struct {
	rows     map[string]llm.FeatureConfig
	failNext bool
}

func (s *mutableConfigStore) FeatureConfigs(context.Context) (map[string]llm.FeatureConfig, error) {
	if s.failNext {
		return nil, errors.New("db down")
	}
	return s.rows, nil
}

// codeDefaults is the in-code fallback set the production composition passes.
func codeDefaults() map[string]llm.FeatureConfig {
	return map[string]llm.FeatureConfig{
		"blog": {Model: "gpt-4o-mini", SystemPrompt: "code default"},
		"chat": {Model: "gpt-4o", SystemPrompt: "chat default"},
	}
}

func newTestManager(t *testing.T, store llm.ConfigStore) *llm.ConfigManager {
	t.Helper()
	manager, err := llm.NewConfigManager(context.Background(), codeDefaults(), store)
	if err != nil {
		t.Fatalf("construct: %v", err)
	}
	return manager
}

// The stored row must be resolvable straight after construction: production
// builds the manager at boot and never calls Reload, so a load deferred to
// Reload leaves the panel's override dead at runtime.
func TestConfigManager_StoredOverrideIsLiveAfterConstruction(t *testing.T) {
	store := &mutableConfigStore{rows: map[string]llm.FeatureConfig{
		"blog": {Model: "gpt-4o", SystemPrompt: "panel prompt"},
	}}
	manager := newTestManager(t, store)

	cfg := manager.Get("blog")
	if cfg.Model != "gpt-4o" || cfg.SystemPrompt != "panel prompt" {
		t.Fatalf("the stored override is not live without a Reload: %+v", cfg)
	}
	if cfg.Feature != "blog" {
		t.Fatalf("expected the feature name to be filled in, got %+v", cfg)
	}
}

func TestConfigManager_UsesCodeDefaultWithoutOverride(t *testing.T) {
	store := &mutableConfigStore{rows: map[string]llm.FeatureConfig{}}
	manager := newTestManager(t, store)

	cfg := manager.Get("blog")
	if cfg.Model != "gpt-4o-mini" || cfg.SystemPrompt != "code default" {
		t.Fatalf("expected the code default, got %+v", cfg)
	}
}

func TestConfigManager_NilStoreServesCodeDefaults(t *testing.T) {
	manager, err := llm.NewConfigManager(context.Background(), codeDefaults(), nil)
	if err != nil {
		t.Fatalf("construct without a store: %v", err)
	}
	if cfg := manager.Get("blog"); cfg.Model != "gpt-4o-mini" {
		t.Fatalf("expected the code default without a store, got %+v", cfg)
	}
}

func TestConfigManager_PanelEditTakesEffectAfterReloadWithoutRestart(t *testing.T) {
	store := &mutableConfigStore{rows: map[string]llm.FeatureConfig{}}
	manager := newTestManager(t, store)

	if cfg := manager.Get("blog"); cfg.Model != "gpt-4o-mini" {
		t.Fatalf("expected the code default first, got %+v", cfg)
	}

	// The panel writes an override and the manager reloads.
	store.rows["blog"] = llm.FeatureConfig{Model: "gpt-4o", SystemPrompt: "panel prompt"}
	if err := manager.Reload(context.Background()); err != nil {
		t.Fatalf("reload: %v", err)
	}
	cfg := manager.Get("blog")
	if cfg.Model != "gpt-4o" || cfg.SystemPrompt != "panel prompt" {
		t.Fatalf("the override did not take effect without a restart: %+v", cfg)
	}
	if cfg.Feature != "blog" {
		t.Fatalf("expected the feature name to be filled in, got %+v", cfg)
	}

	// The override shadows one feature only; another keeps its code default.
	if other := manager.Get("chat"); other.Model != "gpt-4o" || other.SystemPrompt != "chat default" {
		t.Fatalf("expected the chat code default to survive the reload, got %+v", other)
	}
	// A feature nobody configured resolves to a zero config named after itself.
	if unknown := manager.Get("nobody"); unknown.Feature != "nobody" || unknown.Model != "" {
		t.Fatalf("unknown feature should resolve to a zero default, got %+v", unknown)
	}
}

func TestConfigManager_ReloadFailureKeepsWorkingConfig(t *testing.T) {
	store := &mutableConfigStore{rows: map[string]llm.FeatureConfig{}}
	manager := newTestManager(t, store)

	store.rows["blog"] = llm.FeatureConfig{Model: "gpt-4o"}
	if err := manager.Reload(context.Background()); err != nil {
		t.Fatalf("reload: %v", err)
	}
	store.failNext = true
	if err := manager.Reload(context.Background()); err == nil {
		t.Fatal("expected the store failure to surface")
	}
	if cfg := manager.Get("blog"); cfg.Model != "gpt-4o" {
		t.Fatalf("a failed reload must leave the previous config in place, got %+v", cfg)
	}
}

func TestConfigManager_ConstructionToleratesStoreFailure(t *testing.T) {
	store := &mutableConfigStore{rows: map[string]llm.FeatureConfig{}, failNext: true}
	manager, err := llm.NewConfigManager(context.Background(), codeDefaults(), store)
	if err == nil {
		t.Fatal("expected the store failure to surface at construction")
	}
	if cfg := manager.Get("blog"); cfg.Model != "gpt-4o-mini" {
		t.Fatalf("a failed load must leave the code default in place, got %+v", cfg)
	}
}
