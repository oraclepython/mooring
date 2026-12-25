package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// addOp writes one operation row of the kind and status.
func addOp(t *testing.T, s *SQLite, base, id, kind, status string, at time.Time) {
	t.Helper()
	o := op(id, "", at)
	o.Kind, o.Status = kind, status
	if _, err := s.CommitOperation(t.Context(), cut, base, Revision{}, nil, o); err != nil {
		t.Fatal(err)
	}
}

func TestOperationUpdate(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	addOp(t, s, base.ID, "a", OperationChangeSet, OperationRunning, recAt)
	if got := operationGet(t, s, "a"); got.FinishedAt != nil {
		t.Fatalf("running finished at %v", got.FinishedAt)
	}
	end := recAt.Add(time.Minute).In(time.FixedZone("x", 3600))
	update := func(u OperationUpdate, want bool) {
		t.Helper()
		if ok, err := s.OperationUpdate(ctx, u); err != nil || ok != want {
			t.Fatalf("update %+v = %v, %v; want %v", u, ok, err, want)
		}
	}
	check := func(status, result string, finished *time.Time) {
		t.Helper()
		got := operationGet(t, s, "a")
		same := got.FinishedAt == nil && finished == nil ||
			got.FinishedAt != nil && finished != nil && got.FinishedAt.Equal(*finished)
		if got.Status != status || string(got.Result) != result || !same {
			t.Errorf("got %s %s %v; want %s %s %v", got.Status, got.Result, got.FinishedAt, status, result, finished)
		}
	}
	u := OperationUpdate{ID: "a", From: []string{OperationDone, OperationNeedsAttention},
		Status: OperationFailed, Result: []byte(`{"n":2}`), FinishedAt: &end}
	// In another status, no status given, and a missing row: nothing written.
	update(u, false)
	u.From = nil
	update(u, false)
	u.From, u.ID = []string{OperationRunning}, "missing"
	update(u, false)
	check(OperationRunning, `{"n":1}`, nil)
	u.ID = "a"
	update(u, true)
	check(OperationFailed, `{"n":2}`, &end)
	// Any of the From statuses will do, and a nil FinishedAt clears it.
	update(OperationUpdate{ID: "a", From: []string{OperationDone, OperationFailed},
		Status: OperationNeedsAttention, Result: []byte(`{"n":3}`)}, true)
	check(OperationNeedsAttention, `{"n":3}`, nil)

	// The caller's transaction rolls back: nothing is left of the update.
	boom := errors.New("boom")
	err := inTx(t, s, func(tx *sql.Tx) error {
		ok, err := s.OperationUpdateIn(ctx, tx, OperationUpdate{ID: "a", From: []string{OperationNeedsAttention},
			Status: OperationDone, Result: []byte(`{"n":4}`), FinishedAt: &end})
		if err != nil || !ok {
			t.Fatalf("in = %v, %v", ok, err)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	check(OperationNeedsAttention, `{"n":3}`, nil)
}

func TestOperationFinishedAtOpen(t *testing.T) {
	s, base := imported(t)
	addOp(t, s, base.ID, "failed", OperationChangeSet, OperationFailed, recAt)
	if got := operationGet(t, s, "failed"); got.FinishedAt == nil || !got.FinishedAt.Equal(recAt) {
		t.Errorf("failed finished at %v, want %v", got.FinishedAt, recAt)
	}
	o := op("attention", "", recAt)
	o.Status, o.FinishedAt = OperationNeedsAttention, new(recAt)
	if _, err := s.CommitOperation(t.Context(), cut, base.ID, Revision{}, nil, o); err != nil {
		t.Fatal(err)
	}
	if got := operationGet(t, s, "attention"); got.FinishedAt != nil {
		t.Errorf("needs_attention finished at %v", got.FinishedAt)
	}
}

func TestOperationPage(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	later := recAt.Add(time.Second)
	addOp(t, s, base.ID, "c", OperationBatch, OperationDone, recAt)
	addOp(t, s, base.ID, "a", OperationChangeSet, OperationDone, later)
	addOp(t, s, base.ID, "b", OperationChangeSet, OperationFailed, recAt)
	addOp(t, s, base.ID, "d", OperationChangeSet, OperationDone, recAt)
	for _, c := range []struct {
		q     OperationQuery
		want  []string
		total int
	}{
		{OperationQuery{}, []string{"a", "d", "c", "b"}, 4},
		{OperationQuery{Kind: OperationChangeSet}, []string{"a", "d", "b"}, 3},
		{OperationQuery{Status: OperationDone}, []string{"a", "d", "c"}, 3},
		{OperationQuery{Kind: OperationChangeSet, Status: OperationDone}, []string{"a", "d"}, 2},
		{OperationQuery{Limit: 2}, []string{"a", "d"}, 4},
		{OperationQuery{Limit: 2, Offset: 3}, []string{"b"}, 4},
		{OperationQuery{Offset: 1}, []string{"d", "c", "b"}, 4},
		{OperationQuery{Limit: 2, Offset: 9}, nil, 4},
		{OperationQuery{Kind: "none"}, nil, 0},
	} {
		rows, total, err := s.OperationPage(ctx, c.q)
		var got []string
		for _, r := range rows {
			got = append(got, r.ID)
		}
		if err != nil || total != c.total || !slices.Equal(got, c.want) {
			t.Errorf("%+v = %v, %d, %v; want %v, %d", c.q, got, total, err, c.want, c.total)
		}
	}
}

func TestOperationPruneKeepsOpen(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	for _, status := range []string{OperationRunning, OperationNeedsAttention, OperationDone, OperationFailed, OperationCancelled} {
		addOp(t, s, base.ID, status, OperationChangeSet, status, recAt)
	}
	if n, err := s.OperationPrune(ctx, recAt.Add(time.Hour)); err != nil || n != 3 {
		t.Fatalf("pruned %d, %v; want 3", n, err)
	}
	operationGet(t, s, OperationRunning)
	operationGet(t, s, OperationNeedsAttention)
}

func TestDNSJobsFor(t *testing.T) {
	ctx := t.Context()
	s, _ := openTest(t)
	enqueue := func(kind, target string) string {
		t.Helper()
		j, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: kind, Target: target, NotBefore: recAt})
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	a, b := enqueue("sweep", "a.z"), enqueue("sweep", "b.z")
	enqueue("sweep", "c.z")
	other := enqueue("remove", "a.z")
	check := func(targets []string, want ...string) {
		t.Helper()
		got, err := s.DNSJobsFor(ctx, "sweep", targets)
		slices.Sort(got)
		slices.Sort(want)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("DNSJobsFor(%d targets) = %v, %v; want %v", len(targets), got, err, want)
		}
	}
	check([]string{"a.z"}, a)
	full := enqueue("sweep", "")
	enqueue("remove", "")
	check([]string{"a.z"}, a, full)
	check([]string{"a.z", "b.z", "none"}, a, b, full)
	check(nil, full)
	many := []string{"b.z"}
	for i := range 2000 {
		many = append(many, fmt.Sprintf("%d.z", i))
	}
	check(many, b, full)
	if got, err := s.DNSJobsFor(ctx, "remove", []string{"a.z"}); err != nil || !slices.Contains(got, other) || len(got) != 2 {
		t.Errorf("remove = %v, %v", got, err)
	}
}

func TestDNSRecordsOpen(t *testing.T) {
	ctx := t.Context()
	s, _ := openTest(t)
	finding := func(zone, name, value, kind, detail string, at time.Time) string {
		t.Helper()
		f, err := s.DNSFindingUpsert(ctx, DNSFinding{Zone: zone, Name: name, Type: "A", Value: value,
			Kind: kind, Detail: detail, LastSeen: at})
		if err != nil {
			t.Fatal(err)
		}
		return f.ID
	}
	later := recAt.Add(time.Hour)
	finding("z", "a.z", "1", "would_write", "dry run", recAt)
	finding("z", "b.z", "2", "would_remove", "", recAt)
	finding("y", "c.y", "3", "update_refused", "REFUSED", recAt)
	finding("y", "d.y", "4", "changed_meanwhile", "now other", recAt)
	// Ignored: resolved, another kind, a record not given.
	gone := finding("z", "e.z", "5", "would_write", "resolved", recAt)
	if err := s.DNSFindingResolve(ctx, gone, recAt); err != nil {
		t.Fatal(err)
	}
	finding("z", "f.z", "6", "untracked", "other kind", recAt)
	finding("z", "g.z", "7", "would_write", "not given", recAt)
	// Two findings of one record, the newest stored first and last.
	finding("z", "h.z", "8", "update_refused", "newest", later)
	finding("z", "h.z", "8", "would_write", "older", recAt)
	finding("z", "i.z", "9", "would_write", "older", recAt)
	finding("z", "i.z", "9", "update_refused", "newest", later)

	wanted := func(zone, name, value string) DNSWanted { return DNSWanted{zone, name, "A", value} }
	records := []DNSWanted{wanted("z", "i.z", "9"), wanted("z", "h.z", "8"), wanted("y", "d.y", "4"),
		wanted("y", "c.y", "3"), wanted("z", "b.z", "2"), wanted("z", "a.z", "1"), wanted("z", "a.z", "1"),
		wanted("z", "e.z", "5"), wanted("z", "f.z", "6"),
		// The same record in another zone or with another value.
		wanted("y", "g.z", "7"), wanted("z", "g.z", "0")}
	for i := range 2000 {
		records = append(records, wanted(fmt.Sprintf("%d.z", i), "n", "1"))
	}
	open := func(records []DNSWanted) (got []string) {
		t.Helper()
		err := inTx(t, s, func(tx *sql.Tx) (err error) {
			got, err = s.DNSRecordsOpenIn(ctx, tx, records)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := []string{"A a.z → 1: dry run", "A b.z → 2", "A c.y → 3: REFUSED", "A d.y → 4: now other",
		"A h.z → 8: newest", "A i.z → 9: newest"}
	if got := open(records); !slices.Equal(got, want) {
		t.Errorf("open = %q, want %q", got, want)
	}
	if got := open(nil); len(got) != 0 {
		t.Errorf("no records: %q", got)
	}
}

func TestNotificationAddIn(t *testing.T) {
	ctx := t.Context()
	s, _ := openTest(t)
	n := Notification{Type: "change-set-failed", Severity: "error", Title: "failed", Entity: "operation=1",
		Detail: json.RawMessage(`{"k":1}`), Time: recAt}
	add := func(end error) (got Notification) {
		t.Helper()
		err := inTx(t, s, func(tx *sql.Tx) (err error) {
			if got, err = s.NotificationAddIn(ctx, tx, n); err != nil {
				t.Fatal(err)
			}
			return end
		})
		if !errors.Is(err, end) {
			t.Fatal(err)
		}
		return got
	}
	add(errors.New("boom"))
	if c, err := s.NotificationsCount(ctx, NotificationQuery{}); err != nil || c != 0 {
		t.Fatalf("after rollback: %d, %v", c, err)
	}
	got := add(nil)
	rows, _, unread, err := s.Notifications(ctx, NotificationQuery{})
	if err != nil || unread != 1 || len(rows) != 1 {
		t.Fatalf("%d rows, %d unread, %v", len(rows), unread, err)
	}
	if got.ID == "" || rows[0].ID != got.ID || rows[0].Type != n.Type || rows[0].Severity != n.Severity ||
		string(rows[0].Detail) != `{"k":1}` || !rows[0].Time.Equal(recAt) {
		t.Errorf("stored %+v, returned %+v", rows[0], got)
	}
}
