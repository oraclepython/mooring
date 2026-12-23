package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var testModel = []byte(`{"model_version":3,"global":{"comments":[],"body":[]}}`)

func rev(summary string) Revision {
	return Revision{Model: testModel, ModelVersion: 3, RenderedSHA256: "ab", Summary: summary}
}

func change(path string) Change {
	return Change{Method: "PATCH", Path: path, Summary: "s", Result: "ok"}
}

func imported(t *testing.T) (*SQLite, Revision) {
	t.Helper()
	s, _ := openTest(t)
	r, err := s.Import(context.Background(), rev("import"))
	if err != nil {
		t.Fatal(err)
	}
	return s, r
}

func TestImport(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if e, err := s.Empty(ctx); err != nil || !e {
		t.Fatalf("Empty = %v, %v", e, err)
	}
	if _, err := s.Draft(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Draft before import: %v", err)
	}
	r, err := s.Import(ctx, rev("import"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Cause != CauseImport || r.ParentID != "" || r.CreatedAt.IsZero() {
		t.Fatalf("import revision %+v", r)
	}
	d, err := s.Draft(ctx)
	if err != nil || d.BaseID != r.ID || d.HeadID != r.ID || len(d.Changes) != 0 {
		t.Fatalf("Draft = %+v, %v", d, err)
	}
	if _, err := s.Import(ctx, rev("again")); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("second Import: %v", err)
	}
	got, err := s.Revision(ctx, r.ID)
	if err != nil || string(got.Model) != string(testModel) {
		t.Fatalf("Revision = %q, %v", got.Model, err)
	}
	if _, err := s.Revision(ctx, uuid.NewString()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing revision: %v", err)
	}
}

func TestIDsAreV7AndSortByCreation(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	ids := []string{r.ID}
	head := r.ID
	for range 20 {
		d, err := s.Commit(ctx, head, rev("c"), change("/v1/x"))
		if err != nil {
			t.Fatal(err)
		}
		head = d.HeadID
		ids = append(ids, head)
	}
	for _, id := range ids {
		u, err := uuid.Parse(id)
		if err != nil || u.Version() != 7 {
			t.Fatalf("id %s: version %v, %v", id, u.Version(), err)
		}
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("ids not sorted by creation: %v", ids)
	}
	list, err := s.Revisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, l := range list {
		if l.Model != nil {
			t.Fatal("Revisions includes the model")
		}
		listed = append(listed, l.ID)
	}
	slices.Reverse(listed)
	if !slices.Equal(listed, ids) {
		t.Fatalf("Revisions not newest first")
	}
}

func TestCommitAndReset(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	d, err := s.Commit(ctx, r.ID, rev("one"), change("/v1/a"))
	if err != nil {
		t.Fatal(err)
	}
	ch := change("/v1/b")
	ch.Renames = map[string]string{"a": "b"}
	d, err = s.Commit(ctx, d.HeadID, rev("two"), ch)
	if err != nil {
		t.Fatal(err)
	}
	if d.Changes[0].Renames != nil || d.Changes[1].Renames["a"] != "b" {
		t.Errorf("renames: %v %v", d.Changes[0].Renames, d.Changes[1].Renames)
	}
	if d.BaseID != r.ID || len(d.Changes) != 2 || d.Changes[0].Seq != 1 || d.Changes[1].Seq != 2 ||
		d.Changes[1].RevisionID != d.HeadID || d.Changes[1].Path != "/v1/b" {
		t.Fatalf("draft %+v", d)
	}
	head, err := s.Revision(ctx, d.HeadID)
	if err != nil || head.Cause != CauseDraft || head.ParentID != d.Changes[0].RevisionID {
		t.Fatalf("head %+v, %v", head, err)
	}
	if _, err := s.Reset(ctx, r.ID); !errors.Is(err, ErrStale) {
		t.Fatalf("stale Reset: %v", err)
	}
	d, err = s.Reset(ctx, d.HeadID)
	if err != nil || d.HeadID != r.ID || len(d.Changes) != 0 {
		t.Fatalf("Reset = %+v, %v", d, err)
	}
}

func TestCommitStaleWritesNothing(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	d, err := s.Commit(ctx, r.ID, rev("one"), change("/v1/a"))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.Revisions(ctx)
	if _, err := s.Commit(ctx, r.ID, rev("stale"), change("/v1/b")); !errors.Is(err, ErrStale) {
		t.Fatalf("stale Commit: %v", err)
	}
	after, _ := s.Revisions(ctx)
	d2, _ := s.Draft(ctx)
	if len(after) != len(before) || d2.HeadID != d.HeadID || len(d2.Changes) != 1 {
		t.Fatalf("stale Commit wrote: %d -> %d revisions, draft %+v", len(before), len(after), d2)
	}
}

func TestCommitFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	boom := errors.New("boom")
	s.afterRevision = func() error { return boom }
	if _, err := s.Commit(ctx, r.ID, rev("one"), change("/v1/a")); !errors.Is(err, boom) {
		t.Fatalf("Commit: %v", err)
	}
	s.afterRevision = nil
	list, _ := s.Revisions(ctx)
	d, _ := s.Draft(ctx)
	if len(list) != 1 || d.HeadID != r.ID || len(d.Changes) != 0 {
		t.Fatalf("not rolled back: %d revisions, draft %+v", len(list), d)
	}
}

