package draft

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// appliedLog registers a hook that records every Applied.
func appliedLog(p *Pipeline) *[]Applied {
	var got []Applied
	p.OnApplied(func(_ context.Context, a Applied) error {
		got = append(got, a)
		return nil
	})
	return &got
}

func renderOf(t *testing.T, m *model.Model) string {
	t.Helper()
	b, err := render.Render(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestActorOf(t *testing.T) {
	if a, v := ActorOf(context.Background()); a != "" || v != "" {
		t.Fatalf("unset: %q %q", a, v)
	}
	if a, v := ActorOf(WithActor(context.Background(), "tok1", "bearer")); a != "tok1" || v != "bearer" {
		t.Fatalf("set: %q %q", a, v)
	}
}

func TestAppliedHookDeploy(t *testing.T) {
	f := setupDeploy(t)
	got := appliedLog(f.p)
	ctx := WithActor(context.Background(), "tok1", "bearer")
	row, err := f.p.Deploy(ctx, f.tag, f.d)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", row, err)
	}
	if len(*got) != 1 {
		t.Fatalf("calls %d", len(*got))
	}
	a := (*got)[0]
	if a.Cause != CauseDeploy || a.DeploymentID != row.ID || a.RevisionID != row.RevisionID || a.Actor != "tok1" || a.Via != "bearer" {
		t.Fatalf("applied %+v", a)
	}
	if renderOf(t, a.Before) != f.old || renderOf(t, a.After) == f.old {
		t.Fatal("Before is not the base or After equals it")
	}
}

func TestAppliedHookRecordOnly(t *testing.T) {
	f := setupDeploy(t)
	got := appliedLog(f.p)
	tag := f.profileOnly(t)
	row, err := f.p.Deploy(context.Background(), tag, f.d)
	if err != nil || !row.RecordOnly {
		t.Fatalf("%+v %v", row, err)
	}
	if len(*got) != 1 || (*got)[0].DeploymentID != row.ID {
		t.Fatalf("calls %+v", *got)
	}
}

func TestAppliedHookNotOnFailure(t *testing.T) {
	f := setupDeploy(t)
	got := appliedLog(f.p)
	f.h.TestResp = helperproto.Response{RC: 1, Output: "bad\n"}
	if _, err := f.p.Deploy(context.Background(), f.tag, f.d); err == nil {
		t.Fatal("no error")
	}
	g := setupDeploy(t)
	got2 := appliedLog(g.p)
	g.h.WaitErrs = []error{&deploy.HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: "container is restarting\n"}}
	if _, err := g.p.Deploy(context.Background(), g.tag, g.d); err == nil {
		t.Fatal("no error")
	}
	if len(*got)+len(*got2) != 0 {
		t.Fatalf("hook called: %d %d", len(*got), len(*got2))
	}
}

func TestAppliedHookRestore(t *testing.T) {
	ctx := context.Background()
	f := setupDeploy(t)
	importID := head(t, f.st).BaseID
	if _, err := f.p.Deploy(ctx, f.tag, f.d); err != nil {
		t.Fatal(err)
	}
	d := head(t, f.st)
	deployed, _, err := f.p.Revision(ctx, d.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	got := appliedLog(f.p)
	row, err := f.p.Restore(WithActor(ctx, "tok2", "bearer"), ETag(d.HeadID), importID, f.d)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", row, err)
	}
	if len(*got) != 1 {
		t.Fatalf("calls %d", len(*got))
	}
	a := (*got)[0]
	if a.Cause != CauseRestore || a.DeploymentID != row.ID || a.Actor != "tok2" {
		t.Fatalf("applied %+v", a)
	}
	if renderOf(t, a.Before) != renderOf(t, deployed) || renderOf(t, a.After) != f.old {
		t.Fatal("Before/After are not the pre-restore and restored models")
	}
}

