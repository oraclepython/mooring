package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// delFx is a deployable fixture with an empty draft, the delete switch on
// and the first n reservations as tracked, eligible hosts.
func delFx(t *testing.T, enable bool, n int) (*leaseFx, []LifecycleRow) {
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
	var rows []LifecycleRow
	for i, r := range semantic.Reservations(m) {
		if i >= 6 {
			break
		}
		el := i < n
		rows = append(rows, LifecycleRow{Status: lifecycle.Status{HostID: r.ID, State: lifecycle.Stale, Age: 100 * day, DeleteEligible: el}, Host: lifecycle.Host{ID: r.ID, Name: r.Name, Tracked: true, TrackedSince: time.Now().Add(-200 * day)}})
	}
	return f, rows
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
	f, rows := delFx(t, true, 2)
	seen := time.Date(2026, 8, 1, 10, 30, 0, 0, time.UTC)
	rows[0].Host.LastSeen, rows[0].Host.LastMAC = &seen, "00:11:22:33:44:55" // rows[1].Host was never seen
	f.srv.lifecycleDelete(t.Context(), rows)
	deps, err := f.srv.store.DeploymentList(t.Context())
	if err != nil || len(deps) != 2 { // the fixture's deployment and this one
		t.Fatalf("deployments %d %v", len(deps), err)
	}
	if !draftEmpty(t, f) || hasHost(t, f, rows[0].Host.ID) || hasHost(t, f, rows[1].Host.ID) || !hasHost(t, f, rows[2].Host.ID) {
		t.Fatal("applied model does not lose exactly the two hosts")
	}
	for i := range 2 {
		es, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: rows[i].Host.ID, Limit: 10})
		if err != nil || len(es) == 0 {
			t.Fatalf("history %v %v", es, err)
		}
		e := es[0]
		if e.Action != "deleted" || e.By != "automatic" || e.Actor != "mooring" || e.Cause != "lifecycle" ||
			e.Reason != lifecycle.Reason(rows[i].Host, 100) {
			t.Fatalf("entry %+v", e)
		}
	}
	if r := lifecycle.Reason(rows[0].Host, 100); !strings.HasPrefix(r, "stale: not seen for 100 days (last DHCPACK 01 Aug 2026, 10:30 UTC from 00:11") ||
		!strings.HasPrefix(lifecycle.Reason(rows[1].Host, 100), "stale: never seen since tracking began ") {
		t.Fatalf("reason forms changed: %q", r)
	}
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if len(ns) != 1 || ns[0].Severity != "info" || !strings.Contains(ns[0].Title, rows[0].Host.Name) || !strings.Contains(ns[0].Title, rows[1].Host.Name) {
		t.Fatalf("notes %+v", ns)
	}
}

