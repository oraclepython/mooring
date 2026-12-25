package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"
)

// beginning is a running deployment of revision and its operation, under a new id.
func beginning(t *testing.T, revision string) (Deployment, Operation) {
	t.Helper()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	return Deployment{ID: id, RevisionID: revision, Status: DeploymentRunning, RenderedSHA256: "aa", Started: at},
		Operation{ID: id, Kind: OperationDeployment, Status: OperationRunning, BodySHA256: "cd", ETag: `"e"`, CreatedAt: at}
}

func TestDeploymentBegin(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	calls := hooked(s)
	rows := func() [2]int { return [2]int{count(t, s, "deployments"), count(t, s, "operations")} }
	d, o := beginning(t, base.ID)

	for name, id := range map[string]string{"empty": "", "not a UUID": "nope", "a UUIDv4": uuid.NewV4().String()} {
		bad, badOp := d, o
		bad.ID, badOp.ID = id, id
		if err := s.DeploymentBegin(ctx, bad, badOp); err == nil {
			t.Errorf("%s id accepted", name)
		}
	}
	other, _ := beginning(t, base.ID)
	if err := s.DeploymentBegin(ctx, other, o); err == nil {
		t.Error("two ids accepted")
	}
	if got := rows(); got != [2]int{} {
		t.Fatalf("deployments, operations = %v after refusals", got)
	}

	if err := s.DeploymentBegin(ctx, d, o); err != nil {
		t.Fatal(err)
	}
	dep, err := s.DeploymentGet(ctx, d.ID)
	if err != nil || !reflect.DeepEqual(dep, d) {
		t.Errorf("deployment = %+v, %v", dep, err)
	}
	got, err := s.OperationGet(ctx, d.ID)
	if err != nil || got.Kind != OperationDeployment || got.Status != OperationRunning || got.FinishedAt != nil {
		t.Errorf("operation = %+v, %v", got, err)
	}
	if err := s.DeploymentBegin(ctx, d, o); err == nil {
		t.Error("a second begin succeeded")
	}
	if got := rows(); got != [2]int{1, 1} || *calls != 0 {
		t.Errorf("deployments, operations = %v, hook calls %d", got, *calls)
	}

	// The operation's id is taken: no deployment stays behind.
	taken, takenOp := beginning(t, base.ID)
	if _, err := s.CommitOperation(ctx, cut, base.ID, rev("x"), nil, op(taken.ID, "", takenOp.CreatedAt)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeploymentBegin(ctx, taken, takenOp); err == nil {
		t.Error("a taken operation id was accepted")
	}
	if _, err := s.DeploymentGet(ctx, taken.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deployment of the refused begin: %v", err)
	}
}

// finishing opens a store with a running deployment, with one pending change
// when pending, and the end that applies it, without a draft move.
func finishing(t *testing.T, pending bool) (s *SQLite, dir, base, head string, e DeploymentEnd) {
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
	d, o := beginning(t, head)
	if err := s.DeploymentBegin(ctx, d, o); err != nil {
		t.Fatal(err)
	}
	at := d.Started.Add(time.Minute)
	d.Status, d.Backup, d.Problems, d.Finished = DeploymentApplied, "b1", []string{"p"}, at
	entry := HistoryEntry{ID: "h1", Time: at, DeploymentID: d.ID, Cause: "deployment", By: "mooring", Entity: "host=1", Kind: "host", Name: "a", Action: "added"}
	return s, dir, base, head, DeploymentEnd{
		Row: d, ExpectHead: head,
		History:      []HistoryEntry{entry},
		Notification: &Notification{Type: "deployment", Severity: "info", Title: "applied", Time: at},
		Operation: &OperationUpdate{ID: d.ID, From: []string{OperationRunning}, Status: OperationDone,
			Result: json.RawMessage(`{"ok":true}`), FinishedAt: new(at)},
	}
}

// finished checks all that a successful end of e stored.
func finished(t *testing.T, s *SQLite, e DeploymentEnd, got Draft, n *Notification, base, head string) {
	t.Helper()
	ctx := t.Context()
	d, err := s.Draft(ctx)
	if err != nil || !reflect.DeepEqual(got, d) || got.BaseID != base || got.HeadID != head {
		t.Errorf("returned draft %+v, stored %+v, %v; want base %s head %s", got, d, err, base, head)
	}
	dep, err := s.DeploymentGet(ctx, e.Row.ID)
	if err != nil || !reflect.DeepEqual(dep, e.Row) {
		t.Errorf("deployment = %+v, %v", dep, err)
	}
	o, err := s.OperationGet(ctx, e.Row.ID)
	if err != nil || o.Status != OperationDone || string(o.Result) != `{"ok":true}` || o.FinishedAt == nil {
		t.Errorf("operation = %+v, %v", o, err)
	}
	if n == nil || n.ID == "" || n.Title != "applied" {
		t.Errorf("notification = %+v", n)
	}
	if h, m := count(t, s, "history_entries"), count(t, s, "mooring_notifications"); h != 1 || m != 1 {
		t.Errorf("history %d, notifications %d", h, m)
	}
}

func TestDeploymentFinish(t *testing.T) {
	t.Run("adopt", func(t *testing.T) {
		s, _, _, head, e := finishing(t, true)
		calls := hooked(s)
		e.Adopt = true
		got, n, err := s.DeploymentFinish(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		finished(t, s, e, got, n, head, head)
		if len(got.Changes) != 0 || *calls != 1 {
			t.Errorf("changes %d, hook calls %d", len(got.Changes), *calls)
		}
	})
	t.Run("rollback", func(t *testing.T) {
		s, _, base, _, e := finishing(t, false)
		calls := hooked(s)
		e.Rollback = new(rev("back"))
		got, n, err := s.DeploymentFinish(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.Revision(t.Context(), got.BaseID)
		if err != nil || r.Cause != CauseRollback || r.ParentID != base {
			t.Fatalf("new base = %+v, %v", r, err)
		}
		finished(t, s, e, got, n, r.ID, r.ID)
		if *calls != 1 {
			t.Errorf("hook calls %d", *calls)
		}
	})
	t.Run("no move", func(t *testing.T) {
		s, _, base, head, e := finishing(t, true)
		calls := hooked(s)
		e.ExpectHead = "" // unused without a move
		got, n, err := s.DeploymentFinish(t.Context(), e)
		if err != nil {
			t.Fatal(err)
		}
		finished(t, s, e, got, n, base, head)
		if len(got.Changes) != 1 || *calls != 0 {
			t.Errorf("changes %d, hook calls %d", len(got.Changes), *calls)
		}
	})
	t.Run("row only", func(t *testing.T) {
		s, _, _, _, e := finishing(t, false)
		e.History, e.Notification, e.Operation = nil, nil, nil
		_, n, err := s.DeploymentFinish(t.Context(), e)
		if err != nil || n != nil {
			t.Fatalf("notification %+v, %v", n, err)
		}
		o, err := s.OperationGet(t.Context(), e.Row.ID)
		if err != nil || o.Status != OperationRunning {
			t.Errorf("operation = %+v, %v", o, err)
		}
		if h, m := count(t, s, "history_entries"), count(t, s, "mooring_notifications"); h != 0 || m != 0 {
			t.Errorf("history %d, notifications %d", h, m)
		}
	})
}

// contents is every row of each table a deployment's end may write.
func contents(t *testing.T, s *SQLite) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range []string{"drafts", "draft_changes", "revisions", "deployments", "history_entries", "mooring_notifications", "operations"} {
		rows, err := s.db.QueryContext(t.Context(), "SELECT * FROM "+table+" ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for rows.Next() {
			values := make([]any, len(cols))
			into := make([]any, len(cols))
			for i := range values {
				into[i] = &values[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, values...)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		out[table] = b.String()
	}
	return out
}

func TestDeploymentFinishAllOrNothing(t *testing.T) {
	adopt := func(e *DeploymentEnd) { e.Adopt = true }
	rollback := func(e *DeploymentEnd) { e.Rollback = new(rev("back")) }
	for _, c := range []struct {
		name    string
		pending bool
		move    func(*DeploymentEnd)
		fail    func(*DeploymentEnd)
		trigger string
		want    error // nil: any
	}{
		{name: "both moves", move: adopt, fail: rollback},
		{name: "stale adopt", pending: true, move: adopt, fail: func(e *DeploymentEnd) { e.ExpectHead = "old" }, want: ErrStale},
		{name: "stale rollback", move: rollback, fail: func(e *DeploymentEnd) { e.ExpectHead = "old" }, want: ErrStale},
		{name: "rollback over changes", pending: true, move: rollback, want: ErrDraftNotEmpty},
		{name: "unknown row", pending: true, move: adopt, fail: func(e *DeploymentEnd) { e.Row.ID = "nope" }, want: ErrNotFound},
		{name: "history", pending: true, move: adopt, fail: func(e *DeploymentEnd) { e.History = append(e.History, e.History[0]) }},
		{name: "notification", move: rollback, trigger: "INSERT ON mooring_notifications"},
		{name: "operation moved", pending: true, move: adopt,
			fail: func(e *DeploymentEnd) { e.Operation.From = []string{OperationNeedsAttention} }, want: ErrOperationMoved},
		{name: "operation unknown", move: rollback, fail: func(e *DeploymentEnd) { e.Operation.ID = "nope" }, want: ErrOperationMoved},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, dir, _, _, e := finishing(t, c.pending)
			c.move(&e)
			if c.fail != nil {
				c.fail(&e)
			}
			if c.trigger != "" {
				refuse(t, dir, "refuse", c.trigger)
			}
			calls := hooked(s)
			before := contents(t, s)
			_, n, err := s.DeploymentFinish(t.Context(), e)
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if n != nil || *calls != 0 {
				t.Errorf("notification %+v, hook calls %d", n, *calls)
			}
			for table, rows := range contents(t, s) {
				if rows != before[table] {
					t.Errorf("%s changed:\n%s\nbefore:\n%s", table, rows, before[table])
				}
			}
		})
	}
}