func TestAppliedHookReconcile(t *testing.T) {
	ctx := WithActor(context.Background(), "tok3", "bearer")
	f := setupDeploy(t)
	d, err := f.p.Reset(ctx, f.tag)
	if err != nil {
		t.Fatal(err)
	}
	got := appliedLog(f.p)
	res, _, err := f.p.Reconcile(ctx, ETag(d.HeadID), readOf(f.old), nil)
	if err != nil || !res.NoChange || len(*got) != 0 {
		t.Fatalf("no-change: %+v %v calls %d", res, err, len(*got))
	}
	edited := strings.Replace(f.old, "default-lease-time", "min-lease-time 77;\ndefault-lease-time", 1)
	res, _, err = f.p.Reconcile(ctx, ETag(d.HeadID), readOf(edited), nil)
	if err != nil || res.NoChange {
		t.Fatalf("%+v %v", res, err)
	}
	if len(*got) != 1 {
		t.Fatalf("calls %d", len(*got))
	}
	a := (*got)[0]
	if a.Cause != CauseReconcile || a.DeploymentID != "" || a.RevisionID != res.Draft.BaseID || a.Actor != "tok3" || a.Before == nil || a.After == nil {
		t.Fatalf("applied %+v", a)
	}
}

func TestAppliedHookReconcileRebase(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	steps := e.withPoolChange(t)
	got := appliedLog(e.p)
	live := strings.Replace(mergeBase, "192.168.50.1;", "192.168.50.254;", 1)
	res, _, err := e.p.Reconcile(context.Background(), ETag(e.d.HeadID), readOf(live), steps)
	if err != nil || res.NoChange {
		t.Fatalf("%+v %v", res, err)
	}
	if len(*got) != 1 {
		t.Fatalf("calls %d", len(*got))
	}
	if a := (*got)[0]; a.Cause != CauseReconcile || a.DeploymentID != "" || a.RevisionID != res.Draft.BaseID {
		t.Fatalf("applied %+v", a)
	}
}

func TestAppliedHookFailureProblemLine(t *testing.T) {
	f := setupDeploy(t)
	var buf bytes.Buffer
	f.p.Log = slog.New(slog.NewTextHandler(&buf, nil))
	f.p.OnApplied(func(context.Context, Applied) error { return errors.New("write failed for " + ns10Secret) })
	row, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", row, err)
	}
	if len(row.Problems) != 1 || row.Problems[0] != HistoryProblem {
		t.Fatalf("returned problems %q", row.Problems)
	}
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != store.DeploymentApplied || !strings.Contains(strings.Join(rows[0].Problems, "|"), HistoryProblem) {
		t.Fatalf("stored %+v", rows)
	}
	if s := buf.String(); !strings.Contains(s, "level=ERROR") || !strings.Contains(s, "change history not recorded") || strings.Contains(s, ns10Secret) {
		t.Fatalf("log %q", s)
	}
}

func TestAppliedHookFailureReconcile(t *testing.T) {
	ctx := context.Background()
	f := setupDeploy(t)
	var buf bytes.Buffer
	f.p.Log = slog.New(slog.NewTextHandler(&buf, nil))
	d, err := f.p.Reset(ctx, f.tag)
	if err != nil {
		t.Fatal(err)
	}
	f.p.OnApplied(func(context.Context, Applied) error { return errors.New("boom " + ns10Secret) })
	edited := strings.Replace(f.old, "default-lease-time", "min-lease-time 77;\ndefault-lease-time", 1)
	res, _, err := f.p.Reconcile(ctx, ETag(d.HeadID), readOf(edited), nil)
	if err != nil || len(res.Problems) != 1 || res.Problems[0] != HistoryProblem {
		t.Fatalf("%+v %v", res, err)
	}
	if s := buf.String(); !strings.Contains(s, "level=ERROR") || strings.Contains(s, ns10Secret) {
		t.Fatalf("log %q", s)
	}
}

func TestAppliedHookPanicIsProblem(t *testing.T) {
	f := setupDeploy(t)
	var buf bytes.Buffer
	f.p.Log = slog.New(slog.NewTextHandler(&buf, nil))
	f.p.OnApplied(func(context.Context, Applied) error { panic("kaboom " + ns10Secret) })
	row, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", row, err)
	}
	if len(row.Problems) != 1 || row.Problems[0] != HistoryProblem {
		t.Fatalf("problems %q", row.Problems)
	}
	if s := buf.String(); !strings.Contains(s, "level=ERROR") || !strings.Contains(s, "panic in history hook") || strings.Contains(s, ns10Secret) {
		t.Fatalf("log %q", s)
	}
}

