package etl

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// fakeSink is an in-memory destination that upholds the Upserter contract:
// a row that already exists under its key is rewritten, never duplicated.
type fakeSink struct {
	rows map[string][]string
	// failOnCall makes the nth batch fail, which is how an interrupted import
	// is reproduced without a database.
	failOnCall int
	calls      int
}

func newFakeSink() *fakeSink {
	return &fakeSink{rows: make(map[string][]string)}
}

func (f *fakeSink) Upsert(_ context.Context, rows [][]string) (int, int, error) {
	f.calls++
	if f.calls == f.failOnCall {
		return 0, 0, errors.New("sink refused the batch")
	}
	inserted := 0
	for _, row := range rows {
		if _, ok := f.rows[row[0]]; !ok {
			inserted++
		}
		f.rows[row[0]] = slices.Clone(row)
	}
	return inserted, len(rows) - inserted, nil
}

func (f *fakeSink) keys() []string {
	keys := make([]string, 0, len(f.rows))
	for key := range f.rows {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

var peopleTable = Table{
	Name:    "people",
	Columns: []string{"id", "nome"},
	Keys:    []string{"id"},
}

const peopleSource = "people.csv"

// TestImportDecodesLegacyEncoding is the non-UTF8 contract: a Latin-1 file
// with accented names reaches the sink as correct UTF-8 text.
func TestImportDecodesLegacyEncoding(t *testing.T) {
	sink := newFakeSink()
	source := latin1(t, "id,nome\n1,João Gonçalves\n2,Conceição Alves\n3,José Ávila\n")

	report, err := Import(context.Background(), bytes.NewReader(source), Options{
		Table:     peopleTable,
		Sink:      sink,
		Source:    peopleSource,
		HeaderRow: true,
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if report.Encoding != Windows1252 {
		t.Errorf("encoding = %q, want %q", report.Encoding, Windows1252)
	}
	if report.Inserted != 3 || report.Rows != 3 {
		t.Errorf("report = %+v, want 3 inserted rows", report)
	}
	want := map[string]string{"1": "João Gonçalves", "2": "Conceição Alves", "3": "José Ávila"}
	for id, name := range want {
		if got := sink.rows[id][1]; got != name {
			t.Errorf("row %s name = %q, want %q", id, got, name)
		}
	}
}

// The importer must hand the sink rows it owns: the CSV reader reuses its
// record buffer, so a batch held by the sink would otherwise lose its rows.
func TestImportRowsSurviveBatching(t *testing.T) {
	sink := newFakeSink()
	source := []byte("id,nome\n1,Ana\n2,Bruno\n3,Carla\n4,Diego\n")

	report, err := Import(context.Background(), bytes.NewReader(source), Options{
		Table:     peopleTable,
		Sink:      sink,
		Source:    peopleSource,
		HeaderRow: true,
		BatchSize: 2,
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if report.Batches != 2 {
		t.Errorf("batches = %d, want 2", report.Batches)
	}
	if got := sink.keys(); !slices.Equal(got, []string{"1", "2", "3", "4"}) {
		t.Errorf("sink rows = %v, want 4 rows", got)
	}
	if got := sink.rows["4"][1]; got != "Diego" {
		t.Errorf("last row name = %q, want %q (rows lost their buffer)", got, "Diego")
	}
}

// Re-running an import over the same source inserts nothing, and skipping the
// rows the marker already committed keeps a resume from reprocessing them.
func TestImportResumesFromMarker(t *testing.T) {
	marker, err := OpenMarker(t.TempDir() + "/people.marker")
	if err != nil {
		t.Fatalf("open marker: %v", err)
	}
	source := []byte("id,nome\n1,Ana\n2,Bruno\n3,Carla\n4,Diego\n5,Elza\n6,Fabio\n")

	first := newFakeSink()
	report, err := Import(context.Background(), bytes.NewReader(source), Options{
		Table:     peopleTable,
		Sink:      first,
		Source:    peopleSource,
		HeaderRow: true,
		BatchSize: 2,
		Marker:    marker,
	})
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if report.Inserted != 6 || marker.Rows(peopleSource) != 6 {
		t.Fatalf("first run = %+v, marker rows = %d, want 6", report, marker.Rows(peopleSource))
	}

	reloaded, err := OpenMarker(marker.path)
	if err != nil {
		t.Fatalf("reopen marker: %v", err)
	}
	second := newFakeSink()
	report, err = Import(context.Background(), bytes.NewReader(source), Options{
		Table:     peopleTable,
		Sink:      second,
		Source:    peopleSource,
		HeaderRow: true,
		BatchSize: 2,
		Marker:    reloaded,
		Resume:    true,
	})
	if err != nil {
		t.Fatalf("resumed import: %v", err)
	}
	if report.Skipped != 6 || report.Rows != 0 {
		t.Errorf("resumed run = %+v, want 6 skipped and 0 processed", report)
	}
	if second.calls != 0 {
		t.Errorf("resumed run called the sink %d times, want 0", second.calls)
	}
}

// An interrupted run must leave the marker behind the data, never ahead of
// it: the batch that failed is replayed by the next run.
func TestImportMarkerNeverOutrunsCommittedRows(t *testing.T) {
	path := t.TempDir() + "/people.marker"
	marker, err := OpenMarker(path)
	if err != nil {
		t.Fatalf("open marker: %v", err)
	}
	source := []byte("id,nome\n1,Ana\n2,Bruno\n3,Carla\n4,Diego\n")

	interrupted := newFakeSink()
	interrupted.failOnCall = 2
	report, err := Import(context.Background(), bytes.NewReader(source), Options{
		Table:     peopleTable,
		Sink:      interrupted,
		Source:    peopleSource,
		HeaderRow: true,
		BatchSize: 2,
		Marker:    marker,
	})
	if err == nil {
		t.Fatal("import succeeded, want the second batch to fail")
	}
	if report.Inserted != 2 {
		t.Errorf("interrupted run committed %d rows, want 2", report.Inserted)
	}

	reloaded, err := OpenMarker(path)
	if err != nil {
		t.Fatalf("reopen marker: %v", err)
	}
	if got := reloaded.Rows(peopleSource); got != 2 {
		t.Fatalf("marker rows = %d, want 2", got)
	}

	// The retry starts at the failed batch and finishes the file; the rows the
	// first run committed are neither reprocessed nor lost.
	retry := newFakeSink()
	report, err = Import(context.Background(), bytes.NewReader(source), Options{
		Table:     peopleTable,
		Sink:      retry,
		Source:    peopleSource,
		HeaderRow: true,
		BatchSize: 2,
		Marker:    reloaded,
		Resume:    true,
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if report.Skipped != 2 || report.Inserted != 2 || report.Rows != 2 {
		t.Errorf("retry = %+v, want 2 skipped and 2 inserted", report)
	}
}

// A marker that records more rows than the source has means the file was
// replaced: the run stops instead of silently importing a prefix.
func TestImportRefusesMarkerBeyondSource(t *testing.T) {
	path := t.TempDir() + "/people.marker"
	marker, err := OpenMarker(path)
	if err != nil {
		t.Fatalf("open marker: %v", err)
	}
	if err := marker.Advance(peopleSource, 10, UTF8); err != nil {
		t.Fatalf("advance marker: %v", err)
	}

	_, err = Import(context.Background(), bytes.NewReader([]byte("id,nome\n1,Ana\n")), Options{
		Table:     peopleTable,
		Sink:      newFakeSink(),
		Source:    peopleSource,
		HeaderRow: true,
		Marker:    marker,
		Resume:    true,
	})
	if err == nil || !strings.Contains(err.Error(), "remove the marker") {
		t.Fatalf("error = %v, want a marker/source mismatch", err)
	}
}

// A marker written for another file must not skip part of this one.
func TestMarkerIgnoresAnotherSource(t *testing.T) {
	marker, err := OpenMarker(t.TempDir() + "/people.marker")
	if err != nil {
		t.Fatalf("open marker: %v", err)
	}
	if err := marker.Advance("other.csv", 10, UTF8); err != nil {
		t.Fatalf("advance marker: %v", err)
	}
	if got := marker.Rows(peopleSource); got != 0 {
		t.Errorf("marker rows for %s = %d, want 0", peopleSource, got)
	}
}

func TestImportReportsHeaderMismatch(t *testing.T) {
	_, err := Import(context.Background(), strings.NewReader("id,sobrenome\n1,Ana\n"), Options{
		Table:     peopleTable,
		Sink:      newFakeSink(),
		Source:    peopleSource,
		HeaderRow: true,
	})
	if err == nil || !strings.Contains(err.Error(), `no column "nome"`) {
		t.Fatalf("error = %v, want a missing column report", err)
	}
}

func TestTableValidation(t *testing.T) {
	tests := []struct {
		name  string
		table Table
	}{
		{"no name", Table{Columns: []string{"id"}, Keys: []string{"id"}}},
		{"no columns", Table{Name: "people"}},
		{"no keys", Table{Name: "people", Columns: []string{"id"}}},
		{"key not a column", Table{Name: "people", Columns: []string{"id", "nome"}, Keys: []string{"email"}}},
		{"whole row is the key", Table{Name: "people", Columns: []string{"id"}, Keys: []string{"id"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.table.validate(); err == nil {
				t.Fatal("validate accepted an unusable table")
			}
		})
	}
}
