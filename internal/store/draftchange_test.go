package store

import (
	"errors"
	"testing"
)

// The hook runs once per committed move of the draft, and not for a refused one.
func TestOnDraftChange(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n := 0
	s.OnDraftChange(func() { n++ })
	one := rev("r")
	step := func(name string, want int, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n != want {
			t.Fatalf("%s: hook ran %d times, want %d", name, n, want)
		}
	}
	r, err := s.Import(ctx, one)
	step("import", 1, err)
	d, err := s.Commit(ctx, r.ID, one, Change{Method: "PUT", Path: "/x"})
	step("commit", 2, err)
	if _, err := s.Commit(ctx, r.ID, one, Change{}); !errors.Is(err, ErrStale) {
		t.Fatalf("stale commit: %v", err)
	}
	step("stale commit", 2, nil)
	d, err = s.ReconcileRebase(ctx, d.HeadID, one, one)
	step("reconcile rebase", 3, err)
	d, err = s.Reset(ctx, d.HeadID)
	step("reset", 4, err)
	d, err = s.Commit(ctx, d.HeadID, one, Change{Method: "PUT", Path: "/x"})
	step("commit again", 5, err)
	d, err = s.Adopt(ctx, d.HeadID)
	step("adopt", 6, err)
	r, err = s.Rollback(ctx, d.HeadID, one)
	step("rollback", 7, err)
	_, err = s.Reconcile(ctx, r.ID, one)
	step("reconcile", 8, err)
}
