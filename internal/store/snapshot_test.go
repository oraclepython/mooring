package store

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotTo(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	before, _, err := s.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "it's a copy")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mooring.db")
	if err := s.SnapshotTo(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.TokenCreate(ctx); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}

	snap, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	tokens, err := snap.TokenList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0].ID != before {
		t.Errorf("snapshot tokens = %+v, want only %s", tokens, before)
	}

	existing := filepath.Join(t.TempDir(), "taken")
	if err := os.WriteFile(existing, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SnapshotTo(ctx, existing); !errors.Is(err, fs.ErrExist) {
		t.Errorf("existing file: err = %v, want fs.ErrExist", err)
	}
	if got, err := os.ReadFile(existing); err != nil || !bytes.Equal(got, []byte("keep me")) {
		t.Errorf("existing file changed: %q, %v", got, err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	none := filepath.Join(t.TempDir(), "none")
	if err := s.SnapshotTo(cancelled, none); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v, want context.Canceled", err)
	}
	if _, err := os.Lstat(none); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("cancelled context left a file: %v", err)
	}
}
