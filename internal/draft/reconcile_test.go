package draft

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// TestReconcileReadsUnderLock: Reconcile reads the live file while it
// holds the pipeline's lock, so no write can move the draft between the
// read and the record, and returns the bytes it read.
func TestReconcileReadsUnderLock(t *testing.T) {
	f := setupDeploy(t)
	d, err := f.p.Reset(context.Background(), f.tag)
	if err != nil {
		t.Fatal(err)
	}
	locked := false
	read := func() ([]byte, error) {
		if f.p.mu.TryLock() {
			f.p.mu.Unlock()
		} else {
			locked = true
		}
		return f.d.ReadLive()
	}
	res, b, err := f.p.Reconcile(context.Background(), ETag(d.HeadID), read)
	if err != nil || !res.NoChange {
		t.Fatalf("reconcile = %+v, %v; want no change", res, err)
	}
	if !locked {
		t.Error("the live file was read outside the pipeline's lock")
	}
	if string(b) != f.old {
		t.Error("the bytes read are not returned")
	}
}

// TestReconcileReadAfterPreconditions: a stale ETag is refused before the
// file is read (as Adopt), and nothing read is returned.
func TestReconcileReadAfterPreconditions(t *testing.T) {
	f := setupDeploy(t)
	reads := 0
	read := func() ([]byte, error) { reads++; return f.d.ReadLive() }
	_, b, err := f.p.Reconcile(context.Background(), `"stale"`, read)
	if !errors.Is(err, ErrPrecondition) || reads != 0 || b != nil {
		t.Fatalf("err %v, reads %d, bytes %d; want ErrPrecondition before any read", err, reads, len(b))
	}
}

// TestVerbatimEditIsDrift: a hand edit to a Verbatim statement (ns10's
// ddns-txt lines) is drift: a deployment is refused with CodeDrift.
func TestVerbatimEditIsDrift(t *testing.T) {
	f := setupDeploy(t)
	if !strings.Contains(f.old, `ddns-txt = "txt-001";`) {
		t.Fatal("the fixture has no ddns-txt line")
	}
	if err := os.WriteFile(f.d.LivePath(), []byte(strings.Replace(f.old, `ddns-txt = "txt-001";`, `ddns-txt = "txt-009";`, 1)), 0o640); err != nil {
		t.Fatal(err)
	}
	_, err := f.p.Deploy(context.Background(), f.tag, f.d)
	var mm *LiveMismatch
	if !errors.As(err, &mm) || mm.Code != CodeDrift {
		t.Fatalf("deploy = %v, want drift", err)
	}
}