func TestModelVersionChecked(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	bad := rev("bad")
	bad.ModelVersion = 99
	if _, err := s.Commit(ctx, r.ID, bad, change("/v1/a")); !errors.Is(err, ErrModelVersion) {
		t.Fatalf("Commit unknown model version: %v", err)
	}
}

// revisionRows reads every revisions column of every row as text.
func revisionRows(t *testing.T, s *SQLite) map[string]string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		"SELECT id, coalesce(parent_id,''), model, model_version, rendered_sha256, created_at, cause, summary FROM revisions")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, p, m, v, h, c, ca, su string
		if err := rows.Scan(&id, &p, &m, &v, &h, &c, &ca, &su); err != nil {
			t.Fatal(err)
		}
		out[id] = p + "|" + m + "|" + v + "|" + h + "|" + c + "|" + ca + "|" + su
	}
	return out
}

func TestRevisionsAreNeverRewritten(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	head := r.ID
	seen := map[string]string{}
	for i := range 12 {
		if i%4 == 3 {
			d, err := s.Reset(ctx, head)
			if err != nil {
				t.Fatal(err)
			}
			head = d.HeadID
		} else {
			d, err := s.Commit(ctx, head, rev("c"), change("/v1/x"))
			if err != nil {
				t.Fatal(err)
			}
			head = d.HeadID
		}
		now := revisionRows(t, s)
		for id, row := range seen {
			if now[id] != row {
				t.Fatalf("revision %s changed or vanished", id)
			}
		}
		seen = now
	}
	if len(seen) != 10 {
		t.Fatalf("%d revisions, want 10", len(seen))
	}
	if err := s.client.Revision.DeleteOneID(r.ID).Exec(ctx); err == nil {
		t.Fatal("deleting a revision through ent succeeded")
	}
}