func TestLifecycleDeleteWaitsForDraft(t *testing.T) {
	f, rows := delFx(t, true, 2)
	body(t, f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"open.example"}]}`,
		"If-Match", mustHead(t, f), "Content-Type", "application/json"), 200)
	now := time.Now()
	f.srv.nowFn = func() time.Time { return now }
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.lifecycleDelete(t.Context(), rows)
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 1 || !hasHost(t, f, rows[0].Host.ID) {
		t.Fatalf("first day: %d waiting notes, host there %v", len(notes(t, f.srv.store, "lifecycle-delete-waiting")), hasHost(t, f, rows[0].Host.ID))
	}
	if d, _ := f.srv.store.Draft(t.Context()); d.HeadID == d.BaseID {
		t.Fatal("draft emptied")
	}
	f.srv.nowFn = func() time.Time { return now.Add(25 * time.Hour) }
	f.srv.lifecycleDelete(t.Context(), rows)
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 2 {
		t.Fatal("no second note after 24 h")
	}
	body(t, f.do("DELETE", "/v1/draft", f.authHdr(), "", "If-Match", mustHead(t, f)), 200)
	f.srv.lifecycleDelete(t.Context(), rows)
	if hasHost(t, f, rows[0].Host.ID) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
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
	f, rows := delFx(t, true, 4) // 4 of 6 tracked
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.lifecycleDelete(t.Context(), rows)
	ns := notes(t, f.srv.store, "lifecycle-delete-held")
	if len(ns) != 1 || ns[0].Severity != "error" || !draftEmpty(t, f) || !hasHost(t, f, rows[0].Host.ID) {
		t.Fatalf("notes %+v", ns)
	}
	if deps, _ := f.srv.store.DeploymentList(t.Context()); len(deps) != 1 {
		t.Fatalf("deployments %d", len(deps))
	}
}

func TestLifecycleDeleteDisabledByDefault(t *testing.T) {
	f, rows := delFx(t, false, 2)
	f.srv.lifecycleDelete(t.Context(), rows)
	if !hasHost(t, f, rows[0].Host.ID) || !draftEmpty(t, f) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 0 {
		t.Fatal("something happened with delete disabled")
	}
}

func TestLifecycleDeleteDeployFails(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.h.TestResp = helperproto.Response{RC: 1, Output: "bad line " + fixtureSecret + "\n"}
	f.srv.lifecycleDelete(t.Context(), rows)
	if draftEmpty(t, f) || !hasHost(t, f, rows[0].Host.ID) {
		t.Fatal("the change must stay in the draft, applied model untouched")
	}
	ns := notes(t, f.srv.store, "lifecycle-delete-failed")
	if len(ns) != 1 || ns[0].Severity != "error" {
		t.Fatalf("notes %+v", ns)
	}
	if strings.Contains(ns[0].Title, fixtureSecret) || strings.Contains(string(ns[0].Detail), fixtureSecret) {
		t.Fatal("secret in the notification")
	}
	f.srv.lifecycleDelete(t.Context(), rows) // draft not empty: waiting, no retry
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 1 {
		t.Fatal("no waiting note on the retry")
	}
}

func TestLifecycleDeleteRetriesAfterDeploymentRunning(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), rows) // staged; Deploy sees a running deployment
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	if draftEmpty(t, f) || !hasHost(t, f, rows[0].Host.ID) {
		t.Fatal("the deletion should be staged, not deployed")
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if !draftEmpty(t, f) || hasHost(t, f, rows[0].Host.ID) || hasHost(t, f, rows[1].Host.ID) {
		t.Fatal("the staged deletion was not deployed")
	}
	es, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: rows[0].Host.ID, Limit: 10})
	if err != nil || len(es) == 0 || es[0].By != "automatic" || es[0].Actor != "mooring" || es[0].Cause != "lifecycle" {
		t.Fatalf("history %+v %v", es, err)
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 0 || len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
		t.Fatal("waiting note, or no deleted note")
	}
}

func TestLifecycleDeleteStagedSurvivesRestart(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	st, ok, err := f.srv.store.LifecycleStagedGet(t.Context())
	if err != nil || !ok || len(st.IDs) != 2 {
		t.Fatalf("staged row %+v %v %v", st, ok, err)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if !draftEmpty(t, f) || hasHost(t, f, rows[0].Host.ID) || hasHost(t, f, rows[1].Host.ID) {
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
	f, rows := delFx(t, true, 2)
	fc := &flagCtx{Context: t.Context()}
	var ctx context.Context = fc
	f.srv.afterApply = func() { fc.set.Store(true) }
	f.h.TestResp = helperproto.Response{RC: 1, Output: "x\n"}
	f.srv.lifecycleDelete(ctx, rows)
	if n := len(notes(t, f.srv.store, "lifecycle-delete-failed")); n != 0 {
		t.Fatalf("%d failure notes", n)
	}
	st, ok, _ := f.srv.store.LifecycleStagedGet(t.Context())
	if !ok || len(st.IDs) != 2 {
		t.Fatalf("staged row %+v %v", st, ok)
	}
}

func TestLifecycleDeleteDraftChangedIsNotFailure(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), rows)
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
	f.srv.lifecycleDelete(t.Context(), rows)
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
	f, rows := delFx(t, true, 2)
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == rows[0].Host.ID {
			return notFound()
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note")
	}
	if hasHost(t, f, rows[1].Host.ID) {
		t.Fatal("rows[1].Host not deleted")
	}
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if len(ns) != 1 || !strings.Contains(ns[0].Title, rows[1].Host.Name) || strings.Contains(ns[0].Title, rows[0].Host.Name) {
		t.Fatalf("notes %+v", ns)
	}
}

func TestLifecycleDeleteOneHostRefused(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == rows[0].Host.ID {
			return errors.New("refused for test")
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if hasHost(t, f, rows[1].Host.ID) || !hasHost(t, f, rows[0].Host.ID) {
		t.Fatal("wrong hosts removed")
	}
	ns := notes(t, f.srv.store, "lifecycle-delete-failed")
	if len(ns) != 1 || !strings.Contains(string(ns[0].Detail), rows[0].Host.ID) || !strings.Contains(string(ns[0].Detail), "refused for test") ||
		!strings.Contains(string(ns[0].Detail), `"failed"`) {
		t.Fatalf("notes %+v", ns)
	}
	if len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
		t.Fatal("no deleted note")
	}
	if es, _ := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: rows[0].Host.ID, Limit: 10}); len(es) > 0 && es[0].By == "automatic" {
		t.Fatalf("history for the refused host: %+v", es[0])
	}
}

func TestLifecycleAckLostHoldsDeletion(t *testing.T) {
	f, rows := delFx(t, true, 2)
	prev := f.srv.appliedFn
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return nil, errors.New("unreadable") }
	f.srv.LifecycleEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck, IP: "10.0.0.9", MAC: "00:11:22:33:44:66", Time: time.Now()})
	f.srv.appliedFn = prev
	if len(notes(t, f.srv.store, "lifecycle-ack-lost")) != 1 {
		t.Fatal("no ack-lost note")
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if !hasHost(t, f, rows[0].Host.ID) || len(notes(t, f.srv.store, "lifecycle-delete-held")) != 1 {
		t.Fatal("deletion not held")
	}
	if err := f.srv.LifecycleStart(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if hasHost(t, f, rows[0].Host.ID) {
		t.Fatal("deletion did not resume after the restart")
	}
}

func TestLifecycleDeleteStagedShutdownKeepsRow(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	f.srv.deployerErr = errors.New("no deployer")
	fc := &flagCtx{Context: t.Context()}
	fc.set.Store(true)
	f.srv.lifecycleDelete(fc, rows)
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); !ok {
		t.Fatal("staged row dropped on shutdown")
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note on shutdown")
	}
}

func TestLifecycleDeletePerHostShutdownStagesApplied(t *testing.T) {
	f, rows := delFx(t, true, 3)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.srv.lcRemove = func(m *model.Model, id string) error {
		switch id {
		case rows[0].Host.ID:
			return errors.New("refused for test")
		case rows[2].Host.ID:
			cancel()
			return errors.New("cancelled")
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(ctx, rows)
	st, ok, _ := f.srv.store.LifecycleStagedGet(t.Context())
	if !ok || len(st.IDs) != 1 || st.IDs[0] != rows[1].Host.ID {
		t.Fatalf("staged row %+v %v", st, ok)
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note on shutdown")
	}
}

func TestLifecycleDeleteEndToEnd(t *testing.T) {
	f, rows := delFx(t, true, 0)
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
	if len(rows) < 3 {
		t.Fatalf("fixture has %d reservations", len(rows))
	}
	a, b, c := rows[0].Host, rows[1].Host, rows[2].Host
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

func stageTwo(t *testing.T) (*leaseFx, []LifecycleRow) {
	t.Helper()
	f, rows := delFx(t, true, 2)
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.afterApply = nil
	f.srv.pipeline.SetDeployingForTest(false)
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); !ok {
		t.Fatal("not staged")
	}
	return f, rows
}

func TestLifecycleDeleteStagedHostSeenAgainNotDeployed(t *testing.T) {
	f, rows := stageTwo(t)
	rows[0].Status.DeleteEligible = false
	f.srv.lifecycleDelete(t.Context(), rows)
	if !hasHost(t, f, rows[0].Host.ID) || !hasHost(t, f, rows[1].Host.ID) || !draftEmpty(t, f) {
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
	f, rows := stageTwo(t)
	body(t, f.deploy(mustHead(t, f)), 201)
	f.srv.lifecycleDelete(t.Context(), rows)
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 {
		t.Fatal("failure note")
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
	deps, err := f.srv.store.DeploymentList(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if len(ns) != 1 || !strings.Contains(string(ns[0].Detail), deps[0].ID) {
		t.Fatalf("notes %+v", ns)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if n := len(notes(t, f.srv.store, "lifecycle-deleted")); n != 1 {
		t.Fatalf("%d deleted notes after a second pass", n)
	}
}

func TestLifecycleDeleteStagedRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hosts int
		bad   bool // the first host is refused: the per-host path
	}{{"batch", 2, false}, {"per host", 3, true}} {
		t.Run(tc.name, func(t *testing.T) {
			f, rows := delFx(t, true, tc.hosts)
			want := rows[:tc.hosts]
			if tc.bad {
				f.srv.lcRemove = func(m *model.Model, id string) error {
					if id == rows[0].Host.ID {
						return errors.New("refused for test")
					}
					return realRemove(m, id)
				}
				want = rows[1:tc.hosts]
			}
			refuseInserts(t, f, "lifecycle_staged")
			f.srv.lifecycleDelete(t.Context(), rows)
			if deps, _ := f.srv.store.DeploymentList(t.Context()); !draftEmpty(t, f) || len(deps) != 1 {
				t.Fatalf("draft empty %v, deployments %d", draftEmpty(t, f), len(deps))
			}
			execSQL(t, f, "DROP TRIGGER refuse")
			f.srv.lifecycleDelete(t.Context(), rows)
			for _, r := range want {
				if hasHost(t, f, r.Host.ID) {
					t.Fatalf("%s not deleted", r.Host.Name)
				}
			}
			if !draftEmpty(t, f) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 1 {
				t.Fatalf("draft empty %v, notes %+v", draftEmpty(t, f), notes(t, f.srv.store, "lifecycle-deleted"))
			}
		})
	}
}

func TestLifecycleDeleteNotificationNotLost(t *testing.T) {
	for _, tc := range []struct {
		name    string
		disable bool // deletion is switched off between the passes
	}{{"enabled", false}, {"disabled", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f, rows := delFx(t, true, 2)
			refuseInserts(t, f, "mooring_notifications")
			f.srv.lifecycleDelete(t.Context(), rows)
			_, ok, err := f.srv.store.LifecycleStagedGet(t.Context())
			if err != nil || !ok || hasHost(t, f, rows[0].Host.ID) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 0 {
				t.Fatalf("after the deploying pass: row %v %v, host there %v", ok, err, hasHost(t, f, rows[0].Host.ID))
			}
			execSQL(t, f, "DROP TRIGGER refuse")
			if tc.disable {
				set, err := f.srv.store.LifecycleSettingsGet(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				set.DeleteEnabled = false
				if _, err := f.srv.store.LifecycleSettingsPut(t.Context(), set, set.Version); err != nil {
					t.Fatal(err)
				}
			}
			f.srv.lifecycleDelete(t.Context(), rows)
			deps, err := f.srv.store.DeploymentList(t.Context())
			if err != nil || len(deps) != 2 {
				t.Fatalf("deployments %d %v", len(deps), err)
			}
			ns := notes(t, f.srv.store, "lifecycle-deleted")
			if len(ns) != 1 || !strings.Contains(ns[0].Title, rows[0].Host.Name) || !strings.Contains(ns[0].Title, rows[1].Host.Name) ||
				!strings.Contains(string(ns[0].Detail), deps[0].ID) {
				t.Fatalf("notes %+v", ns)
			}
			f.srv.lifecycleDelete(t.Context(), rows)
			if n := len(notes(t, f.srv.store, "lifecycle-deleted")); n != 1 {
				t.Fatalf("%d deleted notes after a third pass", n)
			}
		})
	}
}

func TestLifecycleDeleteStagedReset(t *testing.T) {
	f, rows := stageTwo(t)
	body(t, f.do("DELETE", "/v1/draft", f.authHdr(), "", "If-Match", mustHead(t, f)), 200)
	rows[0].Status.DeleteEligible, rows[1].Status.DeleteEligible = false, false
	f.srv.lifecycleDelete(t.Context(), rows)
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
	if len(notes(t, f.srv.store, "lifecycle-deleted")) != 0 || !hasHost(t, f, rows[0].Host.ID) || !hasHost(t, f, rows[1].Host.ID) {
		t.Fatal("a reset deletion reported or applied")
	}
	if strings.Contains(f.logs.String(), "already deployed") {
		t.Fatal("a reset draft logged as already deployed")
	}
}

func TestLifecycleDeleteStagedDeployedWithMore(t *testing.T) {
	f, rows := stageTwo(t)
	patch := func(domain string) {
		body(t, f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"`+domain+`"}]}`,
			"If-Match", mustHead(t, f), "Content-Type", "application/json"), 200)
	}
	patch("more.example")
	body(t, f.deploy(mustHead(t, f)), 201)
	patch("open.example")
	head := mustHead(t, f)
	f.srv.lifecycleDelete(t.Context(), rows)
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if len(ns) != 1 || strings.Contains(string(ns[0].Detail), `"deployment"`) {
		t.Fatalf("notes %+v", ns)
	}
	if _, ok, _ := f.srv.store.LifecycleStagedGet(t.Context()); ok {
		t.Fatal("row not cleared")
	}
	if mustHead(t, f) != head || draftEmpty(t, f) {
		t.Fatal("the user's draft was touched")
	}
}