// TestManualDeployStillManual: without WithAutomatic a deployment is a
// plain deploy: cause deploy, not automatic, no reasons.
func TestManualDeployStillManual(t *testing.T) {
	f := setupDeploy(t)
	got := appliedLog(f.p)
	if _, err := f.p.Deploy(WithActor(context.Background(), "tok1", "bearer"), f.tag, f.d); err != nil {
		t.Fatal(err)
	}
	a := (*got)[0]
	if a.Cause != CauseDeploy || a.Automatic || a.Reasons != nil || a.Actor != "tok1" {
		t.Fatalf("applied %+v", a)
	}
}

func TestAppliedHookAutomatic(t *testing.T) {
	f := setupDeploy(t)
	got := appliedLog(f.p)
	ctx := WithAutomatic(WithActor(context.Background(), "mooring", "lifecycle"), CauseLifecycle, map[string]string{"h": "why"})
	if _, err := f.p.Deploy(ctx, f.tag, f.d); err != nil {
		t.Fatal(err)
	}
	a := (*got)[0]
	if a.Cause != CauseLifecycle || !a.Automatic || a.Reasons["h"] != "why" || a.Actor != "mooring" || a.Via != "lifecycle" {
		t.Fatalf("applied %+v", a)
	}
}

func TestAppliedHookInterrupted(t *testing.T) {
	f := setupDeploy(t)
	got := appliedLog(f.p)
	f.h.RestartErrs = []error{panicErr{}}
	f.h.WaitErrs = []error{errNotUp}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		_, _ = f.p.Deploy(context.Background(), f.tag, f.d)
	}()
	if rows := f.rows(t); len(rows) != 1 || rows[0].Status != store.DeploymentInterrupted {
		t.Fatalf("rows %+v", rows)
	}
	if len(*got) != 0 {
		t.Errorf("hook called: %+v", *got)
	}
}

func TestAppliedHookNotAdopted(t *testing.T) {
	f := setupDeploy(t)
	f.p.Store = failAdopt{f.st}
	got := appliedLog(f.p)
	row, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if !errors.Is(err, ErrNotAdopted) || row.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", row, err)
	}
	// Not recorded yet: the hooks run once it is, and only then.
	if len(*got) != 0 {
		t.Errorf("hook calls %d before the record", len(*got))
	}
	f.p.Store = f.st
	for range 2 {
		if err := f.p.Relook(context.Background(), f.d); err != nil {
			t.Fatal(err)
		}
	}
	if len(*got) != 1 || (*got)[0].DeploymentID != row.ID {
		t.Errorf("hook calls %+v, want 1", *got)
	}
}

// failUpdate fails the first DeploymentUpdate only: after a good record
// step, that is the one adding HistoryProblem.
type failUpdate struct {
	store.Store
	n int
}

func (s *failUpdate) DeploymentUpdate(ctx context.Context, d store.Deployment) error {
	if s.n++; s.n == 1 {
		return errors.New("disk full")
	}
	return s.Store.DeploymentUpdate(ctx, d)
}

func TestAppliedHookSecondUpdateFails(t *testing.T) {
	f := setupDeploy(t)
	f.p.Store = &failUpdate{Store: f.st}
	f.p.OnApplied(func(context.Context, Applied) error { return errors.New("write failed") })
	row, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if !errors.Is(err, ErrRowNotRecorded) {
		t.Fatal(err)
	}
	if row.Status != store.DeploymentApplied || !slices.Contains(row.Problems, HistoryProblem) {
		t.Errorf("returned row %+v", row)
	}
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != store.DeploymentApplied || slices.Contains(rows[0].Problems, HistoryProblem) {
		t.Errorf("stored rows %+v", rows)
	}
}
