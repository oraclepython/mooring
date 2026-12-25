package store

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

func refuse(t *testing.T, dir, name, when string) (undo func()) {
	t.Helper()
	db := openRaw(t, dir)
	t.Cleanup(func() { db.Close() })
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TRIGGER " + name + " BEFORE " + when + " BEGIN SELECT RAISE(ABORT, 'refused'); END")
	return func() { exec("DROP TRIGGER " + name) }
}

func count(t *testing.T, s *SQLite, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wantCounts(t *testing.T, s *SQLite, history, notifications, jobs int) {
	t.Helper()
	got := []int{count(t, s, "history_entries"), count(t, s, "mooring_notifications"), count(t, s, "dns_jobs")}
	if want := []int{history, notifications, jobs}; !slices.Equal(got, want) {
		t.Errorf("history, notifications, dns_jobs = %v, want %v", got, want)
	}
}

func lifecycles(t *testing.T, s *SQLite) []HostLifecycle {
	t.Helper()
	ls, err := s.HostLifecycles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func staleTransition(at time.Time) HostTransition {
	return HostTransition{
		HostID:       "host=1",
		Since:        at.Add(-time.Hour),
		StaleAt:      new(at),
		History:      []HistoryEntry{{ID: "h1", Time: at, Cause: "lifecycle", By: "mooring", Entity: "host", Kind: "host", Name: "a", Action: "stale"}},
		Notification: &Notification{Type: "stale", Title: "a is stale", Entity: "host=1"},
		DNSJobs: []DNSJob{
			{Kind: "remove", Target: "host=1", NotBefore: at},
			{Kind: "check", Target: "zone", NotBefore: at},
		},
	}
}

func TestHostTransitionApply(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

	n, err := s.HostTransitionApply(ctx, staleTransition(at))
	if err != nil {
		t.Fatal(err)
	}
	if n == nil || n.ID == "" {
		t.Fatalf("notification = %+v, want one with an id", n)
	}
	ls := lifecycles(t, s)
	if len(ls) != 1 || !ls[0].TrackedSince.Equal(at.Add(-time.Hour)) || ls[0].StaleMarked == nil || !ls[0].StaleMarked.Equal(at) {
		t.Fatalf("lifecycles = %+v", ls)
	}
	wantCounts(t, s, 1, 1, 2)

	n, err = s.HostTransitionApply(ctx, HostTransition{HostID: "host=1", Since: at})
	if err != nil || n != nil {
		t.Fatalf("clear = %+v, %v", n, err)
	}
	ls = lifecycles(t, s)
	if len(ls) != 1 || ls[0].StaleMarked != nil || !ls[0].TrackedSince.Equal(at.Add(-time.Hour)) {
		t.Fatalf("lifecycles after clear = %+v", ls)
	}

	absent := staleTransition(at)
	absent.HostID, absent.StaleAt, absent.History[0].ID = "host=2", nil, "h2"
	if n, err := s.HostTransitionApply(ctx, absent); !errors.Is(err, ErrNotFound) || n != nil {
		t.Fatalf("clear absent = %+v, %v, want ErrNotFound", n, err)
	}
	wantCounts(t, s, 1, 1, 2)
	if got := len(lifecycles(t, s)); got != 1 {
		t.Errorf("rows = %d, want 1", got)
	}
}

func TestHostTransitionAllOrNothing(t *testing.T) {
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, when string
		existing   bool
	}{
		{"history", "INSERT ON history_entries", false},
		{"notification", "INSERT ON mooring_notifications", false},
		{"dnsjob", "INSERT ON dns_jobs", false},
		{"lifecycleInsert", "INSERT ON host_lifecycle", false},
		{"lifecycleUpdate", "UPDATE ON host_lifecycle", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, dir := openTest(t)
			ctx := t.Context()
			if c.existing {
				if _, err := s.HostLifecycleEnsure(ctx, "host=1", at); err != nil {
					t.Fatal(err)
				}
			}
			undo := refuse(t, dir, "refuse", c.when)
			if n, err := s.HostTransitionApply(ctx, staleTransition(at)); err == nil || n != nil {
				t.Fatalf("refused apply = %+v, %v", n, err)
			}
			ls := lifecycles(t, s)
			if want := map[bool]int{true: 1}[c.existing]; len(ls) != want {
				t.Errorf("rows = %+v, want %d", ls, want)
			}
			for _, l := range ls {
				if l.StaleMarked != nil {
					t.Errorf("mark set: %+v", l)
				}
			}
			wantCounts(t, s, 0, 0, 0)

			undo()
			tr := staleTransition(at)
			tr.DNSJobs = tr.DNSJobs[:1]
			if _, err := s.HostTransitionApply(ctx, tr); err != nil {
				t.Fatal(err)
			}
			wantCounts(t, s, 1, 1, 1)
		})
	}
}

