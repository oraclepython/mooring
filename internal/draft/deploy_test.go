package draft

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// ns10Secret is the TSIG secret of testdata/conf/ns10-anon.conf.
const ns10Secret = "TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs"

// deployFixture is ns10-anon imported, its rendering live (0640) in a
// temp config folder, one draft change (default-lease-time 7200) and a
// Deployer on a scripted helper.
type deployFixture struct {
	st   store.Store
	dir  string // the store's folder
	p    *Pipeline
	d    *deploy.Deployer
	h    *deploytest.Helper
	logs *bytes.Buffer
	tag  string // the draft head's ETag
	old  string // the live file (rendered base)
}

func setupDeploy(t *testing.T) *deployFixture {
	t.Helper()
	src, err := os.ReadFile("../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	st, dir := openDir(t)
	p, d := setupFrom(t, st, string(src))
	base, _, err := p.Revision(context.Background(), d.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.Render(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config")
	if err := os.Mkdir(cfg, 0o750); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(cfg, "dhcpd.conf")
	if err := os.WriteFile(live, out, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(live, 0o640); err != nil {
		t.Fatal(err)
	}
	r, err := p.Apply(context.Background(), ETag(d.HeadID), desc(), setLease(7200))
	if err != nil {
		t.Fatal(err)
	}
	h := &deploytest.Helper{Dir: cfg, Live: "dhcpd.conf"}
	var logs bytes.Buffer
	dep := &deploy.Deployer{ConfigDir: cfg, LiveName: "dhcpd.conf", DataDir: filepath.Join(t.TempDir(), "data"), Helper: h,
		Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	return &deployFixture{st: st, dir: dir, p: p, d: dep, h: h, logs: &logs, tag: r.ETag, old: string(out)}
}

func (f *deployFixture) live(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.d.LivePath())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *deployFixture) listing(t *testing.T) []string {
	t.Helper()
	es, err := os.ReadDir(f.d.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		fi, _ := e.Info()
		out = append(out, e.Name()+" "+fi.Mode().Perm().String())
	}
	return out
}

func (f *deployFixture) rows(t *testing.T) []store.Deployment {
	t.Helper()
	l, err := f.st.DeploymentList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// renderedHead is the rendering of the draft head.
func (f *deployFixture) renderedHead(t *testing.T) (string, store.Revision) {
	t.Helper()
	d := head(t, f.st)
	m, _, err := f.p.Revision(context.Background(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := f.st.Revision(context.Background(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.Render(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), rev
}

func TestDeployApplied(t *testing.T) {
	f := setupDeploy(t)
	want, rev := f.renderedHead(t)
	before, _ := os.Stat(f.d.LivePath())
	dep, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	if dep.Status != store.DeploymentApplied || dep.RevisionID != rev.ID || dep.RenderedSHA256 != rev.RenderedSHA256 ||
		dep.Backup == "" || dep.Finished.IsZero() || dep.Started.IsZero() || dep.RecordOnly {
		t.Fatalf("deployment %+v", dep)
	}
	if got := f.live(t); got != want {
		t.Fatal("live file is not the rendered head")
	}
	after, _ := os.Stat(f.d.LivePath())
	if after.Mode() != before.Mode() {
		t.Fatalf("mode %v, was %v", after.Mode(), before.Mode())
	}
	if want := []string{"dhcpd.conf -rw-r-----", dep.Backup + " -rw-r-----"}; !slices.Equal(f.listing(t), want) {
		t.Fatalf("folder %v, want %v", f.listing(t), want)
	}
	if b, err := os.ReadFile(filepath.Join(f.d.DataDir, "backups", dep.Backup)); err != nil || string(b) != f.old {
		t.Fatalf("data backup: %v", err)
	}
	if d := head(t, f.st); d.BaseID != rev.ID || d.HeadID != rev.ID || len(d.Changes) != 0 {
		t.Fatalf("draft %+v not emptied onto the deployed revision", d)
	}
	if rows := f.rows(t); len(rows) != 1 || rows[0].ID != dep.ID || rows[0].Status != store.DeploymentApplied {
		t.Fatalf("rows %+v", rows)
	}
	// The new base is what is live: a second deployment finds no drift
	// and refuses the empty draft.
	if _, err := f.p.Deploy(context.Background(), ETag(rev.ID), f.d); !errors.Is(err, ErrEmptyDraft) {
		t.Fatalf("second deploy: %v", err)
	}
}

// failedDeploy checks a deployment that changed nothing on disk.
func (f *deployFixture) checkUnchanged(t *testing.T, before []string, status store.DeploymentStatus) store.Deployment {
	t.Helper()
	if got := f.live(t); got != f.old {
		t.Fatal("live file changed")
	}
	if after := f.listing(t); status == store.DeploymentFailed && !slices.Equal(after, before) {
		t.Fatalf("folder %v, want %v", after, before)
	}
	d := head(t, f.st)
	if d.BaseID == d.HeadID || len(d.Changes) != 1 || ETag(d.HeadID) != f.tag {
		t.Fatalf("draft changed: %+v", d)
	}
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != status || rows[0].Finished.IsZero() {
		t.Fatalf("rows %+v, want one %s", rows, status)
	}
	return rows[0]
}

func TestDeployTestFails(t *testing.T) {
	f := setupDeploy(t)
	f.h.TestResp = helperproto.Response{RC: 1, Output: "/config/x line 25: secret \"" + ns10Secret + "\" bad\n" + ns10Secret + "\nConfiguration file errors encountered -- exiting\n"}
	before := f.listing(t)
	_, err := f.p.Deploy(context.Background(), f.tag, f.d)
	var de *deploy.Error
	if !errors.Is(err, deploy.ErrTestFailed) || !errors.As(err, &de) || de.Step != deploy.StepTest {
		t.Fatalf("err %v", err)
	}
	row := f.checkUnchanged(t, before, store.DeploymentFailed)
	if p := strings.Join(row.Problems, "\n"); strings.Contains(p, ns10Secret) || !strings.Contains(p, "[REDACTED]") || !strings.Contains(p, "exiting") {
		t.Fatalf("problems %q", row.Problems)
	}
	if calls := f.h.CallList(); len(calls) != 1 {
		t.Fatalf("calls %v", calls)
	}
}

func TestDeployRestartFailsRestores(t *testing.T) {
	f := setupDeploy(t)
	want, _ := f.renderedHead(t)
	f.h.WaitErrs = []error{&deploy.HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: "container is restarting\n"}}
	dep, err := f.p.Deploy(context.Background(), f.tag, f.d)
	var de *deploy.Error
	if !errors.As(err, &de) || de.Status != store.DeploymentRestored || dep.Status != store.DeploymentRestored {
		t.Fatalf("err %v, deployment %+v", err, dep)
	}
	row := f.checkUnchanged(t, nil, store.DeploymentRestored)
	if row.Backup == "" || !slices.Contains(row.Problems, "container is restarting") {
		t.Fatalf("row %+v", row)
	}
	if string(f.h.LiveAtRestart[0]) != want || string(f.h.LiveAtRestart[1]) != f.old {
		t.Fatal("restarts not on the new, then the restored file")
	}
	if calls := f.h.CallList(); len(calls) != 5 || calls[3] != "restart" {
		t.Fatalf("calls %v", calls)
	}
}

func TestDeployRestoreFails(t *testing.T) {
	f := setupDeploy(t)
	f.h.WaitErrs = []error{errors.New("first wait failed"), errors.New("second wait failed")}
	_, err := f.p.Deploy(context.Background(), f.tag, f.d)
	var de *deploy.Error
	if !errors.As(err, &de) || de.Status != store.DeploymentRestoreFailed {
		t.Fatalf("err %v", err)
	}
	for _, s := range []string{"wait-ready: first wait failed", "restore failed at wait-ready: second wait failed"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q lacks %q", err, s)
		}
	}
	f.checkUnchanged(t, nil, store.DeploymentRestoreFailed)
	if !strings.Contains(f.logs.String(), `"level":"WARN"`) {
		t.Fatal("no WARN line")
	}
}

func TestDeployDrift(t *testing.T) {
	f := setupDeploy(t)
	if err := os.WriteFile(f.d.LivePath(), []byte(f.old+"# edited by hand\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	f.old += "# edited by hand\n"
	before := f.listing(t)
	_, err := f.p.Deploy(context.Background(), f.tag, f.d)
	var mm *LiveMismatch
	if !errors.As(err, &mm) || mm.Code != CodeDrift || mm.Base == nil || mm.Live == nil {
		t.Fatalf("err %v", err)
	}
	if got := f.live(t); got != f.old || !slices.Equal(f.listing(t), before) {
		t.Fatal("drift wrote the folder")
	}
	if len(f.h.CallList()) != 0 || len(f.rows(t)) != 0 {
		t.Fatalf("calls %v, rows %v", f.h.CallList(), f.rows(t))
	}
	// A live file that no longer parses is drift too, without a model.
	if err := os.WriteFile(f.d.LivePath(), []byte("subnet {{{\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Deploy(context.Background(), f.tag, f.d); !errors.As(err, &mm) || mm.Code != CodeDrift || mm.Live != nil {
		t.Fatalf("unparseable: %v", err)
	}
}

func TestDeployPreconditions(t *testing.T) {
	f := setupDeploy(t)
	ctx := context.Background()
	if _, err := f.p.Deploy(ctx, "", f.d); !errors.Is(err, ErrNoPrecondition) {
		t.Fatalf("no If-Match: %v", err)
	}
	if _, err := f.p.Deploy(ctx, `"stale"`, f.d); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("stale If-Match: %v", err)
	}
	if len(f.rows(t)) != 0 || len(f.h.CallList()) != 0 {
		t.Fatal("a refused deploy did work")
	}
}

func TestDeployOneAtATime(t *testing.T) {
	f := setupDeploy(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	f.h.Started, f.h.Release = started, release
	done := make(chan error, 1)
	go func() {
		_, err := f.p.Deploy(context.Background(), f.tag, f.d)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("first deploy ended before the test step: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("first deploy never reached the test step")
	}
	if _, err := f.p.Deploy(context.Background(), f.tag, f.d); !errors.Is(err, ErrDeploymentRunning) {
		t.Fatalf("second deploy: %v", err)
	}
	if rows := f.rows(t); len(rows) != 1 || rows[0].Status != store.DeploymentRunning {
		t.Fatalf("rows while running %+v", rows)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	if rows := f.rows(t); len(rows) != 1 || rows[0].Status != store.DeploymentApplied {
		t.Fatalf("rows %+v", rows)
	}
}

// TestDeployNoSecretAnywhere: helper output quoting the TSIG secret, with
// and without its keyword, reaches neither the row, the error nor the log.
func TestDeployNoSecretAnywhere(t *testing.T) {
	out := "line 25: secret " + ns10Secret + ";\n" + ns10Secret + "\n"
	for _, c := range []struct {
		name   string
		script func(*deploytest.Helper)
	}{
		{"test", func(h *deploytest.Helper) { h.TestResp = helperproto.Response{RC: 1, Output: out} }},
		{"restore", func(h *deploytest.Helper) {
			h.WaitErrs = []error{&deploy.HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: out},
				fmt.Errorf("wrapped: %w", &deploy.HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: ns10Secret})}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setupDeploy(t)
			c.script(f.h)
			dep, err := f.p.Deploy(context.Background(), f.tag, f.d)
			if err == nil {
				t.Fatal("deploy succeeded")
			}
			all := fmt.Sprintf("%+v\n%+v\n%s\n%s", dep, f.rows(t), err, f.logs)
			if strings.Contains(all, ns10Secret) {
				t.Fatalf("secret leaked:\n%s", all)
			}
			if !strings.Contains(fmt.Sprint(f.rows(t)), "[REDACTED]") {
				t.Fatalf("nothing masked: %+v", f.rows(t))
			}
		})
	}
}

// TestDeployReadsGoOnWritesRefused: while Install runs (the helper blocks
// in test), reads answer promptly and every write is refused with
// ErrDeploymentRunning; after the deployment, writes work again.
func TestDeployReadsGoOnWritesRefused(t *testing.T) {
	f := setupDeploy(t)
	ctx := context.Background()
	started, release := make(chan struct{}, 1), make(chan struct{})
	f.h.Started, f.h.Release = started, release
	done := make(chan error, 1)
	go func() {
		_, err := f.p.Deploy(ctx, f.tag, f.d)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("deploy never reached the test step")
	}
	d := head(t, f.st)
	read := make(chan error, 1)
	go func() {
		m, _, err := f.p.Revision(ctx, d.HeadID)
		if err == nil {
			_, err = live.RenderedEqual(m, []byte(f.old))
		}
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("a read waited for the deployment")
	}
	if _, err := f.p.Apply(ctx, f.tag, desc(), setLease(900)); !errors.Is(err, ErrDeploymentRunning) {
		t.Errorf("Apply during deploy: %v", err)
	}
	if _, err := f.p.Reset(ctx, f.tag); !errors.Is(err, ErrDeploymentRunning) {
		t.Errorf("Reset during deploy: %v", err)
	}
	if _, err := f.p.Adopt(ctx, f.tag, f.d.ReadLive); !errors.Is(err, ErrDeploymentRunning) {
		t.Errorf("Adopt during deploy: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("deploy: %v", err)
	}
	d = head(t, f.st)
	if _, err := f.p.Apply(ctx, ETag(d.HeadID), desc(), setLease(900)); err != nil {
		t.Fatalf("Apply after deploy: %v", err)
	}
}

// TestDeployInstallPanics: a panic inside Install is recorded as failed
// with the panic in the problems, then re-raised; the lock is free after.
func TestDeployInstallPanics(t *testing.T) {
	f := setupDeploy(t)
	f.h.TestErr = panicErr{}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		_, _ = f.p.Deploy(context.Background(), f.tag, f.d)
	}()
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != store.DeploymentFailed || !strings.Contains(strings.Join(rows[0].Problems, "\n"), "panic") {
		t.Fatalf("rows %+v", rows)
	}
	if _, err := f.p.Apply(context.Background(), f.tag, desc(), setLease(900)); err != nil {
		t.Fatalf("Apply after panic: %v", err)
	}
}

// TestDeployPanicAfterRenameIsInterrupted: a panic once the new file is
// live (here in the restore after a failed restart) leaves the row
// interrupted, not failed, with a WARN that points to GET /v1/live.
func TestDeployPanicAfterRenameIsInterrupted(t *testing.T) {
	f := setupDeploy(t)
	f.h.RestartErrs = []error{panicErr{}}
	// dhcpd does not run on the new file, so the question stays.
	f.h.WaitErrs = []error{errors.New("down")}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		_, _ = f.p.Deploy(context.Background(), f.tag, f.d)
	}()
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != store.DeploymentInterrupted || rows[0].Finished.IsZero() {
		t.Fatalf("rows %+v", rows)
	}
	if !strings.Contains(strings.Join(rows[0].Problems, "\n"), "panic") {
		t.Errorf("no panic in the problems: %v", rows[0].Problems)
	}
	if l := f.logs.String(); !strings.Contains(l, "GET /v1/live") || !strings.Contains(l, `"WARN"`) {
		t.Errorf("no WARN pointing to GET /v1/live: %s", l)
	}
}

// TestDeployPanicAfterBackupIsInterrupted: a panic after the backup exists
// cannot be placed before or after the rename, so it is interrupted too.
func TestDeployPanicAfterBackupIsInterrupted(t *testing.T) {
	f := setupDeploy(t)
	f.h.WaitErrs = []error{errors.New("down")}
	f.d.Helper = panicAfterTest{f.h}
	func() {
		defer func() { _ = recover() }()
		_, _ = f.p.Deploy(context.Background(), f.tag, f.d)
	}()
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != store.DeploymentInterrupted {
		t.Fatalf("rows %+v", rows)
	}
}

// panicAfterTest panics at Restart, which Install reaches after the
// install.
type panicAfterTest struct{ *deploytest.Helper }

func (panicAfterTest) Restart(context.Context) (time.Time, error) { panic("restart exploded") }

// panicErr panics when Install formats it.
type panicErr struct{}

func (panicErr) Error() string { panic("helper exploded") }

// TestDeployNotAdopted: Store.Adopt failing after a good install is
// ErrNotAdopted, the row applied with a problem line.
func TestDeployNotAdopted(t *testing.T) {
	f := setupDeploy(t)
	f.p.Store = failAdopt{f.st}
	dep, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if !errors.Is(err, ErrNotAdopted) || dep.Status != store.DeploymentApplied || len(dep.Problems) == 0 {
		t.Fatalf("err %v, deployment %+v", err, dep)
	}
}

type failAdopt struct{ store.Store }

func (failAdopt) Adopt(context.Context, string) (store.Draft, error) {
	return store.Draft{}, errors.New("disk full")
}

func (failAdopt) AdoptDeployment(context.Context, string, store.Deployment) (store.Draft, error) {
	return store.Draft{}, errors.New("disk full")
}

func (f failAdopt) DeploymentFinish(ctx context.Context, e store.DeploymentEnd) (store.Draft, *store.Notification, error) {
	if e.Adopt {
		return store.Draft{}, nil, errors.New("disk full")
	}
	return f.Store.DeploymentFinish(ctx, e)
}

// profileOnly resets the fixture's draft and applies an edit that only sets
// profile data: the rendering stays the base's.
func (f *deployFixture) profileOnly(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	d, err := f.p.Reset(ctx, f.tag)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.p.Apply(ctx, ETag(d.HeadID), desc(), func(m *model.Model) error {
		if m.Profiles == nil {
			m.Profiles = map[string]json.RawMessage{}
		}
		m.Profiles["x"] = json.RawMessage(`{"k":1}`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return r.ETag
}

func TestDeployRecordOnly(t *testing.T) {
	f := setupDeploy(t)
	tag := f.profileOnly(t)
	before, _ := os.Stat(f.d.LivePath())
	calls := len(f.h.CallList())
	dep, err := f.p.Deploy(context.Background(), tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	if dep.Status != store.DeploymentApplied || !dep.RecordOnly || dep.Backup != "" || dep.Finished.IsZero() {
		t.Fatalf("deployment %+v", dep)
	}
	if len(f.h.CallList()) != calls {
		t.Fatalf("helper called: %v", f.h.CallList())
	}
	after, _ := os.Stat(f.d.LivePath())
	if f.live(t) != f.old || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the live file was written")
	}
	if want := []string{"dhcpd.conf -rw-r-----"}; !slices.Equal(f.listing(t), want) {
		t.Fatalf("folder %v", f.listing(t))
	}
	if d := head(t, f.st); d.BaseID != dep.RevisionID || d.HeadID != dep.RevisionID {
		t.Fatalf("draft %+v", d)
	}
	if rows := f.rows(t); len(rows) != 1 || !rows[0].RecordOnly {
		t.Fatalf("rows %+v", rows)
	}
}

func TestDeployRecordOnlyDriftFirst(t *testing.T) {
	f := setupDeploy(t)
	tag := f.profileOnly(t)
	hand := regexp.MustCompile(`default-lease-time \d+;`).ReplaceAllString(f.old, "default-lease-time 1234;")
	if hand == f.old {
		t.Fatal("no default-lease-time in the rendering")
	}
	if err := os.WriteFile(f.d.LivePath(), []byte(hand), 0o640); err != nil {
		t.Fatal(err)
	}
	_, err := f.p.Deploy(context.Background(), tag, f.d)
	var mm *LiveMismatch
	if !errors.As(err, &mm) || mm.Code != CodeDrift {
		t.Fatalf("err %v", err)
	}
	if len(f.rows(t)) != 0 || len(f.h.CallList()) != 0 {
		t.Fatal("drift made a row or a call")
	}
}

// v1 makes the whole history version 1 and reads it through a fresh
// pipeline (the old one caches decoded revisions).
func (f *deployFixture) v1(t *testing.T) {
	t.Helper()
	v1ify(t, f.dir)
	f.p = &Pipeline{Store: f.st}
}

// TestDeployOnV1Base: a normal deployment whose base is a version-1
// revision is applied.
func TestDeployOnV1Base(t *testing.T) {
	f := setupDeploy(t)
	f.v1(t)
	dep, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil || dep.Status != store.DeploymentApplied {
		t.Fatalf("deploy: %+v %v", dep, err)
	}
}

// TestRestoreV1Revision: restoring the version-1 import revision installs
// it and records a version-2 rollback revision with the same rendering.
func TestRestoreV1Revision(t *testing.T) {
	ctx := context.Background()
	f := setupDeploy(t)
	f.v1(t)
	importID := head(t, f.st).BaseID
	dep, err := f.p.Deploy(ctx, f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	if f.live(t) == f.old {
		t.Fatal("deployment did not change the live file")
	}
	d := head(t, f.st)
	if d.BaseID != dep.RevisionID {
		t.Fatalf("draft %+v", d)
	}
	imp, err := f.st.Revision(ctx, importID)
	if err != nil || imp.ModelVersion != 1 {
		t.Fatalf("import revision: %+v %v", imp, err)
	}
	row, err := f.p.Restore(ctx, ETag(d.HeadID), importID, f.d)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("restore: %+v %v", row, err)
	}
	if f.live(t) != f.old {
		t.Fatal("the import rendering is not live")
	}
	nd := head(t, f.st)
	if nd.BaseID != nd.HeadID || nd.BaseID == d.BaseID {
		t.Fatalf("draft did not move: %+v", nd)
	}
	rb, err := f.st.Revision(ctx, nd.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Cause != store.CauseRollback || rb.ModelVersion != model.ModelVersion || rb.RenderedSHA256 != imp.RenderedSHA256 ||
		!strings.Contains(string(rb.Model), `"model_version":3`) {
		t.Fatalf("rollback revision %+v", rb)
	}
}

// TestApplyOnV1Base: a write on top of a version-1 head commits a version-2
// revision; a write that changes nothing is still R16.
func TestApplyOnV1Base(t *testing.T) {
	ctx := context.Background()
	f := setupDeploy(t)
	if _, err := f.p.Deploy(ctx, f.tag, f.d); err != nil {
		t.Fatal(err)
	}
	f.v1(t)
	d := head(t, f.st)
	same, err := f.p.Apply(ctx, ETag(d.HeadID), desc(), setLease(7200))
	if err != nil || !same.NoChange {
		t.Fatalf("no-change apply: %+v %v", same, err)
	}
	r, err := f.p.Apply(ctx, ETag(d.HeadID), desc(), setLease(3600))
	if err != nil || r.NoChange {
		t.Fatalf("apply: %+v %v", r, err)
	}
	rev, err := f.st.Revision(ctx, head(t, f.st).HeadID)
	if err != nil || rev.ModelVersion != model.ModelVersion {
		t.Fatalf("new revision: %+v %v", rev, err)
	}
}

func TestOnDeployEndHook(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	called := make(chan bool, 4)
	p.OnDeployEnd(func(reason string) {
		if reason != "deployment" {
			t.Errorf("reason %q", reason)
		}
		called <- p.Deploying()
	})
	if _, err := p.Deploy(context.Background(), ETag(d.HeadID), nil); !errors.Is(err, ErrEmptyDraft) {
		t.Fatal(err)
	}
	select {
	case still := <-called:
		if still {
			t.Fatal("hook ran while Deploying()")
		}
	case <-time.After(time.Second):
		t.Fatal("hook not called")
	}
	select {
	case <-called:
		t.Fatal("hook called twice")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestOnDeployStartCalled(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	var n atomic.Int32
	p.OnDeployStart(func(string) {
		if !p.Deploying() {
			t.Error("start hook ran while not Deploying()")
		}
		n.Add(1)
	})
	if _, err := p.Deploy(context.Background(), ETag(d.HeadID), nil); !errors.Is(err, ErrEmptyDraft) {
		t.Fatal(err)
	}
	if n.Load() != 1 {
		t.Fatalf("start hook calls %d, want 1", n.Load())
	}
	p.SetDeployingForTest(true)
	if _, err := p.Deploy(context.Background(), ETag(d.HeadID), nil); !errors.Is(err, ErrDeploymentRunning) {
		t.Fatal(err)
	}
	p.SetDeployingForTest(false)
	if n.Load() != 1 {
		t.Fatalf("start hook called for a refused deploy: %d", n.Load())
	}
}

func TestOnDeployStartCalledByRestore(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	var n atomic.Int32
	p.OnDeployStart(func(string) { n.Add(1) })
	_, _ = p.Restore(context.Background(), ETag(d.HeadID), "no-such-revision", nil)
	if n.Load() != 1 {
		t.Fatalf("start hook calls %d, want 1", n.Load())
	}
	p.SetDeployingForTest(true)
	if _, err := p.Restore(context.Background(), ETag(d.HeadID), "no-such-revision", nil); !errors.Is(err, ErrDeploymentRunning) {
		t.Fatal(err)
	}
	p.SetDeployingForTest(false)
	if n.Load() != 1 {
		t.Fatalf("start hook called for a refused restore: %d", n.Load())
	}
}

// stepLog collects the deployer's OnStep calls as "step:state".
func (f *deployFixture) stepLog() *[]string {
	var mu sync.Mutex
	var got []string
	f.d.OnStep = func(step, state string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, step+":"+state)
	}
	return &got
}

func TestBeginDeployReturnsBeforeInstallEnds(t *testing.T) {
	f := setupDeploy(t)
	started, release := make(chan struct{}, 4), make(chan struct{})
	f.h.RestartStarted, f.h.RestartRelease = started, release
	run, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	if run.Row.Status != store.DeploymentRunning || run.Row.ID == "" || !f.p.Deploying() {
		t.Fatalf("row %+v deploying %v", run.Row, f.p.Deploying())
	}
	<-started
	if _, err := f.p.BeginDeploy(context.Background(), f.tag, f.d); !errors.Is(err, ErrDeploymentRunning) {
		t.Fatalf("second begin: %v", err)
	}
	close(release)
	dep, err := run.Wait()
	if err != nil || dep.Status != store.DeploymentApplied || dep.ID != run.Row.ID {
		t.Fatalf("%+v %v", dep, err)
	}
	if f.p.Deploying() {
		t.Fatal("still deploying")
	}
}

func TestBeginDeployRefusalIsSync(t *testing.T) {
	f := setupDeploy(t)
	run, err := f.p.BeginDeploy(context.Background(), `"wrong"`, f.d)
	if !errors.Is(err, ErrPrecondition) || run != nil || f.p.Deploying() {
		t.Fatalf("run %v err %v deploying %v", run, err, f.p.Deploying())
	}
}

func TestBeginDeployRecordStep(t *testing.T) {
	f := setupDeploy(t)
	got := f.stepLog()
	run, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run.Wait(); err != nil {
		t.Fatal(err)
	}
	if s := *got; len(s) < 2 || strings.Join(s[len(s)-2:], " ") != "record:start record:ok" {
		t.Fatalf("steps %v", s)
	}

	g := setupDeploy(t)
	got = g.stepLog()
	tag := g.profileOnly(t)
	run, err = g.p.BeginDeploy(context.Background(), tag, g.d)
	if err != nil {
		t.Fatal(err)
	}
	if dep, err := run.Wait(); err != nil || !dep.RecordOnly {
		t.Fatalf("%+v %v", dep, err)
	}
	if s := strings.Join(*got, " "); s != "record:start record:ok" {
		t.Fatalf("record-only steps %q", s)
	}
}

func TestBeginDeployPanicReraisedByWait(t *testing.T) {
	f := setupDeploy(t)
	f.h.TestErr = panicErr{}
	run, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		_, _ = run.Wait()
	}()
	rows := f.rows(t)
	if len(rows) != 1 || rows[0].Status != store.DeploymentFailed || !strings.Contains(strings.Join(rows[0].Problems, "\n"), "panic") {
		t.Fatalf("rows %+v", rows)
	}
	if _, err := f.p.Apply(context.Background(), f.tag, desc(), setLease(900)); err != nil {
		t.Fatalf("Apply after panic: %v", err)
	}
}

func TestBeginRestartSteps(t *testing.T) {
	f := setupDeploy(t)
	got := f.stepLog()
	run, err := f.p.BeginRestart(context.Background(), f.d)
	if err != nil {
		t.Fatal(err)
	}
	res, err := run.WaitRestart()
	if err != nil || !res.Ready {
		t.Fatalf("%+v %v", res, err)
	}
	if s := strings.Join(*got, " "); s != "restart:start restart:ok wait-ready:start wait-ready:ok" {
		t.Fatalf("steps %q", s)
	}
}

// A panic in a start hook never leaves the deploying flag set.
func TestBeginClearsDeployingOnPanic(t *testing.T) {
	f := setupDeploy(t)
	f.p.OnDeployStart(func(string) { panic("boom") })
	cases := map[string]func() error{
		"deploy":  func() error { _, err := f.p.BeginDeploy(context.Background(), f.tag, f.d); return err },
		"restore": func() error { _, err := f.p.BeginRestore(context.Background(), f.tag, "x", f.d); return err },
		"restart": func() error { _, err := f.p.BeginRestart(context.Background(), f.d); return err },
	}
	for name, begin := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			_ = begin()
		}()
		if f.p.Restarting() {
			t.Errorf("%s: restarting still set after a panic", name)
		}
		if f.p.Deploying() {
			t.Errorf("%s: deploying still set after a panic", name)
			f.p.SetDeployingForTest(false)
		}
	}
}

func TestRestartHelperFails(t *testing.T) {
	f := setupDeploy(t)
	got := f.stepLog()
	boom := errors.New("docker down")
	f.h.RestartErrs = []error{boom}
	res, err := f.p.Restart(context.Background(), f.d)
	if !errors.Is(err, boom) || !res.RestartedAt.IsZero() || res.Ready || res.Problems != nil {
		t.Fatalf("%+v %v", res, err)
	}
	if f.p.Deploying() || f.p.Restarting() {
		t.Errorf("deploying %v restarting %v", f.p.Deploying(), f.p.Restarting())
	}
	if s := strings.Join(*got, " "); s != "restart:start restart:failed" {
		t.Errorf("steps %q", s)
	}
}

// restartNotReady restarts with a failing WaitReady.
func restartNotReady(t *testing.T, f *deployFixture) RestartResult {
	t.Helper()
	f.h.WaitErrs = []error{errors.New("no start marker")}
	res, err := f.p.Restart(context.Background(), f.d)
	if err != nil || res.Ready {
		t.Fatalf("%+v %v", res, err)
	}
	if len(res.Problems) < 2 || !strings.HasPrefix(res.Problems[0], "dhcpd did not report ready after the restart: ") {
		t.Fatalf("problems %q", res.Problems)
	}
	return res
}

func TestRestartNotReadyTestRefuses(t *testing.T) {
	f := setupDeploy(t)
	f.h.TestResp = helperproto.Response{RC: 1, Output: ns10Secret + "\n" + strings.Repeat("bad line\n", 29)}
	res := restartNotReady(t, f)
	if len(res.Problems) != 20 {
		t.Errorf("%d problems", len(res.Problems))
	}
	if strings.Contains(strings.Join(res.Problems, "\n"), ns10Secret) {
		t.Error("secret in the problems")
	}
}

func TestRestartNotReadyTestAccepts(t *testing.T) {
	res := restartNotReady(t, setupDeploy(t))
	if res.Problems[1] != "dhcpd -t accepts the live file; see dhcpd's log or the events page" {
		t.Errorf("problems %q", res.Problems)
	}
}

func TestRestartNotReadyTestErrors(t *testing.T) {
	f := setupDeploy(t)
	f.h.TestErr = errors.New("helper gone")
	if res := restartNotReady(t, f); res.Problems[1] != "helper gone" {
		t.Errorf("problems %q", res.Problems)
	}
}

func TestRestartHookKinds(t *testing.T) {
	f := setupDeploy(t)
	starts, ends := make(chan string, 4), make(chan string, 4)
	f.p.OnDeployStart(func(k string) { starts <- k })
	f.p.OnDeployEnd(func(r string) { ends <- r })
	next := func(c chan string) string {
		select {
		case v := <-c:
			return v
		case <-time.After(2 * time.Second):
			t.Fatal("hook not called")
			return ""
		}
	}
	if _, err := f.p.Restart(context.Background(), f.d); err != nil {
		t.Fatal(err)
	}
	if s, e := next(starts), next(ends); s != KindRestart || e != "restart" {
		t.Errorf("restart: start %q end %q", s, e)
	}
	if _, err := f.p.Deploy(context.Background(), `"wrong"`, f.d); !errors.Is(err, ErrPrecondition) {
		t.Fatal(err)
	}
	if s, e := next(starts), next(ends); s != KindDeployment || e != "deployment" {
		t.Errorf("deploy: start %q end %q", s, e)
	}
}

// TestAppliedWithBase: the base and the row's applied status are saved
// together, so a crash never leaves the new base with a running row.
func TestAppliedWithBase(t *testing.T) {
	// watch reads the newest row each time a commit moved the base.
	watch := func(t *testing.T, f *deployFixture) *[]store.Deployment {
		t.Helper()
		var seen []store.Deployment
		base := head(t, f.st).BaseID
		f.st.OnDraftChange(func() {
			if d := head(t, f.st); d.BaseID != base {
				base = d.BaseID
				seen = append(seen, f.rows(t)[0])
			}
		})
		return &seen
	}
	check := func(t *testing.T, seen []store.Deployment, dep store.Deployment) {
		t.Helper()
		if len(seen) != 1 || seen[0].ID != dep.ID || seen[0].Status != store.DeploymentApplied || seen[0].Finished.IsZero() {
			t.Fatalf("rows when the base moved %+v, want %s applied and finished", seen, dep.ID)
		}
		if dep.Status != store.DeploymentApplied || !dep.Finished.Equal(seen[0].Finished) {
			t.Errorf("returned %+v, stored %+v: the row was written again", dep, seen[0])
		}
	}
	t.Run("deployment", func(t *testing.T) {
		f := setupDeploy(t)
		seen := watch(t, f)
		dep, err := f.p.Deploy(t.Context(), f.tag, f.d)
		if err != nil {
			t.Fatal(err)
		}
		check(t, *seen, dep)
	})
	t.Run("restore", func(t *testing.T) {
		f := setupDeploy(t)
		imported := head(t, f.st).BaseID
		first, err := f.p.Deploy(t.Context(), f.tag, f.d)
		if err != nil {
			t.Fatal(err)
		}
		seen := watch(t, f)
		dep, err := f.p.Restore(t.Context(), ETag(first.RevisionID), imported, f.d)
		if err != nil {
			t.Fatal(err)
		}
		check(t, *seen, dep)
	})
	t.Run("record only", func(t *testing.T) {
		f := setupDeploy(t)
		tag := f.profileOnly(t)
		seen := watch(t, f)
		dep, err := f.p.Deploy(t.Context(), tag, f.d)
		if err != nil {
			t.Fatal(err)
		}
		if !dep.RecordOnly {
			t.Fatalf("deployment %+v", dep)
		}
		check(t, *seen, dep)
	})
}

// refuseApplied makes the store refuse to set a row to applied, until the
// returned func is called.
func (f *deployFixture) refuseApplied(t *testing.T) func() {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(stmt string) {
		t.Helper()
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER refuse_applied BEFORE UPDATE ON deployments WHEN NEW.status = 'applied' BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	return func() { exec(`DROP TRIGGER refuse_applied`) }
}

// TestDeployStatusRefused: when the applied status cannot be saved, the
// base does not move either.
func TestDeployStatusRefused(t *testing.T) {
	t.Run("deployment", func(t *testing.T) {
		f := setupDeploy(t)
		want, _ := f.renderedHead(t)
		base := head(t, f.st).BaseID
		drop := f.refuseApplied(t)
		_, err := f.p.Deploy(t.Context(), f.tag, f.d)
		if !errors.Is(err, ErrNotAdopted) || !errors.Is(err, ErrRowNotRecorded) {
			t.Fatalf("err %v", err)
		}
		if d := head(t, f.st); d.BaseID != base || len(d.Changes) != 1 || ETag(d.HeadID) != f.tag {
			t.Fatalf("draft %+v, want the old base and the changes", d)
		}
		if f.live(t) != want {
			t.Fatal("the new file is not live")
		}
		drop()
		read := func() ([]byte, error) { return live.Read(f.d.LivePath(), 0) }
		_, err = f.p.Adopt(t.Context(), f.tag, read)
		u, ok := errors.AsType[*UnresolvedError](err)
		if !ok {
			t.Fatalf("adopt: %v", err)
		}
		run, err := f.p.BeginAnswer(t.Context(), u.ID, AnswerFinish, f.d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := run.Wait(); err != nil {
			t.Fatal(err)
		}
		if d := head(t, f.st); d.BaseID != d.HeadID || len(d.Changes) != 0 {
			t.Fatalf("draft %+v not emptied by adopt", d)
		}
	})
	t.Run("restore", func(t *testing.T) {
		f := setupDeploy(t)
		imported := head(t, f.st).BaseID
		first, err := f.p.Deploy(t.Context(), f.tag, f.d)
		if err != nil {
			t.Fatal(err)
		}
		f.refuseApplied(t)
		_, err = f.p.Restore(t.Context(), ETag(first.RevisionID), imported, f.d)
		if !errors.Is(err, ErrRollbackNotRecorded) || !errors.Is(err, ErrRowNotRecorded) {
			t.Fatalf("err %v", err)
		}
		if d := head(t, f.st); d.BaseID != first.RevisionID || d.HeadID != first.RevisionID {
			t.Fatalf("draft %+v, want the old base", d)
		}
		if f.live(t) != f.old {
			t.Fatal("the restored file is not live")
		}
	})
}
