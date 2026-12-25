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
	e := env{st: st, log: &syncBuffer{}, ab: &abandoned{}}
	log := slog.New(slog.NewJSONHandler(e.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r, err := Start(t.Context(), Config{DB: st.DB(), Log: log, Abandoned: e.ab.close})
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

// killed runs Do in a child process that dies in the Save ("in-save") or once
// Do returned ("after"), and returns its database, opened again.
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
