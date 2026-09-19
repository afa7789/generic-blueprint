// Package etl imports delimited exports into Postgres in a streaming,
// repeatable way.
//
// A legacy export is a file that is too large to hold in memory, whose
// encoding is whatever the exporting tool happened to emit, and whose import
// may be interrupted or simply run twice by an operator. Import therefore
//
//   - reads the source as a stream, one record at a time, and commits rows in
//     fixed size batches instead of buffering the whole file;
//   - detects the encoding of the stream (UTF-8 with or without a byte order
//     mark, falling back to Windows-1252 for anything that is not valid
//     UTF-8) and transcodes it to UTF-8 before parsing;
//   - delegates the write to an Upserter that must be idempotent per row, which
//     is what makes a re-run insert no duplicates;
//   - advances an optional progress Marker only after the batch it describes
//     has been committed, so an interrupted run resumes at the last committed
//     row and a re-run never replays work the marker already records.
//
// The last two properties are independent on purpose: the marker makes a
// re-run cheap, the upsert makes it correct even when the marker is missing,
// stale or deliberately ignored.
package etl

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
)

// DefaultBatchSize is the number of rows committed per transaction when
// Options.BatchSize is not set. It bounds both the memory the importer holds
// and how much work an interrupted run has to replay.
const DefaultBatchSize = 500

// inputBufferSize is the read buffer in front of the source. It is large
// enough that encoding detection sees a representative probe without seeking.
const inputBufferSize = 64 << 10

// Table names the destination of an import: the columns the source provides,
// in order, and the subset of them that identifies a row.
type Table struct {
	// Name is the destination table, unqualified (search_path applies).
	Name string
	// Columns are the destination columns, in the order the importer passes
	// values to the sink.
	Columns []string
	// Keys is the conflict target of the upsert: the columns that identify an
	// existing row. It must be a proper subset of Columns, because the upsert
	// updates the remaining ones.
	Keys []string
}

// validate rejects a table description the upsert statement cannot be built
// from, before any source byte is read.
func (t Table) validate() error {
	switch {
	case t.Name == "":
		return errors.New("etl: table name is required")
	case len(t.Columns) == 0:
		return errors.New("etl: table needs at least one column")
	case len(t.Keys) == 0:
		return errors.New("etl: table needs at least one key column")
	}
	for _, key := range t.Keys {
		if !slices.Contains(t.Columns, key) {
			return fmt.Errorf("etl: key column %q is not one of the table columns", key)
		}
	}
	if len(t.Keys) == len(t.Columns) {
		return fmt.Errorf("etl: table %s has no column left to update; the conflict target cannot be the whole row", t.Name)
	}
	return nil
}

// Upserter is the destination of an import. Upsert writes one batch, which
// must be atomic, and reports how many rows it created and how many it
// updated. Calling it twice with the same rows must leave the destination
// unchanged: that is the property the importer relies on to be safe to re-run.
type Upserter interface {
	Upsert(ctx context.Context, rows [][]string) (inserted, updated int, err error)
}

// Report is the outcome of one import run.
type Report struct {
	// Source is the name Options.Source recorded for the stream.
	Source string
	// Encoding is the encoding the stream was decoded from.
	Encoding Encoding
	// Rows is how many rows this run committed.
	Rows int
	// Skipped is how many rows the progress marker had already committed and
	// this run therefore did not reprocess.
	Skipped int
	// Inserted and Updated split Rows by what the destination reported.
	Inserted int
	Updated  int
	// Batches is how many transactions the run committed.
	Batches int
}

func (r Report) String() string {
	return fmt.Sprintf("%s (%s): %d rows, %d skipped, %d inserted, %d updated, %d batches",
		r.Source, r.Encoding, r.Rows, r.Skipped, r.Inserted, r.Updated, r.Batches)
}

// Options configures one import run.
type Options struct {
	// Table describes the destination. Required.
	Table Table
	// Sink writes the batches. Required.
	Sink Upserter
	// Source names the stream in reports and in the progress marker (a file
	// path, a URL, "stdin"). It is what the marker keys on: a marker written
	// for another source is ignored.
	Source string
	// BatchSize is the rows committed per transaction. Zero means
	// DefaultBatchSize.
	BatchSize int
	// Delimiter is the CSV field delimiter. Zero means ','.
	Delimiter rune
	// HeaderRow declares that the first record names the columns, in which
	// case they are matched to Table.Columns by name. When false the records
	// are positional and must have at least len(Table.Columns) fields.
	HeaderRow bool
	// Encoding overrides detection. EncodingAuto (the zero value) detects it.
	Encoding Encoding
	// Marker records the committed row count. Nil disables progress tracking.
	Marker *Marker
	// Resume skips the rows Marker already records as committed. Ignored
	// without a Marker.
	Resume bool
}

