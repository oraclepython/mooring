package draft

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

func (e *mergeEnv) withPoolChange(t *testing.T) MergeSteps {
	t.Helper()
	step := e.movePool("192.168.40.100", "192.168.40.200")
	d, err := e.p.Apply(context.Background(), ETag(e.d.HeadID),
		ChangeDesc{Method: "PATCH", Path: "/v1/pools/pool=" + e.pool, Summary: "move pool"}, step.Edit)
	if err != nil {
		t.Fatal(err)
	}
	e.d = d.Draft
	return func() ([]MergeStep, []MergeStep, error) {
		return []MergeStep{e.movePool("192.168.40.100", "192.168.40.200")}, nil, nil
	}
}

func (e *mergeEnv) rev(t *testing.T, id string) string {
	t.Helper()
	m, _, err := e.p.Revision(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	js, _ := m.MarshalJSON()
	return string(js)
}

func readOf(s string) func() ([]byte, error) { return func() ([]byte, error) { return []byte(s), nil } }

func TestReconcileRebasesDraft(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	steps := e.withPoolChange(t)
	oldBase := e.d.BaseID
	live := strings.Replace(mergeBase, "192.168.50.1;", "192.168.50.254;", 1)
	hooks := make(chan string, 2)
	e.p.OnDeployEnd(func(r string) { hooks <- r })
	res, _, err := e.p.Reconcile(context.Background(), ETag(e.d.HeadID), readOf(live), steps)
	if err != nil || res.NoChange {
		t.Fatalf("res %+v err %v", res, err)
	}
	if res.Draft.BaseID == oldBase || res.Draft.HeadID == res.Draft.BaseID || len(res.Draft.Changes) != 1 ||
		res.Draft.Changes[0].RevisionID != res.Draft.HeadID {
		t.Fatalf("draft %+v", res.Draft)
	}
	if b := e.rev(t, res.Draft.BaseID); !strings.Contains(b, "192.168.50.254") || strings.Contains(b, "192.168.40.100") {
		t.Fatalf("base %s", b)
	}
	if h := e.rev(t, res.Draft.HeadID); !strings.Contains(h, "192.168.50.254") || !strings.Contains(h, "192.168.40.100") {
		t.Fatalf("head %s", h)
	}
	select {
	case r := <-hooks:
		if r != "reconcile" {
			t.Fatalf("reason %q", r)
		}
	case <-time.After(time.Second):
		t.Fatal("no hook")
	}
}

func TestReconcileRebaseOverlap(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	steps := e.withPoolChange(t)
	// The drift diff names the pool's subnet (the pool's range is part of
	// its path), so the step targets that entity.
	sub := e.subnet40(t)
	inner := steps
	steps = func() ([]MergeStep, []MergeStep, error) {
		ds, bs, err := inner()
		ds[0].Entity = sub
		return ds, bs, err
	}
	live := strings.Replace(mergeBase, "192.168.40.253", "192.168.40.250", 1)
	_, _, err := e.p.Reconcile(context.Background(), ETag(e.d.HeadID), readOf(live), steps)
	var oe *OverlapError
	if !errors.As(err, &oe) || len(oe.Overlaps) != 1 || oe.Overlaps[0].Batch || oe.Overlaps[0].Index != 0 {
		t.Fatalf("err %v", err)
	}
	d, err := e.p.Store.Draft(context.Background())
	if err != nil || d.HeadID != e.d.HeadID || d.BaseID != e.d.BaseID {
		t.Fatalf("draft changed: %+v %v", d, err)
	}
}

func TestReconcileNilStepsNonEmptyDraft(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	e.withPoolChange(t)
	_, _, err := e.p.Reconcile(context.Background(), ETag(e.d.HeadID), readOf(mergeBase), nil)
	if !errors.Is(err, ErrDraftNotEmpty) {
		t.Fatalf("err %v", err)
	}
}

func TestReconcileEmptyDraftHook(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	hooks := make(chan string, 2)
	e.p.OnDeployEnd(func(r string) { hooks <- r })
	live := strings.Replace(mergeBase, "192.168.50.1;", "192.168.50.254;", 1)
	res, _, err := e.p.Reconcile(context.Background(), ETag(e.d.HeadID), readOf(live), nil)
	if err != nil || res.NoChange {
		t.Fatalf("%+v %v", res, err)
	}
	select {
	case r := <-hooks:
		if r != "reconcile" {
			t.Fatalf("reason %q", r)
		}
	case <-time.After(time.Second):
		t.Fatal("no hook")
	}
}

func TestDriftChangesPublic(t *testing.T) {
	a, _, _ := model.FromFile(mergeBase)
	b, _, _ := model.FromFile(strings.Replace(mergeBase, "192.168.50.1;", "192.168.50.254;", 1))
	var cs []store.DriftChange
	cs, err := DriftChanges(a, b)
	if err != nil || len(cs) == 0 {
		t.Fatalf("%v %v", cs, err)
	}
}

func (e *mergeEnv) subnet40(t *testing.T) string {
	t.Helper()
	m, _, err := e.p.Revision(context.Background(), e.d.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range m.Global.Body {
		if s, ok := b.(*model.Subnet); ok && s.Network.String() == "192.168.40.0" {
			return s.ID
		}
	}
	t.Fatal("no subnet")
	return ""
}
