package durable

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// Ids of deployments: UUIDv7s.
const (
	dep1 = "019b5f10-0000-7000-8000-000000000001"
	dep2 = "019b5f10-0000-7000-8000-000000000002"
	dep3 = "019b5f10-0000-7000-8000-000000000003"
)

func deploymentOf(id string) (store.Deployment, store.Operation) {
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	return store.Deployment{ID: id, RevisionID: "r1", Status: store.DeploymentRunning, RenderedSHA256: "aa", Started: at},
		store.Operation{ID: id, Kind: store.OperationDeployment, Status: store.OperationRunning, BodySHA256: "cd", ETag: `"e"`, CreatedAt: at}
}

func beginDeployment(t *testing.T, e env, id string) {
	t.Helper()
	d, op := deploymentOf(id)
	if err := (Operations{Runner: e.r, Store: e.st}).BeginDeployment(t.Context(), d, op); err != nil {
		t.Fatal(err)
	}
}

// deploymentRows counts the deployments and the operations.
func deploymentRows(t *testing.T, e env) []string {
	t.Helper()
	return column(t, e.st.DB(), "SELECT (SELECT count(*) FROM deployments) || ' ' || (SELECT count(*) FROM operations)")
}

func TestDeploymentKind(t *testing.T) {
	dns, set, dep := prefixed("dns"), prefixed("set"), prefixed("dep")
	release := make(chan struct{})
	depRelease := make(chan struct{})
	dns.wait, set.wait, dep.wait = block(release), block(release), block(depRelease)
	e := startKinds(t, openDB(t, t.TempDir()),
		map[string]Follow{KindHostDNS: dns.follow(), KindChangeSet: set.follow(), KindDeployment: dep.follow()})
	begin(t, e, "op1")
	if err := e.r.Begin(KindChangeSet, "op2", insert("op2")); err != nil {
		t.Fatal(err)
	}

	d, op := deploymentOf(dep1)
	op.ID = dep2
	if err := (Operations{Runner: e.r, Store: e.st}).BeginDeployment(t.Context(), d, op); err == nil {
		t.Error("two ids accepted")
	}
	if got := deploymentRows(t, e); !slices.Equal(got, []string{"0 0"}) {
		t.Fatalf("rows after the refusal %v", got)
	}

	beginDeployment(t, e, dep3)
	noJobs(t, e)
	if got := deploymentRows(t, e); !slices.Equal(got, []string{"1 1"}) {
		t.Errorf("rows %v", got)
	}
	until(t, "Wait", func() bool { return dep.waits.Load() == 1 })
	if got := column(t, e.st.DB(), "SELECT name || ' ' || status FROM workflow_status WHERE workflow_uuid = '"+dep3+"'"); !slices.Equal(got, []string{"deployment PENDING"}) {
		t.Errorf("workflow %v", got)
	}
	close(depRelease)
	succeeded(t, e, dep3)
	if got, want := dep.seen(), []string{"wait " + dep3, "close " + dep3, "closed " + dep3}; !slices.Equal(got, want) {
		t.Errorf("calls %v", got)
	}
	for _, id := range []string{"op1", "op2"} {
		if got := status(t, e.st.DB(), id); got != "PENDING" {
			t.Errorf("%s: status %q", id, got)
		}
	}
	close(release)
	succeeded(t, e, "op1")
	succeeded(t, e, "op2")
}

// childDeploy begins a deployment and dies at the point at.
func childDeploy(t *testing.T, at string) {
	f := newFollower() // never ready: the process ends before Wait
	e := startKinds(t, openDB(t, os.Getenv(childDir)), map[string]Follow{KindDeployment: f.follow()})
	if at == "in-save" {
		d, op := deploymentOf(dep1)
		err := e.r.Begin(KindDeployment, dep1, func(ctx context.Context, tx store.SQLTx) error {
			if err := e.st.DeploymentBeginIn(ctx, tx, d, op); err != nil {
				return err
			}
			os.Exit(9)
			return nil
		})
		t.Fatal(err)
	}
	beginDeployment(t, e, dep1)
	os.Exit(9)
}

func TestBeginDeploymentKilled(t *testing.T) {
	for _, c := range []struct {
		at    string
		saved bool
	}{
		{"in-save", false},
		{"after-save", true},
	} {
		t.Run(c.at, func(t *testing.T) {
			st := killed(t, "deploy-"+c.at)
			f := readyFollower()
			e := startKinds(t, st, map[string]Follow{KindDeployment: f.follow()})
			succeeded(t, e, dep1)
			_, depErr := st.DeploymentGet(t.Context(), dep1)
			_, opErr := st.OperationGet(t.Context(), dep1)
			calls := [3]int32{}
			if c.saved {
				calls = [3]int32{1, 1, 1}
				if depErr != nil || opErr != nil {
					t.Errorf("deployment %v, operation %v", depErr, opErr)
				}
			} else if !errors.Is(depErr, store.ErrNotFound) || !errors.Is(opErr, store.ErrNotFound) {
				t.Errorf("deployment %v, operation %v", depErr, opErr)
			}
			if got := f.calls(); got != calls {
				t.Errorf("wait, close, closed: %v", got)
			}
			quiet(t, e.log.String())
		})
	}
}

func TestPruneSparesDeployment(t *testing.T) {
	const running, attention, done = dep1, dep2, dep3
	f := readyFollower()
	release := make(chan struct{})
	f.wait = func(ctx context.Context, id string) error {
		if id == running {
			return block(release)(ctx, id)
		}
		return nil
	}
	st := openDB(t, t.TempDir())
	f.close = func(ctx context.Context, tx store.SQLTx, id string) error {
		u := store.OperationUpdate{ID: id, From: []string{store.OperationRunning}, Status: store.OperationNeedsAttention}
		if id == done {
			u.Status, u.FinishedAt = store.OperationDone, new(time.Now())
		}
		_, err := st.OperationUpdateIn(ctx, tx, u)
		return err
	}
	e := startKinds(t, st, map[string]Follow{KindDeployment: f.follow()})
	for _, id := range []string{running, attention, done} {
		beginDeployment(t, e, id)
	}
	succeeded(t, e, attention)
	succeeded(t, e, done)

	later := time.Now().Add(time.Hour)
	if n, err := st.OperationPrune(t.Context(), later); err != nil || n != 1 {
		t.Errorf("pruned %d operations, %v", n, err)
	}
	if _, err := e.r.Prune(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	got := column(t, st.DB(), "SELECT id || ' ' || status FROM operations ORDER BY id")
	if want := []string{running + " running", attention + " needs_attention"}; !slices.Equal(got, want) {
		t.Errorf("operations %v", got)
	}
	if got := status(t, st.DB(), running); got != "PENDING" {
		t.Errorf("the running one's workflow: %q", got)
	}
	close(release)
}
