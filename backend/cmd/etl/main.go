// Command etl imports a delimited export into a table, in a streaming batch
// upsert that is safe to run twice.
//
// It is an operator tool, not a server: it reads the file the operator names,
// detects its encoding, upserts the rows into the table the operator
// describes, and prints what it did. Running the same command again inserts
// nothing, because every row is upserted on the key columns.
//
// Usage:
//
//	cd backend && go run ./cmd/etl \
//	  -file export.csv -table people -key id \
//	  -checkpoint export.csv.marker -resume
//
// The source columns are matched to the destination columns by the header row,
// unless -header=false, in which case the records are positional and must
// follow -columns order.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/afa/blueprint/backend/internal/etl"
	"github.com/afa/blueprint/backend/pkg/config"
	"github.com/afa/blueprint/backend/pkg/database"
)

// config is a parsed and validated command line.
type settings struct {
	file       string
	table      etl.Table
	batchSize  int
	delimiter  rune
	headerRow  bool
	encoding   etl.Encoding
	checkpoint string
	resume     bool
	dsn        string
}

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatalf("etl: %v", err)
	}
}

func run(ctx context.Context, args []string) error {
	cfg, err := parseFlags(args)
	if err != nil {
		return err
	}

	pool, err := database.NewPool(cfg.dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()

	sink, err := etl.NewPostgresSink(pool, cfg.table)
	if err != nil {
		return err
	}

	source := cfg.file
	if source == "-" {
		source = "stdin"
	}

	options := etl.Options{
		Table:     cfg.table,
		Sink:      sink,
		Source:    source,
		BatchSize: cfg.batchSize,
		Delimiter: cfg.delimiter,
		HeaderRow: cfg.headerRow,
		Encoding:  cfg.encoding,
		Resume:    cfg.resume,
	}
	if cfg.checkpoint != "" {
		marker, err := etl.OpenMarker(cfg.checkpoint)
		if err != nil {
			return err
		}
		options.Marker = marker
	}

	file, err := openSource(cfg.file)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	// The report is printed even when the import failed half way: what was
	// committed before the failure is exactly what a resumed run will skip.
	report, importErr := etl.Import(ctx, file, options)
	log.Printf("etl: %s", report)
	if importErr != nil {
		return importErr
	}
	return nil
}

func openSource(path string) (*os.File, error) {
	if path == "-" {
		return os.Stdin, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return file, nil
}

func parseFlags(args []string) (settings, error) {
	var (
		cfg      settings
		columns  string
		keys     string
		encoding string
	)
	flags := flag.NewFlagSet("etl", flag.ContinueOnError)
	flags.StringVar(&cfg.file, "file", "", "source file to import, or - for stdin")
	flags.StringVar(&cfg.table.Name, "table", "", "destination table (required)")
	flags.StringVar(&columns, "columns", "", "destination columns, comma separated; comma order is the order values are bound")
	flags.StringVar(&keys, "key", "", "conflict target columns, comma separated (required)")
	flags.IntVar(&cfg.batchSize, "batch", etl.DefaultBatchSize, "rows committed per transaction")
	flags.Var(newDelimiter(&cfg.delimiter), "delimiter", "CSV field delimiter")
	flags.BoolVar(&cfg.headerRow, "header", true, "the first record names the columns")
	flags.StringVar(&encoding, "encoding", "auto", "source encoding: auto, utf-8, utf-8-bom or windows-1252")
	flags.StringVar(&cfg.checkpoint, "checkpoint", "", "progress marker file; empty disables it")
	flags.BoolVar(&cfg.resume, "resume", false, "skip the rows the marker already committed")
	flags.StringVar(&cfg.dsn, "dsn", "", "database URL; defaults to DATABASE_URL")

	flags.Usage = func() {
		_, _ = fmt.Fprintf(flags.Output(), "usage: go run ./cmd/etl -file FILE -table TABLE -key COL[,COL] [flags]\n\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return settings{}, err
	}
	if flags.NArg() > 0 {
		return settings{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	switch {
	case cfg.file == "":
		return settings{}, errors.New("import needs a source: set -file (or -file - for stdin)")
	case cfg.table.Name == "":
		return settings{}, errors.New("import needs a destination: set -table")
	case columns == "":
		return settings{}, errors.New("import needs the destination columns: set -columns")
	case keys == "":
		return settings{}, errors.New("import needs a conflict target: set -key")
	case cfg.batchSize <= 0:
		return settings{}, fmt.Errorf("batch size must be positive, got %d", cfg.batchSize)
	case cfg.resume && cfg.checkpoint == "":
		return settings{}, errors.New("-resume needs -checkpoint to read the committed row count from")
	}

	cfg.table.Columns = splitList(columns)
	cfg.table.Keys = splitList(keys)

	parsed, err := parseEncoding(encoding)
	if err != nil {
		return settings{}, err
	}
	cfg.encoding = parsed

	if cfg.dsn == "" {
		cfg.dsn = config.Load().DBURL
	}
	return cfg, nil
}

// splitList turns a comma separated flag value into its items, rejecting the
// empty entries a trailing comma produces.
func splitList(value string) []string {
	items := make([]string, 0, strings.Count(value, ",")+1)
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

func parseEncoding(value string) (etl.Encoding, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "auto", "":
		return etl.EncodingAuto, nil
	case "utf-8", "utf8":
		return etl.UTF8, nil
	case "utf-8-bom", "utf8-bom":
		return etl.UTF8BOM, nil
	case "windows-1252", "cp1252", "latin1", "latin-1", "iso-8859-1":
		return etl.Windows1252, nil
	default:
		return etl.EncodingAuto, fmt.Errorf("unknown encoding %q: use auto, utf-8, utf-8-bom or windows-1252", value)
	}
}

// delimiterFlag accepts a single rune and rejects anything longer, so a
// mistyped "\t" is a clear error rather than a silent single-character read.
type delimiterFlag struct {
	target *rune
}

func newDelimiter(target *rune) *delimiterFlag {
	*target = ','
	return &delimiterFlag{target: target}
}

func (d *delimiterFlag) String() string {
	if d.target == nil {
		return ","
	}
	return string(*d.target)
}

func (d *delimiterFlag) Set(value string) error {
	runes := []rune(value)
	if len(runes) != 1 {
		return fmt.Errorf("delimiter must be a single character, got %q", value)
	}
	*d.target = runes[0]
	return nil
}
