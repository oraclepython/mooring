package draft

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

const (
	notInstalledBeforeLine = "Mooring stopped before the file was replaced; nothing was installed"
	notInstalledLine       = "the new file was not installed"
	finishedLine           = "finished after a restart of Mooring"
	closedLine             = "closed by hand"
	supersededText         = "something else was deployed or adopted since; closed without a look"
	otherText              = "# written by someone else\ndefault-lease-time 60;\n"
)

// left is a deployment as a stopped process leaves it.
type left struct {
	restore    bool
	recordOnly bool
	mark       string
	file       string // "old", "new", "other" or "unreadable"
	status     store.DeploymentStatus
}

// stopped is the fixture after the old process: the row, the operation, its
// state and the files are written, and p is a NEW Pipeline on the store.
type stopped struct {
	*deployFixture
	id               string
	row              store.Deployment
	state            DeployState
	newText, oldText string
	before           store.Draft
	entries          int // history entries before
	applied          *[]Applied
	told             *[]string
}

func (f *deployFixture) newPipeline() *Pipeline {
	p := &Pipeline{Store: f.st, Log: f.p.log()}
	p.Entries = oneEntry
	f.p = p
	return p
}

// hooked gives p recording Attention and Told hooks.
func hooked(p *Pipeline) *[]string {
	told := new([]string)
	p.Attention = func(row store.Deployment, st DeployState) *store.Notification {
		return &store.Notification{Type: "deployment-attention", Severity: "error", Title: "attention " + st.Reason,
			Entity: row.ID, Detail: []byte(`{}`)}
	}
	p.Told = func(_, status string, n *store.Notification) {
		s := status
		if n != nil {
			s += "+" + strings.TrimPrefix(n.Title, "attention ")
		}
		*told = append(*told, s)
	}
	return told
}

