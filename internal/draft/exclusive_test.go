package draft

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

// endHooks collects the end hooks' reasons.
func endHooks(p *Pipeline) <-chan string {
	c := make(chan string, 16)
	p.OnDeployEnd(func(reason string) { c <- reason })
	return c
}

func wantReason(t *testing.T, c <-chan string, want string) {
	t.Helper()
	select {
	case got := <-c:
		if got != want {
			t.Fatalf("reason %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("end hook not called")
	}
}

func TestExclusiveRunsAndEnds(t *testing.T) {
	f := setupDeploy(t)
	c := endHooks(f.p)
	starts := 0
	f.p.OnDeployStart(func(string) { starts++ })
	ran := false
	if !f.p.Exclusive(func() {
		ran = f.p.Deploying()
		if f.p.Restarting() {
			t.Error("Restarting inside Exclusive")
		}
	}) {
		t.Fatal("refused while idle")
	}
	if !ran || f.p.Deploying() {
		t.Fatalf("ran with the flag %v, flag after %v", ran, f.p.Deploying())
	}
	wantReason(t, c, "exclusive")
	if starts != 0 {
		t.Fatalf("start hooks %d", starts)
	}
}

func TestExclusiveRefusedWhileRunning(t *testing.T) {
	f := setupDeploy(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	f.h.Started, f.h.Release = started, release
	r, err := f.p.BeginDeploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if f.p.Exclusive(func() { t.Error("f ran") }) {
		t.Error("not refused")
	}
	if !f.p.Deploying() {
		t.Error("the refusal cleared the flag")
	}
	close(release)
	if _, err := r.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestExclusiveHoldsEverythingElse(t *testing.T) {
	ctx := context.Background()
	f := setupDeploy(t)
	d := head(t, f.st)
	tag := ETag(d.HeadID)
	ok := f.p.Exclusive(func() {
		errs := map[string]error{}
		_, errs["Deploy"] = f.p.Deploy(ctx, tag, f.d)
		_, errs["Restore"] = f.p.Restore(ctx, tag, d.BaseID, f.d)
		_, errs["RestoreRevision"] = f.p.RestoreRevision(ctx, tag, d.BaseID, "x", f.d)
		_, errs["Restart"] = f.p.Restart(ctx, f.d)
		_, errs["Apply"] = f.p.Apply(ctx, tag, desc(), setLease(3600))
		_, errs["Reset"] = f.p.Reset(ctx, tag)
		_, errs["Adopt"] = f.p.Adopt(ctx, tag, f.d.ReadLive)
		_, _, errs["Reconcile"] = f.p.Reconcile(ctx, tag, f.d.ReadLive, nil)
		if f.p.Exclusive(func() { t.Error("nested f ran") }) {
			t.Error("Exclusive: not refused")
		}
		for name, err := range errs {
			if !errors.Is(err, ErrDeploymentRunning) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	if !ok {
		t.Fatal("refused while idle")
	}
}

func TestExclusivePanic(t *testing.T) {
	f := setupDeploy(t)
	c := endHooks(f.p)
	func() {
		defer func() {
			if v := recover(); v != "boom" {
				t.Errorf("recovered %v", v)
			}
		}()
		f.p.Exclusive(func() { panic("boom") })
	}()
	if f.p.Deploying() {
		t.Fatal("the flag is set after a panic")
	}
	wantReason(t, c, KindExclusive)
}

// deployed is a fixture after one deployment: the import revision is the
// restore target, its deployment the row of the live state.
func deployed(t *testing.T) (*deployFixture, string, store.Deployment, string) {
	t.Helper()
	f := setupDeploy(t)
	importID := head(t, f.st).BaseID
	dep, err := f.p.Deploy(context.Background(), f.tag, f.d)
	if err != nil {
		t.Fatal(err)
	}
	return f, importID, dep, ETag(head(t, f.st).HeadID)
}

func TestRestoreRevisionAfterRowGone(t *testing.T) {
	ctx := context.Background()
	f, _, first, tag := deployed(t)
	next := f.live(t)
	r, err := f.p.Apply(ctx, tag, desc(), setLease(3600))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Deploy(ctx, r.ETag, f.d); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM deployments WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	before := head(t, f.st)
	row, err := f.p.RestoreRevision(ctx, ETag(before.HeadID), first.RevisionID, "preserved copy p1", f.d)
	if err != nil || row.Status != store.DeploymentApplied || row.RevisionID != first.RevisionID {
		t.Fatalf("restore: %+v %v", row, err)
	}
	if f.live(t) != next {
		t.Fatal("the revision's rendering is not live")
	}
	nd := head(t, f.st)
	if nd.BaseID != nd.HeadID || nd.BaseID == before.BaseID {
		t.Fatalf("draft did not move: %+v", nd)
	}
	rb, err := f.st.Revision(ctx, nd.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Cause != store.CauseRollback || rb.Summary != "restore of preserved copy p1" || rb.ParentID != before.BaseID {
		t.Fatalf("rollback revision %+v", rb)
	}
}

func TestRestoreRevisionRefusals(t *testing.T) {
	ctx := context.Background()
	f, importID, dep, tag := deployed(t)
	before := len(f.rows(t))
	for _, c := range []struct {
		name, tag, rev string
		want           error
	}{
		{"no If-Match", "", importID, ErrNoPrecondition},
		{"stale", `"stale"`, importID, ErrPrecondition},
		{"already current", tag, dep.RevisionID, ErrAlreadyCurrent},
		{"unknown", tag, "no-such-revision", ErrUnknownDeployment},
		{"a deployment id", tag, dep.ID, ErrUnknownDeployment},
	} {
		if _, err := f.p.RestoreRevision(ctx, c.tag, c.rev, "x", f.d); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := f.p.Apply(ctx, tag, desc(), setLease(3600)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.RestoreRevision(ctx, ETag(head(t, f.st).HeadID), importID, "x", f.d); !errors.Is(err, ErrDraftNotEmpty) {
		t.Errorf("draft not empty: %v", err)
	}
	if len(f.rows(t)) != before || f.p.Deploying() {
		t.Fatalf("a refused restore did work: %v", f.rows(t))
	}
}

func TestRestoreRevisionDrift(t *testing.T) {
	ctx := context.Background()
	f, importID, _, tag := deployed(t)
	edited := []byte("subnet {{{\n")
	writeLive(t, f, edited)
	var mm *LiveMismatch
	if _, err := f.p.RestoreRevision(ctx, tag, importID, "x", f.d); !errors.As(err, &mm) || mm.Code != CodeDrift {
		t.Fatalf("err %v", err)
	}
	if f.live(t) != string(edited) {
		t.Fatal("drift wrote the live file")
	}
}

func TestBeginRestoreRevisionV1(t *testing.T) {
	ctx := context.Background()
	f := setupDeploy(t)
	f.v1(t)
	importID := head(t, f.st).BaseID
	if _, err := f.p.Deploy(ctx, f.tag, f.d); err != nil {
		t.Fatal(err)
	}
	r, err := f.p.BeginRestoreRevision(ctx, ETag(head(t, f.st).HeadID), importID, "preserved copy p1", f.d)
	if err != nil {
		t.Fatal(err)
	}
	if row, err := r.Wait(); err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("restore: %+v %v", row, err)
	}
	if f.live(t) != f.old {
		t.Fatal("the import rendering is not live")
	}
	rb, err := f.st.Revision(ctx, head(t, f.st).BaseID)
	if err != nil || rb.ModelVersion != model.ModelVersion || !strings.Contains(string(rb.Model), `"model_version":3`) ||
		rb.Summary != "restore of preserved copy p1" {
		t.Fatalf("rollback revision %+v %v", rb, err)
	}
}

func writeLive(t *testing.T, f *deployFixture, b []byte) {
	t.Helper()
	if err := os.WriteFile(f.d.LivePath(), b, 0o640); err != nil {
		t.Fatal(err)
	}
}

// TestExclusiveWaitsForAWrite: a write that passed the flag check before it
// was set holds p.mu until it has committed; f must not run before that.
func TestExclusiveWaitsForAWrite(t *testing.T) {
	f := setupDeploy(t)
	f.p.mu.Lock()
	ran, done := make(chan struct{}), make(chan bool, 1)
	go func() { done <- f.p.Exclusive(func() { close(ran) }) }()
	select {
	case <-ran:
		f.p.mu.Unlock()
		t.Fatal("f ran while a write was under way")
	case <-time.After(200 * time.Millisecond):
	}
	if !f.p.Deploying() {
		t.Error("the flag is not held while waiting")
	}
	f.p.mu.Unlock()
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("f did not run after the write ended")
	}
	if !<-done {
		t.Error("refused")
	}
}