// Import streams src into opts.Sink until the source is exhausted.
//
// It returns the outcome of every batch it committed plus the error that
// stopped it, if any. A batch is committed as a unit and the marker is
// advanced only after the commit, so a run that stops mid-file leaves the
// destination and the marker consistent with each other and another run can
// pick up from there.
func Import(ctx context.Context, src io.Reader, opts Options) (Report, error) {
	rep := Report{Source: opts.Source}
	if opts.Sink == nil {
		return rep, errors.New("etl: import needs a sink")
	}
	if err := opts.Table.validate(); err != nil {
		return rep, err
	}

	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	delimiter := opts.Delimiter
	if delimiter == 0 {
		delimiter = ','
	}

	reader := bufio.NewReaderSize(src, inputBufferSize)
	encoding := opts.Encoding
	if encoding == EncodingAuto {
		detected, err := DetectEncoding(reader)
		if err != nil {
			return rep, fmt.Errorf("detect encoding of %s: %w", sourceName(opts.Source), err)
		}
		encoding = detected
	}
	rep.Encoding = encoding

	cr := csv.NewReader(Decode(reader, encoding))
	cr.Comma = delimiter
	// ReuseRecord keeps a large import from allocating the CSV reader's own
	// record buffer per row; every row handed to the sink is copied out of it
	// first, so the batch owns its rows.
	cr.ReuseRecord = true

	indexes, err := opts.readHeader(cr)
	if err != nil {
		return rep, err
	}

	if opts.Resume && opts.Marker != nil {
		skip, err := skipCommitted(cr, opts.Marker.Rows(opts.Source), sourceName(opts.Source))
		if err != nil {
			return rep, err
		}
		rep.Skipped = skip
	}

	batch := make([][]string, 0, batchSize)
	// dataRow counts the records the source has handed over, header excluded,
	// so an error can point at the offending line of the file.
	dataRow := rep.Skipped

	for {
		record, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		dataRow++
		if err != nil {
			return rep, fmt.Errorf("read %s row %d: %w", sourceName(opts.Source), dataRow, err)
		}
		values, err := opts.Table.values(record, indexes)
		if err != nil {
			return rep, fmt.Errorf("read %s row %d: %w", sourceName(opts.Source), dataRow, err)
		}
		batch = append(batch, values)
		if len(batch) < batchSize {
			continue
		}
		if err := commitBatch(ctx, opts, &rep, batch, encoding); err != nil {
			return rep, err
		}
		batch = batch[:0]
	}
	if len(batch) > 0 {
		if err := commitBatch(ctx, opts, &rep, batch, encoding); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// commitBatch writes one batch and, only once the destination accepted it,
// advances the marker past it.
func commitBatch(ctx context.Context, opts Options, rep *Report, batch [][]string, encoding Encoding) error {
	inserted, updated, err := opts.Sink.Upsert(ctx, batch)
	if err != nil {
		return fmt.Errorf("upsert %d rows into %s: %w", len(batch), opts.Table.Name, err)
	}
	rep.Inserted += inserted
	rep.Updated += updated
	rep.Rows += len(batch)
	rep.Batches++
	if opts.Marker == nil {
		return nil
	}
	if err := opts.Marker.Advance(opts.Source, rep.Skipped+rep.Rows, encoding); err != nil {
		return err
	}
	return nil
}

// skipCommitted discards the records an earlier run already committed. A
// marker that claims more rows than the source has fails the run instead of
// silently importing a prefix: the file was replaced, and only the operator
// knows whether to drop the marker or point the import at the new file.
func skipCommitted(cr *csv.Reader, rows int, name string) (int, error) {
	for i := range rows {
		if _, err := cr.Read(); err != nil {
			if errors.Is(err, io.EOF) {
				return 0, fmt.Errorf("marker records %d committed rows for %s but the source ended at row %d: remove the marker before resuming", rows, name, i)
			}
			return 0, fmt.Errorf("skip committed %s row %d: %w", name, i+1, err)
		}
	}
	return rows, nil
}

// readHeader returns the position of every table column in a record, or nil
// when the records are positional.
func (o Options) readHeader(cr *csv.Reader) ([]int, error) {
	if !o.HeaderRow {
		return nil, nil
	}
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read %s header: %w", sourceName(o.Source), err)
	}
	indexes := make([]int, len(o.Table.Columns))
	for i, column := range o.Table.Columns {
		index := slices.Index(header, column)
		if index < 0 {
			return nil, fmt.Errorf("%s header has no column %q", sourceName(o.Source), column)
		}
		indexes[i] = index
	}
	return indexes, nil
}

// values projects one record onto the table columns, in the order the sink
// expects them.
//
// ponytail: values are bound as text and Postgres casts them to the column
// type; an empty field stays an empty string, never NULL. Add per-column type
// handling when a source needs nullable numerics.
func (t Table) values(record []string, indexes []int) ([]string, error) {
	if indexes == nil {
		if len(record) < len(t.Columns) {
			return nil, fmt.Errorf("record has %d fields, table %s needs %d", len(record), t.Name, len(t.Columns))
		}
		// The CSV reader reuses its record buffer, so the slice the batch
		// holds must be a copy the next read cannot overwrite.
		return slices.Clone(record[:len(t.Columns)]), nil
	}
	values := make([]string, len(indexes))
	for i, index := range indexes {
		values[i] = record[index]
	}
	return values, nil
}

// sourceName keeps error messages readable when Options.Source is unset.
func sourceName(source string) string {
	if source == "" {
		return "source"
	}
	return source
}