func renderRevision(t *testing.T, p *Pipeline, id string) string {
	t.Helper()
	m, _, err := p.Revision(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.Render(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
}

func leave(t *testing.T, c left) *stopped {
	t.Helper()
	ctx := context.Background()
	f := setupDeploy(t)
	imported := f.draft(t).BaseID
	if c.restore {
		if _, err := f.p.Deploy(ctx, f.tag, f.d); err != nil {
			t.Fatal(err)
		}
	} else if c.recordOnly {
		f.tag = f.profileOnly(t)
	}
	dr := f.draft(t)
	s := &stopped{deployFixture: f, before: dr}
	target := dr.HeadID
	st := DeployState{Mode: modeDeploy, Cause: CauseDeploy, Actor: "token-1", Via: "bearer", Base: dr.BaseID, ExpectHead: dr.HeadID}
	if c.restore {
		target = imported
		st.Mode, st.Cause, st.What = modeRestore, CauseRestore, "the import revision "+imported
	}
	s.oldText, s.newText = f.live(t), renderRevision(t, f.p, target)
	rev, err := f.st.Revision(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	st.OldSHA256, st.NewSHA256, st.RecordOnly, st.Mark = sha(s.oldText), rev.RenderedSHA256, c.recordOnly, c.mark
	st.Steps = []DeployStep{{Step: "test", State: "start", At: time.Now().UTC()}}
	row := store.Deployment{ID: uuid.NewV7().String(), RevisionID: target, Status: store.DeploymentRunning,
		RenderedSHA256: rev.RenderedSHA256, RecordOnly: c.recordOnly, Started: time.Now().UTC()}
	if c.mark != "" {
		// As a run leaves it: only the state names the backup.
		st.Backup = "dhcpd.conf.mooring-20261225T000000Z-" + row.ID[len(row.ID)-8:]
		writeFile(t, filepath.Join(f.d.ConfigDir, st.Backup), s.oldText)
	}
	result, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.DeploymentBegin(ctx, row, store.Operation{ID: row.ID, Kind: store.OperationDeployment,
		Status: store.OperationRunning, Subject: target, Result: result, CreatedAt: row.Started}); err != nil {
		t.Fatal(err)
	}
	if c.status != "" && c.status != store.DeploymentRunning {
		row.Status, row.Finished = c.status, time.Now().UTC()
		if err := f.st.DeploymentUpdate(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	switch c.file {
	case "new":
		writeFile(t, f.d.LivePath(), s.newText)
	case "other":
		writeFile(t, f.d.LivePath(), otherText)
	case "unreadable":
		if err := os.Remove(f.d.LivePath()); err != nil {
			t.Fatal(err)
		}
	}
	s.id, s.row, s.state = row.ID, row, st
	s.entries = len(f.history(t))
	f.h = &deploytest.Helper{Dir: f.d.ConfigDir, Live: "dhcpd.conf"}
	f.d.Helper = f.h
	p := f.newPipeline()
	s.applied, s.told = appliedLog(p), hooked(p)
	return s
}

// load is LoadOpen.
func (s *stopped) load(t *testing.T) {
	t.Helper()
	if err := s.p.LoadOpen(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (s *stopped) end(t *testing.T) {
	t.Helper()
	if err := s.p.EndDeployment(context.Background(), s.id, s.d); err != nil {
		t.Fatal(err)
	}
}

func (s *stopped) rowNow(t *testing.T) store.Deployment {
	t.Helper()
	r, err := s.st.DeploymentGet(context.Background(), s.id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// folder is the config folder: names, modes, mtimes and contents.
func (f *deployFixture) folder(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(f.d.ConfigDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		var content []byte
		if !d.IsDir() {
			if content, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		fmt.Fprintf(&b, "%s %v %d %x\n", path, fi.Mode(), fi.ModTime().UnixNano(), content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// untouched asserts that fn replaced no file and restarted nothing.
func (f *deployFixture) untouched(t *testing.T, fn func()) {
	t.Helper()
	before := f.folder(t)
	n := len(f.h.CallList())
	fn()
	if f.folder(t) != before {
		t.Error("the config folder changed")
	}
	if slices.Contains(f.h.CallList()[n:], "restart") {
		t.Errorf("dhcpd was restarted: %v", f.h.CallList()[n:])
	}
}

type end struct {
	row    store.DeploymentStatus
	op     string
	reason string
	line   string
}

var (
	endNotInstalledBefore = end{store.DeploymentFailed, store.OperationFailed, "", notInstalledBeforeLine}
	endNotInstalled       = end{store.DeploymentFailed, store.OperationFailed, "", notInstalledLine}
	endApplied            = end{store.DeploymentApplied, store.OperationDone, "", finishedLine}
	endRestored           = end{store.DeploymentRestored, store.OperationFailed, "", ""}
)

func asks(reason string) end {
	return end{store.DeploymentInterrupted, store.OperationNeedsAttention, reason, ""}
}

// check asserts row, operation, draft, history, unresolved and the flag.
func (s *stopped) check(t *testing.T, want end) {
	t.Helper()
	row := s.rowNow(t)
	op, st := s.operation(t, s.id)
	if row.Status != want.row || op.Status != want.op || st.Reason != want.reason {
		t.Errorf("row %s operation %s reason %q, want %s %s %q", row.Status, op.Status, st.Reason, want.row, want.op, want.reason)
	}
	if row.Finished.IsZero() {
		t.Error("the row has no finish time")
	}
	if row.Backup != st.Backup {
		t.Errorf("the row's backup %q, the state's %q", row.Backup, st.Backup)
	}
	if want.line != "" && !slices.Contains(row.Problems, want.line) {
		t.Errorf("problems %q lack %q", row.Problems, want.line)
	}
	if (op.FinishedAt == nil) != (want.op == store.OperationNeedsAttention) {
		t.Errorf("operation %s finished %v", op.Status, op.FinishedAt)
	}
	after := s.draft(t)
	moved := 0
	if want.op == store.OperationDone {
		moved = 1
		if s.state.Mode == modeRestore {
			rb, err := s.st.Revision(context.Background(), after.BaseID)
			if err != nil || after.BaseID != after.HeadID || rb.ParentID != s.before.BaseID || rb.RenderedSHA256 != s.state.NewSHA256 ||
				rb.Summary != "restore of "+s.state.What {
				t.Errorf("draft %+v rollback %q %v", after, rb.Summary, err)
			}
		} else if after.BaseID != s.before.HeadID || after.HeadID != s.before.HeadID {
			t.Errorf("draft %+v, was %+v", after, s.before)
		}
		if a := *s.applied; len(a) != 1 || a[0].DeploymentID != s.id || a[0].Actor != "token-1" || a[0].Cause != s.state.Cause ||
			!a[0].HistoryStored || a[0].Before == nil || a[0].After == nil {
			t.Errorf("hooks %+v", *s.applied)
		}
	} else {
		if after.BaseID != s.before.BaseID || after.HeadID != s.before.HeadID {
			t.Errorf("draft moved: %+v, was %+v", after, s.before)
		}
		if len(*s.applied) != 0 {
			t.Errorf("hooks %+v", *s.applied)
		}
	}
	if n := len(s.history(t)) - s.entries; n != moved {
		t.Errorf("%d history entries added, want %d", n, moved)
	}
	wantID := ""
	if want.op == store.OperationNeedsAttention {
		wantID = s.id
	}
	if got := s.p.Unresolved(); got != wantID {
		t.Errorf("unresolved %q, want %q", got, wantID)
	}
	if s.p.Deploying() || s.p.Running() {
		t.Errorf("flag %v running %v", s.p.Deploying(), s.p.Running())
	}
}

var errNotUp = errors.New("dhcpd did not come up")

// silent is a helper that cannot be reached.
var silent = &net.OpError{Op: "dial", Err: errors.New("no socket")}

func TestDecide(t *testing.T) {
	type row struct {
		name string
		mark string
		file string
		wait error
		want end
		look bool // the helper is asked
	}
	rows := []row{
		{"no mark, old", "", "old", nil, endNotInstalledBefore, false},
		{"no mark, other", "", "other", nil, endNotInstalledBefore, false},
		{"new loaded", deploy.MarkInstall, "new", nil, endApplied, true},
		{"new loaded, mark restore", deploy.MarkRestore, "new", nil, endApplied, true},
		{"old loaded, install", deploy.MarkInstall, "old", nil, endNotInstalled, true},
		{"old loaded, restore", deploy.MarkRestore, "old", nil, endRestored, true},
		{"old not loaded", deploy.MarkInstall, "old", errNotUp, asks(ReasonNotLoaded), true},
		{"new not loaded", deploy.MarkInstall, "new", errNotUp, asks(ReasonNotLoaded), true},
		{"new, helper silent", deploy.MarkInstall, "new", silent, asks(ReasonHelper), true},
		{"other", deploy.MarkInstall, "other", nil, asks(ReasonOtherFile), false},
		{"unreadable", deploy.MarkRestore, "unreadable", nil, asks(ReasonUnreadable), false},
	}
	for _, restore := range []bool{false, true} {
		for _, r := range rows {
			t.Run(fmt.Sprintf("restore=%v/%s", restore, r.name), func(t *testing.T) {
				s := leave(t, left{restore: restore, mark: r.mark, file: r.file})
				s.d.RestartWait = 7 * time.Second
				s.h.WaitErrs = []error{r.wait}
				s.load(t)
				s.untouched(t, func() { s.end(t) })
				s.check(t, r.want)
				want := []string(nil)
				if r.look {
					want = []string{"wait 7s"}
				}
				if got := s.h.CallList(); !slices.Equal(got, want) {
					t.Errorf("calls %v, want %v", got, want)
				}
				told := r.want.op
				if r.want.reason != "" {
					told += "+" + r.want.reason
					if n := s.notes(t); len(n) != 1 || n[0].Entity != s.id {
						t.Errorf("notifications %+v", n)
					}
				}
				if !slices.Equal(*s.told, []string{told}) {
					t.Errorf("told %v, want %q", *s.told, told)
				}
			})
		}
	}
	for _, file := range []string{"old", "other"} {
		t.Run("record only, "+file, func(t *testing.T) {
			s := leave(t, left{recordOnly: true, file: file})
			s.load(t)
			s.untouched(t, func() { s.end(t) })
			s.check(t, endNotInstalledBefore)
			if len(s.h.CallList()) != 0 {
				t.Errorf("calls %v", s.h.CallList())
			}
		})
	}
	t.Run("base moved", func(t *testing.T) {
		s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
		if _, err := s.st.Adopt(context.Background(), s.before.HeadID); err != nil {
			t.Fatal(err)
		}
		s.before = s.draft(t)
		s.load(t)
		s.untouched(t, func() { s.end(t) })
		s.checkSuperseded(t, store.DeploymentInterrupted)
	})
	t.Run("record fails", func(t *testing.T) {
		s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
		s.p.Store = opStore{Store: s.st, finish: func(e store.DeploymentEnd) error {
			if e.Adopt {
				return errors.New("disk full")
			}
			return nil
		}}
		s.load(t)
		s.untouched(t, func() { s.end(t) })
		s.check(t, asks(ReasonNotRecorded))
		if slices.Contains(s.rowNow(t).Problems, finishedLine) {
			t.Error("the row says finished")
		}
	})
	t.Run("nothing can be stored", func(t *testing.T) {
		s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
		full := errors.New("disk full")
		s.p.Store = opStore{Store: s.st, finish: func(store.DeploymentEnd) error { return full }}
		s.load(t)
		s.untouched(t, func() {
			if err := s.p.EndDeployment(context.Background(), s.id, s.d); !errors.Is(err, full) {
				t.Errorf("err %v", err)
			}
		})
		if op, _ := s.operation(t, s.id); op.Status != store.OperationRunning || !s.p.Deploying() || s.p.Running() {
			t.Errorf("operation %s flag %v running %v", op.Status, s.p.Deploying(), s.p.Running())
		}
		s.p.Store = s.st
		s.end(t) // DBOS tries again
		s.check(t, endApplied)
	})
}

func (s *stopped) notes(t *testing.T) []store.Notification {
	t.Helper()
	n, _, _, err := s.st.Notifications(context.Background(), store.NotificationQuery{Type: "deployment-attention"})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDecideFinalRow(t *testing.T) {
	for _, status := range []store.DeploymentStatus{store.DeploymentFailed, store.DeploymentRestored, store.DeploymentRestoreFailed} {
		t.Run(string(status), func(t *testing.T) {
			// A file and a mark that would decide otherwise.
			s := leave(t, left{mark: deploy.MarkInstall, file: "new", status: status})
			before := s.rowNow(t)
			s.load(t)
			s.untouched(t, func() { s.end(t) })
			s.check(t, end{status, store.OperationFailed, "", ""})
			if got := s.rowNow(t); !got.Finished.Equal(before.Finished) || !slices.Equal(got.Problems, before.Problems) {
				t.Errorf("row changed: %+v", got)
			}
			if len(s.h.CallList()) != 0 || len(s.notes(t)) != 0 {
				t.Errorf("calls %v notes %v", s.h.CallList(), s.notes(t))
			}
		})
	}
	applied := func(c left) left { c.status = store.DeploymentApplied; return c }
	for _, restore := range []bool{false, true} {
		t.Run(fmt.Sprintf("applied, restore=%v", restore), func(t *testing.T) {
			s := leave(t, applied(left{restore: restore, mark: deploy.MarkInstall, file: "new"}))
			s.load(t)
			s.untouched(t, func() { s.end(t) })
			s.check(t, endApplied)
			s.untouched(t, func() { s.end(t) })
			s.check(t, endApplied) // the history exactly once
		})
	}
	t.Run("applied, record only", func(t *testing.T) {
		s := leave(t, applied(left{recordOnly: true, file: "old"}))
		s.load(t)
		s.untouched(t, func() { s.end(t) })
		s.check(t, endApplied)
	})
	for name, c := range map[string]struct {
		file string
		wait error
	}{"not loaded": {"new", errNotUp}, "silent": {"new", silent}, "old file": {"old", nil}, "other": {"other", nil}} {
		t.Run("applied, "+name, func(t *testing.T) {
			s := leave(t, applied(left{mark: deploy.MarkInstall, file: c.file}))
			s.h.WaitErrs = []error{c.wait}
			s.load(t)
			s.untouched(t, func() { s.end(t) })
			s.check(t, end{store.DeploymentApplied, store.OperationNeedsAttention, ReasonNotRecorded, ""})
		})
	}
}

// parkAt parks for good in the second Restart, or the WaitReady after it, as
// a stopped process would.
type parkAt struct {
	*deploytest.Helper
	inWait  bool
	reached chan struct{}
	n       *int
}

func (h parkAt) Restart(ctx context.Context) (time.Time, error) {
	if *h.n++; *h.n == 2 && !h.inWait {
		close(h.reached)
		select {}
	}
	return h.Helper.Restart(ctx)
}

func (h parkAt) WaitReady(ctx context.Context, since time.Time, timeout time.Duration) error {
	if *h.n == 2 && h.inWait {
		close(h.reached)
		select {}
	}
	return h.Helper.WaitReady(ctx, since, timeout)
}

// stopAt parks the run for good at the n-th step (0-based), as a stopped
// process would, and returns once it is there with the steps so far.
func (f *deployFixture) stopAt(t *testing.T, n int, begin func() (*Run, error)) []string {
	t.Helper()
	reached := make(chan []string)
	var got []string
	f.d.OnStep = func(step, state string) {
		got = append(got, step+":"+state)
		if len(got) == n+1 {
			reached <- got
			select {}
		}
	}
	run, err := begin()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-reached:
		return s
	case <-run.Done():
		t.Fatalf("the run ended before step %d: %v", n, got)
		return nil
	}
}

// restarted is a NEW Pipeline and helper on the store, its open deployments
// loaded.
func (f *deployFixture) restarted(t *testing.T) *Pipeline {
	t.Helper()
	f.h = &deploytest.Helper{Dir: f.d.ConfigDir, Live: "dhcpd.conf"}
	f.d.Helper, f.d.OnStep = f.h, nil
	p := f.newPipeline()
	if err := p.LoadOpen(context.Background()); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStoppedAfterEachStep(t *testing.T) {
	const install = "test:start test:ok backup:start backup:ok install:start install:ok restart:start"
	type at struct {
		n    int
		step string
		want end
	}
	for _, seq := range []struct {
		name   string
		errs   []error
		steps  string
		stopAt []at
	}{
		{"install", nil, install + " restart:ok wait-ready:start wait-ready:ok record:start", []at{
			{0, "test:start", endNotInstalledBefore}, {1, "test:ok", endNotInstalledBefore},
			{2, "backup:start", endNotInstalledBefore}, {3, "backup:ok", endNotInstalledBefore},
			{4, "install:start", endNotInstalled}, {5, "install:ok", endApplied}, {6, "restart:start", endApplied},
			{7, "restart:ok", endApplied}, {8, "wait-ready:start", endApplied}, {9, "wait-ready:ok", endApplied},
			{10, "record:start", endApplied},
		}},
		{"put back", []error{errNotUp}, install + " restart:failed restore:start restore:ok", []at{
			{7, "restart:failed", endApplied}, {8, "restore:start", endApplied}, {9, "restore:ok", endRestored},
		}},
	} {
		for _, a := range seq.stopAt {
			t.Run(fmt.Sprintf("%s/%d %s", seq.name, a.n, a.step), func(t *testing.T) {
				f := setupDeploy(t)
				f.h.RestartErrs = seq.errs
				before := f.draft(t)
				got := f.stopAt(t, a.n, func() (*Run, error) { return f.p.BeginDeploy(context.Background(), f.tag, f.d) })
				if want := strings.Fields(seq.steps)[:a.n+1]; !slices.Equal(got, want) {
					t.Fatalf("steps %v, want %v", got, want)
				}
				p := f.restarted(t)
				id := f.rows(t)[0].ID
				f.untouched(t, func() {
					if err := p.EndDeployment(context.Background(), id, f.d); err != nil {
						t.Fatal(err)
					}
				})
				op, _ := f.operation(t, id)
				row := f.rows(t)[0]
				if row.Status != a.want.row || op.Status != a.want.op || a.want.line != "" && !slices.Contains(row.Problems, a.want.line) {
					t.Errorf("row %s %q operation %s, want %+v", row.Status, row.Problems, op.Status, a.want)
				}
				wantBase := before.BaseID
				if a.want.op == store.OperationDone {
					wantBase = before.HeadID
				}
				if d := f.draft(t); d.BaseID != wantBase || d.HeadID != before.HeadID {
					t.Errorf("draft %+v, was %+v", d, before)
				}
				if p.Deploying() || p.Unresolved() != "" {
					t.Errorf("flag %v unresolved %q", p.Deploying(), p.Unresolved())
				}
			})
		}
	}
}

func TestStoppedInThePutBacksRestart(t *testing.T) {
	for name, inWait := range map[string]bool{"restart": false, "wait": true} {
		t.Run(name, func(t *testing.T) {
			f := setupDeploy(t)
			f.h.RestartErrs = []error{errNotUp}
			h := parkAt{f.h, inWait, make(chan struct{}), new(int)}
			f.d.Helper = h
			if _, err := f.p.BeginDeploy(context.Background(), f.tag, f.d); err != nil {
				t.Fatal(err)
			}
			<-h.reached
			p := f.restarted(t)
			id := f.rows(t)[0].ID
			f.untouched(t, func() {
				if err := p.EndDeployment(context.Background(), id, f.d); err != nil {
					t.Fatal(err)
				}
			})
			op, _ := f.operation(t, id)
			if row := f.rows(t)[0]; row.Status != store.DeploymentRestored || op.Status != store.OperationFailed || f.live(t) != f.old {
				t.Errorf("row %s operation %s", row.Status, op.Status)
			}
		})
	}
}

// writes tries every write and returns its error by name.
func (s *stopped) writes(t *testing.T) map[string]error {
	t.Helper()
	ctx := context.Background()
	d := s.draft(t)
	tag := ETag(d.HeadID)
	out := map[string]error{}
	ran := func(name string, run *Run, err error) {
		out[name] = err
		if run != nil {
			_, _ = run.Wait()
		}
	}
	run, err := s.p.BeginDeploy(ctx, tag, s.d)
	ran("deploy", run, err)
	run, err = s.p.BeginRestore(ctx, tag, d.BaseID, s.d)
	ran("restore", run, err)
	run, err = s.p.BeginRestoreRevision(ctx, tag, d.BaseID, "x", s.d)
	ran("restore revision", run, err)
	_, out["adopt"] = s.p.Adopt(ctx, tag, s.d.ReadLive)
	_, _, out["reconcile"] = s.p.Reconcile(ctx, tag, s.d.ReadLive, nil)
	_, out["reset"] = s.p.Reset(ctx, tag)
	_, out["apply"] = s.p.Apply(ctx, ETag(s.draft(t).HeadID), desc(), setLease(900))
	return out
}

func TestLoadOpenHoldsWrites(t *testing.T) {
	for _, unresolved := range []bool{false, true} {
		s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
		if unresolved {
			s.h.WaitErrs = []error{errNotUp}
		}
		s.load(t)
		if !s.p.Deploying() || s.p.Running() || s.p.Unresolved() != "" {
			t.Errorf("flag %v running %v unresolved %q", s.p.Deploying(), s.p.Running(), s.p.Unresolved())
		}
		for name, err := range s.writes(t) {
			if !errors.Is(err, ErrDeploymentRunning) {
				t.Errorf("%s while held: %v", name, err)
			}
		}
		if _, err := s.p.BeginRestart(context.Background(), s.d); !errors.Is(err, ErrDeploymentRunning) {
			t.Errorf("restart while held: %v", err)
		}
		if s.p.Exclusive(func() {}) {
			t.Error("exclusive while held")
		}
		if err := s.p.Relook(context.Background(), s.d); !errors.Is(err, ErrDeploymentRunning) || len(s.h.CallList()) != 0 {
			t.Errorf("relook while held: %v %v", err, s.h.CallList())
		}
		s.end(t)
		errs := s.writes(t)
		if unresolved {
			for name, err := range errs {
				if u, ok := errors.AsType[*UnresolvedError](err); !ok || u.ID != s.id {
					t.Errorf("%s: %v", name, err)
				}
			}
		} else if errs["apply"] != nil || errors.Is(errs["deploy"], ErrDeploymentRunning) {
			t.Errorf("writes after the end: %v", errs)
		}
	}
}

func TestUnresolvedRefuses(t *testing.T) {
	s := leave(t, left{mark: deploy.MarkInstall, file: "other"})
	s.load(t)
	s.end(t)
	before := s.draft(t)
	s.untouched(t, func() {
		for name, err := range s.writes(t) {
			u, ok := errors.AsType[*UnresolvedError](err)
			if !ok || u.ID != s.id || !strings.Contains(err.Error(), s.id) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	if d := s.draft(t); d.BaseID != before.BaseID || d.HeadID != before.HeadID || len(s.rows(t)) != 1 || s.p.Deploying() {
		t.Errorf("draft %+v rows %d flag %v", d, len(s.rows(t)), s.p.Deploying())
	}
	if _, _, err := s.p.Revision(context.Background(), before.HeadID); err != nil {
		t.Errorf("read: %v", err)
	}
	if !s.p.Exclusive(func() {}) {
		t.Error("exclusive refused")
	}
	if res, err := s.p.Restart(context.Background(), s.d); err != nil || !res.Ready {
		t.Errorf("restart: %+v %v", res, err)
	}
	if s.p.Unresolved() != s.id {
		t.Errorf("unresolved %q", s.p.Unresolved())
	}
}

// unresolved is a deployment waiting for an answer, with a fresh helper.
func unresolved(t *testing.T, reason string) *stopped {
	t.Helper()
	c := left{mark: deploy.MarkInstall, file: "new"}
	wait := errNotUp
	switch reason {
	case ReasonHelper:
		wait = silent
	case ReasonNotRecorded:
		c.status = store.DeploymentApplied
	case ReasonOtherFile:
		c.file = "other"
	case ReasonUnreadable:
		c.file = "unreadable"
	}
	s := leave(t, c)
	s.h.WaitErrs = []error{wait}
	s.load(t)
	s.end(t)
	if _, st := s.operation(t, s.id); st.Reason != reason || s.p.Unresolved() != s.id {
		t.Fatalf("reason %q unresolved %q, want %q", st.Reason, s.p.Unresolved(), reason)
	}
	s.h = &deploytest.Helper{Dir: s.d.ConfigDir, Live: "dhcpd.conf"}
	s.d.Helper = s.h
	*s.told = nil
	return s
}

func (s *stopped) answer(t *testing.T, answer string) (store.Deployment, error) {
	t.Helper()
	run, err := s.p.BeginAnswer(context.Background(), s.id, answer, s.d)
	if err != nil {
		t.Fatal(err)
	}
	return run.Wait()
}

func TestDeployActions(t *testing.T) {
	all := []string{AnswerFinish, AnswerPutBack, AnswerAcknowledge}
	two := []string{AnswerPutBack, AnswerAcknowledge}
	for _, c := range []struct {
		reason, mark, backup string
		want                 []string
	}{
		{ReasonNotLoaded, "install", "b", all}, {ReasonHelper, "restore", "b", all}, {ReasonNotRecorded, "install", "b", all},
		{ReasonOtherFile, "install", "b", two}, {ReasonUnreadable, "install", "b", two},
		{ReasonNotRecorded, "", "", []string{AnswerFinish, AnswerAcknowledge}},
		{ReasonOtherFile, "install", "", []string{AnswerAcknowledge}},
		{ReasonOtherFile, "", "b", []string{AnswerAcknowledge}},
		{"", "install", "b", nil},
	} {
		got := DeployActions(DeployState{Reason: c.reason, Mark: c.mark, Backup: c.backup})
		if !slices.Equal(got, c.want) {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestAnswers(t *testing.T) {
	ctx := context.Background()
	reasons := []string{ReasonNotLoaded, ReasonHelper, ReasonNotRecorded, ReasonOtherFile, ReasonUnreadable}
	for _, reason := range reasons {
		canFinish := reason != ReasonOtherFile && reason != ReasonUnreadable
		t.Run(reason+"/finish", func(t *testing.T) {
			s := unresolved(t, reason)
			if !canFinish {
				s.untouched(t, func() {
					if _, err := s.p.BeginAnswer(ctx, s.id, AnswerFinish, s.d); !errors.Is(err, ErrAnswer) {
						t.Errorf("err %v", err)
					}
				})
				if len(s.h.CallList()) != 0 || s.p.Unresolved() != s.id || s.p.Deploying() {
					t.Errorf("calls %v unresolved %q", s.h.CallList(), s.p.Unresolved())
				}
				return
			}
			s.h.WaitErrs = []error{errNotUp}
			row, err := s.answer(t, AnswerFinish)
			if err != nil || row.Status != store.DeploymentApplied {
				t.Fatalf("%+v %v", row, err)
			}
			if got := s.h.CallList(); !slices.Equal(got, []string{"wait 1s", "restart", "wait 30s", "wait 1s"}) {
				t.Errorf("calls %v", got)
			}
			s.check(t, endApplied)
			if _, st := s.operation(t, s.id); !strings.HasPrefix(stepNames(st), "test:start restart:start restart:ok wait-ready:start wait-ready:ok record:ok") {
				t.Errorf("steps %q", stepNames(st))
			}
		})
		t.Run(reason+"/finish when loaded already", func(t *testing.T) {
			if !canFinish {
				return
			}
			s := unresolved(t, reason)
			s.untouched(t, func() {
				if row, err := s.answer(t, AnswerFinish); err != nil || row.Status != store.DeploymentApplied {
					t.Fatalf("%+v %v", row, err)
				}
			})
			s.check(t, endApplied)
		})
		t.Run(reason+"/put_back", func(t *testing.T) {
			s := unresolved(t, reason)
			want := []string{"restart", "wait 30s", "wait 1s"}
			if canFinish { // it looks first; of another file nothing is asked
				s.h.WaitErrs = []error{errNotUp}
				want = append([]string{"wait 1s"}, want...)
			}
			row, err := s.answer(t, AnswerPutBack)
			if err != nil || row.Status != store.DeploymentRestored || s.live(t) != s.oldText {
				t.Fatalf("%+v %v", row, err)
			}
			if got := s.h.CallList(); !slices.Equal(got, want) {
				t.Errorf("calls %v", got)
			}
			s.check(t, endRestored)
			_, st := s.operation(t, s.id)
			if st.Mark != deploy.MarkRestore || stepNames(st) != "test:start restore:start restore:ok restart:start restart:ok wait-ready:start wait-ready:ok" {
				t.Errorf("mark %q steps %q", st.Mark, stepNames(st))
			}
		})
		t.Run(reason+"/acknowledge", func(t *testing.T) {
			s := unresolved(t, reason)
			status := s.rowNow(t).Status
			s.untouched(t, func() {
				if err := s.p.Acknowledge(ctx, s.id); err != nil {
					t.Fatal(err)
				}
			})
			s.check(t, end{status, store.OperationCancelled, reason, closedLine})
			if len(s.h.CallList()) != 0 || !slices.Equal(*s.told, []string{store.OperationCancelled}) {
				t.Errorf("calls %v told %v", s.h.CallList(), *s.told)
			}
			if err := s.p.Acknowledge(ctx, s.id); !errors.Is(err, ErrAnswer) {
				t.Errorf("again: %v", err)
			}
		})
	}
	for _, answer := range []string{AnswerFinish, AnswerPutBack} {
		t.Run("the restart fails, "+answer, func(t *testing.T) {
			s := unresolved(t, ReasonNotLoaded)
			s.h.RestartErrs = []error{errors.New("docker: no such container")}
			s.h.WaitErrs = []error{errNotUp, errNotUp}
			_, err := s.answer(t, answer)
			if _, ok := errors.AsType[*deploy.Error](err); !ok {
				t.Errorf("err %v", err)
			}
			s.check(t, asks(ReasonNotLoaded))
			if _, st := s.operation(t, s.id); !strings.Contains(strings.Join(st.Problems, "\n"), "no such container") {
				t.Errorf("problems %q", st.Problems)
			}
			if len(*s.told) != 0 || len(s.notes(t)) != 1 {
				t.Errorf("told %v", *s.told)
			}
		})
	}
	t.Run("put_back, dhcpd loaded the new file meanwhile", func(t *testing.T) {
		s := unresolved(t, ReasonNotLoaded)
		s.untouched(t, func() {
			if row, err := s.answer(t, AnswerPutBack); err != nil || row.Status != store.DeploymentApplied {
				t.Errorf("%+v %v", row, err)
			}
		})
		s.check(t, endApplied)
	})
	t.Run("put_back, somebody wrote the file meanwhile", func(t *testing.T) {
		s := unresolved(t, ReasonNotLoaded)
		if err := os.WriteFile(s.d.LivePath(), []byte(otherText), 0o640); err != nil {
			t.Fatal(err)
		}
		s.untouched(t, func() {
			if row, err := s.answer(t, AnswerPutBack); err != nil || row.Status != store.DeploymentInterrupted {
				t.Errorf("%+v %v", row, err)
			}
		})
		s.check(t, asks(ReasonOtherFile))
		// Asked again with that file in place, it is the person's choice.
		if row, err := s.answer(t, AnswerPutBack); err != nil || row.Status != store.DeploymentRestored || s.live(t) != s.oldText {
			t.Errorf("%+v %v", row, err)
		}
	})
	t.Run("finish, only the record fails", func(t *testing.T) {
		s := unresolved(t, ReasonNotRecorded)
		s.p.Store = opStore{Store: s.st, finish: func(e store.DeploymentEnd) error {
			if e.Adopt {
				return errors.New("disk full")
			}
			return nil
		}}
		s.untouched(t, func() { _, _ = s.answer(t, AnswerFinish) })
		if s.p.Unresolved() != s.id {
			t.Error("the question closed")
		}
	})
	t.Run("not the one", func(t *testing.T) {
		s := unresolved(t, ReasonNotLoaded)
		s.untouched(t, func() {
			for _, c := range [][2]string{{"nope", AnswerFinish}, {s.id, AnswerAcknowledge}, {s.id, "retry"}} {
				if _, err := s.p.BeginAnswer(ctx, c[0], c[1], s.d); !errors.Is(err, ErrAnswer) {
					t.Errorf("%v: %v", c, err)
				}
			}
			if err := s.p.Acknowledge(ctx, "nope"); !errors.Is(err, ErrAnswer) {
				t.Errorf("acknowledge: %v", err)
			}
		})
		if len(s.h.CallList()) != 0 || s.p.Deploying() {
			t.Errorf("calls %v", s.h.CallList())
		}
	})
	for _, what := range []string{AnswerFinish, AnswerPutBack, AnswerAcknowledge, "restart"} {
		t.Run("during a look, "+what, func(t *testing.T) {
			s := unresolved(t, ReasonNotLoaded)
			s.h.WaitErrs = []error{errNotUp, errNotUp}
			looking, release := make(chan struct{}), make(chan struct{})
			d := new(*s.d)
			d.Helper = heldLook{s.h, looking, release}
			looked := make(chan error, 1)
			go func() { looked <- s.p.Relook(ctx, d) }()
			<-looking
			// Other writes are told of the question, not of a deployment.
			for name, err := range s.writes(t) {
				if u, ok := errors.AsType[*UnresolvedError](err); !ok || u.ID != s.id {
					t.Errorf("%s: %v", name, err)
				}
			}
			answered := make(chan error, 1)
			go func() {
				if what == "restart" {
					run, err := s.p.BeginRestart(ctx, s.d)
					if err == nil {
						_, err = run.WaitRestart()
					}
					answered <- err
					return
				}
				answered <- s.answerErr(what)
			}()
			select {
			case err := <-answered:
				t.Fatalf("answered during the look: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			gone, cancel := context.WithCancel(ctx)
			cancel()
			if err := s.p.Acknowledge(gone, s.id); err == nil {
				t.Error("an answer nobody waits for was taken")
			}
			close(release)
			if err := <-looked; err != nil {
				t.Errorf("look: %v", err)
			}
			if err := <-answered; err != nil {
				t.Errorf("answer: %v", err)
			}
			if what != "restart" && s.p.Unresolved() != "" {
				t.Error("the question is still open")
			}
		})
	}
	t.Run("a second at once", func(t *testing.T) {
		s := unresolved(t, ReasonNotLoaded)
		s.h.WaitErrs = []error{errNotUp}
		started, release := make(chan struct{}, 1), make(chan struct{})
		s.h.RestartStarted, s.h.RestartRelease = started, release
		run, err := s.p.BeginAnswer(ctx, s.id, AnswerFinish, s.d)
		if err != nil {
			t.Fatal(err)
		}
		<-started
		if _, err := s.p.BeginAnswer(ctx, s.id, AnswerPutBack, s.d); !errors.Is(err, ErrDeploymentRunning) {
			t.Errorf("answer: %v", err)
		}
		if err := s.p.Acknowledge(ctx, s.id); !errors.Is(err, ErrDeploymentRunning) {
			t.Errorf("acknowledge: %v", err)
		}
		if err := s.p.Relook(ctx, s.d); !errors.Is(err, ErrDeploymentRunning) {
			t.Errorf("relook: %v", err)
		}
		close(release)
		if _, err := run.Wait(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestAnswerInterrupted(t *testing.T) {
	for _, c := range []struct {
		answer string
		n      int // the answer's step it stops at
		step   string
		want   end
	}{
		{AnswerFinish, 0, "restart:start", endApplied},
		{AnswerFinish, 1, "restart:ok", endApplied},
		{AnswerPutBack, 0, "restore:start", endApplied},
		{AnswerPutBack, 1, "restore:ok", endRestored},
		{AnswerPutBack, 2, "restart:start", endRestored},
	} {
		t.Run(c.answer+" at "+c.step, func(t *testing.T) {
			s := unresolved(t, ReasonNotLoaded)
			s.h.WaitErrs = []error{errNotUp}
			got := s.stopAt(t, c.n, func() (*Run, error) { return s.p.BeginAnswer(context.Background(), s.id, c.answer, s.d) })
			if got[c.n] != c.step {
				t.Fatalf("steps %v", got)
			}
			p := s.restarted(t)
			s.applied, s.told = appliedLog(p), hooked(p)
			if p.Unresolved() != s.id || p.Deploying() {
				t.Fatalf("unresolved %q flag %v", p.Unresolved(), p.Deploying())
			}
			s.untouched(t, func() {
				if err := p.Relook(context.Background(), s.d); err != nil {
					t.Fatal(err)
				}
			})
			s.check(t, c.want)
		})
	}
}

// blockWait holds WaitReady until released or ctx ends.
type blockWait struct {
	*deploytest.Helper
	entered, release chan struct{}
}

func (h blockWait) WaitReady(ctx context.Context, since time.Time, timeout time.Duration) error {
	h.entered <- struct{}{}
	select {
	case <-h.release:
		return h.Helper.WaitReady(ctx, since, timeout)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *deployFixture) blockLooks() blockWait {
	h := blockWait{f.h, make(chan struct{}, 4), make(chan struct{})}
	f.d.Helper = h
	return h
}

func TestRunning(t *testing.T) {
	ctx := context.Background()
	state := func(t *testing.T, p *Pipeline, when string, running, deploying bool) {
		t.Helper()
		if p.Running() != running || p.Deploying() != deploying {
			t.Errorf("%s: running %v flag %v", when, p.Running(), p.Deploying())
		}
	}
	// A look at a held deployment.
	s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
	s.load(t)
	state(t, s.p, "held", false, true)
	h := s.blockLooks()
	done := make(chan error)
	go func() { done <- s.p.EndDeployment(ctx, s.id, s.d) }()
	<-h.entered
	state(t, s.p, "look", true, true)
	// A second caller waits for the first.
	go func() { done <- s.p.EndDeployment(ctx, s.id, s.d) }()
	close(h.release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	state(t, s.p, "after the look", false, false)

	// A relook and an answer.
	s = unresolved(t, ReasonNotLoaded)
	state(t, s.p, "unresolved", false, false)
	h = s.blockLooks()
	go func() { done <- s.p.Relook(ctx, s.d) }()
	<-h.entered
	state(t, s.p, "relook", true, true)
	close(h.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s = unresolved(t, ReasonNotLoaded)
	h = s.blockLooks()
	run, err := s.p.BeginAnswer(ctx, s.id, AnswerFinish, s.d)
	if err != nil {
		t.Fatal(err)
	}
	<-h.entered
	state(t, s.p, "answer", true, true)
	close(h.release)
	if _, err := run.Wait(); err != nil {
		t.Fatal(err)
	}

	// A run, which EndDeployment waits for, and a restart.
	f := setupDeploy(t)
	run, _, _, release := f.blockedRun(t, func() (*Run, error) { return f.p.BeginDeploy(ctx, f.tag, f.d) })
	state(t, f.p, "run", true, true)
	cancelled, cancel := context.WithCancelCause(ctx)
	why := errors.New("stopping")
	cancel(why)
	if err := f.p.EndDeployment(cancelled, run.Row.ID, f.d); !errors.Is(err, why) {
		t.Errorf("ended ctx: %v", err)
	}
	go func() { done <- f.p.EndDeployment(ctx, run.Row.ID, f.d) }()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the run: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if op, _ := f.operation(t, run.Row.ID); op.Status != store.OperationDone {
		t.Errorf("operation %s", op.Status)
	}
	started, rel := make(chan struct{}, 1), make(chan struct{})
	f.h.RestartStarted, f.h.RestartRelease = started, rel
	rr, err := f.p.BeginRestart(ctx, f.d)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	state(t, f.p, "restart", true, true)
	close(rel)
	if _, err := rr.WaitRestart(); err != nil {
		t.Fatal(err)
	}
	state(t, f.p, "after the restart", false, false)
}

func TestRelook(t *testing.T) {
	ctx := context.Background()
	s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
	s.load(t)
	s.h.WaitErrs = []error{errNotUp, errNotUp, silent}
	s.end(t)
	ends := make(chan string, 8)
	s.p.OnDeployEnd(func(kind string) { ends <- kind })
	before, _ := s.operation(t, s.id)
	relook := func(want string) {
		t.Helper()
		s.untouched(t, func() {
			if err := s.p.Relook(ctx, s.d); err != nil {
				t.Fatal(err)
			}
		})
		if got := <-ends; got != want {
			t.Errorf("end hooks %q, want %q", got, want)
		}
	}
	relook(KindExclusive) // the same reason
	if op, _ := s.operation(t, s.id); string(op.Result) != string(before.Result) || len(*s.told) != 1 {
		t.Errorf("stored or told again: %v", *s.told)
	}
	relook(KindDeployment) // another reason
	if _, st := s.operation(t, s.id); st.Reason != ReasonHelper || len(*s.told) != 1 || len(s.notes(t)) != 1 {
		t.Errorf("reason %q told %v", st.Reason, *s.told)
	}
	relook(KindDeployment) // dhcpd came up by other means
	s.check(t, endApplied)
	if want := []string{"needs_attention+not_loaded", "done"}; !slices.Equal(*s.told, want) {
		t.Errorf("told %v", *s.told)
	}
	n := len(s.h.CallList())
	if err := s.p.Relook(ctx, s.d); err != nil || len(s.h.CallList()) != n {
		t.Errorf("relook with none: %v", err)
	}
}

func TestPanicDecided(t *testing.T) {
	panics := func(t *testing.T, f *deployFixture) {
		t.Helper()
		run, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		_, _ = run.Wait()
	}
	for _, c := range []struct {
		name string
		wait error
		row  store.DeploymentStatus
		op   string
	}{
		{"ended", nil, store.DeploymentApplied, store.OperationDone},
		{"unresolved", errNotUp, store.DeploymentInterrupted, store.OperationNeedsAttention},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setupDeploy(t)
			f.h.WaitErrs = []error{c.wait}
			f.d.Helper = panicAfterTest{f.h}
			panics(t, f)
			row := f.rows(t)[0]
			op, _ := f.operation(t, row.ID)
			if row.Status != c.row || op.Status != c.op || f.p.Deploying() || (f.p.Unresolved() == row.ID) != (c.wait != nil) {
				t.Errorf("row %s operation %s unresolved %q flag %v", row.Status, op.Status, f.p.Unresolved(), f.p.Deploying())
			}
		})
	}
	t.Run("a record that fails once", func(t *testing.T) {
		f := setupDeploy(t)
		n := 0
		f.p.Store = opStore{Store: f.st, finish: func(store.DeploymentEnd) error {
			if n++; n == 1 {
				return errors.New("disk full")
			}
			return nil
		}}
		row, err := f.p.Deploy(context.Background(), f.tag, f.d)
		if !errors.Is(err, ErrNotAdopted) {
			t.Fatalf("err %v", err)
		}
		op, _ := f.operation(t, row.ID)
		if d := f.draft(t); op.Status != store.OperationDone || d.BaseID != d.HeadID || f.p.Deploying() {
			t.Errorf("operation %s draft %+v", op.Status, d)
		}
	})
}

func TestEndDeploymentStopped(t *testing.T) {
	s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
	s.load(t)
	h := s.blockLooks()
	ctx, cancel := context.WithCancelCause(context.Background())
	why := errors.New("stopping")
	done := make(chan error)
	s.untouched(t, func() {
		go func() { done <- s.p.EndDeployment(ctx, s.id, s.d) }()
		<-h.entered
		cancel(why)
		if err := <-done; !errors.Is(err, why) {
			t.Errorf("err %v", err)
		}
	})
	op, st := s.operation(t, s.id)
	if op.Status != store.OperationRunning || st.Reason != "" || s.rowNow(t).Status != store.DeploymentRunning ||
		!s.p.Deploying() || s.p.Running() || s.p.Unresolved() != "" || len(*s.told) != 0 {
		t.Errorf("operation %s reason %q flag %v running %v", op.Status, st.Reason, s.p.Deploying(), s.p.Running())
	}
}

func TestRecordAfterStopOnce(t *testing.T) {
	f := setupDeploy(t)
	f.p.Entries = oneEntry
	row, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	before, draft := len(f.history(t)), f.draft(t)
	p := f.restarted(t)
	got := appliedLog(p)
	if p.Deploying() {
		t.Error("held")
	}
	f.untouched(t, func() {
		if err := p.EndDeployment(context.Background(), row.ID, f.d); err != nil {
			t.Fatal(err)
		}
	})
	ends := make(chan string, 1)
	p.OnDeployEnd(func(kind string) { ends <- kind })
	if err := p.EndDeployment(context.Background(), row.ID, f.d); err != nil {
		t.Fatal(err)
	}
	select {
	case kind := <-ends:
		t.Errorf("the flag was taken for an ended deployment: %s", kind)
	case <-time.After(100 * time.Millisecond):
	}
	if len(f.history(t)) != before || f.draft(t).BaseID != draft.BaseID || len(*got) != 0 || len(f.h.CallList()) != 0 {
		t.Errorf("changed again: hooks %v calls %v", *got, f.h.CallList())
	}
}

func TestNoSecretAfterStop(t *testing.T) {
	out := "line 25: secret " + ns10Secret + ";\n" + ns10Secret + "\n"
	leak := func() error {
		return &deploy.HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: out}
	}
	s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
	m, _, err := model.FromFile(s.oldText)
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{ns10Secret}
	for _, v := range live.KeySecrets(m) {
		secrets = append(secrets, v)
	}
	s.h.WaitErrs = []error{leak()}
	s.load(t)
	s.end(t)
	s.h.RestartErrs, s.h.WaitErrs = []error{nil, leak()}, []error{nil, leak(), leak(), leak()}
	_, aerr := s.answer(t, AnswerPutBack)
	op, st := s.operation(t, s.id)
	if len(st.Problems) == 0 || aerr == nil {
		t.Fatalf("problems %q err %v", st.Problems, aerr)
	}
	all := string(op.Result) + fmt.Sprint(s.rowNow(t).Problems, aerr, s.notes(t)) + s.logs.String()
	for i, v := range secrets {
		if v != "" && strings.Contains(all, v) {
			t.Errorf("secret %d leaked", i)
		}
	}
}

// adoptSince is what an older Mooring does after a rollback to it: the draft's
// base moves while our operation stays open.
func (s *stopped) adoptSince(t *testing.T) {
	t.Helper()
	if _, err := s.st.Adopt(context.Background(), s.draft(t).HeadID); err != nil {
		t.Fatal(err)
	}
	s.before = s.draft(t)
}

// checkClosed asserts an operation closed without a look, and that writes are
// possible again.
func (s *stopped) checkClosed(t *testing.T) {
	t.Helper()
	op, err := s.st.OperationGet(context.Background(), s.id)
	if err != nil {
		t.Fatal(err)
	}
	if op.Status != store.OperationCancelled || op.FinishedAt == nil {
		t.Errorf("operation %s finished %v", op.Status, op.FinishedAt)
	}
	if s.p.Unresolved() != "" || s.p.Deploying() || s.p.Running() {
		t.Errorf("unresolved %q flag %v running %v", s.p.Unresolved(), s.p.Deploying(), s.p.Running())
	}
	if !slices.Equal(*s.told, []string{store.OperationCancelled}) {
		t.Errorf("told %v", *s.told)
	}
	if len(s.h.CallList()) != 0 || len(*s.applied) != 0 || len(s.history(t)) != s.entries {
		t.Errorf("calls %v hooks %v", s.h.CallList(), *s.applied)
	}
	if d := s.draft(t); d.BaseID != s.before.BaseID || d.HeadID != s.before.HeadID {
		t.Errorf("draft %+v, was %+v", d, s.before)
	}
	if _, err := s.p.Apply(context.Background(), ETag(s.before.HeadID), desc(), setLease(900)); err != nil {
		t.Errorf("a write: %v", err)
	}
}

// checkSuperseded is checkClosed for a base that moved.
func (s *stopped) checkSuperseded(t *testing.T, status store.DeploymentStatus) {
	t.Helper()
	row := s.rowNow(t)
	if row.Status != status || row.Finished.IsZero() || !slices.Contains(row.Problems, supersededText) {
		t.Errorf("row %s finished %v problems %q, want %s", row.Status, row.Finished, row.Problems, status)
	}
	s.checkClosed(t)
}

func TestSuperseded(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		left left
		row  store.DeploymentStatus
	}{
		"running row": {left{mark: deploy.MarkInstall, file: "new"}, store.DeploymentInterrupted},
		"no mark":     {left{file: "old"}, store.DeploymentInterrupted},
		"interrupted row": {left{mark: deploy.MarkInstall, file: "old", status: store.DeploymentInterrupted},
			store.DeploymentInterrupted},
		"applied row": {left{mark: deploy.MarkInstall, file: "new", status: store.DeploymentApplied}, store.DeploymentApplied},
		"failed row":  {left{mark: deploy.MarkInstall, file: "old", status: store.DeploymentFailed}, store.DeploymentFailed},
	} {
		t.Run(name, func(t *testing.T) {
			s := leave(t, c.left)
			s.adoptSince(t)
			s.load(t)
			s.untouched(t, func() { s.end(t) })
			s.checkSuperseded(t, c.row)
			if n := s.notes(t); len(n) != 0 {
				t.Errorf("notifications %+v", n)
			}
		})
	}
	// A question that was open when the process began.
	open := func(t *testing.T) *stopped {
		s := unresolved(t, ReasonNotLoaded)
		p := s.restarted(t)
		s.applied, s.told = appliedLog(p), hooked(p)
		if p.Unresolved() != s.id {
			t.Fatalf("unresolved %q", p.Unresolved())
		}
		s.adoptSince(t)
		return s
	}
	t.Run("an open question, relook", func(t *testing.T) {
		s := open(t)
		s.untouched(t, func() {
			if err := s.p.Relook(ctx, s.d); err != nil {
				t.Fatal(err)
			}
		})
		s.checkSuperseded(t, store.DeploymentInterrupted)
		if n := s.notes(t); len(n) != 1 {
			t.Errorf("notifications %+v", n)
		}
	})
	for _, answer := range []string{AnswerFinish, AnswerPutBack, AnswerAcknowledge} {
		t.Run("an open question, "+answer, func(t *testing.T) {
			s := open(t)
			ends := make(chan string, 1)
			s.p.OnDeployEnd(func(kind string) { ends <- kind })
			s.untouched(t, func() {
				if err := s.answerErr(answer); !errors.Is(err, ErrAnswer) {
					t.Errorf("err %v", err)
				}
			})
			if kind := <-ends; kind != KindDeployment {
				t.Errorf("end hooks %q", kind)
			}
			s.checkSuperseded(t, store.DeploymentInterrupted)
		})
	}
	t.Run("the draft cannot be read", func(t *testing.T) {
		s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
		broken := errors.New("disk broke")
		s.load(t)
		s.p.Store = failing{Store: s.st, draft: broken}
		if err := s.p.EndDeployment(ctx, s.id, s.d); !errors.Is(err, broken) {
			t.Errorf("err %v", err)
		}
		if op, _ := s.operation(t, s.id); op.Status != store.OperationRunning || !s.p.Deploying() {
			t.Errorf("operation %s flag %v", op.Status, s.p.Deploying())
		}
	})
}

// answerErr is the refusal of an answer.
func (s *stopped) answerErr(answer string) error {
	if answer == AnswerAcknowledge {
		return s.p.Acknowledge(context.Background(), s.id)
	}
	run, err := s.p.BeginAnswer(context.Background(), s.id, answer, s.d)
	if run != nil {
		_, _ = run.Wait()
	}
	return err
}

// heldLook parks the first wait for dhcpd until release.
type heldLook struct {
	*deploytest.Helper
	looking, release chan struct{}
}

func (h heldLook) WaitReady(ctx context.Context, since time.Time, wait time.Duration) error {
	close(h.looking)
	<-h.release
	return h.Helper.WaitReady(ctx, since, wait)
}

// failing fails single reads.
type failing struct {
	store.Store
	draft, deployment error
	revision          string // the revision that cannot be read
	garbled           bool   // it is read, and cannot be decoded
}

func (f failing) Draft(ctx context.Context) (store.Draft, error) {
	if f.draft != nil {
		return store.Draft{}, f.draft
	}
	return f.Store.Draft(ctx)
}

func (f failing) DeploymentGet(ctx context.Context, id string) (store.Deployment, error) {
	if f.deployment != nil {
		return store.Deployment{}, f.deployment
	}
	return f.Store.DeploymentGet(ctx, id)
}

func (f failing) Revision(ctx context.Context, id string) (store.Revision, error) {
	if id != f.revision {
		return f.Store.Revision(ctx, id)
	}
	if !f.garbled {
		return store.Revision{}, errors.New("cannot read")
	}
	r, err := f.Store.Revision(ctx, id)
	r.Model = []byte("{")
	return r, err
}

// ways are the ways an open deployment is come upon: by DBOS while it runs,
// and by a look or an answer while it asks.
var ways = []string{"end", "relook", AnswerPutBack, AnswerAcknowledge}

// come leaves a deployment, breaks it, and comes upon it in the way named.
func come(t *testing.T, way string, breakIt func(*stopped)) (*stopped, *bytes.Buffer) {
	t.Helper()
	var s *stopped
	if way == "end" {
		s = leave(t, left{mark: deploy.MarkInstall, file: "new"})
	} else {
		s = unresolved(t, ReasonNotLoaded)
	}
	p := s.restarted(t)
	s.applied, s.told = appliedLog(p), hooked(p)
	s.before, s.entries = s.draft(t), len(s.history(t))
	logs := new(bytes.Buffer)
	p.Log = slog.New(slog.NewTextHandler(logs, nil))
	breakIt(s)
	s.untouched(t, func() {
		var err error
		switch way {
		case "end":
			err = p.EndDeployment(context.Background(), s.id, s.d)
		case "relook":
			err = p.Relook(context.Background(), s.d)
		default:
			if err = s.answerErr(way); errors.Is(err, ErrAnswer) {
				err = nil
			} else {
				t.Errorf("answer: %v", err)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	})
	return s, logs
}

func (s *stopped) warned(t *testing.T, logs *bytes.Buffer) {
	t.Helper()
	if l := logs.String(); strings.Count(l, "level=WARN") != 1 || !strings.Contains(l, s.id) || !strings.Contains(l, "error_type=") {
		t.Errorf("log %q", l)
	}
}

func TestOpenWithoutRow(t *testing.T) {
	for _, way := range ways {
		t.Run(way, func(t *testing.T) {
			s, logs := come(t, way, func(s *stopped) {
				db, err := sql.Open("sqlite", "file:"+filepath.Join(s.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(`DELETE FROM deployments WHERE id = ?`, s.id); err != nil {
					t.Fatal(err)
				}
			})
			s.checkClosed(t)
			s.warned(t, logs)
		})
	}
	t.Run("another read error", func(t *testing.T) {
		s := leave(t, left{mark: deploy.MarkInstall, file: "new"})
		broken := errors.New("disk broke")
		s.load(t)
		s.p.Store = failing{Store: s.st, deployment: broken}
		if err := s.p.EndDeployment(context.Background(), s.id, s.d); !errors.Is(err, broken) {
			t.Errorf("err %v", err)
		}
		if op, _ := s.operation(t, s.id); op.Status != store.OperationRunning || !s.p.Deploying() {
			t.Errorf("operation %s flag %v", op.Status, s.p.Deploying())
		}
	})
}

func TestOpenUndecodable(t *testing.T) {
	for _, way := range ways {
		t.Run(way, func(t *testing.T) {
			s, logs := come(t, way, func(s *stopped) {
				op, err := s.st.OperationGet(context.Background(), s.id)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.st.OperationUpdate(context.Background(), store.OperationUpdate{ID: s.id, From: []string{op.Status},
					Status: op.Status, Result: []byte(`[]`)}); err != nil {
					t.Fatal(err)
				}
			})
			s.checkClosed(t)
			s.warned(t, logs)
			if op, _ := s.st.OperationGet(context.Background(), s.id); string(op.Result) != `[]` {
				t.Errorf("result %s", op.Result)
			}
		})
	}
}

func TestRevisionUnreadableAsks(t *testing.T) {
	for _, c := range []struct {
		name                     string
		restore, garbled, ofBase bool
	}{
		{"target", false, false, false}, {"target garbled", false, true, false},
		{"base", false, false, true}, {"restore target", true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := leave(t, left{restore: c.restore, mark: deploy.MarkInstall, file: "new"})
			s.load(t)
			id := s.row.RevisionID
			if c.ofBase {
				id = s.before.BaseID
			}
			s.p.Store = failing{Store: s.st, revision: id, garbled: c.garbled}
			s.untouched(t, func() { s.end(t) })
			s.check(t, asks(ReasonNotRecorded))
			_, err := s.p.Apply(context.Background(), ETag(s.before.HeadID), desc(), setLease(900))
			if _, ok := errors.AsType[*UnresolvedError](err); !ok {
				t.Errorf("a write: %v", err)
			}
		})
	}
}
