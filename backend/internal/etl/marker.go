package etl

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// Marker is the progress marker of an import: a small JSON sidecar beside the
// source that records how many data rows a run has committed.
//
// It is written after the batch it describes is committed and replaced
// atomically, so a crash can only ever leave the marker behind the data, never
// ahead of it. Being behind is safe (the next run replays a few rows, and the
// upsert absorbs them); being ahead would skip rows, which is why the order is
// commit-then-advance.
type Marker struct {
	path  string
	state markerState
}

// markerState is the on-disk form. It keys on the source name so a sidecar
// left over from another file cannot skip part of a new one.
type markerState struct {
	Source    string    `json:"source"`
	Encoding  Encoding  `json:"encoding"`
	Rows      int       `json:"rows"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OpenMarker loads the marker at path. A missing file is an empty marker
// rather than an error: the first run of an import has nothing to resume from.
func OpenMarker(path string) (*Marker, error) {
	m := &Marker{path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return m, nil
		}
		return nil, fmt.Errorf("read marker %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &m.state); err != nil {
		return nil, fmt.Errorf("parse marker %s: %w", path, err)
	}
	return m, nil
}

// Rows reports how many data rows an earlier run committed for source. A
// marker that belongs to another source reports zero.
func (m *Marker) Rows(source string) int {
	if m == nil || m.state.Source != source {
		return 0
	}
	return m.state.Rows
}

// Advance records rows as the committed row count for source, replacing the
// previous marker atomically so a reader never sees a half-written file.
func (m *Marker) Advance(source string, rows int, encoding Encoding) error {
	state := markerState{Source: source, Encoding: encoding, Rows: rows, UpdatedAt: time.Now().UTC()}
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode marker: %w", err)
	}
	data = append(data, '\n')

	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write marker %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, m.path); err != nil {
		return fmt.Errorf("replace marker %s: %w", m.path, err)
	}
	m.state = state
	return nil
}
