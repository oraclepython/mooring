package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
)

//go:generate go run ./gen -dir migrations

// migrations are the numbered schema migrations, generated from the ent
// schema by ./gen and applied in order by migrate.
//
//go:embed migrations/*.sql
var migrations embed.FS

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version int
	name    string
}

// migrationList returns the embedded migrations in version order.
func migrationList() ([]migration, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	var ms []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("store: bad migration file name %q", e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		if len(ms) > 0 && ms[len(ms)-1].version == v {
			return nil, fmt.Errorf("store: duplicate migration version %d", v)
		}
		ms = append(ms, migration{v, e.Name()})
	}
	slices.SortFunc(ms, func(a, b migration) int { return a.version - b.version })
	return ms, nil
}

// latestVersion is the highest embedded migration version.
func latestVersion() (int, error) {
	ms, err := migrationList()
	if err != nil || len(ms) == 0 {
		return 0, err
	}
	return ms[len(ms)-1].version, nil
}

// migrate applies every embedded migration newer than the recorded
// schema_version, each in its own transaction. It refuses a database whose
// schema_version is newer than this build knows.
//
// Not yet handled: when Atlas emits a SQLite table rebuild (PRAGMA
// foreign_keys = off/on around CREATE new_*, copy, DROP, RENAME), the PRAGMA
// is a no-op inside a transaction. The first such migration will need the
// runner to pin one *sql.Conn, run PRAGMA foreign_keys=OFF before BEGIN,
// apply the file without its PRAGMA lines, run PRAGMA foreign_key_check
// before COMMIT (refusing on any row), and restore foreign_keys=ON after.
func migrate(ctx context.Context, db *sql.DB) error {
	current, err := ensureVersionTable(ctx, db)
	if err != nil {
		return fmt.Errorf("store: schema_version: %w", err)
	}
	ms, err := migrationList()
	if err != nil {
		return err
	}
	if len(ms) > 0 && current > ms[len(ms)-1].version {
		return fmt.Errorf("store: database schema version %d is newer than this build (%d)", current, ms[len(ms)-1].version)
	}
	for _, m := range ms {
		if m.version <= current {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + m.name)
		if err != nil {
			return err
		}
		if err := applyMigration(ctx, db, m.version, string(body)); err != nil {
			return fmt.Errorf("store: migration %s: %w", m.name, err)
		}
	}
	return nil
}

// ensureVersionTable creates schema_version if needed and returns the
// highest recorded version. It runs in a write transaction (BEGIN IMMEDIATE
// via the DSN) so concurrent Opens wait on the busy timeout instead of
// failing a read-to-write lock upgrade.
func ensureVersionTable(ctx context.Context, db *sql.DB) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version integer NOT NULL PRIMARY KEY,
		applied_at text NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')))`); err != nil {
		return 0, err
	}
	var current int
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version`).Scan(&current); err != nil {
		return 0, err
	}
	return current, tx.Commit()
}

func applyMigration(ctx context.Context, db *sql.DB, version int, body string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Re-read under the write lock (BEGIN IMMEDIATE via the DSN): a
	// concurrent Open may have applied this migration meanwhile.
	var current int
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) FROM schema_version`).Scan(&current); err != nil {
		return err
	}
	if current >= version {
		return nil
	}
	if _, err := tx.ExecContext(ctx, body); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, version); err != nil {
		return err
	}
	return tx.Commit()
}
