package api

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
)

// holdHook runs inside a transaction of a database that has a trigger calling
// test_hold().
var holdHook atomic.Pointer[func()]

func init() {
	sqlite.MustRegisterScalarFunction("test_hold", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		if h := holdHook.Load(); h != nil {
			(*h)()
		}
		return nil, nil
	})
}

// holdSave runs h once, inside the next save of a draft change.
func holdSave(t *testing.T, f *fixture, h func()) {
	t.Helper()
	sideExec(t, f, `CREATE TRIGGER hold AFTER INSERT ON draft_changes BEGIN SELECT test_hold(); END`)
	var done atomic.Bool
	once := func() {
		if done.CompareAndSwap(false, true) {
			h()
		}
	}
	holdHook.Store(&once)
	t.Cleanup(func() { holdHook.Store(nil) })
}

func sideDB(t *testing.T, f *fixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func sideExec(t *testing.T, f *fixture, q string) {
	t.Helper()
	if _, err := sideDB(t, f).Exec(q); err != nil {
		t.Fatal(err)
	}
}

func sideCount(t *testing.T, f *fixture, q string) (n int) {
	t.Helper()
	if err := sideDB(t, f).QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func sqliteOf(f *fixture) *store.SQLite {
	return f.srv.store.(*auditRecorder).Store.(*store.SQLite)
}

// durably makes f save batches through a real durable.Runner on its store.
func durably(t *testing.T, f *fixture) {
	t.Helper()
	st := sqliteOf(f)
	r, err := durable.Start(t.Context(), durable.Config{DB: st.DB(), Log: f.srv.log,
		Abandoned: func(ctx context.Context, tx store.SQLTx, id string) error {
			return st.CancelOperationIn(ctx, tx, store.Operation{ID: id, Kind: store.OperationBatch, CreatedAt: time.Now()})
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Stop(5 * time.Second); err != nil {
			t.Error(err)
		}
	})
	f.srv.SetOperations(durable.Operations{Runner: r, Store: st})
}

func batchKeyFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := batchFixture(t)
	f.srv.RegisterKeysZones()
	durably(t, f)
	return f, tag
}

// crashedCopy is where copyDB put the database, opened as a new process would.
func openCrashed(t *testing.T, orig *fixture, dir string) *fixture {
	t.Helper()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec := &auditRecorder{Store: st}
	logs := &bytes.Buffer{}
	s := NewServer(Config{}, rec, &draft.Pipeline{Store: rec}, slog.New(slog.NewJSONHandler(logs, nil)))
	s.RegisterRead()
	s.RegisterGlobal()
	s.RegisterReservations()
	s.RegisterBatch()
	f := &fixture{srv: s, audit: rec, logs: logs, token: orig.token, tokID: orig.tokID, dir: dir}
	durably(t, f)
	return f
}

// copyDB copies f's database as it is on disk now, into a new folder.
func copyDB(t *testing.T, db *sql.DB, dir string) {
	if _, err := db.Exec(`VACUUM INTO ?`, filepath.Join(dir, "mooring.db")); err != nil {
		t.Error(err)
	}
}

func crashDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "crashed")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

const (
	opA = `[{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"a.example\""}}]`
	opB = `[{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"b.example\""}}]`
)

func batchBody(ops string) string { return `{"operations":` + ops + `}` }

func (f *fixture) keyed(tag, ops string, keys ...string) *httptest.ResponseRecorder {
	return f.keyedCtx(context.Background(), tag, ops, keys...)
}

func (f *fixture) keyedCtx(ctx context.Context, tag, ops string, keys ...string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, f.keyedReq(ctx, tag, ops, keys...))
	return w
}

func (f *fixture) keyedReq(ctx context.Context, tag, ops string, keys ...string) *http.Request {
	req := httptest.NewRequestWithContext(ctx, "POST", "/v1/draft/batch", strings.NewReader(batchBody(ops)))
	req.Header.Set("Authorization", f.authHdr())
	req.Header.Set("If-Match", tag)
	for _, k := range keys {
		req.Header.Add("Idempotency-Key", k)
	}
	return req
}

// wantRepeated checks that again is first marked as repeated.
func wantRepeated(t *testing.T, first, again *httptest.ResponseRecorder) {
	t.Helper()
	a, b := body(t, first, 200), body(t, again, 200)
	if _, ok := a["repeated"]; ok {
		t.Errorf("a first answer says repeated: %v", a)
	}
	if b["repeated"] != true {
		t.Errorf("repeated %v", b["repeated"])
	}
	delete(b, "repeated")
	if !reflect.DeepEqual(a, b) {
		t.Errorf("repeated answer differs:\n%s\n%s", first.Body, again.Body)
	}
	if got, want := again.Header().Get("ETag"), first.Header().Get("ETag"); got != want || got == "" {
		t.Errorf("ETag %q want %q", got, want)
	}
}

