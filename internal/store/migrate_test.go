package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect/sql/schema"
)

func openTest(t *testing.T) (*SQLite, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func schemaVersions(t *testing.T, s *SQLite) []int {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), "SELECT version FROM schema_version ORDER BY version")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var vs []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		vs = append(vs, v)
	}
	return vs
}

func TestOpenMigratesToLatestOnce(t *testing.T) {
	s, dir := openTest(t)
	latest, err := latestVersion()
	if err != nil || latest < 1 {
		t.Fatalf("latestVersion = %d, %v", latest, err)
	}
	first := schemaVersions(t, s)
	if len(first) == 0 || first[len(first)-1] != latest {
		t.Fatalf("schema_version = %v, want up to %d", first, latest)
	}
	s.Close()
	s2, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if again := schemaVersions(t, s2); len(again) != len(first) {
		t.Fatalf("second Open changed schema_version: %v -> %v", first, again)
	}
}

func TestMigratedSchemaEqualsEnt(t *testing.T) {
	s, _ := openTest(t)
	var buf bytes.Buffer
	if err := s.client.Schema.WriteTo(context.Background(), &buf,
		schema.WithDropColumn(true), schema.WithDropIndex(true)); err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(buf.String()) {
		switch strings.TrimSpace(line) {
		case "", "BEGIN;", "COMMIT;":
		default:
			t.Errorf("schema drift: %s", line)
		}
	}
}

func TestFileModes(t *testing.T) {
	_, dir := openTest(t)
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "mooring.db"): 0o600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s mode %o, want %o", filepath.Base(path), got, want)
		}
	}
}