func TestTokens(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	id, plain, err := s.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(plain)
	if err != nil || len(raw) != 32 {
		t.Fatalf("plaintext not 256-bit: %d bytes, %v", len(raw), err)
	}
	tok, err := s.client.Token.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256([]byte(plain)); string(tok.Hash) != string(sum[:]) {
		t.Fatal("stored value is not the SHA-256 of the plaintext")
	}
	if got, ok, err := s.TokenCheck(ctx, plain); err != nil || !ok || got != id {
		t.Fatalf("TokenCheck = %q, %v, %v", got, ok, err)
	}
	if _, ok, _ := s.TokenCheck(ctx, plain+"x"); ok {
		t.Fatal("wrong token accepted")
	}
	if err := s.TokenDelete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.TokenCheck(ctx, plain); ok {
		t.Fatal("deleted token accepted")
	}
	if err := s.TokenDelete(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestTokenList(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if l, err := s.TokenList(ctx); err != nil || len(l) != 0 {
		t.Fatalf("empty store: %v, %v", l, err)
	}
	a, _, err := s.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	l, err := s.TokenList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 || l[0].ID != a || l[1].ID != b || l[0].CreatedAt.IsZero() {
		t.Fatalf("TokenList = %+v, want %s then %s with times", l, a, b)
	}
}

func TestAudit(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if err := s.Audit(ctx, AuditEntry{TokenID: "t", Method: "GET", Path: "/v1/draft", Status: 200}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.client.AuditLog.Query().Count(ctx); err != nil || n != 1 {
		t.Fatalf("audit rows %d, %v", n, err)
	}
}

func TestConcurrentCommitsOnSameHead(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	errs := make(chan error, 8)
	for range 8 {
		go func() {
			_, err := s.Commit(ctx, r.ID, rev("c"), change("/v1/x"))
			errs <- err
		}()
	}
	ok, stale := 0, 0
	for range 8 {
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.Is(err, ErrStale):
			stale++
		default:
			t.Error(err)
		}
	}
	d, err := s.Draft(ctx)
	if err != nil || ok != 1 || stale != 7 || len(d.Changes) != 1 {
		t.Fatalf("ok=%d stale=%d changes=%d err=%v", ok, stale, len(d.Changes), err)
	}
}

func TestAdoptMovesBase(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	head := r.ID
	for range 2 {
		d, err := s.Commit(ctx, head, rev("c"), change("/v1/x"))
		if err != nil {
			t.Fatal(err)
		}
		head = d.HeadID
	}
	before, err := s.Revisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Adopt(ctx, head)
	if err != nil {
		t.Fatal(err)
	}
	if d.BaseID != head || d.HeadID != head || len(d.Changes) != 0 {
		t.Fatalf("Adopt = %+v, want base = head = %s, no changes", d, head)
	}
	if got, err := s.Draft(ctx); err != nil || got.BaseID != head || got.HeadID != head || len(got.Changes) != 0 {
		t.Fatalf("Draft after Adopt = %+v, %v", got, err)
	}
	after, err := s.Revisions(ctx)
	if err != nil || len(after) != len(before) {
		t.Fatalf("revisions %d -> %d, %v", len(before), len(after), err)
	}
}

func TestAdoptStaleHead(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	d, err := s.Commit(ctx, r.ID, rev("c"), change("/v1/x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Adopt(ctx, r.ID); !errors.Is(err, ErrStale) {
		t.Fatalf("stale Adopt: %v", err)
	}
	if got, err := s.Draft(ctx); err != nil || got.BaseID != r.ID || got.HeadID != d.HeadID || len(got.Changes) != 1 {
		t.Fatalf("stale Adopt changed the draft: %+v, %v", got, err)
	}
}

func TestAuditLiveSHA256(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := s.Audit(ctx, AuditEntry{Method: "POST", Path: "/v1/live/adopt", Status: 200, LiveSHA256: sum}); err != nil {
		t.Fatal(err)
	}
	row, err := s.client.AuditLog.Query().Only(ctx)
	if err != nil || row.LiveSha256 != sum {
		t.Fatalf("audit row %+v, %v", row, err)
	}
}

// TestMigrate0003KeepsAuditRows: 0003 rebuilds audit_log; rows, ids and
// values survive and live_sha256 starts empty.
func TestMigrate0003KeepsAuditRows(t *testing.T) {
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
		if m.version > 2 {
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
	for _, r := range []struct {
		id            int
		tok, meth, pa string
		st            int
	}{{7, "t1", "GET", "/v1/a", 200}, {9, "", "POST", "/v1/b", 409}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO audit_log (id, time, token_id, method, path, status) VALUES (?, '2026-11-29T10:00:00Z', ?, ?, ?, ?)`,
			r.id, r.tok, r.meth, r.pa, r.st); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.db.QueryContext(ctx, `SELECT id, token_id, method, path, status, live_sha256 FROM audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id, status int
		var tok, meth, path, sha string
		if err := rows.Scan(&id, &tok, &meth, &path, &status, &sha); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d|%s|%s|%s|%d|%q", id, tok, meth, path, status, sha))
	}
	if want := []string{`7|t1|GET|/v1/a|200|""`, `9||POST|/v1/b|409|""`}; !slices.Equal(got, want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
}

func TestRollbackCreatesRevisionOnBase(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	d, err := s.Commit(ctx, r.ID, rev("c"), change("/v1/x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rollback(ctx, d.HeadID, rev("back")); !errors.Is(err, ErrDraftNotEmpty) {
		t.Fatalf("with changes: %v", err)
	}
	d, err = s.Adopt(ctx, d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rollback(ctx, r.ID, rev("back")); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	n := len(mustRevisions(t, s))
	rb, err := s.Rollback(ctx, d.HeadID, rev("back"))
	if err != nil {
		t.Fatal(err)
	}
	if rb.Cause != CauseRollback || rb.ParentID != d.BaseID || rb.ID == d.BaseID {
		t.Fatalf("rollback revision %+v, base was %s", rb, d.BaseID)
	}
	got, err := s.Draft(ctx)
	if err != nil || got.BaseID != rb.ID || got.HeadID != rb.ID || len(got.Changes) != 0 {
		t.Fatalf("draft %+v, %v", got, err)
	}
	if len(mustRevisions(t, s)) != n+1 {
		t.Fatal("history was rewritten")
	}
}

func mustRevisions(t *testing.T, s *SQLite) []Revision {
	t.Helper()
	rs, err := s.Revisions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestReconcileCreatesRevisionOnBase: a reconcile revision has cause
// reconcile and the base as parent, becomes base and head, needs an empty
// draft and the current head, and keeps history.
func TestReconcileCreatesRevisionOnBase(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	d, err := s.Commit(ctx, r.ID, rev("c"), change("/v1/x"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reconcile(ctx, d.HeadID, rev("live")); !errors.Is(err, ErrDraftNotEmpty) {
		t.Fatalf("with changes: %v", err)
	}
	if d, err = s.Adopt(ctx, d.HeadID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reconcile(ctx, r.ID, rev("live")); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	n := len(mustRevisions(t, s))
	rc, err := s.Reconcile(ctx, d.HeadID, rev("live"))
	if err != nil {
		t.Fatal(err)
	}
	if rc.Cause != CauseReconcile || rc.ParentID != d.BaseID || rc.ID == d.BaseID {
		t.Fatalf("reconcile revision %+v, base was %s", rc, d.BaseID)
	}
	if got, err := s.Revision(ctx, rc.ID); err != nil || got.Cause != CauseReconcile {
		t.Fatalf("stored %+v, %v", got, err)
	}
	got, err := s.Draft(ctx)
	if err != nil || got.BaseID != rc.ID || got.HeadID != rc.ID || len(got.Changes) != 0 {
		t.Fatalf("draft %+v, %v", got, err)
	}
	if len(mustRevisions(t, s)) != n+1 {
		t.Fatal("history was rewritten")
	}
}

func TestStoreReadsV1(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	if _, err := s.db.ExecContext(ctx, "UPDATE revisions SET model_version = 1 WHERE id = ?", r.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Revision(ctx, r.ID)
	if err != nil || got.ModelVersion != 1 {
		t.Fatalf("Revision of a v1 row: %+v %v", got, err)
	}
	old := rev("old")
	old.ModelVersion = 1
	if _, err := s.Commit(ctx, r.ID, old, change("/v1/a")); !errors.Is(err, ErrModelVersion) {
		t.Fatalf("Commit with version 1: %v", err)
	}
}

func TestCommitStoresBodyNotInDraft(t *testing.T) {
	s, base := imported(t)
	ctx := context.Background()
	ch := change("/v1/a")
	ch.Body = json.RawMessage(`{"secret":"s3cr3t"}`)
	d, err := s.Commit(ctx, base.ID, rev("a"), ch)
	if err != nil {
		t.Fatal(err)
	}
	if d.Changes[0].Body != nil || d.Changes[0].Ops != nil {
		t.Fatalf("Commit's Draft carries a body: %+v", d.Changes[0])
	}
	d, err = s.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d.Changes[0].Body != nil || d.Changes[0].Ops != nil {
		t.Fatalf("Draft carries a body: %+v", d.Changes[0])
	}
	ops, ok, err := s.DraftOps(ctx)
	if err != nil || !ok || len(ops) != 1 || string(ops[0].Body) != `{"secret":"s3cr3t"}` || ops[0].Method != "PATCH" {
		t.Fatalf("ops = %+v ok=%v err=%v", ops, ok, err)
	}
}

func TestDraftOpsBatchExpands(t *testing.T) {
	s, base := imported(t)
	ctx := context.Background()
	ch := change("/v1/batch")
	ch.Ops = []Op{{Method: "POST", Path: "/v1/1", Body: json.RawMessage(`{"a":1}`)}, {Method: "POST", Path: "/v1/2"}, {Method: "DELETE", Path: "/v1/3"}}
	d, err := s.Commit(ctx, base.ID, rev("a"), ch)
	if err != nil {
		t.Fatal(err)
	}
	ch2 := change("/v1/b")
	ch2.Body = json.RawMessage(`{"b":2}`)
	if _, err := s.Commit(ctx, d.HeadID, rev("b"), ch2); err != nil {
		t.Fatal(err)
	}
	ops, ok, err := s.DraftOps(ctx)
	if err != nil || !ok || len(ops) != 4 {
		t.Fatalf("ops = %+v ok=%v err=%v", ops, ok, err)
	}
	if ops[0].Path != "/v1/1" || ops[2].Path != "/v1/3" || ops[3].Path != "/v1/b" || string(ops[3].Body) != `{"b":2}` {
		t.Fatalf("order/bodies: %+v", ops)
	}
}

func TestDraftOpsDeleteWithoutBody(t *testing.T) {
	s, base := imported(t)
	ctx := context.Background()
	if _, err := s.Commit(ctx, base.ID, rev("a"), Change{Method: "DELETE", Path: "/v1/x"}); err != nil {
		t.Fatal(err)
	}
	ops, ok, err := s.DraftOps(ctx)
	if err != nil || !ok || len(ops) != 1 || ops[0].Body != nil || ops[0].Method != "DELETE" {
		t.Fatalf("ops = %+v ok=%v err=%v", ops, ok, err)
	}
}

func TestDraftOpsPreMigrationNotReplayable(t *testing.T) {
	s, base := imported(t)
	ctx := context.Background()
	if err := s.client.DraftChange.Create().SetSeq(1).SetMethod("PATCH").SetPath("/v1/old").
		SetRevisionID(base.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	_, ok, err := s.DraftOps(ctx)
	if err != nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestDraftOpsEmpty(t *testing.T) {
	s, _ := imported(t)
	ops, ok, err := s.DraftOps(context.Background())
	if err != nil || !ok || len(ops) != 0 {
		t.Fatalf("ops = %+v ok=%v err=%v", ops, ok, err)
	}
}

func TestDriftRecordCurrentResolve(t *testing.T) {
	s, _ := imported(t)
	ctx := context.Background()
	if _, err := s.DriftRecord(ctx, DriftEvent{Kind: DriftClear, LiveSHA256: "aa", Inode: 7, BaseRevision: "r"}, ""); err != nil {
		t.Fatal(err)
	}
	want := []DriftChange{{EntityID: "pool=1", Field: "ranges"}}
	rec, err := s.DriftRecord(ctx, DriftEvent{Kind: DriftDrift, LiveSHA256: "bb", Inode: 8, BaseRevision: "r",
		Diff: json.RawMessage(`{"x":1}`), Changed: want}, "")
	if err != nil || !strings.HasPrefix(rec.ID, "drift=") || rec.DetectedAt.IsZero() {
		t.Fatalf("rec = %+v err=%v", rec, err)
	}
	cur, err := s.DriftCurrent(ctx)
	if err != nil || cur.ID != rec.ID || cur.Kind != DriftDrift || cur.Inode != 8 || !slices.Equal(cur.Changed, want) ||
		string(cur.Diff) != `{"x":1}` || cur.ResolvedAt != nil {
		t.Fatalf("cur = %+v err=%v", cur, err)
	}
	// a resolve that fails (no such reason) stores nothing
	clearEv := DriftEvent{Kind: DriftClear, LiveSHA256: "cc", BaseRevision: "r"}
	if _, err := s.DriftRecord(ctx, clearEv, "bogus"); err == nil {
		t.Fatal("bogus reason accepted")
	}
	if cur, err = s.DriftCurrent(ctx); err != nil || cur.ID != rec.ID || cur.ResolvedAt != nil {
		t.Fatalf("after a failed resolve: cur = %+v err=%v", cur, err)
	}
	after, err := s.DriftRecord(ctx, clearEv, "reconcile")
	if err != nil || after.ResolvedAt != nil {
		t.Fatalf("after = %+v err=%v", after, err)
	}
	all, err := s.client.DriftEvent.Query().All(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("%d events, %v", len(all), err)
	}
	for _, e := range all {
		if resolved := e.ID == rec.ID; (e.ResolvedAt != nil) != resolved ||
			resolved && (e.ResolvedBy == nil || string(*e.ResolvedBy) != "reconcile") {
			t.Errorf("%s %s resolved at %v by %v", e.ID, e.Kind, e.ResolvedAt, e.ResolvedBy)
		}
	}
}

// TestDriftPrune: events older than the cut go, but never the newest one,
// which DriftCurrent returns.
func TestDriftPrune(t *testing.T) {
	s, _ := imported(t)
	ctx := context.Background()
	now := time.Now()
	record := func(age time.Duration) string {
		e, err := s.DriftRecord(ctx, DriftEvent{Kind: DriftClear, LiveSHA256: "aa", BaseRevision: "r", DetectedAt: now.Add(-age)}, "")
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	prune := func(want int, keep ...string) {
		t.Helper()
		n, err := s.DriftPrune(ctx, now.Add(-24*time.Hour))
		if err != nil || n != want {
			t.Fatalf("pruned %d, %v, want %d", n, err, want)
		}
		ids, err := s.client.DriftEvent.Query().IDs(ctx)
		slices.Sort(ids)
		slices.Sort(keep)
		if err != nil || !slices.Equal(ids, keep) {
			t.Fatalf("left %v, %v, want %v", ids, err, keep)
		}
	}
	prune(0)
	record(72 * time.Hour)
	newest := record(48 * time.Hour)
	prune(1, newest)
	fresh := record(time.Hour)
	prune(1, fresh)
}

func TestDriftCurrentNone(t *testing.T) {
	s, _ := imported(t)
	if _, err := s.DriftCurrent(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

// TestReconcileRebaseKeepsChanges: the draft's changes survive a rebase,
// re-pointed to the new head; the ops are unchanged.
func TestReconcileRebaseKeepsChanges(t *testing.T) {
	ctx := context.Background()
	s, r := imported(t)
	ch := change("/v1/x")
	ch.Body = json.RawMessage(`{"a":1}`)
	d, err := s.Commit(ctx, r.ID, rev("c"), ch)
	if err != nil {
		t.Fatal(err)
	}
	opsBefore, _, _ := s.DraftOps(ctx)
	if _, err := s.ReconcileRebase(ctx, "stale", rev("live"), rev("head")); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	nd, err := s.ReconcileRebase(ctx, d.HeadID, rev("live"), rev("head"))
	if err != nil {
		t.Fatal(err)
	}
	if nd.BaseID == r.ID || nd.HeadID == nd.BaseID || len(nd.Changes) != 1 {
		t.Fatalf("draft %+v", nd)
	}
	c := nd.Changes[0]
	if c.Seq != 1 || c.Path != "/v1/x" || c.Method != "PATCH" || c.RevisionID != nd.HeadID {
		t.Fatalf("change %+v", c)
	}
	got, err := s.Draft(ctx)
	if err != nil || got.BaseID != nd.BaseID || got.HeadID != nd.HeadID {
		t.Fatalf("stored %+v, %v", got, err)
	}
	ops, ok, err := s.DraftOps(ctx)
	if err != nil || !ok || len(ops) != 1 || string(ops[0].Body) != string(opsBefore[0].Body) {
		t.Fatalf("ops %+v ok=%v err=%v", ops, ok, err)
	}
	b, _ := s.Revision(ctx, nd.BaseID)
	h, _ := s.Revision(ctx, nd.HeadID)
	if b.Cause != CauseReconcile || b.ParentID != r.ID || h.Cause != CauseDraft || h.ParentID != b.ID {
		t.Fatalf("base %+v head %+v", b, h)
	}
}
