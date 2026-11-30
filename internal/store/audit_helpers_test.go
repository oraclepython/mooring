package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// schemaDir returns a data dir whose database is migrated to version v.
func schemaDir(t *testing.T, v int) string {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db := openRaw(t, dir)
	defer db.Close()
	if _, err := ensureVersionTable(ctx, db); err != nil {
		t.Fatal(err)
	}
	ms, err := migrationList()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.version > v {
			break
		}
		body, err := migrations.ReadFile("migrations/" + m.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyMigration(ctx, db, m.version, string(body)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// openRaw opens the database file of dir without migrating it.
func openRaw(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, dbFile)+"?"+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	return db
}
