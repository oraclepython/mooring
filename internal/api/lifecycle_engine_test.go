package api

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

const day = 24 * time.Hour

func engineFx(t *testing.T) (*leaseFx, *Engine, *fakeDNS, string, string) {
	t.Helper()
	f, _, _ := watchFx(t)
	m, _, err := model.FromFileNoSemantic(strings.Replace(lcSrc, `ddns-domainname "wired.example";`, `ddns-domainname "wired.example"; ddns-hostname "h1";`, 1))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return m, nil }
	h1, h2 := resv(t, m, "h1").ID, resv(t, m, "h2").ID
	fd := &fakeDNS{}
	f.srv.SetDNS(fd)
	f.srv.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	f.srv.watchReady.Store(true)
	return f, f.srv.NewLifecycleEngine(), fd, h1, h2
}

func staleSet(t *testing.T, f *leaseFx) map[string]bool {
	t.Helper()
	m, err := f.srv.StaleHosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// execSQL runs one statement on the fixture's database; tests use it to make
// the store refuse a write.
func execSQL(t *testing.T, f *leaseFx, stmt string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(f.fixture.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), stmt); err != nil {
		t.Fatal(err)
	}
}

func refuseInserts(t *testing.T, f *leaseFx, table string) {
	t.Helper()
	execSQL(t, f, "CREATE TRIGGER refuse BEFORE INSERT ON "+table+" BEGIN SELECT RAISE(ABORT, 'refused'); END")
}

// refuseJobs refuses a new job and a merge into an existing one.
func refuseJobs(t *testing.T, f *leaseFx) {
	t.Helper()
	refuseInserts(t, f, "dns_jobs")
	execSQL(t, f, "CREATE TRIGGER refuse_merge BEFORE UPDATE ON dns_jobs BEGIN SELECT RAISE(ABORT, 'refused'); END")
}

// sweepJobs maps the zone of every queued zone sweep to the job's Rev.
func sweepJobs(t *testing.T, f *leaseFx) map[string]int {
	t.Helper()
	js, err := f.srv.store.DNSJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, j := range js {
		if j.Kind == dnsrec.JobSweep && j.Target != "" {
			out[j.Target] = j.Rev
		}
	}
	return out
}

// wantSweeps expects one sweep job per zone of the host, each at rev.
func wantSweeps(t *testing.T, f *leaseFx, rev int) {
	t.Helper()
	want := map[string]int{"wired.example.": rev, "0.10.in-addr.arpa.": rev}
	if got := sweepJobs(t, f); !reflect.DeepEqual(got, want) {
		t.Fatalf("sweeps %v, want %v", got, want)
	}
}

func noDNSWork(t *testing.T, f *leaseFx, fd *fakeDNS) {
	t.Helper()
	js, err := f.srv.store.DNSJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(js) != 0 || fd.wakes() != 0 {
		t.Fatalf("dns jobs %+v, %d wakes", js, fd.wakes())
	}
}

// transitionRecords is everything a stale mark or its clearing saves.
type transitionRecords struct {
	Marked                  bool
	History, Stale, Cleared int
	Jobs                    map[string]int
}

func recordsOf(t *testing.T, f *leaseFx, id string) transitionRecords {
	t.Helper()
	hist, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: id, Cause: "lifecycle", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return transitionRecords{Marked: staleSet(t, f)[id], History: len(hist),
		Stale: len(notes(t, f.srv.store, "host-stale")), Cleared: len(notes(t, f.srv.store, "host-active-again")),
		Jobs: sweepJobs(t, f)}
}

