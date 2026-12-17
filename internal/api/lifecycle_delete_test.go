package api

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// delFx is a deployable fixture with an empty draft, the delete switch on
// and the first n reservations as tracked, eligible hosts.
func delFx(t *testing.T, enable bool, n int) (*leaseFx, []lifecycle.Status, []lifecycle.Host) {
	t.Helper()
	f := newLeaseFx(t)
	f.srv.RegisterHistory()
	body(t, f.deploy(f.tag), 201) // the fixture's own change: the draft is empty now
	if enable {
		set, err := f.srv.store.LifecycleSettingsGet(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		set.DeleteEnabled = true
		if _, err := f.srv.store.LifecycleSettingsPut(t.Context(), set, set.Version); err != nil {
			t.Fatal(err)
		}
	}
	m, err := f.srv.appliedModel(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var sts []lifecycle.Status
	var hosts []lifecycle.Host
	for i, r := range semantic.Reservations(m) {
		if i >= 6 {
			break
		}
		el := i < n
		sts = append(sts, lifecycle.Status{HostID: r.ID, State: lifecycle.Stale, Age: 100 * day, DeleteEligible: el})
		hosts = append(hosts, lifecycle.Host{ID: r.ID, Name: r.Name, Tracked: true, TrackedSince: time.Now().Add(-200 * day)})
	}
	return f, sts, hosts
}

func draftEmpty(t *testing.T, f *leaseFx) bool {
	t.Helper()
	d, err := f.srv.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return d.HeadID == d.BaseID
}

func hasHost(t *testing.T, f *leaseFx, id string) bool {
	t.Helper()
	m, err := f.srv.appliedModel(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range semantic.Reservations(m) {
		if r.ID == id {
			return true
		}
	}
	return false
}

func TestLifecycleDeleteDeploys(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	seen := time.Date(2026, 8, 1, 10, 30, 0, 0, time.UTC)
	hosts[0].LastSeen, hosts[0].LastMAC = &seen, "00:11:22:33:44:55" // hosts[1] was never seen
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	deps, err := f.srv.store.DeploymentList(t.Context())
	if err != nil || len(deps) != 2 { // the fixture's deployment and this one
		t.Fatalf("deployments %d %v", len(deps), err)
	}
	if !draftEmpty(t, f) || hasHost(t, f, hosts[0].ID) || hasHost(t, f, hosts[1].ID) || !hasHost(t, f, hosts[2].ID) {
		t.Fatal("applied model does not lose exactly the two hosts")
	}
	for i := range 2 {
		es, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: hosts[i].ID, Limit: 10})
		if err != nil || len(es) == 0 {
			t.Fatalf("history %v %v", es, err)
		}
		e := es[0]
		if e.Action != "deleted" || e.By != "automatic" || e.Actor != "mooring" || e.Cause != "lifecycle" ||
			e.Reason != lifecycle.Reason(hosts[i], 100) {
			t.Fatalf("entry %+v", e)
		}
	}
	if r := lifecycle.Reason(hosts[0], 100); !strings.HasPrefix(r, "stale: not seen for 100 days (last DHCPACK 2026-08-01 10:30 from 00:11") ||
		!strings.HasPrefix(lifecycle.Reason(hosts[1], 100), "stale: never seen since tracking began ") {
		t.Fatalf("reason forms changed: %q", r)
	}
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if len(ns) != 1 || ns[0].Severity != "info" || !strings.Contains(ns[0].Title, hosts[0].Name) || !strings.Contains(ns[0].Title, hosts[1].Name) {
		t.Fatalf("notes %+v", ns)
	}
}

func TestLifecycleDeleteWaitsForDraft(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	body(t, f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"open.example"}]}`,
		"If-Match", mustHead(t, f), "Content-Type", "application/json"), 200)
	now := time.Now()
	f.srv.nowFn = func() time.Time { return now }
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 1 || !hasHost(t, f, hosts[0].ID) {
		t.Fatalf("first day: %d waiting notes, host there %v", len(notes(t, f.srv.store, "lifecycle-delete-waiting")), hasHost(t, f, hosts[0].ID))
	}
	if d, _ := f.srv.store.Draft(t.Context()); d.HeadID == d.BaseID {
		t.Fatal("draft emptied")
	}
	f.srv.nowFn = func() time.Time { return now.Add(25 * time.Hour) }
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 2 {
		t.Fatal("no second note after 24 h")
	}
	body(t, f.do("DELETE", "/v1/draft", f.authHdr(), "", "If-Match", mustHead(t, f)), 200)
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if hasHost(t, f, hosts[0].ID) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
		t.Fatal("deletion did not run after the reset")
	}
}

func mustHead(t *testing.T, f *leaseFx) string {
	t.Helper()
	d, err := f.srv.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return `"` + d.HeadID + `"`
}

func TestLifecycleDeleteGuard(t *testing.T) {
	f, sts, hosts := delFx(t, true, 4) // 4 of 6 tracked
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	ns := notes(t, f.srv.store, "lifecycle-delete-held")
	if len(ns) != 1 || ns[0].Severity != "error" || !draftEmpty(t, f) || !hasHost(t, f, hosts[0].ID) {
		t.Fatalf("notes %+v", ns)
	}
	if deps, _ := f.srv.store.DeploymentList(t.Context()); len(deps) != 1 {
		t.Fatalf("deployments %d", len(deps))
	}
}

func TestLifecycleDeleteDisabledByDefault(t *testing.T) {
	f, sts, hosts := delFx(t, false, 2)
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if !hasHost(t, f, hosts[0].ID) || !draftEmpty(t, f) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 0 {
		t.Fatal("something happened with delete disabled")
	}
}

func TestLifecycleDeleteDeployFails(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.h.TestResp = helperproto.Response{RC: 1, Output: "bad line " + fixtureSecret + "\n"}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if draftEmpty(t, f) || !hasHost(t, f, hosts[0].ID) {
		t.Fatal("the change must stay in the draft, applied model untouched")
	}
	ns := notes(t, f.srv.store, "lifecycle-delete-failed")
	if len(ns) != 1 || ns[0].Severity != "error" {
		t.Fatalf("notes %+v", ns)
	}
	if strings.Contains(ns[0].Title, fixtureSecret) || strings.Contains(string(ns[0].Detail), fixtureSecret) {
		t.Fatal("secret in the notification")
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts) // draft not empty: waiting, no retry
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 1 {
		t.Fatal("no waiting note on the retry")
	}
}

func TestLifecycleDeleteRetriesAfterDeploymentRunning(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), sts, hosts) // staged; Deploy sees a running deployment
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	if draftEmpty(t, f) || !hasHost(t, f, hosts[0].ID) {
		t.Fatal("the deletion should be staged, not deployed")
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if !draftEmpty(t, f) || hasHost(t, f, hosts[0].ID) || hasHost(t, f, hosts[1].ID) {
		t.Fatal("the staged deletion was not deployed")
	}
	es, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: hosts[0].ID, Limit: 10})
	if err != nil || len(es) == 0 || es[0].By != "automatic" || es[0].Actor != "mooring" || es[0].Cause != "lifecycle" {
		t.Fatalf("history %+v %v", es, err)
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 0 || len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
		t.Fatal("waiting note, or no deleted note")
	}
}

func TestLifecycleDeleteStagedSurvivesRestart(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	st, ok, err := f.srv.store.LifecycleStagedGet(t.Context())
	if err != nil || !ok || len(st.IDs) != 2 {
		t.Fatalf("staged row %+v %v %v", st, ok, err)
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if !draftEmpty(t, f) || hasHost(t, f, hosts[0].ID) || hasHost(t, f, hosts[1].ID) {
		t.Fatal("the staged deletion was not deployed")
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
	if len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
		t.Fatal("no deleted note")
	}
}

// flagCtx reports context.Canceled once set but never closes Done, so the
// store keeps working: the deletion path sees a shutdown, the notes can be
// written (and a wrong failure note would show).
type flagCtx struct {
	context.Context
	set atomic.Bool
}

func (c *flagCtx) Err() error {
	if c.set.Load() {
		return context.Canceled
	}
	return nil
}

func TestLifecycleDeleteShutdownNotFailed(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	fc := &flagCtx{Context: t.Context()}
	var ctx context.Context = fc
	f.srv.afterApply = func() { fc.set.Store(true) }
	f.h.TestResp = helperproto.Response{RC: 1, Output: "x\n"}
	f.srv.lifecycleDelete(ctx, sts, hosts)
	if n := len(notes(t, f.srv.store, "lifecycle-delete-failed")); n != 0 {
		t.Fatalf("%d failure notes", n)
	}
	st, ok, _ := f.srv.store.LifecycleStagedGet(t.Context())
	if !ok || len(st.IDs) != 2 {
		t.Fatalf("staged row %+v %v", st, ok)
	}
}

func TestLifecycleDeleteDraftChangedIsNotFailure(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	st, ok, _ := f.srv.store.LifecycleStagedGet(t.Context())
	if !ok {
		t.Fatal("not staged")
	}
	body(t, f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"open.example"}]}`,
		"If-Match", mustHead(t, f), "Content-Type", "application/json"), 200)
	dep, err := f.srv.deployer()
	if err != nil {
		t.Fatal(err)
	}
	f.srv.lifecycleDeploy(t.Context(), dep, st)
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note on a draft race")
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 1 {
		t.Fatal("no waiting note")
	}
}

