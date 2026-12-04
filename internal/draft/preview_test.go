package draft

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
)

const hostC = "host c { hardware ethernet 00:00:00:00:00:03; fixed-address 192.168.2.10; }\n"

func TestPreviewMatchesApply(t *testing.T) {
	ctx := context.Background()
	p, d := setup(t, open(t))
	pv, err := p.Preview(ctx, ETag(d.HeadID), desc(), addHost(hostC))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Apply(ctx, ETag(d.HeadID), desc(), addHost(hostC))
	if err != nil {
		t.Fatal(err)
	}
	// An added entity has a fresh id on each run: compare without it.
	noAdded := func(es []Effect) []Effect {
		out := slices.Clone(es)
		for i := range out {
			if out[i].Kind == EffectAdded {
				out[i].ID = ""
			}
		}
		return out
	}
	if !reflect.DeepEqual(noAdded(pv.Effects), noAdded(r.Effects)) || !reflect.DeepEqual(pv.Warnings, r.Warnings) || !reflect.DeepEqual(pv.PreExisting, r.PreExisting) {
		t.Fatalf("preview %+v differs from apply %+v", pv.Result, r)
	}
	head, err := p.snapshot(ctx, r.Draft.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	if diff, err := equiv.Diff(pv.Head, head.model); err != nil || len(diff) != 0 {
		t.Fatalf("head differs: %v %v", diff, err)
	}
}

func TestPreviewStoresNothing(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d := setup(t, st)
	revs, _ := st.Revisions(ctx)
	if _, err := p.Preview(ctx, ETag(d.HeadID), desc(), addHost(hostC)); err != nil {
		t.Fatal(err)
	}
	now, _ := st.Draft(ctx)
	if now.HeadID != d.HeadID || len(now.Changes) != len(d.Changes) {
		t.Fatal("draft changed")
	}
	if r, _ := st.Revisions(ctx); len(r) != len(revs) {
		t.Fatal("revision count changed")
	}
	if len(p.snaps) > 2 {
		t.Fatalf("preview added snapshots: %d", len(p.snaps))
	}
}

func TestPreviewRefusals(t *testing.T) {
	ctx := context.Background()
	p, d := setup(t, open(t))
	if _, err := p.Preview(ctx, "", desc(), addHost(hostC)); !errors.Is(err, ErrNoPrecondition) {
		t.Fatalf("got %v", err)
	}
	if _, err := p.Preview(ctx, `"stale"`, desc(), addHost(hostC)); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("got %v", err)
	}
	dup := addHost("host c { hardware ethernet 00:00:00:00:00:03; fixed-address 192.168.3.10; }\n")
	_, perr := p.Preview(ctx, ETag(d.HeadID), desc(), dup)
	_, aerr := p.Apply(ctx, ETag(d.HeadID), desc(), dup)
	var pr, ar *Refusal
	if !errors.As(perr, &pr) || !errors.As(aerr, &ar) {
		t.Fatalf("got %v / %v", perr, aerr)
	}
	if pr.Status != http.StatusUnprocessableEntity || !reflect.DeepEqual(pr.Findings, ar.Findings) || len(pr.Findings) == 0 {
		t.Fatalf("preview %+v apply %+v", pr, ar)
	}
}

func TestPreviewWhileDeploying(t *testing.T) {
	ctx := context.Background()
	p, d := setup(t, open(t))
	p.deploying.Store(true)
	if _, err := p.Apply(ctx, ETag(d.HeadID), desc(), addHost(hostC)); !errors.Is(err, ErrDeploymentRunning) {
		t.Fatalf("apply: %v", err)
	}
	if _, err := p.Preview(ctx, ETag(d.HeadID), desc(), addHost(hostC)); err != nil {
		t.Fatalf("preview: %v", err)
	}
}

func TestPreviewNoChange(t *testing.T) {
	ctx := context.Background()
	p, d := setup(t, open(t))
	pv, err := p.Preview(ctx, ETag(d.HeadID), desc(), func(*model.Model) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !pv.NoChange || pv.Head == nil || pv.ETag != ETag(d.HeadID) {
		t.Fatalf("%+v", pv)
	}
}
