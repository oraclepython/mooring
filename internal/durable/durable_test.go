package durable

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// abandoned records the ids Abandoned was called with; it writes a row, so a
// test sees that its transaction was committed.
type abandoned struct {
	mu  sync.Mutex
	ids []string
}

func (a *abandoned) close(ctx context.Context, tx store.SQLTx, id string) error {
	a.mu.Lock()
	a.ids = append(a.ids, id)
	a.mu.Unlock()
	_, err := tx.ExecContext(ctx, "INSERT INTO t VALUES (?)", "abandoned "+id)
	return err
}

func (a *abandoned) calls() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.ids)
}

type env struct {
	dir string
	st  *store.SQLite
	r   *Runner
	log *syncBuffer
	ab  *abandoned
}

// openDB opens a Mooring database with the test's table t.
func openDB(t *testing.T, dir string) *store.SQLite {
	t.Helper()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.DB().Exec("CREATE TABLE IF NOT EXISTS t (id TEXT)"); err != nil {
		t.Fatal(err)
	}
	return st
}

func startOn(t *testing.T, st *store.SQLite) env {
	t.Helper()
	return startWith(t, st, Follow{})
}

func startWith(t *testing.T, st *store.SQLite, f Follow) env {
	t.Helper()
	e := env{st: st, log: &syncBuffer{}, ab: &abandoned{}}
	log := slog.New(slog.NewJSONHandler(e.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r, err := Start(t.Context(), Config{DB: st.DB(), Log: log, Abandoned: e.ab.close, Follow: f})
	if err != nil {
		t.Fatal(err)
	}
	e.r = r
	t.Cleanup(func() { r.Stop(5 * time.Second) })
	return e
}

func start(t *testing.T) env {
	t.Helper()
	dir := t.TempDir()
	e := startOn(t, openDB(t, dir))
	e.dir = dir
	return e
}

func insert(id string) Save {
	return func(ctx context.Context, tx store.SQLTx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO t VALUES (?)", id)
		return err
	}
}

func rows(t *testing.T, db *sql.DB) []string {
	t.Helper()
	return column(t, db, "SELECT id FROM t ORDER BY id")
}

func column(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	res, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	var out []string
	for res.Next() {
		var s string
		if err := res.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// status is DBOS's status of the workflow id, "" when it has no record.
func status(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var s string
	err := db.QueryRow("SELECT status FROM workflow_status WHERE workflow_uuid = ?", id).Scan(&s)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return s
}

func exec1(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	res, err := db.Exec(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("%s: %d rows", query, n)
	}
}

func TestDo(t *testing.T) {
	e := start(t)
	if err := e.r.Do("op1", insert("op1")); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, e.st.DB()); !slices.Equal(got, []string{"op1"}) {
		t.Errorf("rows %v", got)
	}
	until(t, "the workflow's end", func() bool { return status(t, e.st.DB(), "op1") == "SUCCESS" })
}

// dump returns every value of every table not in skip.
func dump(t *testing.T, db *sql.DB, skip []string) (tables []string, all string) {
	t.Helper()
	var b strings.Builder
	for _, name := range column(t, db, "SELECT name FROM sqlite_master WHERE type = 'table'") {
		if slices.Contains(skip, name) {
			continue
		}
		tables = append(tables, name)
		res, err := db.Query(`SELECT * FROM "` + name + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := res.Columns()
		for res.Next() {
			vals := make([]any, len(cols))
			for i := range vals {
				vals[i] = new(any)
			}
			if err := res.Scan(vals...); err != nil {
				t.Fatal(err)
			}
			for _, v := range vals {
				x := *v.(*any)
				if raw, ok := x.([]byte); ok {
					x = string(raw)
				}
				s := fmt.Sprint(x)
				b.WriteString(s + "\n")
				// DBOS stores encoded errors as base64.
				if dec, err := base64.StdEncoding.DecodeString(s); err == nil {
					b.Write(dec)
				}
			}
		}
		res.Close()
	}
	return tables, b.String()
}

func TestDoError(t *testing.T) {
	st := openDB(t, t.TempDir())
	mooring := column(t, st.DB(), "SELECT name FROM sqlite_master WHERE type = 'table'")
	e := startOn(t, st)
	reason := errors.New("s3cret")
	err := e.r.Do("op1", func(ctx context.Context, tx store.SQLTx) error {
		if err := insert("op1")(ctx, tx); err != nil {
			return err
		}
		return fmt.Errorf("cannot: %w", reason)
	})
	if !errors.Is(err, reason) {
		t.Fatalf("err %v", err)
	}
	if got := rows(t, st.DB()); len(got) != 0 {
		t.Errorf("rows %v", got)
	}
	tables, all := dump(t, st.DB(), mooring)
	if !slices.Contains(tables, "workflow_status") || !slices.Contains(tables, "operation_outputs") || !strings.Contains(all, "the operation was not saved") {
		t.Errorf("dump misses DBOS's record: tables %v", tables)
	}
	if strings.Contains(all, "s3cret") {
		t.Error("the reason is in a DBOS table")
	}
	if strings.Contains(e.log.String(), "s3cret") {
		t.Error("the reason is in the log")
	}
	if strings.Contains(e.log.String(), "cannot be gob-encoded") {
		t.Error("the fixed error is not registered with gob")
	}
}

func TestDoTooLate(t *testing.T) {
	e := start(t)
	e.r.maxWait = -time.Second
	ran := false
	err := e.r.Do("op1", func(context.Context, store.SQLTx) error { ran = true; return nil })
	if !errors.Is(err, ErrTooLate) || ran {
		t.Errorf("err %v, ran %v", err, ran)
	}
}

func TestDoPanic(t *testing.T) {
	e := start(t)
	err := e.r.Do("op1", func(ctx context.Context, tx store.SQLTx) error {
		insert("op1")(ctx, tx)
		panic("s3cret")
	})
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("err %v", err)
	}
	if strings.Contains(e.log.String(), "s3cret") {
		t.Error("the panic value is in the log")
	}
	if err := e.r.Do("op2", insert("op2")); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, e.st.DB()); !slices.Equal(got, []string{"op2"}) {
		t.Errorf("rows %v", got)
	}
}

func TestDoSameID(t *testing.T) {
	e := start(t)
	if err := e.r.Do("", insert("empty")); err == nil {
		t.Error("an empty id was accepted")
	}
	inSave, release, first := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		first <- e.r.Do("op1", func(ctx context.Context, tx store.SQLTx) error {
			close(inSave)
			<-release
			return insert("op1")(ctx, tx)
		})
	}()
	select {
	case <-inSave:
	case <-time.After(10 * time.Second):
		t.Fatal("the save did not run")
	}
	second := make(chan error, 1)
	go func() { second <- e.r.Do("op1", insert("second")) }()
	select {
	case err := <-second:
		if err == nil {
			t.Error("a running id was accepted")
		}
	case <-time.After(3 * time.Second):
		t.Error("the second Do of a running id waits")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := e.r.Do("op1", insert("third")); err == nil {
		t.Error("a used id was accepted")
	}
	if got := rows(t, e.st.DB()); !slices.Equal(got, []string{"op1"}) {
		t.Errorf("rows %v", got)
	}
}

func TestDoParallel(t *testing.T) {
	e := start(t)
	var wg sync.WaitGroup
	var want []string
	for i := range 20 {
		id := fmt.Sprintf("op%02d", i)
		want = append(want, id)
		wg.Go(func() {
			if err := e.r.Do(id, insert(id)); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		})
	}
	wg.Wait()
	if got := rows(t, e.st.DB()); !slices.Equal(got, want) {
		t.Errorf("rows %v", got)
	}
}

const childMode, childDir = "MOORING_DURABLE_CHILD", "MOORING_DURABLE_DIR"

// TestChild is the process the crash tests kill; it does nothing in a
// normal run.
func TestChild(t *testing.T) {
	mode := os.Getenv(childMode)
	if mode == "" {
		t.Skip("run by the crash tests")
	}
	if at, ok := strings.CutPrefix(mode, "begin-"); ok {
		childBegin(t, at)
	}
	e := startOn(t, openDB(t, os.Getenv(childDir)))
	err := e.r.Do("op1", func(ctx context.Context, tx store.SQLTx) error {
		if err := insert("op1")(ctx, tx); err != nil {
			return err
		}
		if mode == "in-save" {
			os.Exit(9)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	os.Exit(9)
}

// childBegin runs Begin and dies at the point at.
func childBegin(t *testing.T, at string) {
	die := func(where string) {
		if at == where {
			os.Exit(9)
		}
	}
	f := newFollower()
	f.wait = func(context.Context, string) error { die("in-wait"); return nil }
	f.close = func(ctx context.Context, tx store.SQLTx, id string) error {
		if err := insert("closed "+id)(ctx, tx); err != nil {
			return err
		}
		die("in-close")
		return nil
	}
	f.closed = func(string) { die("after-close") }
	if at != "after-save" {
		close(f.ready)
	}
	e := startWith(t, openDB(t, os.Getenv(childDir)), f.follow())
	err := e.r.Begin("op1", func(ctx context.Context, tx store.SQLTx) error {
		if err := insert("op1")(ctx, tx); err != nil {
			return err
		}
		die("in-save")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	die("after-save")
	<-t.Context().Done() // the workflow ends the process
}

// killed runs Do or Begin in a child process that dies at the point mode
// names, and returns its database, opened again.
func killed(t *testing.T, mode string) *store.SQLite {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChild$")
	cmd.Env = append(os.Environ(), childMode+"="+mode, childDir+"="+dir)
	out, err := cmd.CombinedOutput()
	if e, ok := errors.AsType[*exec.ExitError](err); !ok || e.ExitCode() != 9 {
		t.Fatalf("child: %v\n%s", err, out)
	}
	return openDB(t, dir)
}

const abandonedMsg = "operation abandoned by a stopped process; nothing was applied"

func TestKilled(t *testing.T) {
	t.Run("in the save", func(t *testing.T) {
		st := killed(t, "in-save")
		if got := status(t, st.DB(), "op1"); got != "PENDING" {
			t.Fatalf("status before the start %q", got)
		}
		e := startOn(t, st)
		if got := e.ab.calls(); !slices.Equal(got, []string{"op1"}) {
			t.Errorf("abandoned %v", got)
		}
		if got := rows(t, st.DB()); !slices.Equal(got, []string{"abandoned op1"}) {
			t.Errorf("rows %v", got)
		}
		if got := status(t, st.DB(), "op1"); got != "SUCCESS" {
			t.Errorf("status %q", got)
		}
		if l := e.log.String(); !strings.Contains(l, `"level":"WARN","msg":"`+abandonedMsg+`","id":"op1"`) {
			t.Errorf("no warning: %s", l)
		}
		if err := e.r.Stop(5 * time.Second); err != nil {
			t.Fatal(err)
		}
		if got := startOn(t, st).ab.calls(); len(got) != 0 {
			t.Errorf("abandoned again %v", got)
		}
	})
	kept := func(t *testing.T, st *store.SQLite) {
		t.Helper()
		for range 2 {
			e := startOn(t, st)
			if got := e.ab.calls(); len(got) != 0 {
				t.Errorf("abandoned %v", got)
			}
			if got := rows(t, st.DB()); !slices.Equal(got, []string{"op1"}) {
				t.Errorf("rows %v", got)
			}
			if got := status(t, st.DB(), "op1"); got != "SUCCESS" {
				t.Errorf("status %q", got)
			}
			if err := e.r.Stop(5 * time.Second); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("after Do", func(t *testing.T) { kept(t, killed(t, "after")) })
	// The step is committed, the workflow's status is not yet.
	t.Run("after the commit", func(t *testing.T) {
		st := killed(t, "after")
		exec1(t, st.DB(), "UPDATE workflow_status SET status = 'PENDING', completed_at = NULL WHERE workflow_uuid = 'op1'")
		kept(t, st)
	})
}

func TestLeftover(t *testing.T) {
	st := killed(t, "in-save")
	exec1(t, st.DB(), "UPDATE workflow_status SET application_version = '0' WHERE workflow_uuid = 'op1'")
	e := startOn(t, st)
	if got := e.ab.calls(); len(got) != 0 {
		t.Errorf("abandoned %v", got)
	}
	want := `"level":"WARN","msg":"operations left by another version of Mooring will not run","count":1,"ids":["op1"]`
	if l := e.log.String(); !strings.Contains(l, want) {
		t.Errorf("no warning: %s", l)
	}
}

func TestStop(t *testing.T) {
	e := start(t)
	if err := e.r.Do("op1", insert("op1")); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := e.st.DB().Ping(); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, e.st.DB()); len(got) != 1 {
		t.Errorf("rows %v", got)
	}
	l := e.log.String()
	if strings.Contains(l, `"level":"ERROR"`) || strings.Contains(l, `"level":"WARN"`) {
		t.Errorf("log: %s", l)
	}
	if !strings.Contains(l, `"component":"dbos"`) || strings.Contains(l, `"level":"INFO"`) {
		t.Errorf("DBOS's records are not marked, or not at DEBUG: %s", l)
	}
	if err := e.r.Do("late", insert("late")); err == nil {
		t.Error("Do after Stop was accepted")
	}
	e2 := startOn(t, e.st)
	if err := e2.r.Do("op2", insert("op2")); err != nil {
		t.Fatal(err)
	}
	// A save that committed just before the stop is not reported as failed.
	done := make(chan error, 1)
	go func() { done <- e2.r.Do("op3", insert("op3")) }()
	until(t, "op3's row", func() bool { return slices.Contains(rows(t, e.st.DB()), "op3") })
	if err := e2.r.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("a committed save: %v", err)
	}
}

// until waits for ok, which no event announces.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ended waits until no workflow of the given ids runs any more.
func ended(t *testing.T, e env, ids ...string) {
	t.Helper()
	until(t, "the workflows to end", func() bool {
		for _, id := range ids {
			if _, ok := e.r.jobs.Load(id); ok {
				return false
			}
			if status(t, e.st.DB(), id) == "PENDING" {
				return false
			}
		}
		return true
	})
}

const closeFailedMsg = "operation saved, but DBOS could not close its record; it is closed at the next start"

func TestDoSavedThoughCloseFails(t *testing.T) {
	e := start(t)
	if _, err := e.st.DB().Exec(`CREATE TRIGGER noclose BEFORE UPDATE ON workflow_status
		WHEN NEW.status = 'SUCCESS' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Do("op1", insert("op1")); err != nil {
		t.Errorf("a committed save: %v", err)
	}
	if got := rows(t, e.st.DB()); !slices.Equal(got, []string{"op1"}) {
		t.Fatalf("rows %v", got)
	}
	want := `"level":"ERROR","msg":"` + closeFailedMsg + `","id":"op1"`
	until(t, "the error line", func() bool { return strings.Contains(e.log.String(), want) })
	if _, err := e.st.DB().Exec("DROP TRIGGER noclose"); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	e2 := startOn(t, e.st)
	if got := rows(t, e.st.DB()); !slices.Equal(got, []string{"op1"}) {
		t.Errorf("rows after the start %v", got)
	}
	if got := e2.ab.calls(); len(got) != 0 {
		t.Errorf("abandoned %v", got)
	}
	if got := status(t, e.st.DB(), "op1"); got != "SUCCESS" {
		t.Errorf("status %q", got)
	}
}

// writeLock takes the database's write lock on a connection of its own and
// returns what releases it.
func writeLock(t *testing.T, dir string) (release func()) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() {
		if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
			t.Error(err)
		}
		conn.Close()
		db.Close()
	})
	t.Cleanup(release)
	return release
}

func TestDoLockedDatabase(t *testing.T) {
	t.Run("longer than maxWait", func(t *testing.T) {
		e := start(t)
		e.r.maxWait = 300 * time.Millisecond
		release := writeLock(t, e.dir)
		var ran atomic.Bool
		done := make(chan error, 1)
		go func() {
			done <- e.r.Do("op1", func(ctx context.Context, tx store.SQLTx) error {
				ran.Store(true)
				return insert("op1")(ctx, tx)
			})
		}()
		select {
		case err := <-done:
			if !errors.Is(err, ErrTooLate) {
				t.Errorf("err %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("Do waits for the lock")
			release()
			<-done
		}
		release()
		until(t, "the workflow's record", func() bool { return status(t, e.st.DB(), "op1") != "" })
		ended(t, e, "op1")
		if got := rows(t, e.st.DB()); len(got) != 0 || ran.Load() {
			t.Errorf("rows %v, ran %v", got, ran.Load())
		}
		if got := e.ab.calls(); len(got) != 0 || strings.Contains(e.log.String(), abandonedMsg) {
			t.Errorf("abandoned %v", got)
		}
		e.r.maxWait = 10 * time.Second
		if err := e.r.Do("op2", insert("op2")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("shorter than maxWait", func(t *testing.T) {
		e := start(t)
		release := writeLock(t, e.dir)
		time.AfterFunc(300*time.Millisecond, release)
		if err := e.r.Do("op1", insert("op1")); err != nil {
			t.Fatal(err)
		}
		if got := rows(t, e.st.DB()); !slices.Equal(got, []string{"op1"}) {
			t.Errorf("rows %v", got)
		}
	})
}

func TestDoGiveUpRace(t *testing.T) {
	e := start(t)
	// From no wait at all to a long one, around the time a step needs.
	waits := []time.Duration{0, time.Millisecond, 5 * time.Millisecond, 15 * time.Millisecond,
		40 * time.Millisecond, 100 * time.Millisecond, 10 * time.Second}
	var mu sync.Mutex
	results := map[string]error{}
	var wg sync.WaitGroup
	for round, wait := range waits {
		e.r.maxWait = wait // read by Do only, when it begins
		var one sync.WaitGroup
		for i := range 8 {
			id := fmt.Sprintf("op%d-%d", round, i)
			started := make(chan struct{})
			one.Add(1)
			wg.Go(func() {
				defer one.Done()
				close(started)
				err := e.r.Do(id, func(ctx context.Context, tx store.SQLTx) error {
					time.Sleep(3 * time.Millisecond)
					return insert(id)(ctx, tx)
				})
				mu.Lock()
				defer mu.Unlock()
				results[id] = err
			})
			<-started
		}
		one.Wait()
	}
	wg.Wait()
	until(t, "the workflows to end", func() bool {
		n := 0
		e.r.jobs.Range(func(any, any) bool { n++; return true })
		return n == 0
	})
	stored := rows(t, e.st.DB())
	var saved, late int
	for id, err := range results {
		row := slices.Contains(stored, id)
		switch {
		case err == nil && row:
			saved++
		case errors.Is(err, ErrTooLate) && !row:
			late++
		default:
			t.Errorf("%s: err %v, row %v", id, err, row)
		}
	}
	if saved == 0 || late == 0 {
		t.Errorf("no race: %d saved, %d too late", saved, late)
	}
	if got := e.ab.calls(); len(got) != 0 || strings.Contains(e.log.String(), abandonedMsg) {
		t.Errorf("abandoned %v", got)
	}
}

func TestLogLevels(t *testing.T) {
	var out syncBuffer
	var stopping atomic.Bool
	log := slog.New(dbosHandler{slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}), &stopping}).With("a", 1).WithGroup("g")
	log.Info("i")
	log.Error("running")
	stopping.Store(true)
	log.Error("stopped")
	for _, want := range []string{`"level":"DEBUG","msg":"i"`, `"level":"ERROR","msg":"running"`, `"level":"DEBUG","msg":"stopped"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in %s", want, out.String())
		}
	}
}

func TestPrune(t *testing.T) {
	st := killed(t, "in-save")
	exec1(t, st.DB(), "UPDATE workflow_status SET application_version = '0', created_at = 1 WHERE workflow_uuid = 'op1'")
	e := startOn(t, st)
	e.r.pruneBatch = 2
	for _, id := range []string{"old1", "old2", "old3", "old4", "old5", "young"} {
		if err := e.r.Do(id, insert(id)); err != nil {
			t.Fatal(err)
		}
		until(t, "the workflow's end", func() bool { return status(t, st.DB(), id) == "SUCCESS" })
		if id != "young" {
			exec1(t, st.DB(), "UPDATE workflow_status SET created_at = 1, updated_at = 1, completed_at = 1 WHERE workflow_uuid = ?", id)
		}
	}
	n, err := e.r.Prune(t.Context(), time.Now().Add(-30*24*time.Hour))
	if err != nil || n != 5 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	got := column(t, st.DB(), "SELECT workflow_uuid FROM workflow_status ORDER BY workflow_uuid")
	if !slices.Equal(got, []string{"op1", "young"}) {
		t.Errorf("left %v", got)
	}
	if got := column(t, st.DB(), "SELECT workflow_uuid FROM operation_outputs"); !slices.Equal(got, []string{"young"}) {
		t.Errorf("steps left %v", got)
	}
}

func TestEnvRefused(t *testing.T) {
	st := openDB(t, t.TempDir())
	for _, name := range []string{"DBOS__APPVERSION", "DBOS_DOMAIN"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "s3cret")
			log := slog.New(slog.DiscardHandler)
			_, err := Start(t.Context(), Config{DB: st.DB(), Log: log, Abandoned: (&abandoned{}).close})
			if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("err %v", err)
			}
		})
	}
}

func TestBesideMooring(t *testing.T) {
	dir := t.TempDir()
	e := startOn(t, openDB(t, dir))
	if err := e.r.Do("op1", insert("op1")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.NotificationAdd(t.Context(), store.Notification{Type: "t", Title: "kept"}); err != nil {
		t.Fatal(err)
	}
	if err := e.r.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	st := openDB(t, dir)
	got, _, _, err := st.Notifications(t.Context(), store.NotificationQuery{Limit: 10})
	if err != nil || len(got) != 1 || got[0].Title != "kept" {
		t.Errorf("notifications %v, %v", got, err)
	}
}

// follower is a test's Follow. Set its functions before it is used.
type follower struct {
	ready  chan struct{}
	wait   func(ctx context.Context, id string) error
	close  func(ctx context.Context, tx store.SQLTx, id string) error
	closed func(id string)

	waits, closes, closeds atomic.Int32
}

func newFollower() *follower {
	return &follower{
		ready: make(chan struct{}),
		wait:  func(context.Context, string) error { return nil },
		close: func(ctx context.Context, tx store.SQLTx, id string) error {
			return insert("closed "+id)(ctx, tx)
		},
		closed: func(string) {},
	}
}

// readyFollower is a follower whose Ready is closed.
func readyFollower() *follower {
	f := newFollower()
	close(f.ready)
	return f
}

func (f *follower) follow() Follow {
	return Follow{
		Ready: f.ready,
		Wait: func(ctx context.Context, id string) error {
			f.waits.Add(1)
			return f.wait(ctx, id)
		},
		Close: func(ctx context.Context, tx store.SQLTx, id string) error {
			f.closes.Add(1)
			return f.close(ctx, tx, id)
		},
		Closed: func(id string) {
			f.closeds.Add(1)
			f.closed(id)
		},
	}
}

func (f *follower) calls() [3]int32 {
	return [3]int32{f.waits.Load(), f.closes.Load(), f.closeds.Load()}
}

// block is a Wait that returns when release is closed.
func block(release <-chan struct{}) func(context.Context, string) error {
	return func(ctx context.Context, _ string) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// secretError is an error whose text must reach neither log nor table.
type secretError struct{}

func (secretError) Error() string { return "s3cret" }

func succeeded(t *testing.T, e env, id string) {
	t.Helper()
	until(t, id+"'s success", func() bool { return status(t, e.st.DB(), id) == "SUCCESS" })
}

func wantRows(t *testing.T, e env, want ...string) {
	t.Helper()
	if got := rows(t, e.st.DB()); !slices.Equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}

func noJobs(t *testing.T, e env) {
	t.Helper()
	e.r.jobs.Range(func(id, _ any) bool { t.Errorf("job %v left", id); return true })
}

func quiet(t *testing.T, log string) {
	t.Helper()
	if strings.Contains(log, `"level":"ERROR"`) || strings.Contains(log, `"level":"WARN"`) {
		t.Errorf("log: %s", log)
	}
}

// stop stops e's Runner, which must take less than 2 s.
func stop(t *testing.T, e env) {
	t.Helper()
	begin := time.Now()
	if err := e.r.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(begin); d > 2*time.Second {
		t.Errorf("Stop took %v", d)
	}
}

func begin(t *testing.T, e env, id string) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- e.r.Begin(id, insert(id)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Begin does not return")
	}
}

func TestBegin(t *testing.T) {
	f := readyFollower()
	release := make(chan struct{})
	f.wait = block(release)
	e := startWith(t, openDB(t, t.TempDir()), f.follow())
	begin(t, e, "op1")
	wantRows(t, e, "op1")
	noJobs(t, e)
	until(t, "Wait", func() bool { return f.waits.Load() == 1 })
	if got := status(t, e.st.DB(), "op1"); got != "PENDING" {
		t.Errorf("status %q", got)
	}
	if err := e.r.Begin("op1", insert("again")); err == nil {
		t.Error("an open id was accepted")
	}
	noJobs(t, e)
	close(release)
	succeeded(t, e, "op1")
	wantRows(t, e, "closed op1", "op1")
	if got := f.calls(); got != [3]int32{1, 1, 1} {
		t.Errorf("wait, close, closed: %v", got)
	}
}

func TestBeginSaveFails(t *testing.T) {
	st := openDB(t, t.TempDir())
	mooring := column(t, st.DB(), "SELECT name FROM sqlite_master WHERE type = 'table'")
	f := readyFollower()
	e := startWith(t, st, f.follow())
	err := e.r.Begin("op1", func(ctx context.Context, tx store.SQLTx) error {
		if err := insert("op1")(ctx, tx); err != nil {
			return err
		}
		return fmt.Errorf("cannot: %w", secretError{})
	})
	if !errors.Is(err, secretError{}) {
		t.Fatalf("err %v", err)
	}
	until(t, "the workflow's end", func() bool { return status(t, st.DB(), "op1") == "ERROR" })
	wantRows(t, e)
	noJobs(t, e)
	if got := f.calls(); got != [3]int32{} {
		t.Errorf("wait, close, closed: %v", got)
	}
	if _, all := dump(t, st.DB(), mooring); strings.Contains(all, "s3cret") {
		t.Error("the reason is in a DBOS table")
	}
	if strings.Contains(e.log.String(), "s3cret") {
		t.Error("the reason is in the log")
	}
}

func TestBeginWithoutFollow(t *testing.T) {
	e := start(t)
	if err := e.r.Begin("op1", insert("op1")); err == nil {
		t.Error("accepted")
	}
	wantRows(t, e)
	if got := status(t, e.st.DB(), "op1"); got != "" {
		t.Errorf("status %q", got)
	}
}

func TestBeginKilled(t *testing.T) {
	for _, c := range []struct {
		at    string
		rows  []string
		calls [3]int32 // of the process after the killed one
	}{
		{"in-save", nil, [3]int32{}},
		{"after-save", []string{"closed op1", "op1"}, [3]int32{1, 1, 1}},
		{"in-wait", []string{"closed op1", "op1"}, [3]int32{1, 1, 1}},
		{"in-close", []string{"closed op1", "op1"}, [3]int32{0, 1, 1}},
		{"after-close", []string{"closed op1", "op1"}, [3]int32{}},
	} {
		t.Run(c.at, func(t *testing.T) {
			st := killed(t, "begin-"+c.at)
			// However often a process was restarted, DBOS keeps the operation.
			exec1(t, st.DB(), "UPDATE workflow_status SET recovery_attempts = 1000000 WHERE workflow_uuid = 'op1'")
			for i := range 2 {
				f := readyFollower()
				e := startWith(t, st, f.follow())
				succeeded(t, e, "op1")
				wantRows(t, e, c.rows...)
				want := c.calls
				if i > 0 {
					want = [3]int32{}
				}
				if got := f.calls(); got != want {
					t.Errorf("start %d: wait, close, closed: %v, want %v", i, got, want)
				}
				if got := e.ab.calls(); len(got) != 0 {
					t.Errorf("abandoned %v", got)
				}
				quiet(t, e.log.String())
				stop(t, e)
			}
		})
	}
}

func TestBeginStopWhileWaiting(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*follower)
	}{
		{"in Wait", func(f *follower) { f.wait = block(nil) }},
		{"between retries", func(f *follower) {
			f.wait = func(context.Context, string) error { return secretError{} }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := readyFollower()
			c.setup(f)
			e := startWith(t, openDB(t, t.TempDir()), f.follow())
			e.r.retryWait = time.Hour
			begin(t, e, "op1")
			until(t, "Wait", func() bool {
				return f.waits.Load() == 1 && (c.name == "in Wait" || strings.Contains(e.log.String(), `"level":"ERROR"`))
			})
			before := len(e.log.String())
			stop(t, e)
			quiet(t, e.log.String()[before:])
			noJobs(t, e)
			if got := status(t, e.st.DB(), "op1"); got != "PENDING" {
				t.Errorf("status %q", got)
			}
			f2 := readyFollower()
			e2 := startWith(t, e.st, f2.follow())
			succeeded(t, e2, "op1")
			wantRows(t, e2, "closed op1", "op1")
		})
	}
}

func TestStartDoesNotWait(t *testing.T) {
	f := readyFollower()
	// op1 is left in Wait, op2 behind it, after a refused Close.
	f.wait = func(ctx context.Context, id string) error {
		if id == "op1" {
			return block(nil)(ctx, id)
		}
		return nil
	}
	f.close = func(context.Context, store.SQLTx, string) error { return secretError{} }
	e := startWith(t, openDB(t, t.TempDir()), f.follow())
	e.r.retryWait = time.Hour
	begin(t, e, "op1")
	begin(t, e, "op2")
	until(t, "both to block", func() bool {
		return f.waits.Load() == 2 && strings.Contains(e.log.String(), `"level":"ERROR"`)
	})
	stop(t, e)

	f2 := newFollower()
	started := time.Now()
	e2 := startWith(t, e.st, f2.follow())
	if d := time.Since(started); d > 2*time.Second {
		t.Errorf("Start took %v", d)
	}
	// The replayed refusal must not be waited for again.
	e2.r.retryWait = time.Hour
	time.Sleep(500 * time.Millisecond) // no event says that nothing happens
	if got := f2.calls(); got != [3]int32{} {
		t.Errorf("before Ready: wait, close, closed: %v", got)
	}
	close(f2.ready)
	succeeded(t, e2, "op1")
	succeeded(t, e2, "op2")
	wantRows(t, e2, "closed op1", "closed op2", "op1", "op2")
	if got := f2.calls(); got != [3]int32{1, 2, 2} {
		t.Errorf("wait, close, closed: %v", got)
	}
	quiet(t, e2.log.String())
}

func TestWaitRetried(t *testing.T) {
	st := openDB(t, t.TempDir())
	mooring := column(t, st.DB(), "SELECT name FROM sqlite_master WHERE type = 'table'")
	f := readyFollower()
	f.wait = func(context.Context, string) error {
		if f.waits.Load() < 3 {
			return secretError{}
		}
		return nil
	}
	e := startWith(t, st, f.follow())
	e.r.retryWait = 100 * time.Millisecond
	started := time.Now()
	begin(t, e, "op1")
	succeeded(t, e, "op1")
	if d := time.Since(started); d < 200*time.Millisecond {
		t.Errorf("retried after %v", d)
	}
	wantRows(t, e, "closed op1", "op1")
	if got := f.calls(); got != [3]int32{3, 1, 1} {
		t.Errorf("wait, close, closed: %v", got)
	}
	l := e.log.String()
	want := `"level":"ERROR","msg":"` + waitFailedMsg + `","id":"op1","type":"durable.secretError"`
	if strings.Count(l, want) != 2 || strings.Contains(l, "s3cret") {
		t.Errorf("log: %s", l)
	}
	// DBOS records only the end of the waiting.
	if got := column(t, st.DB(), "SELECT function_name FROM operation_outputs ORDER BY function_id"); !slices.Equal(got, []string{"save", "wait", "close"}) {
		t.Errorf("steps %v", got)
	}
	if _, all := dump(t, st.DB(), mooring); strings.Contains(all, "s3cret") {
		t.Error("the reason is in a DBOS table")
	}
}

func TestCloseRetried(t *testing.T) {
	st := openDB(t, t.TempDir())
	mooring := column(t, st.DB(), "SELECT name FROM sqlite_master WHERE type = 'table'")
	if _, err := st.DB().Exec(`CREATE TRIGGER noclose BEFORE INSERT ON t
		WHEN NEW.id LIKE 'closed%' BEGIN SELECT RAISE(ABORT, 's3cret'); END`); err != nil {
		t.Fatal(err)
	}
	f := readyFollower()
	e := startWith(t, st, f.follow())
	e.r.retryWait = 100 * time.Millisecond
	begin(t, e, "op1")
	want := `"level":"ERROR","msg":"` + closeFailedRetryMsg + `","id":"op1","type":"`
	until(t, "the error line", func() bool { return strings.Contains(e.log.String(), want) })
	if f.closeds.Load() != 0 {
		t.Error("Closed after a refused close")
	}
	if _, err := st.DB().Exec("DROP TRIGGER noclose"); err != nil {
		t.Fatal(err)
	}
	succeeded(t, e, "op1")
	wantRows(t, e, "closed op1", "op1")
	if got := f.closeds.Load(); got != 1 || f.closes.Load() < 2 {
		t.Errorf("closes %d, closed %d", f.closes.Load(), got)
	}
	_, all := dump(t, st.DB(), mooring)
	if !strings.Contains(all, "the outcome was not saved") || strings.Contains(all, "s3cret") {
		t.Error("DBOS was not given the fixed error")
	}
	if strings.Contains(e.log.String(), "s3cret") {
		t.Error("the reason is in the log")
	}
}

func TestFollowPanics(t *testing.T) {
	f := readyFollower()
	f.wait = func(context.Context, string) error {
		if f.waits.Load() == 1 {
			panic("s3cret")
		}
		return nil
	}
	f.close = func(ctx context.Context, tx store.SQLTx, id string) error {
		if err := insert("closed "+id)(ctx, tx); err != nil {
			return err
		}
		if f.closes.Load() == 1 {
			panic("s3cret")
		}
		return nil
	}
	f.closed = func(string) { panic("s3cret") }
	e := startWith(t, openDB(t, t.TempDir()), f.follow())
	e.r.retryWait = 10 * time.Millisecond
	begin(t, e, "op1")
	succeeded(t, e, "op1")
	wantRows(t, e, "closed op1", "op1")
	if got := f.calls(); got != [3]int32{2, 2, 1} {
		t.Errorf("wait, close, closed: %v", got)
	}
	l := e.log.String()
	for _, msg := range []string{waitFailedMsg, closeFailedRetryMsg, closedPanicMsg} {
		if !strings.Contains(l, `"level":"ERROR","msg":"`+msg+`","id":"op1"`) {
			t.Errorf("no %q in %s", msg, l)
		}
	}
	if strings.Contains(l, "s3cret") {
		t.Error("the panic value is in the log")
	}
}

func TestManyWaiting(t *testing.T) {
	f := readyFollower()
	release := make(chan struct{})
	f.wait = block(release)
	e := startWith(t, openDB(t, t.TempDir()), f.follow())
	var ids []string
	for i := range 50 {
		ids = append(ids, fmt.Sprintf("op%02d", i))
		begin(t, e, ids[i])
	}
	until(t, "all to wait", func() bool { return f.waits.Load() == 50 })
	done := make(chan error, 1)
	go func() { done <- e.r.Do("do", insert("do")) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Do waits behind the open operations")
	}
	close(release)
	for _, id := range ids {
		succeeded(t, e, id)
	}
	if got := len(rows(t, e.st.DB())); got != 101 {
		t.Errorf("%d rows", got)
	}
}

// errorLines is the log's lines at ERROR.
func errorLines(log string) []string {
	var out []string
	for line := range strings.Lines(log) {
		if strings.Contains(line, `"level":"ERROR"`) {
			out = append(out, line)
		}
	}
	return out
}

// steps is the recorded steps of the workflow id, as number and name.
func steps(t *testing.T, db *sql.DB, id string) []string {
	t.Helper()
	return column(t, db, "SELECT function_id || ' ' || function_name FROM operation_outputs WHERE workflow_uuid = '"+id+"' ORDER BY function_id")
}

// oneWaitError fails unless log's only ERROR line is the one of a lost wait step.
func oneWaitError(t *testing.T, log string) {
	t.Helper()
	got := errorLines(log)
	want := `"msg":"` + waitStepFailedMsg + `","id":"op1","type":"`
	if len(got) != 1 || !strings.Contains(got[0], want) || strings.Contains(got[0], "s3cret") {
		t.Errorf("ERROR lines: %v", got)
	}
}

// unrecorded runs op1 to its end while DBOS cannot record the end of its wait.
func unrecorded(t *testing.T) env {
	t.Helper()
	st := openDB(t, t.TempDir())
	stop(t, startOn(t, st)) // DBOS makes its tables at its first start
	if _, err := st.DB().Exec(`CREATE TRIGGER nowait BEFORE INSERT ON operation_outputs
		WHEN NEW.function_name = 'wait' BEGIN SELECT RAISE(ABORT, 's3cret'); END`); err != nil {
		t.Fatal(err)
	}
	f := readyFollower()
	e := startWith(t, st, f.follow())
	begin(t, e, "op1")
	succeeded(t, e, "op1")
	wantRows(t, e, "closed op1", "op1")
	if got := f.calls(); got != [3]int32{1, 1, 1} {
		t.Errorf("wait, close, closed: %v", got)
	}
	if got := steps(t, st.DB(), "op1"); !slices.Equal(got, []string{"0 save", "2 close"}) {
		t.Errorf("steps %v", got)
	}
	oneWaitError(t, e.log.String())
	return e
}

func TestWaitNotRecorded(t *testing.T) {
	t.Run("then a restart", func(t *testing.T) {
		e := unrecorded(t)
		stop(t, e)
		f := readyFollower()
		e2 := startWith(t, e.st, f.follow())
		succeeded(t, e2, "op1")
		wantRows(t, e2, "closed op1", "op1")
		if got := f.calls(); got != [3]int32{} {
			t.Errorf("wait, close, closed: %v", got)
		}
		quiet(t, e2.log.String())
	})
	// The process died after close and before the workflow's end: wait runs
	// again, close is replayed, whether DBOS can record wait by now or not.
	for _, still := range []bool{true, false} {
		t.Run(fmt.Sprintf("replayed, still refused %v", still), func(t *testing.T) {
			e := unrecorded(t)
			stop(t, e)
			exec1(t, e.st.DB(), "UPDATE workflow_status SET status = 'PENDING', completed_at = NULL WHERE workflow_uuid = 'op1'")
			wantSteps := []string{"0 save", "2 close"}
			if !still {
				if _, err := e.st.DB().Exec("DROP TRIGGER nowait"); err != nil {
					t.Fatal(err)
				}
				wantSteps = []string{"0 save", "1 wait", "2 close"}
			}
			f := readyFollower()
			e2 := startWith(t, e.st, f.follow())
			succeeded(t, e2, "op1")
			wantRows(t, e2, "closed op1", "op1")
			if got := f.calls(); got != [3]int32{1, 0, 0} {
				t.Errorf("wait, close, closed: %v", got)
			}
			if got := steps(t, e.st.DB(), "op1"); !slices.Equal(got, wantSteps) {
				t.Errorf("steps %v", got)
			}
			if still {
				oneWaitError(t, e2.log.String())
			} else {
				quiet(t, e2.log.String())
			}
		})
	}
}

// Another step's record at wait's number makes DBOS refuse before it runs it.
func TestWaitStepRefused(t *testing.T) {
	f := newFollower()
	f.wait = func(context.Context, string) error {
		if f.waits.Load() == 1 {
			return secretError{}
		}
		return nil
	}
	e := startWith(t, openDB(t, t.TempDir()), f.follow())
	e.r.retryWait = 10 * time.Millisecond
	begin(t, e, "op1")
	exec1(t, e.st.DB(), "INSERT INTO operation_outputs (workflow_uuid, function_id, function_name) VALUES ('op1', 1, 'other')")
	close(f.ready)
	succeeded(t, e, "op1")
	wantRows(t, e, "closed op1", "op1")
	if got := f.calls(); got != [3]int32{2, 1, 1} {
		t.Errorf("wait, close, closed: %v", got)
	}
	if got := steps(t, e.st.DB(), "op1"); !slices.Equal(got, []string{"0 save", "1 other", "2 close"}) {
		t.Errorf("steps %v", got)
	}
	got := errorLines(e.log.String())
	// One for the refused step, one for the failed Wait outside it.
	if len(got) != 2 || !strings.Contains(got[0], waitStepFailedMsg) || !strings.Contains(got[1], waitFailedMsg) {
		t.Errorf("ERROR lines: %v", got)
	}
}