func revisions(t *testing.T, f *fixture) int {
	t.Helper()
	return sideCount(t, f, `SELECT count(*) FROM revisions`)
}

func TestBatchRepeated(t *testing.T) {
	f, tag := batchKeyFixture(t)
	first := f.keyed(tag, opA, "k1")
	t1 := first.Header().Get("ETag")
	second := f.keyed(t1, opB, "k2")
	body(t, second, 200)
	now, n := second.Header().Get("ETag"), revisions(t, f)
	wantRepeated(t, first, f.keyed(tag, opA, "k1"))
	f.unchanged(t, now)
	if got := revisions(t, f); got != n {
		t.Errorf("%d revisions, want %d", got, n)
	}

	// A batch that changed nothing.
	same := f.keyed(now, opB, "k3")
	if m := body(t, same, 200); m["changed"] != false {
		t.Fatalf("changed %v", m["changed"])
	}
	moved := f.keyed(now, opA, "k4")
	body(t, moved, 200)
	wantRepeated(t, same, f.keyed(now, opB, "k3"))
	f.unchanged(t, moved.Header().Get("ETag"))
	if got := sideCount(t, f, `SELECT count(*) FROM operations WHERE status='done'`); got != 4 {
		t.Errorf("%d operations, want 4", got)
	}
	// Without a key the batch is recorded too, without the body's hash.
	body(t, f.keyed(moved.Header().Get("ETag"), opB), 200)
	if got := sideCount(t, f, `SELECT count(*) FROM operations WHERE idem_key IS NULL AND body_sha256=''`); got != 1 {
		t.Errorf("%d operations without key and hash, want 1", got)
	}
}

func TestBatchKeyReused(t *testing.T) {
	f, tag := batchKeyFixture(t)
	w := f.keyed(tag, opA, "k1")
	body(t, w, 200)
	now := w.Header().Get("ETag")
	w = f.keyed(now, opB, "k1")
	body(t, w, 422)
	var p struct {
		Errors []struct{ Code, Message string }
	}
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if len(p.Errors) != 1 || p.Errors[0].Code != "idempotency_key_reused" ||
		p.Errors[0].Message != "this Idempotency-Key was used for another batch; send a new key" {
		t.Errorf("%s", w.Body)
	}
	f.unchanged(t, now)
}

func TestBatchKeyInvalid(t *testing.T) {
	f, tag := batchKeyFixture(t)
	for name, keys := range map[string][]string{
		"empty": {""}, "long": {strings.Repeat("k", 129)}, "space": {"a b"}, "control": {"a\x7f"}, "two": {"a", "b"},
	} {
		w := f.keyed(tag, opA, keys...)
		body(t, w, 400)
		code, msg := errorAt(t, w.Body.Bytes(), "Idempotency-Key")
		if code != "invalid_value" || msg != "Idempotency-Key is 1 to 128 visible ASCII characters" {
			t.Errorf("%s: %s", name, w.Body)
		}
	}
	f.unchanged(t, tag)
	body(t, f.keyed(tag, opA, "!~"+strings.Repeat("k", 126)), 200)
}

func TestBatchKeyExpired(t *testing.T) {
	f, tag := batchKeyFixture(t)
	w := f.keyed(tag, opA, "k1")
	body(t, w, 200)
	now := w.Header().Get("ETag")
	sideExec(t, f, `UPDATE operations SET created_at=datetime('now','-25 hours')`)
	sideExec(t, f, `UPDATE operations SET created_at=datetime(created_at,'-1 day')`)
	body(t, f.keyed(tag, opA, "k1"), 412)
	m := body(t, f.keyed(now, opB, "k1"), 200)
	if _, ok := m["repeated"]; ok || m["changed"] != true {
		t.Errorf("answered from the store: %v", m)
	}
	if got := sideCount(t, f, `SELECT count(*) FROM operations WHERE idem_key='k1'`); got != 1 {
		t.Errorf("%d rows hold the key", got)
	}
}