func TestEngineTransitionRetried(t *testing.T) {
	for _, table := range []string{"history_entries", "mooring_notifications", "dns_jobs"} {
		t.Run(table, func(t *testing.T) {
			f, e, _, h1, _ := engineFx(t)
			seedLC(t, f, h1, 20*day)
			step := func(what string, before, after transitionRecords) {
				t.Helper()
				if table == "dns_jobs" {
					refuseJobs(t, f)
				} else {
					refuseInserts(t, f, table)
				}
				e.pass(t.Context())
				if got := recordsOf(t, f, h1); !reflect.DeepEqual(got, before) {
					t.Fatalf("%s refused: %+v, want %+v", what, got, before)
				}
				execSQL(t, f, "DROP TRIGGER refuse")
				if table == "dns_jobs" {
					execSQL(t, f, "DROP TRIGGER refuse_merge")
				}
				e.pass(t.Context())
				e.pass(t.Context())
				if got := recordsOf(t, f, h1); !reflect.DeepEqual(got, after) {
					t.Fatalf("%s retried: %+v, want %+v", what, got, after)
				}
			}
			none := transitionRecords{Jobs: map[string]int{}}
			stale := transitionRecords{Marked: true, History: 1, Stale: 1,
				Jobs: map[string]int{"wired.example.": 0, "0.10.in-addr.arpa.": 0}}
			step("stale", none, stale)
			if _, err := f.srv.store.HostSeen(t.Context(), h1, time.Now(), "00:11:22:33:44:55"); err != nil {
				t.Fatal(err)
			}
			step("active again", stale, transitionRecords{History: 2, Stale: 1, Cleared: 1,
				Jobs: map[string]int{"wired.example.": 1, "0.10.in-addr.arpa.": 1}})
		})
	}
}

