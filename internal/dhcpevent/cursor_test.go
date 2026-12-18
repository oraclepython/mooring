package dhcpevent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCursorRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "cursor.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	want := Cursor{
		ContainerID: "abc123",
		LogTime:     time.Date(2026, 12, 10, 1, 2, 3, 456, time.UTC),
		LogHash:     "0123456789abcdef",
		EventTime:   time.Date(2026, 12, 10, 1, 2, 4, 0, time.UTC),
	}
	if err := SaveCursor(p, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadCursor(p)
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if got.ContainerID != want.ContainerID || got.LogHash != want.LogHash ||
		!got.LogTime.Equal(want.LogTime) || !got.EventTime.Equal(want.EventTime) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
}

func TestCursorMissing(t *testing.T) {
	c, ok, err := LoadCursor(filepath.Join(t.TempDir(), "nope.json"))
	if ok || err != nil || c != (Cursor{}) {
		t.Fatalf("c=%+v ok=%v err=%v", c, ok, err)
	}
}

func TestCursorBadJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := LoadCursor(p); err == nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestLoadCursorCorrupt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cursor.json")
	if err := os.WriteFile(p, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, ok, err := LoadCursor(p)
	if ok || !errors.Is(err, ErrCursorCorrupt) {
		t.Errorf("ok=%v err=%v", ok, err)
	}
}