func realRemove(m *model.Model, id string) error {
	h, err := findHostByID(m, id)
	if err != nil {
		return err
	}
	h.remove()
	return nil
}

func TestLifecycleDeleteSkipsAlreadyRemoved(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == hosts[0].ID {
			return notFound()
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note")
	}
	if hasHost(t, f, hosts[1].ID) {
		t.Fatal("hosts[1] not deleted")
	}
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if len(ns) != 1 || !strings.Contains(ns[0].Title, hosts[1].Name) || strings.Contains(ns[0].Title, hosts[0].Name) {
		t.Fatalf("notes %+v", ns)
	}
}

func TestLifecycleDeleteOneHostRefused(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == hosts[0].ID {
			return errors.New("refused for test")
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if hasHost(t, f, hosts[1].ID) || !hasHost(t, f, hosts[0].ID) {
		t.Fatal("wrong hosts removed")
	}
	ns := notes(t, f.srv.store, "lifecycle-delete-failed")
	if len(ns) != 1 || !strings.Contains(string(ns[0].Detail), hosts[0].ID) || !strings.Contains(string(ns[0].Detail), "refused for test") ||
		!strings.Contains(string(ns[0].Detail), `"failed"`) {
		t.Fatalf("notes %+v", ns)
	}
	if len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
		t.Fatal("no deleted note")
	}
	if es, _ := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: hosts[0].ID, Limit: 10}); len(es) > 0 && es[0].By == "automatic" {
		t.Fatalf("history for the refused host: %+v", es[0])
	}
}

