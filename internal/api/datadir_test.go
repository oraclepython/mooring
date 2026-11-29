package api

import (
	"os"
	"strings"
	"testing"
)

func TestCheckDataDirNotWritable(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("directory stays writable (running as root?)")
	}
	_, err := CheckDataDir(dir)
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("err %v, want one naming %s", err, dir)
	}
}

func TestCheckDataDirWide(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	warns, err := CheckDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], dir) || !strings.Contains(warns[0], "700") {
		t.Fatalf("warnings %q, want one naming the dir and 700", warns)
	}
}

func TestCheckDataDirOK(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	warns, err := CheckDataDir(dir)
	if err != nil || len(warns) != 0 {
		t.Fatalf("warnings %q, err %v; want neither", warns, err)
	}
}