// TestBatchSavedThoughCloseFails: a batch that is stored is answered as
// stored, also when DBOS cannot mark its workflow finished.
func TestBatchSavedThoughCloseFails(t *testing.T) {
	f, tag := batchKeyFixture(t)
	var events atomic.Int32
	sqliteOf(f).OnDraftChange(func() { events.Add(1) })
	sideExec(t, f, `CREATE TRIGGER noclose BEFORE UPDATE ON workflow_status
		WHEN NEW.status = 'SUCCESS' BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	first := f.keyed(tag, opA, "k1")
	body(t, first, 200)
	if n := events.Load(); n != 1 {
		t.Errorf("%d draft events", n)
	}
	wantRepeated(t, first, f.keyed(tag, opA, "k1"))
}

// signalWriter closes wrote at the first byte of the answer.
type signalWriter struct {
	*httptest.ResponseRecorder
	wrote chan struct{}
	done  bool
}

func (w *signalWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseRecorder.Write(b)
	if !w.done {
		w.done = true
		close(w.wrote)
	}
	return n, err
}

func wait(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestBatchKeyConcurrent(t *testing.T) {
	f, tag := batchKeyFixture(t)
	other := f.keyed(tag, opB, "other")
	body(t, other, 200)
	t1 := other.Header().Get("ETag")

	held, release, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{}, 8)
	holdSave(t, f, func() { close(held); <-release })
	free := func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}
	defer free()
	f.srv.keys.waiting = func() { waiting <- struct{}{} }

	run := func() (*httptest.ResponseRecorder, chan struct{}) {
		w, done := httptest.NewRecorder(), make(chan struct{})
		go func() {
			defer close(done)
			f.srv.ServeHTTP(w, f.keyedReq(context.Background(), t1, opA, "same"))
		}()
		return w, done
	}
	first, done1 := run()
	wait(t, held, "the save")
	second, done2 := run()
	wait(t, waiting, "the second request to wait for the key")

	// Another key is not held up: its stored answer is written meanwhile.
	sw := &signalWriter{ResponseRecorder: httptest.NewRecorder(), wrote: make(chan struct{})}
	done3 := make(chan struct{})
	go func() {
		defer close(done3)
		f.srv.ServeHTTP(sw, f.keyedReq(context.Background(), tag, opB, "other"))
	}()
	wait(t, sw.wrote, "the answer to another key")

	// Waiting ends with the context. (A cancelled request does not pass
	// authentication, so the lock is asked directly.)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.srv.keys.lock(ctx, "same"); !errors.Is(err, context.Canceled) {
		t.Errorf("lock of a held key with a cancelled context: %v", err)
	}

	free()
	for i, c := range []chan struct{}{done1, done2, done3} {
		wait(t, c, fmt.Sprintf("request %d", i))
	}
	wantRepeated(t, first, second)
	f.unchanged(t, first.Header().Get("ETag"))
	if got := sideCount(t, f, `SELECT count(*) FROM operations`); got != 2 {
		t.Errorf("%d operations, want 2", got)
	}
	if n := len(f.srv.keys.m); n != 0 {
		t.Errorf("%d key locks left", n)
	}
}

func TestBatchRefusedNotRemembered(t *testing.T) {
	f, tag := batchKeyFixture(t)
	bad := f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"fixed_addresses":["192.0.2.6"]}}]`)
	if m := body(t, f.keyed(tag, bad, "k1"), 422); m["findings"] == nil {
		t.Fatalf("no findings: %v", m)
	}
	if got := sideCount(t, f, `SELECT count(*) FROM operations`); got != 0 {
		t.Fatalf("%d operations after a refusal", got)
	}
	good := f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"fixed_addresses":["192.0.2.7"]}}]`)
	body(t, f.keyed(tag, good, "k1"), 200)
	if got := sideCount(t, f, `SELECT count(*) FROM operations WHERE idem_key='k1'`); got != 1 {
		t.Errorf("%d operations hold the key", got)
	}
}

func TestBatchCrashBeforeSave(t *testing.T) {
	f, tag := batchKeyFixture(t)
	db, dir := sideDB(t, f), crashDir(t)
	holdSave(t, f, func() { copyDB(t, db, dir) })
	body(t, f.keyed(tag, opA, "k1"), 200)

	c := openCrashed(t, f, dir)
	c.unchanged(t, tag)
	if got := sideCount(t, c, `SELECT count(*) FROM operations WHERE status='cancelled' AND idem_key IS NULL`); got != 1 {
		t.Errorf("%d cancelled operations without a key, want 1", got)
	}
	if got := sideCount(t, c, `SELECT count(*) FROM operations WHERE status='done'`); got != 0 {
		t.Errorf("%d done operations before the retry", got)
	}
	w := c.keyed(tag, opA, "k1")
	m := body(t, w, 200)
	if _, ok := m["repeated"]; ok || m["changed"] != true {
		t.Errorf("retry: %v", m)
	}
	wantRepeated(t, w, c.keyed(tag, opA, "k1"))
	if got := sideCount(t, c, `SELECT count(*) FROM draft_changes`); got != 1 {
		t.Errorf("%d draft changes, want 1", got)
	}
}

func TestBatchCrashAfterSave(t *testing.T) {
	f, tag := batchKeyFixture(t)
	db, dir := sideDB(t, f), crashDir(t)
	copied := false
	sqliteOf(f).OnDraftChange(func() {
		if !copied {
			copied = true
			copyDB(t, db, dir)
		}
	})
	first := f.keyed(tag, opA, "k1")
	body(t, first, 200)
	if !copied {
		t.Fatal("the database was not copied")
	}
	c := openCrashed(t, f, dir)
	wantRepeated(t, first, c.keyed(tag, opA, "k1"))
	c.unchanged(t, first.Header().Get("ETag"))
	if got := sideCount(t, c, `SELECT count(*) FROM draft_changes`); got != 1 {
		t.Errorf("%d draft changes, want 1", got)
	}
}

func TestBatchSaveRefused(t *testing.T) {
	f, tag := batchKeyFixture(t)
	events := 0
	sqliteOf(f).OnDraftChange(func() { events++ })
	sideExec(t, f, `CREATE TRIGGER no_op BEFORE INSERT ON operations BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	body(t, f.keyed(tag, opA, "k1"), 500)
	f.unchanged(t, tag)
	if events != 0 {
		t.Errorf("%d draft events after a failed save", events)
	}
	sideExec(t, f, `DROP TRIGGER no_op`)
	body(t, f.keyed(tag, opA, "k1"), 200)
	if events != 1 {
		t.Errorf("%d draft events, want 1", events)
	}
}

