package store

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var recAt = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

func recordsOp(id, hostID, action string, at time.Time) Operation {
	res, err := json.Marshal(DNSRecordsState{Action: action, Host: "a"})
	if err != nil {
		panic(err)
	}
	return Operation{ID: id, Subject: hostID, Result: res, CreatedAt: at}
}

// inTx runs fn in a transaction of the caller, committing when it succeeds.
func inTx(t *testing.T, s *SQLite, fn func(tx *sql.Tx) error) error {
	t.Helper()
	tx, err := s.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func transitionIn(t *testing.T, s *SQLite, tr HostTransition, o Operation) *Notification {
	t.Helper()
	var n *Notification
	err := inTx(t, s, func(tx *sql.Tx) (err error) {
		n, err = s.HostTransitionIn(t.Context(), tx, tr, o)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func operationGet(t *testing.T, s *SQLite, id string) Operation {
	t.Helper()
	o, err := s.OperationGet(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func stateOf(t *testing.T, o Operation) (st DNSRecordsState) {
	t.Helper()
	if err := json.Unmarshal(o.Result, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func jobIDs(t *testing.T, s *SQLite) []string {
	t.Helper()
	js, err := s.DNSJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, j := range js {
		ids = append(ids, j.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestOperationSubjectKeepsRows(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, dbFile)+"?"+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := ensureVersionTable(ctx, db); err != nil {
		t.Fatal(err)
	}
	ms, err := migrationList()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		body, err := migrations.ReadFile("migrations/" + m.name)
		if err != nil {
			t.Fatal(err)
		}
		if m.version > 23 {
			if strings.Contains(string(body), "DROP TABLE") {
				t.Errorf("%s rebuilds a table", m.name)
			}
			continue
		}
		if err := applyMigration(ctx, db, m.version, string(body)); err != nil {
			t.Fatal(err)
		}
	}
	const insert = `INSERT INTO operations (id, kind, status, idem_key, body_sha256, etag, result, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := db.ExecContext(ctx, insert, "o1", "batch", "done", "k", "cd", `"e"`, []byte(`{"n":1}`), recAt); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, insert, "o2", "batch", "cancelled", nil, "", "", nil, recAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := []Operation{
		{ID: "o1", Kind: "batch", Status: "done", Key: "k", BodySHA256: "cd", ETag: `"e"`, Result: []byte(`{"n":1}`), CreatedAt: recAt},
		{ID: "o2", Kind: "batch", Status: "cancelled", CreatedAt: recAt.Add(time.Hour)},
	}
	for _, w := range want {
		if got := operationGet(t, s, w.ID); !reflect.DeepEqual(got, w) {
			t.Errorf("operation = %+v, want %+v", got, w)
		}
	}
	if n := count(t, s, "operations WHERE subject = '' AND finished_at IS NULL"); n != 2 {
		t.Errorf("%d rows with empty subject and no finished_at, want 2", n)
	}
	if _, err := s.OperationGet(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("OperationGet of an unknown id: %v", err)
	}
}

func TestOperationFinishedAt(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	for _, status := range []string{OperationDone, OperationCancelled, OperationRunning} {
		o := op(status, "", recAt)
		o.Status, o.Subject = status, "host=1"
		if _, err := s.CommitOperation(ctx, cut, base.ID, Revision{}, nil, o); err != nil {
			t.Fatal(err)
		}
		got := operationGet(t, s, status)
		if got.Subject != "host=1" {
			t.Errorf("%s: subject %q", status, got.Subject)
		}
		if status == OperationRunning {
			if got.FinishedAt != nil {
				t.Errorf("running finished at %v", got.FinishedAt)
			}
		} else if got.FinishedAt == nil || !got.FinishedAt.Equal(recAt) {
			t.Errorf("%s: finished at %v, want %v", status, got.FinishedAt, recAt)
		}
	}
}

func TestHostTransitionIn(t *testing.T) {
	s, _ := openTest(t)
	merged, err := s.DNSJobEnqueue(t.Context(), DNSJob{Kind: "check", Target: "zone", NotBefore: recAt})
	if err != nil {
		t.Fatal(err)
	}
	tr := staleTransition(recAt)
	tr.DNSJobs = append(tr.DNSJobs, tr.DNSJobs[0])
	n := transitionIn(t, s, tr, recordsOp("o1", "host=1", "remove", recAt))
	if n == nil || n.ID == "" {
		t.Fatalf("notification = %+v", n)
	}
	wantCounts(t, s, 1, 1, 2)
	if ls := lifecycles(t, s); len(ls) != 1 || ls[0].StaleMarked == nil || !ls[0].StaleMarked.Equal(recAt) {
		t.Errorf("lifecycles = %+v", ls)
	}
	o := operationGet(t, s, "o1")
	if o.Kind != OperationDNSRecords || o.Status != OperationRunning || o.Subject != "host=1" || o.FinishedAt != nil || !o.CreatedAt.Equal(recAt) {
		t.Errorf("operation = %+v", o)
	}
	st := stateOf(t, o)
	slices.Sort(st.Jobs)
	ids := jobIDs(t, s)
	if st.Action != "remove" || st.Host != "a" || st.Left != nil || !slices.Equal(st.Jobs, ids) || !slices.Contains(st.Jobs, merged.ID) {
		t.Errorf("state = %+v, want jobs %v with %s", st, ids, merged.ID)
	}
}

func TestHostTransitionInRefused(t *testing.T) {
	for _, table := range []string{"host_lifecycle", "history_entries", "mooring_notifications", "dns_jobs", "operations"} {
		t.Run(table, func(t *testing.T) {
			s, dir := openTest(t)
			refuse(t, dir, "no", "INSERT ON "+table)
			err := inTx(t, s, func(tx *sql.Tx) error {
				_, err := s.HostTransitionIn(t.Context(), tx, staleTransition(recAt), recordsOp("o1", "host=1", "remove", recAt))
				return err
			})
			if err == nil {
				t.Fatal("no error")
			}
			wantCounts(t, s, 0, 0, 0)
			if n := count(t, s, "operations") + count(t, s, "host_lifecycle"); n != 0 {
				t.Errorf("%d operation and lifecycle rows left", n)
			}
		})
	}
}

func TestTransitionCancelsRunning(t *testing.T) {
	s, _ := openTest(t)
	transition := func(hostID, history string) HostTransition {
		tr := staleTransition(recAt)
		tr.HostID, tr.History[0].ID = hostID, history
		return tr
	}
	transitionIn(t, s, transition("host=1", "h1"), recordsOp("o1", "host=1", "remove", recAt))
	transitionIn(t, s, transition("host=2", "h2"), recordsOp("o2", "host=2", "remove", recAt))
	later := recAt.Add(time.Hour)
	transitionIn(t, s, transition("host=1", "h3"), recordsOp("o3", "host=1", "restore", later))
	check := func(id, status string) Operation {
		t.Helper()
		o := operationGet(t, s, id)
		if o.Status != status {
			t.Errorf("%s is %s, want %s", id, o.Status, status)
		}
		return o
	}
	if o := check("o1", OperationCancelled); o.FinishedAt == nil || !o.FinishedAt.Equal(later) {
		t.Errorf("o1 finished at %v, want %v", o.FinishedAt, later)
	}
	check("o2", OperationRunning)
	check("o3", OperationRunning)

	if _, err := s.HostTransitionApply(t.Context(), transition("host=1", "h4")); err != nil {
		t.Fatal(err)
	}
	if o := check("o3", OperationCancelled); o.FinishedAt == nil {
		t.Error("o3 has no finished_at")
	}
	check("o2", OperationRunning)
	if o := check("o1", OperationCancelled); !o.FinishedAt.Equal(later) {
		t.Errorf("o1 finished at %v after Apply", o.FinishedAt)
	}
}

func TestOperationsRunning(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	for _, o := range []Operation{
		{ID: "new", Kind: OperationDNSRecords, Status: OperationRunning, CreatedAt: recAt.Add(time.Hour)},
		{ID: "old", Kind: OperationDNSRecords, Status: OperationRunning, CreatedAt: recAt},
		{ID: "done", Kind: OperationDNSRecords, Status: OperationDone, CreatedAt: recAt},
		{ID: "other", Kind: OperationBatch, Status: OperationRunning, CreatedAt: recAt},
	} {
		if _, err := s.CommitOperation(ctx, cut, base.ID, Revision{}, nil, o); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.OperationsRunning(ctx, OperationDNSRecords)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "old" || got[1].ID != "new" {
		t.Errorf("running = %+v", got)
	}
}

func TestDNSJobsLeft(t *testing.T) {
	ctx := t.Context()
	s, _ := openTest(t)
	enqueue := func(target string) DNSJob {
		t.Helper()
		j, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "remove", Target: target, NotBefore: recAt})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	left := func(want int, ids ...string) {
		t.Helper()
		if n, err := s.DNSJobsLeft(ctx, ids); err != nil || n != want {
			t.Errorf("DNSJobsLeft(%v) = %d, %v; want %d", ids, n, err, want)
		}
	}
	done, failed, again := enqueue("done"), enqueue("failed"), enqueue("again")
	all := []string{done.ID, failed.ID, again.ID}
	left(3, all...)
	left(0)
	if err := s.DNSJobDone(ctx, done.ID, done.Rev); err != nil {
		t.Fatal(err)
	}
	if err := s.DNSJobFailed(ctx, failed.ID, "no", recAt); err != nil {
		t.Fatal(err)
	}
	enqueue("again")
	if err := s.DNSJobDone(ctx, again.ID, again.Rev); err != nil {
		t.Fatal(err)
	}
	left(2, all...)
	anew := enqueue("done")
	if anew.ID == done.ID {
		t.Fatal("same id")
	}
	left(2, all...)
}

func TestDNSRecordsLeft(t *testing.T) {
	ctx := t.Context()
	s, _ := openTest(t)
	owned := func(zone string, rs ...DNSOwned) {
		t.Helper()
		if err := s.DNSOwnedSet(ctx, zone, rs); err != nil {
			t.Fatal(err)
		}
	}
	finding := func(zone, name, typ, value, kind, detail, hostID string) string {
		t.Helper()
		f, err := s.DNSFindingUpsert(ctx, DNSFinding{Zone: zone, Name: name, Type: typ, Value: value,
			Kind: kind, Detail: detail, HostID: hostID, LastSeen: recAt})
		if err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	owned("z", DNSOwned{Name: "b.z", Type: "A", Value: "10.0.0.2", HostID: "host=1"},
		DNSOwned{Name: "a.z", Type: "A", Value: "10.0.0.1", HostID: "host=1"},
		DNSOwned{Name: "c.z", Type: "A", Value: "10.0.0.3", HostID: "host=1"},
		DNSOwned{Name: "o.z", Type: "A", Value: "10.0.0.9", HostID: "host=2"})
	owned("r", DNSOwned{Name: "1.r", Type: "PTR", Value: "a.z", HostID: "host=1"})
	owned("y", DNSOwned{Name: "a.z", Type: "A", Value: "10.0.0.1", HostID: "host=1"})

	finding("z", "a.z", "A", "10.0.0.1", "would_remove", "dry run", "host=1")
	finding("z", "b.z", "A", "10.0.0.2", "update_refused", "REFUSED", "host=1")
	finding("r", "1.r", "PTR", "a.z", "changed_meanwhile", "now other", "host=1")
	// Ignored: a resolved one, another kind, another zone, another host's record.
	gone := finding("z", "c.z", "A", "10.0.0.3", "would_remove", "resolved", "host=1")
	if err := s.DNSFindingResolve(ctx, gone, recAt); err != nil {
		t.Fatal(err)
	}
	finding("z", "c.z", "A", "10.0.0.3", "untracked", "other kind", "host=1")
	finding("q", "c.z", "A", "10.0.0.3", "would_remove", "other zone", "host=1")
	finding("z", "o.z", "A", "10.0.0.9", "would_remove", "other host", "host=2")

	finding("z", "w.z", "A", "10.0.0.4", "would_write", "dry run", "host=1")
	finding("z", "v.z", "A", "10.0.0.5", "update_refused", "", "host=1")
	finding("z", "u.z", "A", "10.0.0.6", "would_write", "not mine", "host=2")
	old := finding("z", "t.z", "A", "10.0.0.7", "would_write", "resolved", "host=1")
	if err := s.DNSFindingResolve(ctx, old, recAt); err != nil {
		t.Fatal(err)
	}

	// Refused, but not wanted: the removal of an old name, and a wanted name
	// with another value.
	finding("z", "old.z", "A", "10.0.0.2", "update_refused", "REFUSED", "host=1")
	finding("z", "b.z", "A", "10.0.0.8", "changed_meanwhile", "old value", "host=1")
	wanted := []DNSWanted{{"z", "b.z", "A", "10.0.0.2"}, {"z", "v.z", "A", "10.0.0.5"},
		{"z", "w.z", "A", "10.0.0.4"}, {"r", "1.r", "PTR", "a.z"}}

	for action, want := range map[string][]string{
		"remove": {
			"A a.z → 10.0.0.1",
			"A a.z → 10.0.0.1: dry run",
			"A b.z → 10.0.0.2: REFUSED",
			"A c.z → 10.0.0.3",
			"PTR 1.r → a.z: now other",
		},
		"restore": {
			"A b.z → 10.0.0.2: REFUSED",
			"A v.z → 10.0.0.5",
			"A w.z → 10.0.0.4: dry run",
			"PTR 1.r → a.z: now other",
		},
	} {
		var got []string
		err := inTx(t, s, func(tx *sql.Tx) (err error) {
			got, err = s.DNSRecordsLeftIn(ctx, tx, action, "host=1", wanted)
			return err
		})
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s = %q, %v; want %q", action, got, err, want)
		}
	}
	err := inTx(t, s, func(tx *sql.Tx) error {
		_, err := s.DNSRecordsLeftIn(context.WithoutCancel(ctx), tx, "other", "host=1", nil)
		return err
	})
	if err == nil {
		t.Error("unknown action accepted")
	}
}

func closeRecords(t *testing.T, s *SQLite, id string, n *Notification) (got *Notification, closed bool, err error) {
	t.Helper()
	err = inTx(t, s, func(tx *sql.Tx) (err error) {
		h := HistoryEntry{ID: "closed", Time: recAt, Cause: "lifecycle", By: "mooring", Entity: "host", Kind: "host", Name: "a", Action: "records"}
		got, closed, err = s.CloseDNSRecordsIn(t.Context(), tx, id, recAt.Add(time.Hour), []string{"A a.z → 10.0.0.1"}, h, n)
		return err
	})
	return got, closed, err
}

func TestCloseDNSRecords(t *testing.T) {
	note := &Notification{Type: "dns", Title: "records left", Entity: "host=1"}
	s, dir := openTest(t)
	transitionIn(t, s, staleTransition(recAt), recordsOp("o1", "host=1", "remove", recAt))
	before := operationGet(t, s, "o1")

	for _, when := range []string{"UPDATE ON operations", "INSERT ON history_entries", "INSERT ON mooring_notifications"} {
		undo := refuse(t, dir, "no", when)
		if _, _, err := closeRecords(t, s, "o1", note); err == nil {
			t.Errorf("%s refused: no error", when)
		}
		undo()
		if got := operationGet(t, s, "o1"); !reflect.DeepEqual(got, before) {
			t.Errorf("%s refused: operation = %+v", when, got)
		}
		wantCounts(t, s, 1, 1, 2)
	}

	n, closed, err := closeRecords(t, s, "o1", note)
	if err != nil || !closed || n == nil || n.ID == "" {
		t.Fatalf("close = %+v, %v, %v", n, closed, err)
	}
	o := operationGet(t, s, "o1")
	st := stateOf(t, o)
	if o.Status != OperationDone || o.FinishedAt == nil || !o.FinishedAt.Equal(recAt.Add(time.Hour)) ||
		!slices.Equal(st.Left, []string{"A a.z → 10.0.0.1"}) || st.Action != "remove" || len(st.Jobs) != 2 {
		t.Errorf("operation = %+v, state = %+v", o, st)
	}
	wantCounts(t, s, 2, 2, 2)

	// Not running any more, cancelled and unknown: nothing is written.
	transitionIn(t, s, HostTransition{HostID: "host=1"}, recordsOp("o2", "host=1", "restore", recAt))
	if _, err := s.HostTransitionApply(t.Context(), HostTransition{HostID: "host=1"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"o1", "o2", "none"} {
		n, closed, err := closeRecords(t, s, id, note)
		if err != nil || closed || n != nil {
			t.Errorf("close %s = %+v, %v, %v", id, n, closed, err)
		}
	}
	wantCounts(t, s, 2, 2, 2)
	if got := operationGet(t, s, "o2"); got.Status != OperationCancelled || stateOf(t, got).Left != nil {
		t.Errorf("o2 = %+v", got)
	}
}

func TestOperationPruneKeepsRunning(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	for _, status := range []string{OperationRunning, OperationDone} {
		o := op(status, "", recAt)
		o.Status = status
		if _, err := s.CommitOperation(ctx, cut, base.ID, Revision{}, nil, o); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.OperationPrune(ctx, recAt.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	operationGet(t, s, OperationRunning)
}
