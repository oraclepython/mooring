package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

func auditCount(t *testing.T, s *SQLite) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestAuditRetention: rows older than the cut are deleted, newer kept; a
// cut in the distant past (retention 0 never calls prune) deletes nothing.
func TestAuditRetention(t *testing.T) {
	ctx := context.Background()
	s, _ := imported(t)
	now := time.Now()
	for _, age := range []int{400, 366, 364, 1, 0} {
		if err := s.Audit(ctx, AuditEntry{Time: now.AddDate(0, 0, -age), Method: "GET", Path: "/v1/x", Status: 200}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.AuditPrune(ctx, now.AddDate(-100, 0, 0)); err != nil || n != 0 {
		t.Fatalf("far cut: %d, %v", n, err)
	}
	n, err := s.AuditPrune(ctx, now.AddDate(0, 0, -365))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v; want 2", n, err)
	}
	if got := auditCount(t, s); got != 3 {
		t.Fatalf("%d rows left, want 3", got)
	}
}

// TestRetentionNeverTouchesRevisions: pruning every audit row leaves the
// revisions, the draft, tokens and deployments alone.
func TestRetentionNeverTouchesRevisions(t *testing.T) {
	ctx := context.Background()
	s, rev := imported(t)
	if _, _, err := s.TokenCreate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeploymentCreate(ctx, Deployment{RevisionID: rev.ID, Status: DeploymentRunning, RenderedSHA256: "aa", Started: time.Now().AddDate(-5, 0, 0)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Audit(ctx, AuditEntry{Time: time.Now().AddDate(-5, 0, 0), Method: "GET", Path: "/v1/x", Status: 200}); err != nil {
		t.Fatal(err)
	}
	count := func() string {
		var out string
		if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM revisions) || '|' || (SELECT count(*) FROM drafts) || '|' ||
			(SELECT count(*) FROM tokens) || '|' || (SELECT count(*) FROM deployments)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := count()
	if n, err := s.AuditPrune(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if after := count(); after != before {
		t.Fatalf("tables changed: %s -> %s", before, after)
	}
}

// TestAuditAggregateRow: count and remotes round-trip; an ordinary row has
// count 1 and remotes 0.
func TestAuditAggregateRow(t *testing.T) {
	ctx := context.Background()
	s, _ := imported(t)
	if err := s.Audit(ctx, AuditEntry{Method: "*", Path: "unauthenticated", Status: 401, Count: 7, Remotes: 3}); err != nil {
		t.Fatal(err)
	}
	if err := s.Audit(ctx, AuditEntry{Method: "GET", Path: "/v1/x", Status: 200}); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.db.QueryRow(`SELECT group_concat(count || ':' || remotes, ',') FROM (SELECT count, remotes FROM audit_log ORDER BY id)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "7:3,1:0" {
		t.Fatalf("rows %q", got)
	}
}

// TestMigrate0005KeepsAuditRows: a database at schema 4 keeps its audit
// rows through 0005, which gives them count 1 and remotes 0.
func TestMigrate0005KeepsAuditRows(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 4)
	db := openRaw(t, dir)
	if _, err := db.ExecContext(ctx, `INSERT INTO audit_log (id, time, token_id, method, path, status, live_sha256) VALUES (5, '2026-11-29T10:00:00Z', 't1', 'GET', '/v1/a', 200, 'bb')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 5) {
		t.Fatalf("versions %v", v)
	}
	var got string
	if err := s.db.QueryRow(`SELECT id || '|' || token_id || '|' || live_sha256 || '|' || count || '|' || remotes FROM audit_log`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "5|t1|bb|1|0" {
		t.Fatalf("row %q", got)
	}
}

// TestAuditPruneBatches: the prune deletes in statements of at most
// pruneBatch rows until none is left, so a large backlog never holds the
// database in one long statement; newer rows stay.
func TestAuditPruneBatches(t *testing.T) {
	ctx := context.Background()
	s, _ := imported(t)
	defer func(b int, h func(int)) { pruneBatch, pruneBatchHook = b, h }(pruneBatch, pruneBatchHook)
	pruneBatch = 10
	var batches []int
	pruneBatchHook = func(n int) { batches = append(batches, n) }
	now := time.Now()
	for i := range 28 {
		age := 400
		if i == 9 || i == 19 || i == 27 {
			age = 1 // three new rows interleaved
		}
		if err := s.Audit(ctx, AuditEntry{Time: now.AddDate(0, 0, -age), Method: "GET", Path: "/v1/x", Status: 200}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.AuditPrune(ctx, now.AddDate(0, 0, -365))
	if err != nil || n != 25 {
		t.Fatalf("pruned %d, %v; want 25", n, err)
	}
	if got := auditCount(t, s); got != 3 {
		t.Fatalf("%d rows left, want 3", got)
	}
	if len(batches) != 3 || batches[0] != 10 || batches[1] != 10 || batches[2] != 5 {
		t.Fatalf("batches %v, want [10 10 5]", batches)
	}
}
