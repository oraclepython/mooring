package leasewatch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func expectEvent(t *testing.T, evs <-chan event, what string) {
	t.Helper()
	select {
	case <-evs:
	case <-time.After(5 * time.Second):
		t.Fatalf("no event for %s", what)
	}
}

func drain(evs <-chan event) {
	for {
		select {
		case <-evs:
		case <-time.After(150 * time.Millisecond):
			return
		}
	}
}

func TestInotifyEvents(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "dhcpd.leases")
	if err := os.WriteFile(file, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	evs, err := watch(ctx, dir, "dhcpd.leases", nil)
	if err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("b\n")
	f.Close()
	expectEvent(t, evs, "append")
	drain(evs)

	// dhcpd's rewrite: write x.new, file -> file~, x.new -> file.
	if err := os.WriteFile(filepath.Join(dir, "dhcpd.leases.new"), []byte("c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	drain(evs) // the .new file is not ours
	os.Rename(file, file+"~")
	os.Rename(filepath.Join(dir, "dhcpd.leases.new"), file)
	expectEvent(t, evs, "rewrite")
	drain(evs)

	// An unrelated file stays silent.
	os.WriteFile(filepath.Join(dir, "other"), []byte("x"), 0o644)
	select {
	case e := <-evs:
		t.Fatalf("event %+v for an unrelated file", e)
	case <-time.After(300 * time.Millisecond):
	}
}
