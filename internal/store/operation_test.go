package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestRenameKeepsNotifications(t *testing.T) {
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
		if m.version > 21 {
			break
		}
		body, err := migrations.ReadFile("migrations/" + m.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyMigration(ctx, db, m.version, string(body)); err != nil {
			t.Fatal(err)
		}
	}
	older := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	newer, read := older.Add(time.Hour), older.Add(2*time.Hour)
	const insert = `INSERT INTO notifications (id, type, severity, title, entity, detail, time, read_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := db.ExecContext(ctx, insert, "a", "t1", "info", "one", "e1", `{"k":1}`, older, read); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, insert, "b", "t2", "warning", "two", "e2", `{"k":2}`, newer, nil); err != nil {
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
	got, _, unread, err := s.Notifications(ctx, NotificationQuery{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Notification{
		{ID: "b", Type: "t2", Severity: "warning", Title: "two", Entity: "e2", Detail: json.RawMessage(`{"k":2}`), Time: newer},
		{ID: "a", Type: "t1", Severity: "info", Title: "one", Entity: "e1", Detail: json.RawMessage(`{"k":1}`), Time: older, ReadAt: &read},
	}
	if !reflect.DeepEqual(got, want) || unread != 1 {
		t.Errorf("notifications = %+v (unread %d), want %+v", got, unread, want)
	}
	objects := func(query string) (n int) {
		t.Helper()
		if err := s.db.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := objects(`SELECT count(*) FROM sqlite_master WHERE name = 'notifications'`); n != 0 {
		t.Error("table notifications still exists")
	}
	if n := objects(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'mooring_notifications'
		AND name IN ('notification_time_id', 'notification_type_time', 'notification_read_at')`); n != 3 {
		t.Errorf("%d of 3 indexes on mooring_notifications", n)
	}
}

// cut is the key expiry the tests pass when no key has expired.
var cut = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func op(id, key string, at time.Time) Operation {
	return Operation{ID: id, Kind: OperationBatch, Status: OperationDone, Key: key,
		BodySHA256: "cd", ETag: `"e"`, Result: json.RawMessage(`{"n":1}`), CreatedAt: at}
}

// stored counts the operations, revisions and draft changes.
func stored(t *testing.T, s *SQLite) [3]int {
	t.Helper()
	return [3]int{count(t, s, "operations"), count(t, s, "revisions"), count(t, s, "draft_changes")}
}

func headOf(t *testing.T, s *SQLite) string {
	t.Helper()
	d, err := s.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return d.HeadID
}

// hooked counts the calls of the OnDraftChange hook.
func hooked(s *SQLite) *int {
	n := new(int)
	s.OnDraftChange(func() { *n++ })
	return n
}

func TestCommitOperation(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	calls := hooked(s)
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	ch := change("/v1/batch")

	d, err := s.CommitOperation(ctx, cut, base.ID, rev("batch"), &ch, op("o1", "k1", at))
	if err != nil {
		t.Fatal(err)
	}
	if d.HeadID == base.ID || len(d.Changes) != 1 || *calls != 1 {
		t.Errorf("draft = %+v, hook calls %d", d, *calls)
	}
	if got := stored(t, s); got != [3]int{1, 2, 1} {
		t.Errorf("operations, revisions, changes = %v", got)
	}
	got, err := s.OperationByKey(ctx, "k1", at)
	want := op("o1", "k1", at)
	want.FinishedAt = new(at)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("operation = %+v, %v", got, err)
	}

	only, err := s.CommitOperation(ctx, cut, d.HeadID, Revision{}, nil, op("o2", "", at))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(only, d) || *calls != 1 {
		t.Errorf("without a change: draft = %+v, hook calls %d", only, *calls)
	}
	if got := stored(t, s); got != [3]int{2, 2, 1} {
		t.Errorf("without a change: %v", got)
	}

	for name, c := range map[string]*Change{"change": &ch, "no change": nil} {
		if _, err := s.CommitOperation(ctx, cut, base.ID, rev("late"), c, op("o3", "", at)); !errors.Is(err, ErrStale) {
			t.Errorf("stale, %s: %v", name, err)
		}
	}
	if got := stored(t, s); got != [3]int{2, 2, 1} {
		t.Errorf("after stale: %v", got)
	}
}

func TestCommitOperationRefused(t *testing.T) {
	ctx := t.Context()
	s, dir := openTest(t)
	base, err := s.Import(ctx, rev("import"))
	if err != nil {
		t.Fatal(err)
	}
	calls := hooked(s)
	ch := change("/v1/batch")
	check := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: no error", name)
		}
		if got := stored(t, s); got != [3]int{0, 1, 0} || headOf(t, s) != base.ID || *calls != 0 {
			t.Errorf("%s: stored %v, head %s, hook calls %d", name, got, headOf(t, s), *calls)
		}
	}

	undo := refuse(t, dir, "refuse", "INSERT ON operations")
	_, err = s.CommitOperation(ctx, cut, base.ID, rev("batch"), &ch, op("o1", "", time.Now()))
	check("operation refused", err)
	undo()

	s.afterRevision = func() error { return errors.New("boom") }
	_, err = s.CommitOperation(ctx, cut, base.ID, rev("batch"), &ch, op("o1", "", time.Now()))
	check("revision refused", err)
}

