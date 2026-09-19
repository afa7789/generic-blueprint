// Package database runs the embedded SQL migrations.
//
// # Rollback procedure
//
// The down migrations exist so the schema can be rebuilt from scratch in tests
// and so a disposable database can be rewound. A production rollback NEVER runs
// them: it redeploys the previous binary and leaves the schema where it is.
// That is safe because the schema may only ever be ahead of the binary, never
// behind it:
//
//   - every SELECT in the repositories lists its columns explicitly, so columns
//     added by a newer migration are simply ignored by an older binary;
//   - columns are only ever added or made nullable, never renamed, retyped or
//     dropped in place;
//   - row level security on users is enabled, not forced, so the table owner
//     keeps full access;
//   - RunMigrations treats a database whose version is higher than the newest
//     embedded migration as up to date instead of failing startup.
//
// Each migration file is executed as one statement batch, which PostgreSQL runs
// inside a single implicit transaction, and the whole run is serialized across
// replicas by a pg_advisory_lock taken by the migration driver. Two instances
// starting at once therefore apply the same migration exactly once, and a file
// that fails half way leaves nothing behind.
package database

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path"
	"strconv"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// RunMigrations applies every pending up migration. A database that is already
// at the newest embedded version, or newer than it, is left untouched and is not
// an error: an old binary must keep running against a schema a rollback left
// ahead of it.
func RunMigrations(fsys fs.FS, dbURL string) error {
	m, err := newMigrator(fsys, dbURL)
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()

	latest, err := LatestVersion(fsys)
	if err != nil {
		return err
	}

	// The migration driver refuses to work when the database is ahead of the
	// source (there is no migration to read past the newer version), so the
	// ahead case is handled here: the schema is left exactly as the newer
	// binary left it.
	version, _, err := m.Version()
	if err == nil && version > latest {
		log.Printf("database schema is at version %d, ahead of this binary (%d); leaving it untouched", version, latest)
		return nil
	}
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return fmt.Errorf("read schema version: %w", err)
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("run migrations: %w", err)
	}
	return nil
}

// MigrateTo applies up migrations until version is reached. Passing 0 is an
// error; use MigrateDown to rewind.
func MigrateTo(fsys fs.FS, dbURL string, version uint) error {
	if version == 0 {
		return errors.New("migrate to 0: use MigrateDown to rewind")
	}

	m, err := newMigrator(fsys, dbURL)
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()

	if err := m.Migrate(version); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate to %d: %w", version, err)
	}
	return nil
}

// MigrateDown rolls back steps migrations. A non-positive step count rolls the
// schema all the way down.
func MigrateDown(fsys fs.FS, dbURL string, steps int) error {
	m, err := newMigrator(fsys, dbURL)
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()

	if steps <= 0 {
		err = m.Down()
	} else {
		err = m.Steps(-steps)
	}
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate down: %w", err)
	}
	return nil
}

// Schema is the migration state of a database.
type Schema struct {
	// Version is the applied migration version, or 0 when none was applied.
	Version uint
	// Dirty is true when the run that wrote Version failed half way.
	Dirty bool
	// Applied is true once at least one migration has been applied.
	Applied bool
}

// ReadSchema returns the migration state of dbURL.
func ReadSchema(fsys fs.FS, dbURL string) (Schema, error) {
	m, err := newMigrator(fsys, dbURL)
	if err != nil {
		return Schema{}, err
	}
	defer func() { _, _ = m.Close() }()

	version, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return Schema{}, nil
	}
	if err != nil {
		return Schema{}, fmt.Errorf("read schema version: %w", err)
	}
	return Schema{Version: version, Dirty: dirty, Applied: true}, nil
}

// LatestVersion returns the newest migration version embedded in fsys.
func LatestVersion(fsys fs.FS) (uint, error) {
	names, err := fs.Glob(fsys, "*.up.sql")
	if err != nil {
		return 0, fmt.Errorf("list migrations: %w", err)
	}
	if len(names) == 0 {
		return 0, errors.New("no migrations found")
	}

	var latest uint
	for _, name := range names {
		version, err := migrationVersion(path.Base(name))
		if err != nil {
			return 0, err
		}
		if version > latest {
			latest = version
		}
	}
	return latest, nil
}

// SchemaAhead reports whether dbURL has a newer schema than the binary knows
// about, which is the state a rollback leaves behind.
func SchemaAhead(fsys fs.FS, dbURL string) (bool, error) {
	m, err := newMigrator(fsys, dbURL)
	if err != nil {
		return false, err
	}
	defer func() { _, _ = m.Close() }()

	return schemaAheadOf(m, fsys)
}

func schemaAheadOf(m *migrate.Migrate, fsys fs.FS) (bool, error) {
	latest, err := LatestVersion(fsys)
	if err != nil {
		return false, err
	}

	version, _, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read schema version: %w", err)
	}
	return version > latest, nil
}

func newMigrator(fsys fs.FS, dbURL string) (*migrate.Migrate, error) {
	source, err := iofs.New(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("iofs source: %w", err)
	}

	m, err := migrate.NewWithSourceInstance("iofs", source, dbURL)
	if err != nil {
		return nil, fmt.Errorf("create migrator: %w", err)
	}
	return m, nil
}

// migrationVersion parses the leading numeric version of a migration file name
// ("002_create_feature_flags.up.sql" -> 2).
func migrationVersion(name string) (uint, error) {
	digits := name
	if i := strings.IndexByte(name, '_'); i != -1 {
		digits = name[:i]
	}

	version, err := strconv.ParseUint(digits, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("migration %q: %w", name, err)
	}
	return uint(version), nil
}
