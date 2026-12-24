package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDeploymentCRUD(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	a, err := s.DeploymentCreate(ctx, Deployment{RevisionID: "r1", Status: DeploymentRunning, RenderedSHA256: "aa", Started: t0})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ID) != 36 || a.RevisionID != "r1" || a.Status != DeploymentRunning {
		t.Fatalf("created %+v", a)
	}
	b, err := s.DeploymentCreate(ctx, Deployment{RevisionID: "r2", Status: DeploymentRunning, RenderedSHA256: "bb", Started: t0.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	a.Status, a.Backup, a.Problems, a.Finished = DeploymentRestored, "dhcpd.conf.mooring-x", []string{"line 1", "line 2"}, t0.Add(30*time.Second)
	if err := s.DeploymentUpdate(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := s.DeploymentGet(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != DeploymentRestored || got.Backup != a.Backup || !slices.Equal(got.Problems, a.Problems) ||
		!got.Finished.Equal(a.Finished) || !got.Started.Equal(t0) || got.RenderedSHA256 != "aa" {
		t.Fatalf("got %+v, want %+v", got, a)
	}
	list, err := s.DeploymentList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID || !list[0].Finished.IsZero() {
		t.Fatalf("list %+v", list)
	}
	if _, err := s.DeploymentGet(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get missing: %v", err)
	}
	if err := s.DeploymentUpdate(ctx, Deployment{ID: "nope", Status: DeploymentFailed}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}

func TestDeploymentPage(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	add := func(t *testing.T, s *SQLite, d Deployment) Deployment {
		t.Helper()
		if d.Status == "" {
			d.Status = DeploymentApplied
		}
		d.RenderedSHA256 = "aa"
		out, err := s.DeploymentCreate(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	page := func(t *testing.T, s *SQLite, q string, limit, offset int) ([]string, int) {
		t.Helper()
		list, total, err := s.DeploymentPage(ctx, q, limit, offset)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, d := range list {
			ids = append(ids, d.ID)
		}
		return ids, total
	}
	want := func(t *testing.T, s *SQLite, q string, limit, offset, total int, ids ...string) {
		t.Helper()
		got, n := page(t, s, q, limit, offset)
		if !slices.Equal(got, ids) || n != total {
			t.Errorf("q=%q limit=%d offset=%d: %v total %d, want %v total %d", q, limit, offset, got, n, ids, total)
		}
	}

	for _, n := range []int{0, 1, 25, 26} {
		s, _ := openTest(t)
		var newest []string
		for i := range n {
			// the older the row, the later it is created: the order is by started, not by id
			d := add(t, s, Deployment{RevisionID: "r", Started: t0.Add(-time.Duration(i) * time.Minute)})
			newest = append(newest, d.ID)
		}
		cut := min(n, 25)
		want(t, s, "", 25, 0, n, newest[:cut]...)
		want(t, s, "", 25, 25, n, newest[cut:]...)
		want(t, s, "", 0, 0, n, newest...)
		want(t, s, "", 25, 100, n)
	}

	s, _ := openTest(t)
	a := add(t, s, Deployment{RevisionID: "rev-alpha", Status: DeploymentFailed, Backup: "bak-100%", Started: t0})
	b := add(t, s, Deployment{RevisionID: "rev-beta", Status: DeploymentRestored, Backup: "bak_b", Started: t0})
	c := add(t, s, Deployment{RevisionID: "rev-gamma", Status: DeploymentRestoreFailed, Started: t0})
	// equal started: the higher id comes first
	byID := []string{a.ID, b.ID, c.ID}
	slices.Sort(byID)
	slices.Reverse(byID)
	want(t, s, "", 0, 0, 3, byID...)
	want(t, s, "", 2, 1, 3, byID[1:]...)
	want(t, s, "", 0, 1, 3, byID[1:]...)
	want(t, s, a.ID, 25, 0, 1, a.ID)
	want(t, s, strings.ToUpper(a.ID), 25, 0, 1, a.ID)
	want(t, s, "V-BET", 25, 0, 1, b.ID)
	want(t, s, "FAILED", 25, 0, 2, filterIDs(byID, a.ID, c.ID)...)
	want(t, s, "BAK-1", 25, 0, 1, a.ID)
	want(t, s, "%", 25, 0, 1, a.ID)
	want(t, s, "_", 25, 0, 2, filterIDs(byID, b.ID, c.ID)...) // c: status restore_failed
	want(t, s, "k_", 25, 0, 1, b.ID)
	want(t, s, "zz", 25, 0, 0)
	want(t, s, "rev-", 1, 0, 3, byID[0])
}

// filterIDs keeps the ids of list that are in keep, in list's order.
func filterIDs(list []string, keep ...string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(id string) bool { return !slices.Contains(keep, id) })
}

func TestDeploymentLatestApplied(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	want := func(id string) {
		t.Helper()
		got, ok, err := s.DeploymentLatestApplied(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ok != (id != "") || got.ID != id {
			t.Fatalf("latest applied %q %v, want %q", got.ID, ok, id)
		}
	}
	create := func(rev string, status DeploymentStatus, recordOnly bool, at time.Duration) string {
		t.Helper()
		d, err := s.DeploymentCreate(ctx, Deployment{RevisionID: rev, Status: status, RecordOnly: recordOnly, RenderedSHA256: "aa", Started: t0.Add(at)})
		if err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	want("")
	d1 := create("r1", DeploymentApplied, false, 0)
	create("r2", DeploymentApplied, true, time.Minute)
	create("r3", DeploymentFailed, false, 2*time.Minute)
	want(d1)
	want(create("r4", DeploymentApplied, false, 3*time.Minute))
}

// TestMigrate0004KeepsData: a database at schema 3 with revisions, a draft,
// tokens and audit rows keeps them all through 0004, and the deployments
// table starts empty.
func TestMigrate0004KeepsData(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, dbFile)+"?"+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ensureVersionTable(ctx, db); err != nil {
		t.Fatal(err)
	}
	ms, err := migrationList()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.version > 3 {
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
	for _, q := range []string{
		`INSERT INTO revisions (id, model, model_version, rendered_sha256, created_at, cause, summary) VALUES ('r1', '{}', 1, 'aa', '2026-11-29T10:00:00Z', 'import', 'import')`,
		`INSERT INTO drafts (id, base_revision_id, head_revision_id) VALUES (1, 'r1', 'r1')`,
		`INSERT INTO tokens (id, hash, created_at) VALUES ('t1', x'00', '2026-11-29T10:00:00Z')`,
		`INSERT INTO audit_log (id, time, token_id, method, path, status, live_sha256) VALUES (5, '2026-11-29T10:00:00Z', 't1', 'GET', '/v1/a', 200, 'bb')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); len(v) < 4 || v[3] != 4 {
		t.Fatalf("versions %v", v)
	}
	var got string
	if err := s.db.QueryRowContext(ctx, `SELECT r.id || '|' || r.rendered_sha256 || '|' || d.head_revision_id || '|' || t.id || '|' || a.id || a.live_sha256
		FROM revisions r, drafts d, tokens t, audit_log a`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "r1|aa|r1|t1|5bb" {
		t.Fatalf("rows %q", got)
	}
	list, err := s.DeploymentList(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("deployments %v, %v", list, err)
	}
	d, err := s.DeploymentCreate(ctx, Deployment{RevisionID: "r1", Status: DeploymentRunning, RenderedSHA256: "aa", Started: time.Now()})
	if err != nil || d.ID == "" {
		t.Fatalf("create after migrate: %+v, %v", d, err)
	}
}

func TestDeploymentRecordOnlyField(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	a, err := s.DeploymentCreate(ctx, Deployment{RevisionID: "r1", Status: DeploymentRunning, RenderedSHA256: "aa", Started: t0, RecordOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.DeploymentGet(ctx, a.ID)
	if err != nil || !got.RecordOnly {
		t.Fatalf("got %+v, %v", got, err)
	}
	a.Status = DeploymentApplied
	if err := s.DeploymentUpdate(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.DeploymentGet(ctx, a.ID); !got.RecordOnly {
		t.Fatal("update lost record_only")
	}
	// A row written before the column existed (no value) reads false.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO deployments (id, revision_id, status, rendered_sha256, started, backup) VALUES ('old', 'r0', 'applied', 'bb', ?, '')`, t0); err != nil {
		t.Fatal(err)
	}
	if got, err = s.DeploymentGet(ctx, "old"); err != nil || got.RecordOnly {
		t.Fatalf("old row %+v, %v", got, err)
	}
}

// TestMigrate0006KeepsDeploymentRows: a database at schema 5 keeps its
// deployments through 0006, which gives them record_only false.
func TestMigrate0006KeepsDeploymentRows(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 5)
	db := openRaw(t, dir)
	if _, err := db.ExecContext(ctx, `INSERT INTO deployments (id, revision_id, status, rendered_sha256, started, backup) VALUES ('d1', 'r1', 'applied', 'aa', '2026-11-29T10:00:00Z', 'b1')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 6) {
		t.Fatalf("versions %v", v)
	}
	got, err := s.DeploymentGet(ctx, "d1")
	if err != nil || got.RecordOnly || got.Backup != "b1" || got.Status != DeploymentApplied {
		t.Fatalf("row %+v, %v", got, err)
	}
}

func TestDeploymentDelete(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	r, err := s.Import(ctx, rev("import"))
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	create := func(status DeploymentStatus) Deployment {
		t.Helper()
		d, err := s.DeploymentCreate(ctx, Deployment{RevisionID: r.ID, Status: status, RenderedSHA256: "aa", Started: t0})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	gone, kept, running := create(DeploymentApplied), create(DeploymentFailed), create(DeploymentRunning)
	e := hent("h1", hT0)
	e.DeploymentID, e.RevisionID = gone.ID, r.ID
	if err := s.RecordHistory(ctx, []HistoryEntry{e}); err != nil {
		t.Fatal(err)
	}

	if err := s.DeploymentDelete(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeploymentGet(ctx, gone.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("get deleted: %v", err)
	}
	if err := s.DeploymentDelete(ctx, running.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete running: %v", err)
	}
	for _, id := range []string{gone.ID, "nope"} {
		if err := s.DeploymentDelete(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("delete %s again or unknown: %v", id, err)
		}
	}
	list, err := s.DeploymentList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	page, total, err := s.DeploymentPage(ctx, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range [][]Deployment{list, page} {
		var ids []string
		for _, d := range l {
			ids = append(ids, d.ID)
		}
		slices.Sort(ids)
		want := []string{kept.ID, running.ID}
		slices.Sort(want)
		if !slices.Equal(ids, want) {
			t.Errorf("left %v, want %v", ids, want)
		}
	}
	if total != 2 {
		t.Errorf("total %d, want 2", total)
	}
	if _, err := s.GetHistory(ctx, "h1"); err != nil {
		t.Errorf("history entry: %v", err)
	}
	if _, err := s.Revision(ctx, r.ID); err != nil {
		t.Errorf("revision: %v", err)
	}
}