func TestBatchNoSecretStored(t *testing.T) {
	f, tag := batchKeyFixture(t)
	ops := `[{"method":"POST","path":"/v1/keys","body":{"name":"k9","algorithm":"hmac-sha256","secret":"` + fakeSecretA + `"}}]`
	w := f.keyed(tag, ops, "k1")
	body(t, w, 200)
	wantRepeated(t, w, f.keyed(tag, ops, "k1"))
	for _, q := range []string{`SELECT count(*) FROM operations`, `SELECT count(*) FROM workflow_status`} {
		if got := sideCount(t, f, q); got != 1 {
			t.Fatalf("%s: %d, want 1", q, got)
		}
	}
	bad := []string{fakeSecretA, base64.StdEncoding.EncodeToString([]byte(fakeSecretA))}
	db := sideDB(t, f)
	var tables []string
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT IN ('revisions','draft_changes')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		rows, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals, dest := make([]any, len(cols)), make([]any, len(cols))
			for i := range vals {
				dest[i] = &vals[i]
			}
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				s := fmt.Sprint(v)
				dec, _ := base64.StdEncoding.DecodeString(s)
				for _, secret := range bad {
					if strings.Contains(s, secret) || bytes.Contains(dec, []byte(secret)) {
						t.Errorf("a secret is in %s.%s", table, cols[i])
					}
				}
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	for _, secret := range bad {
		if strings.Contains(f.logs.String(), secret) {
			t.Error("a secret is in the log")
		}
	}
}

func TestBatchClientGone(t *testing.T) {
	f, tag := batchKeyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	holdSave(t, f, cancel)
	f.keyedCtx(ctx, tag, opA, "k1")
	if ctx.Err() == nil {
		t.Fatal("the request was not cancelled during the save")
	}
	m := body(t, f.keyed(tag, opA, "k1"), 200)
	if m["repeated"] != true || m["changed"] != true {
		t.Errorf("retry: %v", m)
	}
	f.unchanged(t, m["etag"].(string))
}

func TestDryRunNoOperation(t *testing.T) {
	f, tag := batchKeyFixture(t)
	for _, key := range []string{"k1", "not a key"} {
		w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), batchBody(opA), "If-Match", tag, "Idempotency-Key", key)
		body(t, w, 200)
	}
	for _, q := range []string{`SELECT count(*) FROM operations`, `SELECT count(*) FROM workflow_status`} {
		if got := sideCount(t, f, q); got != 0 {
			t.Errorf("%s: %d, want 0", q, got)
		}
	}
}
