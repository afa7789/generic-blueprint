package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kitstorage "github.com/afa/blueprint/kit/storage"

	"github.com/afa/blueprint/backend/internal/infrastructure/storage"
)

// The retention sweep deletes only objects older than the window: an expired
// staging object goes, a fresh one stays, and a prefix the collector was not
// given (public/) is never touched even when it is old.
func TestGarbageCollectorDeletesExpiredKeepsFresh(t *testing.T) {
	root := t.TempDir()
	store, err := kitstorage.NewLocalStore(kitstorage.LocalConfig{Root: root})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	ctx := context.Background()

	for _, key := range []string{"incoming/expired", "incoming/fresh", "public/referenced"} {
		if err := store.Put(ctx, key, strings.NewReader("x"), "application/octet-stream"); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	// Age the expired staging object and the public object past the window; the
	// fresh one keeps the mtime Put just wrote.
	old := time.Now().Add(-48 * time.Hour)
	for _, key := range []string{"incoming/expired", "public/referenced"} {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(key)), old, old); err != nil {
			t.Fatalf("age %s: %v", key, err)
		}
	}

	gc := storage.NewGarbageCollector(store, []string{"incoming/"}, 24*time.Hour)
	deleted, kept, err := gc.Sweep(ctx)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if deleted != 1 || kept != 1 {
		t.Fatalf("sweep reported deleted=%d kept=%d, want 1 deleted and 1 kept", deleted, kept)
	}
	if _, err := os.Stat(filepath.Join(root, "incoming", "expired")); !os.IsNotExist(err) {
		t.Fatalf("expired object survived the sweep (stat err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(root, "incoming", "fresh")); err != nil {
		t.Fatalf("fresh object was deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "public", "referenced")); err != nil {
		t.Fatalf("a prefix outside the configured ones was swept: %v", err)
	}
}
