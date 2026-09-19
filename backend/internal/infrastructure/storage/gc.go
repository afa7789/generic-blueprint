package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/afa/blueprint/backend/internal/domain"
)

// GarbageCollector purges expired objects from the object-storage namespaces
// nothing else is responsible for: the staging namespaces BlobStore writes to
// before an upload is released (incoming/ for bytes the browser staged but
// never committed, quarantine/ for blobs committed but never released).
//
// Retention is age-based and the age is the object's own modification time, so
// the collector needs neither a database nor a refcount to run. It only ever
// touches the prefixes it was given.
//
// Refcount debt (deliberate, documented): released blobs under public/ are
// referenced by rows in other tables (brand kit, blog covers, ...). Nothing
// counts those references, so age alone cannot prove a public object is an
// orphan; deleting a referenced one would break every link to it. The collector
// must therefore not be pointed at public/ until a reference source exists —
// then delete by age only when the reference count is zero.
type GarbageCollector struct {
	store     domain.ObjectStore
	prefixes  []string
	retention time.Duration
}

// NewGarbageCollector builds a collector over store for the given key prefixes.
// An object survives until its modification time is older than retention.
func NewGarbageCollector(store domain.ObjectStore, prefixes []string, retention time.Duration) *GarbageCollector {
	return &GarbageCollector{store: store, prefixes: prefixes, retention: retention}
}

// Sweep deletes every object under the configured prefixes that is older than
// the retention window and reports how many it removed and how many it kept.
//
// One failed deletion does not abort the pass: the remaining objects are still
// swept, and the error is returned so the cron execution fails (which is what
// makes the scheduler back off) while the count of what it did remove is still
// reported.
func (g *GarbageCollector) Sweep(ctx context.Context) (deleted, kept int, err error) {
	if g.store == nil {
		return 0, 0, fmt.Errorf("storage: garbage collector has no store: %w", domain.ErrObjectInvalidInput)
	}
	cutoff := time.Now().Add(-g.retention)
	for _, prefix := range g.prefixes {
		objects, lerr := g.store.List(ctx, prefix)
		if lerr != nil {
			return deleted, kept, fmt.Errorf("storage: list %s: %w", prefix, lerr)
		}
		for _, obj := range objects {
			if obj.ModTime.After(cutoff) {
				kept++
				continue
			}
			if derr := g.store.Delete(ctx, obj.Key); derr != nil {
				return deleted, kept, fmt.Errorf("storage: delete %s: %w", obj.Key, derr)
			}
			deleted++
		}
	}
	return deleted, kept, nil
}
