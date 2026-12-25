package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

const retDay = 24 * time.Hour

// oldRow records a deployment that started age ago, with both of its backups.
func (d *depFixture) oldRow(t *testing.T, age time.Duration, status store.DeploymentStatus) store.Deployment {
	t.Helper()
	ctx := context.Background()
	start := time.Now().UTC().Add(-age)
	row, err := d.srv.store.DeploymentCreate(ctx, store.Deployment{RevisionID: d.draftNow(t).BaseID, Status: status,
		RenderedSHA256: "aa", Started: start, Finished: start})
	if err != nil {
		t.Fatal(err)
	}
	row.Backup = "dhcpd.conf.mooring-" + start.Format("20060102T150405Z") + "-" + row.ID[len(row.ID)-8:]
	if err := d.srv.store.DeploymentUpdate(ctx, row); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(d.srv.cfg.DataDir, "backups"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range d.backupPaths(row) {
		if err := os.WriteFile(p, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return row
}

// backupPaths are the backup in the config folder and in the data folder.
func (d *depFixture) backupPaths(row store.Deployment) []string {
	return []string{filepath.Join(d.dir, row.Backup), filepath.Join(d.srv.cfg.DataDir, "backups", row.Backup)}
}

func (d *depFixture) hasRow(id string) bool {
	_, err := d.srv.store.DeploymentGet(context.Background(), id)
	return !errors.Is(err, store.ErrNotFound)
}

func (d *depFixture) backupsLeft(row store.Deployment) int {
	n := 0
	for _, p := range d.backupPaths(row) {
		if _, err := os.Lstat(p); err == nil {
			n++
		}
	}
	return n
}

func (d *depFixture) clean(t *testing.T) cleanResult {
	t.Helper()
	res, ok, err := d.srv.cleanDeployments(context.Background(), false)
	if err != nil || !ok {
		t.Fatalf("clean: ok %v, %v", ok, err)
	}
	return res
}

func (d *depFixture) notes(t *testing.T) []store.Notification {
	t.Helper()
	list, _, _, err := d.srv.store.Notifications(context.Background(), store.NotificationQuery{Type: "deployment-retention-failed", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// block makes the data folder's backup of row impossible to remove.
func (d *depFixture) block(t *testing.T, row store.Deployment) {
	t.Helper()
	p := d.backupPaths(row)[1]
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
}

func retWait(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !f(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func TestDeploymentRetentionSettings(t *testing.T) {
	f := moptFx(t)
	v := f.srv.Mooring()
	if v.DeploymentDays != 30 || v.DeploymentKeep != 10 || v.DeploymentMaxMonths != 6 {
		t.Errorf("defaults %d %d %d", v.DeploymentDays, v.DeploymentKeep, v.DeploymentMaxMonths)
	}
	get := body(t, f.do("GET", "/v1/settings/mooring", f.authHdr(), ""), 200)
	set, origin := get["settings"].(map[string]any), get["origin"].(map[string]any)
	for k, want := range map[string]float64{"deployment_days": 30, "deployment_keep": 10, "deployment_max_months": 6} {
		if set[k] != want || origin[k] != "default" {
			t.Errorf("%s: %v (%v), want %v (default)", k, set[k], origin[k], want)
		}
	}
	for _, tc := range []struct{ body, msg string }{
		{`{"deployment_days":-1}`, "deployment_days must be between 0 (no normal rule) and 3650"},
		{`{"deployment_days":3651}`, "deployment_days must be between 0 (no normal rule) and 3650"},
		{`{"deployment_keep":-1}`, "deployment_keep must be between 0 and 1000"},
		{`{"deployment_keep":1001}`, "deployment_keep must be between 0 and 1000"},
		{`{"deployment_max_months":-1}`, "deployment_max_months must be between 0 (no hard limit) and 120"},
		{`{"deployment_max_months":121}`, "deployment_max_months must be between 0 (no hard limit) and 120"},
	} {
		if c, b, _ := f.patchMooring(`"0"`, tc.body); c != 422 || !strings.Contains(b, tc.msg) {
			t.Errorf("%s: %d %s", tc.body, c, b)
		}
	}
	for _, ok := range []string{`{"deployment_days":0,"deployment_keep":0,"deployment_max_months":0}`,
		`{"deployment_days":3650,"deployment_keep":1000,"deployment_max_months":120}`} {
		if c, b, _ := f.patchMooring(`"0"`, ok, "?dry_run=true"); c != 200 || !strings.Contains(b, `"deployment_keep"`) {
			t.Errorf("dry run %s: %d %s", ok, c, b)
		}
	}
	if got := f.srv.Mooring(); got.DeploymentDays != 30 || got.Version != 0 {
		t.Errorf("dry run stored: %+v", got)
	}
	if c, b, _ := f.patchMooring(`"0"`, `{"deployment_days":7,"deployment_keep":2,"deployment_max_months":3}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	stored, err := f.srv.store.MooringSettingsGet(t.Context())
	if err != nil || stored.DeploymentDays != 7 || stored.DeploymentKeep != 2 || stored.DeploymentMaxMonths != 3 {
		t.Errorf("stored %+v, %v", stored, err)
	}
	if c, b, _ := f.patchMooring(`"1"`, `{"deployment_days":8,"deployment_keep":3,"deployment_max_months":4}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	stored, err = f.srv.store.MooringSettingsGet(t.Context())
	if err != nil || stored.DeploymentDays != 8 || stored.DeploymentKeep != 3 || stored.DeploymentMaxMonths != 4 {
		t.Errorf("updated %+v, %v", stored, err)
	}
}

func TestCleanDeploymentsRemovesExpiredOnly(t *testing.T) {
	d := newPreservedFixture(t)
	if w := d.deploy(d.tag); w.Code != 201 {
		t.Fatalf("deploy: %d %s", w.Code, w.Body.String())
	}
	if w := d.keep("kept"); w.Code != 201 {
		t.Fatalf("preserve: %d %s", w.Code, w.Body.String())
	}
	old, ancient := d.oldRow(t, 40*retDay, store.DeploymentFailed), d.oldRow(t, 250*retDay, store.DeploymentApplied)
	young := d.oldRow(t, 10*retDay, store.DeploymentFailed)
	neighbour := filepath.Join(d.dir, old.Backup+".keep")
	if err := os.WriteFile(neighbour, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	live := d.liveNow(t)
	before, err := os.Stat(d.path)
	if err != nil {
		t.Fatal(err)
	}
	revs := len(d.revisions(t))
	hist, err := d.srv.store.HistoryCount(t.Context(), store.HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	res := d.clean(t)
	if res.Removed != 2 || len(res.Failed) != 0 {
		t.Errorf("result %+v", res)
	}
	for _, r := range []store.Deployment{old, ancient} {
		if d.hasRow(r.ID) || d.backupsLeft(r) != 0 {
			t.Errorf("%s: row %v, %d backups left", r.ID, d.hasRow(r.ID), d.backupsLeft(r))
		}
	}
	if !d.hasRow(young.ID) || d.backupsLeft(young) != 2 {
		t.Error("the young one went")
	}
	after, err := os.Stat(d.path)
	if err != nil || d.liveNow(t) != live || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("live file changed: %v", err)
	}
	if _, err := os.Stat(neighbour); err != nil {
		t.Errorf("neighbour: %v", err)
	}
	if n, err := d.srv.store.HistoryCount(t.Context(), store.HistoryQuery{}); err != nil || n != hist {
		t.Errorf("history %d, want %d, %v", n, hist, err)
	}
	if n := len(d.revisions(t)); n != revs {
		t.Errorf("revisions %d, want %d", n, revs)
	}
	if _, n, err := d.srv.store.PreservedPage(t.Context(), 0, 0); err != nil || n != 1 {
		t.Errorf("preserved %d, %v", n, err)
	}
	if n := d.logged("INFO", "deployment removed by retention"); n != 2 {
		t.Errorf("%d removal lines", n)
	}
	if first := strings.Index(d.logs.String(), `"deployment":"`+ancient.ID); first < 0 || first > strings.Index(d.logs.String(), `"deployment":"`+old.ID+`","started"`) {
		t.Errorf("not oldest first: %s", d.logs.String())
	}
}

type noRowDelete struct{ store.Store }

func (noRowDelete) DeploymentDelete(context.Context, string) error { return errors.New("locked") }

func TestCleanDeploymentsFailures(t *testing.T) {
	d := newDepFixture(t)
	stuck, foreign := d.oldRow(t, 50*retDay, store.DeploymentFailed), d.oldRow(t, 45*retDay, store.DeploymentFailed)
	other := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.block(t, stuck)
	foreign.Backup = "somebody-elses"
	if err := d.srv.store.DeploymentUpdate(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	res := d.clean(t)
	want := []cleanFailure{{stuck.ID, "the backup in the data folder could not be removed"},
		{foreign.ID, "its backup's name is not one of Mooring's"}}
	if res.Removed != 1 || !slices.Equal(res.Failed, want) {
		t.Errorf("result %+v", res)
	}
	if !d.hasRow(stuck.ID) || !d.hasRow(foreign.ID) || d.hasRow(other.ID) {
		t.Errorf("rows: %v %v %v", d.hasRow(stuck.ID), d.hasRow(foreign.ID), d.hasRow(other.ID))
	}
	if n := d.logged("ERROR", "deployment not removed by retention"); n != 2 {
		t.Errorf("%d error lines", n)
	}
	d.clean(t)
	ns := d.notes(t)
	if len(ns) != 1 || ns[0].Severity != "warning" || ns[0].Title != "2 old deployments could not be removed" {
		t.Fatalf("notifications %+v", ns)
	}
	var detail struct{ IDs []string }
	ids := []string{stuck.ID, foreign.ID}
	slices.Sort(ids)
	if err := json.Unmarshal(ns[0].Detail, &detail); err != nil || !slices.Equal(detail.IDs, ids) {
		t.Errorf("detail %s, %v", ns[0].Detail, err)
	}
	// the next day says it again
	d.srv.nowFn = func() time.Time { return time.Now().Add(25 * time.Hour) }
	d.clean(t)
	if n := len(d.notes(t)); n != 2 {
		t.Errorf("%d notifications after a day", n)
	}
}

func TestCleanDeploymentsRecordNotDeleted(t *testing.T) {
	d := newDepFixture(t)
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.srv.store = noRowDelete{d.srv.store}
	res := d.clean(t)
	if res.Removed != 0 || !slices.Equal(res.Failed, []cleanFailure{{row.ID, "the record could not be deleted"}}) {
		t.Errorf("result %+v", res)
	}
	if ns := d.notes(t); len(ns) != 1 || ns[0].Title != "1 old deployment could not be removed" {
		t.Errorf("notifications %+v", ns)
	}
}

func TestCleanDeploymentsClockBehind(t *testing.T) {
	d := newDepFixture(t)
	old, ahead := d.oldRow(t, 40*retDay, store.DeploymentFailed), d.oldRow(t, -time.Hour, store.DeploymentFailed)
	if res := d.clean(t); res.Removed != 0 || !d.hasRow(old.ID) || !d.hasRow(ahead.ID) {
		t.Errorf("removed %+v", res)
	}
	if n := d.logged("WARN", "deployments not cleaned: the clock is behind a recorded deployment"); n != 1 {
		t.Errorf("%d warnings: %s", n, d.logs.String())
	}
}

func TestCleanDeploymentsHelperDownAndNoLiveFile(t *testing.T) {
	d := newDepFixture(t)
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	live := d.srv.cfg.LiveFile
	d.srv.cfg.LiveFile = ""
	if res := d.clean(t); res.Removed != 0 || len(res.Failed) != 0 || !d.hasRow(row.ID) {
		t.Errorf("no live file: %+v", res)
	}
	d.srv.cfg.LiveFile, d.srv.helper = live, nil
	if res := d.clean(t); res.Removed != 1 || d.hasRow(row.ID) {
		t.Errorf("helper down: %+v", res)
	}
}

// listCount counts the server's reads of the deployment list: one per pass.
type listCount struct {
	store.Store
	n *atomic.Int32
}

func (l listCount) DeploymentList(ctx context.Context) ([]store.Deployment, error) {
	l.n.Add(1)
	return l.Store.DeploymentList(ctx)
}

// runAudit runs RunAudit until the test ends.
func (d *depFixture) runAudit(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.srv.RunAudit(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// started runs the loop and waits for the pass at start to have done its work.
func (d *depFixture) started(t *testing.T) {
	t.Helper()
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.runAudit(t)
	retWait(t, "the pass at start", func() bool { return !d.hasRow(row.ID) && !d.srv.pipeline.Deploying() })
}

func (d *depFixture) goes(t *testing.T, what string, trigger func()) {
	t.Helper()
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	trigger()
	retWait(t, what, func() bool { return !d.hasRow(row.ID) && !d.srv.pipeline.Deploying() })
}

func TestRetentionTriggers(t *testing.T) {
	d := newDepFixture(t)
	d.started(t)
	d.goes(t, "the pass after a deployment", func() {
		if w := d.deploy(d.tag); w.Code != 201 {
			t.Fatalf("deploy: %d %s", w.Code, w.Body.String())
		}
	})
	d.goes(t, "the pass after a restore", func() {
		revs := d.revisions(t)
		first := revs[slices.IndexFunc(revs, func(r store.Revision) bool { return r.Cause == store.CauseImport })]
		w := d.do("GET", "/v1/draft", d.authHdr(), "")
		if w := d.restore(first.ID, w.Header().Get("ETag")); w.Code != 201 {
			t.Fatalf("restore: %d %s", w.Code, w.Body.String())
		}
	})
}

// Saving the rules only stores them: what they expire goes at the next
// automatic clean-up, or with Clean up now.
func TestRetentionSettingsDoNotClean(t *testing.T) {
	f := moptFx(t)
	d := f.depFixture
	d.started(t)
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	for i, patch := range []string{`{"deployment_days":31}`, `{"deployment_keep":11}`, `{"deployment_max_months":7}`} {
		if c, b, _ := f.patchMooring(`"`+string(rune('0'+i))+`"`, patch); c != 200 {
			t.Fatalf("%s: %d %s", patch, c, b)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if !d.hasRow(row.ID) {
		t.Fatal("saving the rules ran the clean-up")
	}
	d.srv.retentionSignal()
	retWait(t, "the next pass", func() bool { return !d.hasRow(row.ID) && !d.srv.pipeline.Deploying() })
}

func TestRetentionTick(t *testing.T) {
	old := auditHour
	auditHour = 20 * time.Millisecond
	t.Cleanup(func() { auditHour = old })
	d := newDepFixture(t)
	d.started(t)
	d.goes(t, "the pass at the tick", func() {})
}

func TestRetentionNoLoop(t *testing.T) {
	d := newDepFixture(t)
	n := new(atomic.Int32)
	d.srv.store = listCount{d.srv.store, n}
	d.started(t)
	time.Sleep(200 * time.Millisecond)
	if got := n.Load(); got != 2 {
		t.Errorf("%d reads of the list, want 2 (one pass): a pass must not start the next", got)
	}
}

// A hold refuses edits and deployments, and a pass follows every deployment:
// one with nothing to remove must not hold.
func TestRetentionNothingDueTakesNoHold(t *testing.T) {
	d := newDepFixture(t)
	d.oldRow(t, 10*retDay, store.DeploymentFailed)
	n, holds := new(atomic.Int32), new(atomic.Int32)
	d.srv.store = listCount{d.srv.store, n}
	d.srv.pipeline.OnDeployEnd(func(reason string) {
		if reason == draft.KindExclusive {
			holds.Add(1)
		}
	})
	d.runAudit(t)
	retWait(t, "the pass at start", func() bool { return n.Load() >= 1 })
	d.srv.retentionSignal()
	retWait(t, "the signalled pass", func() bool { return n.Load() >= 2 })
	time.Sleep(100 * time.Millisecond)
	if got := holds.Load(); got != 0 {
		t.Errorf("%d holds with nothing to remove", got)
	}
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.srv.retentionSignal()
	retWait(t, "the pass with one due", func() bool { return !d.hasRow(row.ID) && holds.Load() == 1 })
}

func TestRetentionSkippedByDeployment(t *testing.T) {
	d := newDepFixture(t)
	d.started(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.Started, d.h.Release = started, release
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.deploy(d.tag) }()
	<-started
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.srv.retentionSignal()
	time.Sleep(100 * time.Millisecond)
	if !d.hasRow(row.ID) {
		t.Error("cleaned during a deployment")
	}
	close(release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("deploy: %d %s", w.Code, w.Body.String())
	}
	retWait(t, "the pass at the deployment's end", func() bool { return !d.hasRow(row.ID) && !d.srv.pipeline.Deploying() })
}

func TestRetentionSkippedByExclusive(t *testing.T) {
	d := newDepFixture(t)
	d.srv.RegisterPreserved()
	d.started(t)
	held := heldSnapshot{d.srv.store, make(chan struct{}, 1), make(chan struct{}), new(atomic.Bool)}
	d.srv.store = held
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.keep("first") }()
	<-held.started
	row := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.srv.retentionSignal()
	time.Sleep(100 * time.Millisecond)
	if !d.hasRow(row.ID) {
		t.Error("cleaned while a copy was being made")
	}
	close(held.release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("preserve: %d %s", w.Code, w.Body.String())
	}
	retWait(t, "the pass after the copy", func() bool { return !d.hasRow(row.ID) && !d.srv.pipeline.Deploying() })
}

func (d *depFixture) preview(q string) *httptest.ResponseRecorder {
	return d.do("GET", "/v1/deployments/retention"+q, d.authHdr(), "")
}

func (d *depFixture) cleanup(q, b string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/deployments/cleanup"+q, d.authHdr(), b)
}

// retSet is the rows the route tests start from: two expired under the
// defaults (the first the oldest), one young.
func (d *depFixture) retSet(t *testing.T) (oldest, old, young store.Deployment) {
	t.Helper()
	return d.oldRow(t, 250*retDay, store.DeploymentApplied), d.oldRow(t, 40*retDay, store.DeploymentFailed),
		d.oldRow(t, 10*retDay, store.DeploymentFailed)
}

func TestRetentionPreview(t *testing.T) {
	f := moptFx(t)
	d := f.depFixture
	empty := body(t, d.preview(""), 200)
	if _, has := empty["oldest"]; has || empty["would_remove"] != float64(0) {
		t.Errorf("empty: %v", empty)
	}
	oldest, _, young := d.retSet(t)
	at := oldest.Started.Format(time.RFC3339Nano)
	for _, tc := range []struct {
		q                     string
		n, days, keep, months float64
		oldestIs              string
	}{
		{"", 2, 30, 10, 6, at},
		{"?days=5", 3, 5, 10, 6, at},
		{"?days=0&max_months=0", 0, 0, 10, 0, ""},
		{"?days=0", 1, 0, 10, 6, at},
		{"?keep=0&max_months=0", 1, 30, 0, 0, ""},
	} {
		got := body(t, d.preview(tc.q), 200)
		if got["would_remove"] != tc.n || got["days"] != tc.days || got["keep"] != tc.keep || got["max_months"] != tc.months {
			t.Errorf("%q: %v", tc.q, got)
		}
		if tc.oldestIs != "" {
			if o, _ := time.Parse(time.RFC3339Nano, got["oldest"].(string)); !o.Equal(oldest.Started) {
				t.Errorf("%q: oldest %v, want %v", tc.q, got["oldest"], at)
			}
		}
	}
	if !d.hasRow(oldest.ID) || d.backupsLeft(oldest) != 2 || !d.hasRow(young.ID) {
		t.Error("the preview removed something")
	}
	for name, qs := range map[string][]string{"days": {"?days=-1", "?days=3651", "?days=x", "?days="},
		"keep": {"?keep=-1", "?keep=1001"}, "max_months": {"?max_months=-1", "?max_months=121"}} {
		for _, q := range qs {
			w := d.preview(q)
			if w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_range" || !strings.Contains(w.Body.String(), `"path":"`+name+`"`) {
				t.Errorf("%q: %d %s", q, w.Code, w.Body.String())
			}
		}
	}
	want := body(t, d.preview(""), 200)["would_remove"]
	if got := body(t, d.cleanup("", ""), 200); got["removed"] != want {
		t.Errorf("clean-up removed %v, preview said %v", got["removed"], want)
	}
	// saved values, not the defaults
	if c, b, _ := f.patchMooring(`"0"`, `{"deployment_days":5}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	got := body(t, d.preview(""), 200)
	if got["days"] != float64(5) || got["would_remove"] != float64(1) {
		t.Errorf("saved: %v", got)
	}
	if done := body(t, d.cleanup("", ""), 200); done["removed"] != got["would_remove"] || d.hasRow(young.ID) {
		t.Errorf("clean-up %v", done)
	}
}

func TestCleanupRoute(t *testing.T) {
	d := newDepFixture(t)
	oldest, old, _ := d.retSet(t)
	for _, w := range []*httptest.ResponseRecorder{d.cleanup("?days=0", ""), d.cleanup("?x", ""), d.cleanup("", "{}")} {
		if w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_body" ||
			!strings.Contains(w.Body.String(), "the clean-up takes no parameters; it uses the saved rules") {
			t.Errorf("%d %s", w.Code, w.Body.String())
		}
	}
	if !d.hasRow(old.ID) {
		t.Fatal("a refused request removed")
	}
	d.block(t, oldest)
	audits := len(d.audit.entries)
	w := d.cleanup("", "")
	got := body(t, w, 200)
	failed, _ := got["failed"].([]any)
	if got["removed"] != float64(1) || len(failed) != 1 || failed[0].(map[string]any)["id"] != oldest.ID ||
		failed[0].(map[string]any)["reason"] != "the backup in the data folder could not be removed" {
		t.Errorf("answer %v", got)
	}
	if strings.Contains(w.Body.String(), d.dir) || strings.Contains(w.Body.String(), d.srv.cfg.DataDir) {
		t.Errorf("a path in the answer: %s", w.Body.String())
	}
	if len(d.audit.entries) != audits+1 || d.audit.entries[audits].Path != "/v1/deployments/cleanup" {
		t.Errorf("audit %+v", d.audit.entries[audits:])
	}
	if w := d.cleanup("", ""); !strings.Contains(w.Body.String(), `"removed":0`) {
		t.Errorf("second: %s", w.Body.String())
	}
}

// heldDelete holds the first DeploymentDelete.
type heldDelete struct {
	store.Store
	once             *sync.Once
	started, release chan struct{}
}

func (h heldDelete) DeploymentDelete(ctx context.Context, id string) error {
	h.once.Do(func() { h.started <- struct{}{}; <-h.release })
	return h.Store.DeploymentDelete(ctx, id)
}

func TestCleanupRouteOneAtATime(t *testing.T) {
	d := newDepFixture(t)
	d.retSet(t)
	h := heldDelete{d.srv.store, new(sync.Once), make(chan struct{}, 1), make(chan struct{})}
	d.srv.store = h
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.cleanup("", "") }()
	select {
	case <-h.started:
	case w := <-done:
		t.Fatalf("no delete: %d %s", w.Code, w.Body.String())
	}
	w := d.cleanup("", "")
	refused(t, w, 409, "deployment_running")
	if !strings.Contains(w.Body.String(), preservedBusy) {
		t.Errorf("message: %s", w.Body.String())
	}
	close(h.release)
	if w := <-done; w.Code != 200 {
		t.Fatalf("first: %d %s", w.Code, w.Body.String())
	}
}

// The clean-up Mooring runs by itself keeps the newest deployment_keep+1
// applied ones past the hard limit too; the one asked for does not (B-200).
func TestRetentionSparesNewest(t *testing.T) {
	f := moptFx(t)
	d := f.depFixture
	if c, b, _ := f.patchMooring(`"0"`, `{"deployment_keep":1}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	third := d.oldRow(t, 402*retDay, store.DeploymentApplied)
	second := d.oldRow(t, 401*retDay, store.DeploymentApplied)
	newest := d.oldRow(t, 400*retDay, store.DeploymentApplied)
	for q, want := range map[string]float64{"": 3, "?automatic=false": 3, "?automatic=true": 1, "?automatic=true&keep=0": 2, "?automatic=true&keep=2": 0} {
		if got := body(t, d.preview(q), 200)["would_remove"]; got != want {
			t.Errorf("preview %q: %v, want %v", q, got, want)
		}
	}
	for _, q := range []string{"?automatic=", "?automatic=x", "?automatic=1"} {
		w := d.preview(q)
		if w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_value" || !strings.Contains(w.Body.String(), `"path":"automatic"`) {
			t.Errorf("%q: %d %s", q, w.Code, w.Body.String())
		}
	}
	d.started(t)
	if d.hasRow(third.ID) || !d.hasRow(second.ID) || !d.hasRow(newest.ID) || d.backupsLeft(second) != 2 || d.backupsLeft(newest) != 2 {
		t.Errorf("after the pass: third %v, second %v, newest %v", d.hasRow(third.ID), d.hasRow(second.ID), d.hasRow(newest.ID))
	}
	if due, _, err := d.srv.retentionWork(t.Context()); due || err != nil {
		t.Errorf("the spared ones are due again: %v, %v", due, err)
	}
	if got := body(t, d.cleanup("", ""), 200)["removed"]; got != float64(2) {
		t.Errorf("Clean up now removed %v, want 2", got)
	}
}

func TestCleanupRouteMatchesScheduledPass(t *testing.T) {
	left := func(d *depFixture, pass func()) []bool {
		a, b, c := d.retSet(t)
		pass()
		return []bool{d.hasRow(a.ID), d.hasRow(b.ID), d.hasRow(c.ID)}
	}
	r := newDepFixture(t)
	byRoute := left(r, func() { body(t, r.cleanup("", ""), 200) })
	s := newDepFixture(t)
	byPass := left(s, func() { s.started(t) })
	// The first is the newest applied one: only the pass spares it (B-200).
	if !slices.Equal(byRoute, []bool{false, false, true}) || !slices.Equal(byPass, []bool{true, false, true}) {
		t.Errorf("route %v, pass %v", byRoute, byPass)
	}
}

func TestAfterCleanUp(t *testing.T) {
	d := newDepFixture(t)
	w := d.deploy(d.tag)
	id, _ := body(t, w, 201)["id"].(string)
	// half a year and more on, even the current one is past the hard limit
	d.srv.nowFn = func() time.Time { return time.Now().AddDate(0, 7, 0) }
	if res := d.clean(t); res.Removed != 1 {
		t.Fatalf("result %+v", res)
	}
	if w := d.do("GET", "/v1/deployments/"+id, d.authHdr(), ""); w.Code != 404 {
		t.Errorf("get: %d %s", w.Code, w.Body.String())
	}
	tag := d.do("GET", "/v1/draft", d.authHdr(), "").Header().Get("ETag")
	if w := d.restore(id, tag); w.Code != 404 {
		t.Errorf("restore: %d %s", w.Code, w.Body.String())
	}
	gaps, err := d.srv.store.HistoryGaps(t.Context(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.srv.HistoryCheckUnrecorded(t.Context()); err != nil {
		t.Fatal(err)
	}
	if now, err := d.srv.store.HistoryGaps(t.Context(), 1000); err != nil || len(now) != len(gaps) {
		t.Errorf("gaps %d, was %d, %v", len(now), len(gaps), err)
	}
	g := dhcpgate.New(dhcpgate.Inputs{
		Status: func(context.Context) (*helperproto.TargetStatus, error) {
			return &helperproto.TargetStatus{Running: true, Ready: true, StartedAt: "2026-01-01T00:00:00Z"}, nil
		},
		DriftKind:      func(context.Context) (store.DriftKind, bool, error) { return "", false, nil },
		LastDeployment: d.srv.store.DeploymentLatestApplied,
		Deploying:      d.srv.pipeline.Deploying,
		OnChange:       func(dhcpgate.State) {},
	})
	g.Connected(t.Context(), time.Now())
	g.Recheck(t.Context())
	if st := g.State(); !st.Open {
		t.Errorf("gate %+v", st)
	}
}

// notesOf are the notifications of one type.
func (d *depFixture) notesOf(t *testing.T, typ string) []store.Notification {
	t.Helper()
	list, _, _, err := d.srv.store.Notifications(context.Background(), store.NotificationQuery{Type: typ, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

const skipTitle = "Old deployments are not removed: a deployment is recorded later than the server's clock"

func (d *depFixture) wantSkipNote(t *testing.T) {
	t.Helper()
	ns := d.notesOf(t, "deployment-retention-skipped")
	if len(ns) != 1 || ns[0].Severity != "warning" || ns[0].Title != skipTitle || string(ns[0].Detail) != `{"key":"clock"}` {
		t.Errorf("notifications %+v", ns)
	}
}

func TestRetentionPassClockBehind(t *testing.T) {
	d := newDepFixture(t)
	old := d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.oldRow(t, -time.Hour, store.DeploymentFailed)
	holds := new(atomic.Int32)
	d.srv.pipeline.OnDeployEnd(func(reason string) {
		if reason == draft.KindExclusive {
			holds.Add(1)
		}
	})
	d.srv.retentionPass(t.Context())
	d.srv.retentionPass(t.Context())
	if holds.Load() != 0 || !d.hasRow(old.ID) {
		t.Errorf("%d holds, row kept %v", holds.Load(), d.hasRow(old.ID))
	}
	if n := d.logged("WARN", "deployments not cleaned: the clock is behind a recorded deployment"); n != 2 {
		t.Errorf("%d warnings", n)
	}
	d.wantSkipNote(t)
}

func TestCleanupRouteClockBehind(t *testing.T) {
	d := newDepFixture(t)
	if got := body(t, d.preview(""), 200); got["clock_behind"] != false {
		t.Errorf("preview: %v", got)
	}
	if got := body(t, d.cleanup("", ""), 200); got["clock_behind"] != false {
		t.Errorf("clean-up: %v", got)
	}
	d.retSet(t)
	d.oldRow(t, -time.Hour, store.DeploymentFailed)
	got := body(t, d.preview(""), 200)
	if _, has := got["oldest"]; has || got["clock_behind"] != true || got["would_remove"] != float64(0) {
		t.Errorf("preview behind: %v", got)
	}
	if n := len(d.notesOf(t, "deployment-retention-skipped")); n != 0 {
		t.Errorf("the preview notified")
	}
	got = body(t, d.cleanup("", ""), 200)
	failed, ok := got["failed"].([]any)
	if got["clock_behind"] != true || got["removed"] != float64(0) || !ok || len(failed) != 0 {
		t.Errorf("clean-up behind: %v", got)
	}
	d.wantSkipNote(t)
}

// noList fails to read the list; stop, when set, ends the pass meanwhile.
type noList struct {
	store.Store
	stop context.CancelFunc
}

func (l noList) DeploymentList(context.Context) ([]store.Deployment, error) {
	if l.stop != nil {
		l.stop()
	}
	return nil, errors.New("locked")
}

func TestRetentionPassFails(t *testing.T) {
	d := newDepFixture(t)
	real := d.srv.store
	ending, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.srv.store = noList{real, cancel}
	d.srv.retentionPass(ending)
	if n := d.logged("ERROR", "deployment retention failed"); n != 0 || len(d.notes(t)) != 0 {
		t.Fatalf("reported a stopped pass: %d lines", n)
	}
	d.srv.store = noList{Store: real}
	d.srv.retentionPass(t.Context())
	d.srv.retentionPass(t.Context())
	ns := d.notes(t)
	if len(ns) != 1 || ns[0].Severity != "warning" || ns[0].Title != "The clean-up of old deployments failed" || string(ns[0].Detail) != `{"key":"pass"}` {
		t.Errorf("notifications %+v", ns)
	}
	if n := d.logged("ERROR", "deployment retention failed"); n != 2 {
		t.Errorf("%d error lines", n)
	}
}

// lateNoList reads the list once; the clean-up's own read fails.
type lateNoList struct {
	store.Store
	n *atomic.Int32
}

func (l lateNoList) DeploymentList(ctx context.Context) ([]store.Deployment, error) {
	if l.n.Add(1) > 1 {
		return nil, errors.New("locked")
	}
	return l.Store.DeploymentList(ctx)
}

func TestRetentionCleanUpFails(t *testing.T) {
	d := newDepFixture(t)
	d.oldRow(t, 40*retDay, store.DeploymentFailed)
	d.srv.store = lateNoList{d.srv.store, new(atomic.Int32)}
	d.srv.retentionPass(t.Context())
	if ns := d.notes(t); len(ns) != 1 || ns[0].Title != "The clean-up of old deployments failed" {
		t.Errorf("notifications %+v", ns)
	}
}
