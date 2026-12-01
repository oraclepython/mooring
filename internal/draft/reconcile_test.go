package draft

import (
	"context"
	"errors"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/live"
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

// TestReconcileAgreesWithDriftOnSecret: a live file that differs from the
// base only in a key's secret is drift, and reconcile records it (not
// NoChange): both use live.ModelsEqual.
func TestReconcileAgreesWithDriftOnSecret(t *testing.T) {
	f := setupDeploy(t)
	if !strings.Contains(f.old, ns10Secret) {
		t.Fatal("the fixture does not hold the secret")
	}
	// The secret statement is removed: SecretChanges (keys in both only)
	// misses that, live.KeySecrets does not.
	edited := strings.Replace(f.old, "secret "+ns10Secret+";", "", 1)
	if edited == f.old {
		t.Fatal("the fixture has no secret statement")
	}
	if err := os.WriteFile(f.d.LivePath(), []byte(edited), 0o640); err != nil {
		t.Fatal(err)
	}
	d, err := f.p.Reset(context.Background(), f.tag)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := model.FromFile(f.old)
	if err != nil {
		t.Fatal(err)
	}
	if eq, err := live.SemanticallyEqual(m, []byte(edited)); err != nil || eq {
		t.Fatalf("drift: equal %v, %v; want drift", eq, err)
	}
	res, _, err := f.p.Reconcile(context.Background(), ETag(d.HeadID), f.d.ReadLive)
	if err != nil || res.NoChange {
		t.Fatalf("reconcile = %+v, %v; want a recorded revision", res, err)
	}
}

// TestReconcileKeepsBlockIDs (leg 7b): reconciling a live file keeps the
// ID of a block it holds unchanged, through an unrelated change and
// through a new block inserted before it; the new block gets a fresh ID.
func TestReconcileKeepsBlockIDs(t *testing.T) {
	const blk = "if option host-name = \"a\" {\n\tmax-lease-time 60;\n}\n"
	ctx := context.Background()
	p, d := setupFrom(t, open(t), "default-lease-time 600;\n"+blk)
	ids := func(id string) []string {
		t.Helper()
		m, _, err := p.Revision(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, b := range model.Blocks(m) {
			out = append(out, model.BlockID(b.Block))
		}
		return out
	}
	base := ids(d.BaseID)
	if len(base) != 1 || !model.ValidBlockID(base[0]) {
		t.Fatalf("base block ids %v", base)
	}
	tag := ETag(d.HeadID)
	for _, live := range []string{
		"default-lease-time 900;\n" + blk,
		"default-lease-time 900;\nif option host-name = \"z\" {\n\tmax-lease-time 30;\n}\n" + blk,
	} {
		res, _, err := p.Reconcile(ctx, tag, func() ([]byte, error) { return []byte(live), nil })
		if err != nil || res.NoChange {
			t.Fatalf("reconcile = %+v, %v", res, err)
		}
		got := ids(res.Draft.BaseID)
		if got[len(got)-1] != base[0] || len(got) == 2 && got[0] == base[0] {
			t.Fatalf("block ids %v after reconcile, base %v", got, base)
		}
		tag = res.ETag
	}
}
