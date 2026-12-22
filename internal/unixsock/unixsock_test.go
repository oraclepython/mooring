package unixsock

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSocketMode0660(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper.sock")
	// A stale socket from a crashed run is replaced.
	if err := os.WriteFile(path+".x", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	l.(interface{ SetUnlinkOnClose(bool) }).SetUnlinkOnClose(false)
	l.Close()
	l, err = Listen(path)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	defer l.Close()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o660 {
		t.Fatalf("mode = %v, want socket 0660", fi.Mode())
	}
	if gid := fi.Sys().(*syscall.Stat_t).Gid; int(gid) != os.Getgid() {
		t.Fatalf("gid = %d, want %d", gid, os.Getgid())
	}

	// A regular file in its place is not removed.
	if _, err := Listen(path + ".x"); err == nil {
		t.Fatal("listen over a regular file succeeded")
	}
}
