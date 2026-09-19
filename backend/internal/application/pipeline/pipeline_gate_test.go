package pipeline

import (
	"strings"
	"testing"

	"github.com/afa/blueprint/backend/internal/application/cache"
)

// pinnedTexts is the gate's record of what every catalog version means: for
// each "<stage>@<version>", the hash of the text that version is defined by.
var pinnedTexts = map[string]string{
	"normalize@1": "ba768b331fd86cec803be04e56ab2b3d4c0e98ef4ee4fcd4e72ad7cce61a1d1f",
	"draft@1":     "8619cfcae787b4876f5bd66ad4451a4f38ddd39f813941b14e74232851b00200",
	"render@1":    "3c110ed899dd0369e212c804fe44bdcd9e7cc33980b253835beafab0da083df9",
}

// catalogEntry resolves a "<stage>@<version>" pin against the shipped catalog.
func catalogEntry(pin string) (cache.Definition, bool) {
	name, version, ok := strings.Cut(pin, "@")
	if !ok {
		return cache.Definition{}, false
	}
	def, ok := StageCatalog[name]
	if !ok || def.Version != version {
		return cache.Definition{}, false
	}
	return def, true
}

// TestCatalogTextsArePinnedToTheirVersions is the prompt/catalog gate: a prompt
// or layout text may only change together with the version that names it,
// because that version is the version component of the stage's cache key. An
// edited text under an unchanged version would keep the old key and serve
// outputs computed from text the stage no longer runs.
//
// So this test fails when a text changes without a version bump, and when a
// version exists whose text was never pinned. The fix is to bump the version in
// StageCatalog and pin the new version here — never to edit a text in place.
func TestCatalogTextsArePinnedToTheirVersions(t *testing.T) {
	for name, def := range StageCatalog {
		pin := name + "@" + def.Version
		want, pinned := pinnedTexts[pin]
		got := cache.Hash(def.Text)
		switch {
		case !pinned:
			t.Errorf("catalog version %s has no pin: add pinnedTexts[%q] = %q", pin, pin, got)
		case got != want:
			t.Errorf("catalog %s text hashes to %s, pinned %s: the text changed without a version bump, so the stage would keep its old cache key — bump the version in StageCatalog and pin the new version", pin, got, want)
		}
	}

	for pin := range pinnedTexts {
		if _, ok := catalogEntry(pin); !ok {
			t.Errorf("pin %s does not match any catalog version: drop it, or restore the version in StageCatalog", pin)
		}
	}
}