func TestLifecycleStagedFinish(t *testing.T) {
	s, dir := openTest(t)
	ctx := t.Context()
	if err := s.LifecycleStagedPut(ctx, LifecycleStaged{ETag: `"x"`, IDs: []string{"host=1"}, Days: 3, StagedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	n := Notification{Type: "deleted", Title: "deleted"}

	undo := refuse(t, dir, "refuse", "INSERT ON mooring_notifications")
	if _, err := s.LifecycleStagedFinish(ctx, n); err == nil {
		t.Fatal("refused finish succeeded")
	}
	if _, ok, err := s.LifecycleStagedGet(ctx); err != nil || !ok {
		t.Fatalf("staged row gone after a refused notification: %v %v", ok, err)
	}
	undo()

	got, err := s.LifecycleStagedFinish(ctx, n)
	if err != nil || got.ID == "" {
		t.Fatalf("finish = %+v, %v", got, err)
	}
	if _, ok, err := s.LifecycleStagedGet(ctx); err != nil || ok {
		t.Fatalf("staged row left: %v %v", ok, err)
	}
	if _, err := s.LifecycleStagedFinish(ctx, n); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second finish = %v, want ErrNotFound", err)
	}
	if got := count(t, s, "mooring_notifications"); got != 1 {
		t.Errorf("notifications = %d, want 1", got)
	}
}

func TestCommitStaged(t *testing.T) {
	s, dir := openTest(t)
	ctx := t.Context()
	r, err := s.Import(ctx, rev("import"))
	if err != nil {
		t.Fatal(err)
	}
	hooks := 0
	s.OnDraftChange(func() { hooks++ })
	staged := LifecycleStaged{ETag: "mine", IDs: []string{"host=1"}, Names: []string{"a"},
		Reasons: map[string]string{"host=1": "stale"}, Days: 3, StagedAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)}
	before := staged
	ch := change("/v1/hosts")
	ch.Staged = &staged

	undo := refuse(t, dir, "refuse", "INSERT ON lifecycle_staged")
	if _, err := s.Commit(ctx, r.ID, rev("one"), ch); err == nil {
		t.Fatal("refused commit succeeded")
	}
	d, err := s.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d.HeadID != r.ID || len(d.Changes) != 0 || count(t, s, "revisions") != 1 || hooks != 0 {
		t.Fatalf("after refusal: head %s changes %d revisions %d hooks %d", d.HeadID, len(d.Changes), count(t, s, "revisions"), hooks)
	}
	undo()

	d, err = s.Commit(ctx, r.ID, rev("one"), ch)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LifecycleStagedGet(ctx)
	if err != nil || !ok {
		t.Fatalf("staged = %v %v", ok, err)
	}
	want := before
	want.ETag = `"` + d.HeadID + `"`
	if !reflect.DeepEqual(got, want) {
		t.Errorf("staged = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(staged, before) || hooks != 1 {
		t.Errorf("caller's value %+v, hooks %d", staged, hooks)
	}

	if _, err := s.Commit(ctx, d.HeadID, rev("two"), change("/v1/hosts")); err != nil {
		t.Fatal(err)
	}
	if after, ok, err := s.LifecycleStagedGet(ctx); err != nil || !ok || !reflect.DeepEqual(after, got) {
		t.Errorf("Commit without Staged changed the row: %+v %v %v", after, ok, err)
	}
}

// deploying opens a store with one pending change and a running deployment of it.
func deploying(t *testing.T, pending bool) (s *SQLite, dir, base, head string, d Deployment) {
	t.Helper()
	s, dir = openTest(t)
	ctx := t.Context()
	r, err := s.Import(ctx, rev("import"))
	if err != nil {
		t.Fatal(err)
	}
	base, head = r.ID, r.ID
	if pending {
		dr, err := s.Commit(ctx, r.ID, rev("one"), change("/v1/hosts"))
		if err != nil {
			t.Fatal(err)
		}
		head = dr.HeadID
	}
	d, err = s.DeploymentCreate(ctx, Deployment{RevisionID: head, Status: DeploymentRunning, RenderedSHA256: "aa", Started: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	d.Status, d.Finished = DeploymentApplied, time.Now()
	return s, dir, base, head, d
}

// wantState checks the draft's base and head and the deployment's status.
func wantState(t *testing.T, s *SQLite, base, head, id string, status DeploymentStatus) {
	t.Helper()
	d, err := s.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dep, err := s.DeploymentGet(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.BaseID != base || d.HeadID != head || dep.Status != status {
		t.Errorf("base %s head %s status %s, want %s %s %s", d.BaseID, d.HeadID, dep.Status, base, head, status)
	}
}

func TestAdoptDeployment(t *testing.T) {
	s, dir, base, head, d := deploying(t, true)
	ctx := t.Context()
	hooks := 0
	s.OnDraftChange(func() { hooks++ })

	undo := refuse(t, dir, "refuse", "UPDATE ON deployments")
	if _, err := s.AdoptDeployment(ctx, head, d); err == nil {
		t.Fatal("refused adopt succeeded")
	}
	wantState(t, s, base, head, d.ID, DeploymentRunning)
	undo()

	if _, err := s.AdoptDeployment(ctx, base, d); !errors.Is(err, ErrStale) {
		t.Fatalf("stale = %v", err)
	}
	unknown := d
	unknown.ID = "nope"
	if _, err := s.AdoptDeployment(ctx, head, unknown); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}
	wantState(t, s, base, head, d.ID, DeploymentRunning)
	if hooks != 0 {
		t.Fatalf("hooks = %d after failures", hooks)
	}

	dr, err := s.AdoptDeployment(ctx, head, d)
	if err != nil || dr.BaseID != head || len(dr.Changes) != 0 || hooks != 1 {
		t.Fatalf("adopt = %+v, %v, hooks %d", dr, err, hooks)
	}
	wantState(t, s, head, head, d.ID, DeploymentApplied)
}

func TestRollbackDeployment(t *testing.T) {
	s, dir, base, head, d := deploying(t, false)
	ctx := t.Context()
	hooks := 0
	s.OnDraftChange(func() { hooks++ })

	undo := refuse(t, dir, "refuse", "UPDATE ON deployments")
	if _, err := s.RollbackDeployment(ctx, head, rev("back"), d); err == nil {
		t.Fatal("refused rollback succeeded")
	}
	wantState(t, s, base, head, d.ID, DeploymentRunning)
	undo()

	if _, err := s.RollbackDeployment(ctx, "old", rev("back"), d); !errors.Is(err, ErrStale) {
		t.Fatalf("stale = %v", err)
	}
	unknown := d
	unknown.ID = "nope"
	if _, err := s.RollbackDeployment(ctx, head, rev("back"), unknown); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}
	wantState(t, s, base, head, d.ID, DeploymentRunning)
	if got := count(t, s, "revisions"); got != 1 || hooks != 0 {
		t.Fatalf("revisions %d hooks %d after failures", got, hooks)
	}

	r, err := s.RollbackDeployment(ctx, head, rev("back"), d)
	if err != nil || r.Cause != CauseRollback || r.ParentID != base || hooks != 1 {
		t.Fatalf("rollback = %+v, %v, hooks %d", r, err, hooks)
	}
	wantState(t, s, r.ID, r.ID, d.ID, DeploymentApplied)
}