func TestCommitOperationIn(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	calls := hooked(s)
	if _, err := s.db.ExecContext(ctx, "CREATE TABLE own (v text)"); err != nil {
		t.Fatal(err)
	}
	ch := change("/v1/batch")
	run := func(finish func(*sql.Tx) error) Draft {
		t.Helper()
		tx, err := s.DB().BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "INSERT INTO own (v) VALUES ('x')"); err != nil {
			t.Fatal(err)
		}
		d, err := s.CommitOperationIn(ctx, tx, cut, base.ID, rev("batch"), &ch, op("o1", "k1", time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if err := finish(tx); err != nil {
			t.Fatal(err)
		}
		return d
	}

	run((*sql.Tx).Rollback)
	if got := stored(t, s); got != [3]int{0, 1, 0} || count(t, s, "own") != 0 || headOf(t, s) != base.ID {
		t.Errorf("after rollback: %v, own %d, head %s", got, count(t, s, "own"), headOf(t, s))
	}
	d := run((*sql.Tx).Commit)
	if got := stored(t, s); got != [3]int{1, 2, 1} || count(t, s, "own") != 1 || headOf(t, s) != d.HeadID {
		t.Errorf("after commit: %v, own %d, head %s want %s", got, count(t, s, "own"), headOf(t, s), d.HeadID)
	}
	if *calls != 0 {
		t.Errorf("hook calls before AnnounceDraft: %d", *calls)
	}
	s.AnnounceDraft()
	if *calls != 1 {
		t.Errorf("hook calls after AnnounceDraft: %d", *calls)
	}
}

func TestOperationKey(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	put := func(head string, keyCut time.Time, o Operation) (Draft, error) {
		ch := change("/v1/batch")
		return s.CommitOperation(ctx, keyCut, head, rev("batch"), &ch, o)
	}
	d, err := put(base.ID, cut, op("o1", "k", at))
	if err != nil {
		t.Fatal(err)
	}
	for _, since := range []time.Time{at.Add(-time.Second), at} {
		if got, err := s.OperationByKey(ctx, "k", since); err != nil || got.ID != "o1" {
			t.Errorf("since %v: %+v, %v", since, got, err)
		}
	}
	if _, err := s.OperationByKey(ctx, "k", at.Add(time.Second)); !errors.Is(err, ErrNotFound) {
		t.Errorf("after the cut: %v", err)
	}

	// Young: the row was created at the cut, not before it.
	if _, err := put(d.HeadID, at, op("o2", "k", at.Add(time.Hour))); !errors.Is(err, ErrOperationKey) {
		t.Errorf("young key: %v", err)
	}
	if got := stored(t, s); got != [3]int{1, 2, 1} || headOf(t, s) != d.HeadID {
		t.Errorf("young key stored something: %v", got)
	}

	d, err = put(d.HeadID, at.Add(time.Second), op("o2", "k", at.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.OperationByKey(ctx, "k", cut); err != nil || got.ID != "o2" {
		t.Errorf("expired key used again: %+v, %v", got, err)
	}
	if n := count(t, s, "operations WHERE id = 'o1' AND idem_key IS NULL"); n != 1 {
		t.Error("the old row is not there without its key")
	}

	for _, id := range []string{"o3", "o4"} {
		if d, err = put(d.HeadID, cut, op(id, "", at)); err != nil {
			t.Fatalf("%s without a key: %v", id, err)
		}
	}
	if _, err := s.OperationByKey(ctx, "", cut); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty key: %v", err)
	}
}

func TestCancelOperationIn(t *testing.T) {
	ctx := t.Context()
	s, _ := imported(t)
	calls := hooked(s)
	tx, err := s.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.CancelOperationIn(ctx, tx, op("o1", "k", time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	const want = "operations WHERE id = 'o1' AND status = 'cancelled' AND idem_key IS NULL AND result IS NULL"
	if n := count(t, s, want); n != 1 {
		t.Error("no cancelled row without key and result")
	}
	if got := stored(t, s); got != [3]int{1, 1, 0} || *calls != 0 {
		t.Errorf("stored %v, hook calls %d", got, *calls)
	}
}

func TestOperationPrune(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for id, when := range map[string]time.Time{"old": at.Add(-time.Second), "at": at, "new": at.Add(time.Second)} {
		if _, err := s.CommitOperation(ctx, cut, base.ID, Revision{}, nil, op(id, "", when)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.OperationPrune(ctx, at); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if count(t, s, "operations") != 2 || count(t, s, "operations WHERE id = 'old'") != 0 {
		t.Error("wrong rows pruned")
	}
}

func TestRevisionIDGiven(t *testing.T) {
	ctx := t.Context()
	s, base := imported(t)
	given := rev("given")
	given.ID = "0190a000-0000-7000-8000-000000000001"
	ch := change("/v1/batch")
	ch.Staged = &LifecycleStaged{IDs: []string{"h"}, Names: []string{"n"}, StagedAt: time.Now()}
	d, err := s.Commit(ctx, base.ID, given, ch)
	if err != nil {
		t.Fatal(err)
	}
	staged, ok, err := s.LifecycleStagedGet(ctx)
	if err != nil || !ok {
		t.Fatalf("staged: %v, %v", ok, err)
	}
	if d.HeadID != given.ID || staged.ETag != `"`+given.ID+`"` {
		t.Errorf("head %s, staged ETag %s", d.HeadID, staged.ETag)
	}
}