func TestEngineRetriesSoon(t *testing.T) {
	for name, broken := range map[string]bool{"stale": false, "active again, watch broken": true} {
		t.Run(name, func(t *testing.T) {
			f, e, _, h1, _ := engineFx(t)
			now := time.Now()
			f.srv.nowFn = func() time.Time { return now }
			seedLC(t, f, h1, 20*day)
			if broken { // only the clearing of a mark runs then
				e.pass(t.Context())
				if _, err := f.srv.store.HostSeen(t.Context(), h1, now, "00:11:22:33:44:55"); err != nil {
					t.Fatal(err)
				}
				f.srv.watchBroken.Store(true)
			}
			rows, err := f.srv.lifecycleRows(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var sts []lifecycle.Status
			if !broken {
				for _, r := range rows {
					sts = append(sts, r.Status)
				}
			}
			want := lifecycle.NextDue(sts, now)
			if want == 10*time.Minute {
				t.Fatal("the fixture cannot tell a retry from the next due time")
			}
			refuseInserts(t, f, "history_entries")
			if d := e.pass(t.Context()); d != 10*time.Minute {
				t.Fatalf("refused pass: wait %v", d)
			}
			execSQL(t, f, "DROP TRIGGER refuse")
			if d := e.pass(t.Context()); d != want {
				t.Fatalf("good pass: wait %v, want %v", d, want)
			}
		})
	}
}

func TestEngineZonesUnknownQueuesFullSweep(t *testing.T) {
	f, e, fd, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	applied, calls := f.srv.appliedFn, 0
	f.srv.appliedFn = func(ctx context.Context) (*model.Model, error) {
		if calls++; calls > 1 { // the first call is for the pass's rows
			return nil, errors.New("applied model unreadable")
		}
		return applied(ctx)
	}
	e.pass(t.Context())
	if !staleSet(t, f)[h1] {
		t.Fatal("not marked")
	}
	js, err := f.srv.store.DNSJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(js) != 1 || js[0].Kind != dnsrec.JobSweep || js[0].Target != "" || js[0].Actor != "mooring" || fd.wakes() != 1 {
		t.Fatalf("jobs %+v, %d wakes", js, fd.wakes())
	}
}

func TestEngineWakeAfterSave(t *testing.T) {
	f, e, fd, h1, _ := engineFx(t)
	hub := events.NewHub()
	f.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	published := func() int {
		n := 0
		for {
			select {
			case ev := <-ch:
				if ev.Name == "notification" {
					n++
				}
			default:
				return n
			}
		}
	}
	seedLC(t, f, h1, 20*day)
	published()
	refuseInserts(t, f, "dns_jobs") // the last write of the transaction
	e.pass(t.Context())
	if n := published(); n != 0 || fd.wakes() != 0 {
		t.Fatalf("refused: %d notifications published, %d wakes", n, fd.wakes())
	}
	execSQL(t, f, "DROP TRIGGER refuse")
	e.pass(t.Context())
	if n := published(); n != 1 || fd.wakes() != 1 {
		t.Fatalf("saved: %d notifications published, %d wakes", n, fd.wakes())
	}
}

func TestEngineNoDNSNoJobs(t *testing.T) {
	f, e, fd, h1, _ := engineFx(t)
	f.srv.SetDNS(nil)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	if !staleSet(t, f)[h1] {
		t.Fatal("not marked")
	}
	noDNSWork(t, f, fd)
}

func TestEngineMarksStaleOnce(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	e.pass(t.Context())
	ns := notes(t, f.srv.store, "host-stale")
	if len(ns) != 1 || ns[0].Severity != "warning" || ns[0].Entity != h1 || !strings.HasPrefix(ns[0].Title, "h1 not seen for 20 days: its DNS records are being removed") {
		t.Fatalf("notes %+v", ns)
	}
	wantSweeps(t, f, 0)
	if !staleSet(t, f)[h1] {
		t.Fatal("not in StaleHosts")
	}
}

func TestEngineActiveAgain(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	if _, err := f.srv.store.HostSeen(t.Context(), h1, time.Now(), "00:11:22:33:44:55"); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	if staleSet(t, f)[h1] {
		t.Fatal("mark not cleared")
	}
	if ns := notes(t, f.srv.store, "host-active-again"); len(ns) != 1 || ns[0].Severity != "info" {
		t.Fatalf("notes %+v", ns)
	}
	wantSweeps(t, f, 1)
}

func TestEngineUntrackStaleRestoresDNS(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	ws, _ := f.srv.store.WatchList(t.Context(), store.WatchQuery{TargetKind: "host", Target: h1})
	if w := f.do("DELETE", "/v1/watches/"+ws[0].ID, f.authHdr(), ""); w.Code != 204 {
		t.Fatalf("delete %d", w.Code)
	}
	e.pass(t.Context())
	if staleSet(t, f)[h1] {
		t.Fatal("untracked host still excluded")
	}
	wantSweeps(t, f, 1)
	if ns := notes(t, f.srv.store, "host-active-again"); len(ns) != 0 {
		t.Fatalf("notes %+v", ns)
	}
	hist, err := f.srv.store.ListHistory(t.Context(), store.HistoryQuery{Entity: h1, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hist {
		if h.Reason == "untracked — DNS records are being restored" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no untrack reason in history: %+v", hist)
	}
}

func TestEngineGateClosedDoesNothing(t *testing.T) {
	f, e, fd, h1, _ := engineFx(t)
	f.srv.gateState = func() dhcpgate.State { return dhcpgate.State{} }
	seedLC(t, f, h1, 20*day)
	if d := e.pass(t.Context()); d < time.Hour {
		t.Fatalf("wait %v", d)
	}
	if len(staleSet(t, f)) != 0 || len(notes(t, f.srv.store, "host-stale")) != 0 {
		t.Fatal("work done with the gate closed")
	}
	noDNSWork(t, f, fd)
	f.srv.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	e.pass(t.Context())
	if !staleSet(t, f)[h1] {
		t.Fatal("control: host not stale with the gate open")
	}
}

func TestEngineOutageDelaysStale(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	now := time.Now()
	if err := f.srv.store.OutageAdd(t.Context(), now.Add(-15*day), now.Add(-5*day), "test"); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	if len(staleSet(t, f)) != 0 || len(notes(t, f.srv.store, "host-stale")) != 0 {
		t.Fatal("marked stale despite a 10 day outage")
	}
	if _, err := f.srv.store.OutagePrune(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	if !staleSet(t, f)[h1] {
		t.Fatal("control: host not stale once the outage is pruned")
	}
}

func TestEngineLoweredThresholdActsAtOnce(t *testing.T) {
	f, e, _, h1, h2 := engineFx(t)
	f.srv.SetLifecycleKick(e.Kick)
	seedLC(t, f, h1, 8*day)
	seedLC(t, f, h2, 5*day)
	e.pass(t.Context())
	if len(staleSet(t, f)) != 0 {
		t.Fatal("stale at 14 days")
	}
	if c, b, _ := f.patchSettings(`"0"`, `{"stale_after_days":3}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	select {
	case <-e.kick:
	default:
		t.Fatal("patch did not kick the engine")
	}
	e.pass(t.Context())
	if s := staleSet(t, f); !s[h1] || !s[h2] {
		t.Fatalf("stale %v", s)
	}
}

func TestEngineRunKickAndStop(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	seedLC(t, f, h1, 20*day)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	e.Kick()
	e.Kick()
	deadline := time.Now().Add(5 * time.Second)
	for !staleSet(t, f)[h1] && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !staleSet(t, f)[h1] {
		t.Fatal("Run did not mark the host")
	}
	cancel()
	<-done
}

// brakeFx has six tracked hosts; the first n were last seen 20 days ago, the
// rest 1 day ago.
func brakeFx(t *testing.T, n int) (*leaseFx, *Engine, *fakeDNS, []string) {
	t.Helper()
	f, _, _ := watchFx(t)
	src := dnsWireHead + "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; ddns-hostname \"h1\"; "
	for i := 1; i <= 6; i++ {
		src += "host h" + string(rune('0'+i)) + " { hardware ethernet 00:11:22:33:44:5" + string(rune('0'+i)) + "; fixed-address 10.0.1." + string(rune('0'+i)) + "; } "
	}
	src += "}\n"
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return m, nil }
	fd := &fakeDNS{}
	f.srv.SetDNS(fd)
	f.srv.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	f.srv.watchReady.Store(true)
	now := time.Now()
	f.srv.nowFn = func() time.Time { return now }
	var ids []string
	for i := 1; i <= 6; i++ {
		id := resv(t, m, "h"+string(rune('0'+i))).ID
		ids = append(ids, id)
		ago := 1 * day
		if i <= n {
			ago = 20 * day
		}
		seedLC(t, f, id, ago)
	}
	return f, f.srv.NewLifecycleEngine(), fd, ids
}

func TestEngineStaleBrakeHolds(t *testing.T) {
	f, e, fd, _ := brakeFx(t, 4)
	e.pass(t.Context())
	e.pass(t.Context())
	if s := staleSet(t, f); len(s) != 0 {
		t.Fatalf("marked %v", s)
	}
	ns := notes(t, f.srv.store, "lifecycle-stale-held")
	if len(ns) != 1 || ns[0].Severity != "error" || !strings.HasPrefix(ns[0].Title, "4 of 6 reservations would go stale at once: held") {
		t.Fatalf("notes %+v", ns)
	}
	if len(notes(t, f.srv.store, "host-stale")) != 0 {
		t.Fatal("work done for held hosts")
	}
	noDNSWork(t, f, fd)
}

func TestEngineStaleBrakeBelowThreshold(t *testing.T) {
	f, e, _, _ := brakeFx(t, 3)
	e.pass(t.Context())
	if s := staleSet(t, f); len(s) != 3 {
		t.Fatalf("marked %v", s)
	}
	if len(notes(t, f.srv.store, "lifecycle-stale-held")) != 0 {
		t.Fatal("brake fired")
	}
}

func TestEngineStaleBrakeSkippedAfterSettingsChange(t *testing.T) {
	f, e, _, _ := brakeFx(t, 4)
	set := store.DefaultLifecycleSettings()
	set.StaleAfterDays = 30 // nothing stale yet
	cur, _ := f.srv.store.LifecycleSettingsGet(t.Context())
	if _, err := f.srv.store.LifecycleSettingsPut(t.Context(), set, cur.Version); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	if len(staleSet(t, f)) != 0 {
		t.Fatal("stale at 30 days")
	}
	cur, _ = f.srv.store.LifecycleSettingsGet(t.Context())
	set.StaleAfterDays = 14
	if _, err := f.srv.store.LifecycleSettingsPut(t.Context(), set, cur.Version); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	if s := staleSet(t, f); len(s) != 4 {
		t.Fatalf("marked %v", s)
	}
	if len(notes(t, f.srv.store, "lifecycle-stale-held")) != 0 {
		t.Fatal("brake fired")
	}
}

// settingsFailStore fails LifecycleSettingsGet from its second call on, so
// a pass computes its rows and then fails inside the brake.
type settingsFailStore struct {
	store.Store
	calls int
}

func (w *settingsFailStore) LifecycleSettingsGet(ctx context.Context) (store.LifecycleSettings, error) {
	w.calls++
	if w.calls >= 2 {
		return store.LifecycleSettings{}, errors.New("settings unreadable")
	}
	return w.Store.LifecycleSettingsGet(ctx)
}

func TestEngineStaleBrakeSettingsErrorHolds(t *testing.T) {
	f, e, fd, ids := brakeFx(t, 1)
	f.srv.store = &settingsFailStore{Store: f.srv.store}
	e.pass(t.Context())
	if s := staleSet(t, f); len(s) != 0 {
		t.Fatalf("marked %v", s)
	}
	if len(notes(t, f.srv.store, "host-stale")) != 0 {
		t.Fatal("work done for a held host")
	}
	noDNSWork(t, f, fd)
	_ = ids
}

func TestEngineNoPassBeforeLifecycleStart(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	ctx := t.Context()
	f.srv.watchReady.Store(false)
	seedLC(t, f, h1, 30*day)
	e.pass(ctx)
	if staleSet(t, f)[h1] {
		t.Fatal("host marked stale before LifecycleStart")
	}
	if err := f.srv.LifecycleStart(ctx); err != nil {
		t.Fatal(err)
	}
	e.pass(ctx)
	if !staleSet(t, f)[h1] {
		t.Fatal("host not stale after LifecycleStart")
	}
}

func TestEngineRetainsDaily(t *testing.T) {
	f, e, _, h1, _ := engineFx(t)
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 10
	seedLC(t, f, h1, 20*day)
	now := time.Now()
	f.srv.nowFn = func() time.Time { return now }
	ctx := t.Context()
	add := func(ago time.Duration) {
		st := now.Add(-ago)
		if err := f.srv.store.OutageAdd(ctx, st, st.Add(time.Hour), "r"); err != nil {
			t.Fatal(err)
		}
		if err := f.srv.store.OutageAdd(ctx, st.Add(3*time.Hour), st.Add(4*time.Hour), "r"); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		os, err := f.srv.store.Outages(ctx, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return len(os)
	}
	add(15 * day)
	e.pass(ctx)
	os, _ := f.srv.store.Outages(ctx, time.Time{})
	if len(os) != 1 || os[0].Reason != "compacted" {
		t.Fatalf("rows %+v", os)
	}
	add(12 * day)
	now = now.Add(time.Hour)
	e.pass(ctx)
	if n := count(); n != 3 {
		t.Fatalf("not run again: %d rows", n)
	}
	now = now.Add(24 * time.Hour)
	e.pass(ctx)
	if n := count(); n != 2 {
		t.Fatalf("after a day: %d rows", n)
	}
}