func TestLifecycleDeletePerHostRowFollows(t *testing.T) {
	f, rows := delFx(t, true, 3)
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == rows[1].Host.ID {
			return errors.New("refused for test")
		}
		return realRemove(m, id)
	}
	f.srv.afterApply = func() { f.srv.pipeline.SetDeployingForTest(true) }
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.pipeline.SetDeployingForTest(false)
	st, ok, err := f.srv.store.LifecycleStagedGet(t.Context())
	if err != nil || !ok || !slices.Equal(st.IDs, []string{rows[0].Host.ID, rows[2].Host.ID}) ||
		!slices.Equal(st.Names, []string{rows[0].Host.Name, rows[2].Host.Name}) || len(st.Reasons) != 2 {
		t.Fatalf("staged row %+v %v %v", st, ok, err)
	}
	if st.ETag != mustHead(t, f) {
		t.Fatalf("row ETag %s, head %s", st.ETag, mustHead(t, f))
	}
}

func TestLifecycleDeleteCancelAfterApplyKeepsRow(t *testing.T) {
	f, rows := delFx(t, true, 2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.srv.lcRemove = func(m *model.Model, id string) error {
		err := realRemove(m, id)
		if id == rows[1].Host.ID {
			cancel()
		}
		return err
	}
	f.srv.lifecycleDelete(ctx, rows)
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
	f, _ := delFx(t, true, 2)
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

func TestNotifyDailyKey(t *testing.T) {
	s, _, _, _ := lcServer(t)
	ctx := t.Context()
	now := time.Now()
	count := func() int { return len(notes(t, s.store, "t")) }
	s.notifyDaily(ctx, now, "t", "error", "a", "k1", map[string]any{"x": 1})
	s.notifyDaily(ctx, now, "t", "error", "a", "k1", map[string]any{"x": 1})
	if count() != 1 {
		t.Fatalf("same key twice: %d", count())
	}
	s.notifyDaily(ctx, now, "t", "error", "a", "k2", map[string]any{"x": 1})
	if count() != 2 {
		t.Fatalf("new key: %d", count())
	}
	s.notifyDaily(ctx, now, "t", "error", "a", "k2", map[string]any{"x": 1})
	if count() != 2 {
		t.Fatalf("k2 again: %d", count())
	}
	s.notifyDaily(ctx, now.Add(25*time.Hour), "t", "error", "a", "k2", map[string]any{"x": 1})
	if count() != 3 {
		t.Fatalf("after 25h: %d", count())
	}
	ns := notes(t, s.store, "t")
	if !strings.Contains(string(ns[0].Detail), `"key":"k2"`) {
		t.Fatalf("detail %s", ns[0].Detail)
	}
}

func TestLifecycleDeleteSecondFailureNotified(t *testing.T) {
	f, rows := delFx(t, true, 2)
	now := time.Now()
	f.srv.nowFn = func() time.Time { return now }
	f.srv.lcRemove = func(m *model.Model, id string) error {
		return errors.New("refused for test")
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if n := len(notes(t, f.srv.store, "lifecycle-delete-failed")); n != 1 {
		t.Fatalf("run 1: %d notes", n)
	}
	f.srv.lcRemove = func(m *model.Model, id string) error {
		if id == rows[0].Host.ID {
			return errors.New("refused for test")
		}
		return realRemove(m, id)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if hasHost(t, f, rows[1].Host.ID) || len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 2 {
		t.Fatalf("run 2: %d notes", len(notes(t, f.srv.store, "lifecycle-delete-failed")))
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if n := len(notes(t, f.srv.store, "lifecycle-delete-failed")); n != 2 {
		t.Fatalf("run 3: %d notes", n)
	}
}

func TestLifecycleDeleteWaitingListsPending(t *testing.T) {
	f, rows := delFx(t, true, 2)
	d, err := f.srv.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.srv.pipeline.Apply(t.Context(), draft.ETag(d.HeadID),
		draft.ChangeDesc{Method: "DELETE", Path: "/v1/reservations", Summary: "race"},
		func(m *model.Model) error { return realRemove(m, rows[0].Host.ID) })
	if err != nil {
		t.Fatal(err)
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	ns := notes(t, f.srv.store, "lifecycle-delete-waiting")
	want := "2 reservation(s) are due for deletion, waiting for the open draft to be deployed or reset; 1 already deleted in the open draft and will ship with its deploy"
	if len(ns) != 1 || ns[0].Title != want {
		t.Fatalf("notes %+v", ns)
	}
	var det struct {
		PendingIDs []string `json:"pending_ids"`
	}
	if err := json.Unmarshal(ns[0].Detail, &det); err != nil || len(det.PendingIDs) != 1 || det.PendingIDs[0] != rows[0].Host.ID {
		t.Fatalf("detail %s", ns[0].Detail)
	}
}

func userPatch(t *testing.T, f *leaseFx, domain string) {
	t.Helper()
	body(t, f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"`+domain+`"}]}`,
		"If-Match", mustHead(t, f), "Content-Type", "application/json"), 200)
}

func stagedRows(t *testing.T, f *leaseFx) bool {
	t.Helper()
	_, ok, err := f.srv.store.LifecycleStagedGet(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestLifecycleDeleteStagedUnderUserEditKept(t *testing.T) {
	f, rows := stageTwo(t)
	userPatch(t, f, "open.example")
	head := mustHead(t, f)
	f.srv.lifecycleDelete(t.Context(), rows)
	if !stagedRows(t, f) || mustHead(t, f) != head || !hasHost(t, f, rows[0].Host.ID) {
		t.Fatalf("row kept %v, draft untouched %v", stagedRows(t, f), mustHead(t, f) == head)
	}
	if len(notes(t, f.srv.store, "lifecycle-delete-waiting")) != 1 {
		t.Fatal("no waiting note")
	}
	body(t, f.deploy(head), 201)
	f.srv.lifecycleDelete(t.Context(), rows)
	f.srv.lifecycleDelete(t.Context(), rows)
	if n := len(notes(t, f.srv.store, "lifecycle-deleted")); n != 1 || stagedRows(t, f) {
		t.Fatalf("%d deleted notes, row %v", n, stagedRows(t, f))
	}
}

func TestLifecycleDeleteStagedResetThenEditCleared(t *testing.T) {
	f, rows := stageTwo(t)
	body(t, f.do("DELETE", "/v1/draft", f.authHdr(), "", "If-Match", mustHead(t, f)), 200)
	userPatch(t, f, "open.example")
	f.srv.lifecycleDelete(t.Context(), rows)
	if stagedRows(t, f) || len(notes(t, f.srv.store, "lifecycle-deleted")) != 0 {
		t.Fatal("row kept, or a reset deletion announced")
	}
}

// settingsHook runs hook once, when the deletion step reads the settings.
type settingsHook struct {
	store.Store
	hook *func()
}

func (s settingsHook) LifecycleSettingsGet(ctx context.Context) (store.LifecycleSettings, error) {
	if h := *s.hook; h != nil {
		*s.hook = nil
		h()
	}
	return s.Store.LifecycleSettingsGet(ctx)
}

func TestLifecycleDeleteUserDeploysDuringPass(t *testing.T) {
	f, rows := stageTwo(t)
	hook := func() { body(t, f.deploy(mustHead(t, f)), 201) }
	f.srv.store = settingsHook{f.srv.store, &hook}
	f.srv.lifecycleDelete(t.Context(), rows)
	if n := len(notes(t, f.srv.store, "lifecycle-deleted")); n != 1 || stagedRows(t, f) {
		t.Fatalf("%d deleted notes, row %v", n, stagedRows(t, f))
	}
}

func TestLifecycleDeleteUserDeploysBeforeDeploy(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.afterApply = func() { body(t, f.deploy(mustHead(t, f)), 201) }
	if !f.srv.lifecycleDelete(t.Context(), rows) {
		t.Fatal("no early retry asked for")
	}
	f.srv.afterApply = nil
	if len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 || !stagedRows(t, f) {
		t.Fatalf("failure notes %d, row %v", len(notes(t, f.srv.store, "lifecycle-delete-failed")), stagedRows(t, f))
	}
	f.srv.lifecycleDelete(t.Context(), rows)
	if n := len(notes(t, f.srv.store, "lifecycle-deleted")); n != 1 || stagedRows(t, f) {
		t.Fatalf("%d deleted notes, row %v", n, stagedRows(t, f))
	}
}

func TestLifecycleDeleteHistoryLineNotStored(t *testing.T) {
	f, rows := delFx(t, true, 2)
	f.srv.store = recordPanics{f.srv.store}
	f.srv.pipeline.Store = historyLineFails{f.srv.pipeline.Store}
	f.srv.lifecycleDelete(t.Context(), rows)
	ns := notes(t, f.srv.store, "lifecycle-deleted")
	if hasHost(t, f, rows[0].Host.ID) || len(ns) != 1 || len(notes(t, f.srv.store, "lifecycle-delete-failed")) != 0 || stagedRows(t, f) {
		t.Fatalf("deleted notes %d, failed %d, row %v", len(ns), len(notes(t, f.srv.store, "lifecycle-delete-failed")), stagedRows(t, f))
	}
}

func TestLifecyclePassRetriesUnstoredResult(t *testing.T) {
	f, rows := delFx(t, true, 0)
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
	a := rows[0].Host
	seedLC(t, f, a.ID, 40*day)
	execSQL(t, f, "CREATE TRIGGER refuse BEFORE INSERT ON mooring_notifications WHEN NEW.type = 'lifecycle-deleted' BEGIN SELECT RAISE(ABORT, 'refused'); END")
	e := f.srv.NewLifecycleEngine()
	if wait := e.pass(ctx); wait != 10*time.Minute || hasHost(t, f, a.ID) {
		t.Fatalf("wait %v, host there %v", wait, hasHost(t, f, a.ID))
	}
	execSQL(t, f, "DROP TRIGGER refuse")
	e.pass(ctx)
	if n := len(notes(t, f.srv.store, "lifecycle-deleted")); n != 1 {
		t.Fatalf("%d deleted notes", n)
	}
}