func TestLifecycleAckLostHoldsDeletion(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	prev := f.srv.appliedFn
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return nil, errors.New("unreadable") }
	f.srv.LifecycleEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck, IP: "10.0.0.9", MAC: "00:11:22:33:44:66", Time: time.Now()})
	f.srv.appliedFn = prev
	if len(notes(t, f.srv.store, "lifecycle-ack-lost")) != 1 {
		t.Fatal("no ack-lost note")
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if !hasHost(t, f, hosts[0].ID) || len(notes(t, f.srv.store, "lifecycle-delete-held")) != 1 {
		t.Fatal("deletion not held")
	}
	if err := f.srv.LifecycleStart(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if hasHost(t, f, hosts[0].ID) {
		t.Fatal("deletion did not resume after the restart")
	}
}

func TestLifecycleDeleteStagedShutdownKeepsRow(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	f.srv.deployerErr = errors.New("no deployer")
	fc := &flagCtx{Context: t.Context()}
	fc.set.Store(true)
	f.srv.lifecycleDelete(fc, sts, hosts)
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); !ok {
		t.Fatal("staged row dropped on shutdown")
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note on shutdown")
	}
}

func TestLifecycleDeletePerHostShutdownStagesApplied(t *testing.T) {
	f, sts, hosts := delFx(t, true, 3)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.srv.lcRemove = func(m *model.Model, id string) error {
		switch id {
		case hosts[0].ID:
			return errors.New("refused for test")
		case hosts[2].ID:
			cancel()
			return errors.New("cancelled")
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(ctx, sts, hosts)
	st, ok, _ := f.srv.store.LifecycleStagedGet(t.Context())
	if !ok || len(st.IDs) != 1 || st.IDs[0] != hosts[1].ID {
		t.Fatalf("staged row %+v %v", st, ok)
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note on shutdown")
	}
}

func TestLifecycleDeleteEndToEnd(t *testing.T) {
	f, _, hosts := delFx(t, true, 0)
	ctx := t.Context()
	set, err := f.srv.store.LifecycleSettingsGet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	set.DeleteAfterDays = 15
	if _, err := f.srv.store.LifecycleSettingsPut(ctx, set, set.Version); err != nil {
		t.Fatal(err)
	}
	f.srv.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	f.srv.watchReady.Store(true)
	if len(hosts) < 3 {
		t.Fatalf("fixture has %d reservations", len(hosts))
	}
	a, b, c := hosts[0], hosts[1], hosts[2]
	seedLC(t, f, a.ID, 40*day)
	seedLC(t, f, b.ID, 40*day)
	seedLC(t, f, c.ID, 2*day)
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == b.ID {
			return errors.New("refused for test")
		}
		return realRemove(m, id)
	}
	e := f.srv.NewLifecycleEngine()
	e.pass(ctx)
	if hasHost(t, f, a.ID) || !hasHost(t, f, b.ID) || !hasHost(t, f, c.ID) {
		t.Fatal("wrong hosts removed")
	}
	if !draftEmpty(t, f) {
		t.Fatal("draft not empty")
	}
	dn := notes(t, f.srv.store, "lifecycle-deleted")
	if len(dn) != 1 || !strings.Contains(dn[0].Title, a.Name) || strings.Contains(dn[0].Title, b.Name) || strings.Contains(dn[0].Title, c.Name) {
		t.Fatalf("deleted notes %+v", dn)
	}
	fn := notes(t, f.srv.store, "lifecycle-delete-failed")
	if len(fn) != 1 || !strings.Contains(string(fn[0].Detail), b.ID) || !strings.Contains(string(fn[0].Detail), "refused for test") {
		t.Fatalf("failed notes %+v", fn)
	}
	hs, err := f.srv.store.ListHistory(ctx, store.HistoryQuery{Entity: a.ID, Limit: 10})
	if err != nil || len(hs) == 0 {
		t.Fatalf("history %v %v", hs, err)
	}
	if h := hs[0]; h.By != "automatic" || h.Actor != "mooring" || h.Cause != "lifecycle" {
		t.Fatalf("history %+v", h)
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(ctx); ok {
		t.Fatal("staged row left")
	}
	e.pass(ctx)
	if len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 || len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 1 {
		t.Fatal("second pass repeated notes")
	}
}

func stageTwo(t *testing.T) (*leaseFx, []lifecycle.Status, []lifecycle.Host) {
	t.Helper()
	f, sts, hosts := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); !ok {
		t.Fatal("not staged")
	}
	return f, sts, hosts
}

func TestLifecycleDeleteStagedHostSeenAgainNotDeployed(t *testing.T) {
	f, sts, hosts := stageTwo(t)
	sts[0].DeleteEligible = false
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if !hasHost(t, f, hosts[0].ID) || !hasHost(t, f, hosts[1].ID) || !draftEmpty(t, f) {
		t.Fatal("hosts deleted or draft not reset")
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
	if len(notes(t, f.srv.store, "lifecycle-deleted")) != 0 || len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("unexpected notes")
	}
}

func TestLifecycleDeleteStagedAlreadyDeployed(t *testing.T) {
	f, sts, hosts := stageTwo(t)
	body(t, f.deploy(mustHead(t, f)), 201)
	f.srv.lifecycleDelete(t.Context(), sts, hosts)
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note")
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
}

func TestLifecycleDeleteCancelAfterApplyKeepsRow(t *testing.T) {
	f, sts, hosts := delFx(t, true, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.srv.lcRemove = func(m *model.Model, id string) error {
		err := realRemove(m, id)
		if id == hosts[1].ID {
			cancel()
		}
		return err
	}
	f.srv.lifecycleDelete(ctx, sts, hosts)
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note on shutdown")
	}
	_, ok, _ := f.srv.store.LifecycleStagedGet(t.Context())
	if !draftEmpty(t, f) && !ok {
		t.Fatal("change in the draft without a staged row")
	}
}

type seenFailStore struct{ store.Store }

func (seenFailStore) HostSeen(context.Context, string, time.Time, string) (bool, error) {
	return false, errors.New("boom")
}

func TestLifecycleAckLostOnSeenWriteFailure(t *testing.T) {
	f, _, _ := delFx(t, true, 2)
	m, err := f.srv.appliedModel(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r := semantic.Reservations(m)[0]
	f.srv.store = seenFailStore{f.srv.store}
	f.srv.LifecycleEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck, IP: r.Addresses[0], MAC: r.MAC, Time: time.Now()})
	if !f.srv.ackLost.Load() || len(notes(t, f.srv.store, "lifecycle-ack-lost")) != 1 {
		t.Fatal("ack not marked lost")
	}
}
