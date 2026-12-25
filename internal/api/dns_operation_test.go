package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsclient/dnstest"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

const (
	rcodeRefused = 5

	h1MAC = "00:11:22:33:44:55"
	h2MAC = "00:11:22:33:44:66"

	staleReason     = "stale: not seen for 20 days — DNS records are being removed"
	restoringReason = "seen again — DNS records are being restored"
)

// dnsOpModel has h1 with DNS records and h2 with them when h2Named.
func dnsOpModel(t *testing.T, h2Named bool) *model.Model {
	t.Helper()
	name := ""
	if h2Named {
		name = `ddns-hostname "h2"; `
	}
	m, _, err := model.FromFileNoSemantic(dnsWireHead +
		"subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; " +
		"host h1 { hardware ethernet " + h1MAC + "; ddns-hostname \"h1\"; fixed-address 10.0.1.5; } " +
		"host h2 { hardware ethernet " + h2MAC + "; " + name + "fixed-address 10.0.1.6; } " +
		"range 10.0.2.10 10.0.2.20; }\n")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// dnsOpFx is the engine with the real store, DBOS and DNS runner on a DNS
// server of its own.
type dnsOpFx struct {
	*leaseFx
	e      *Engine
	m      *model.Model
	st     *store.SQLite
	dns    *dnstest.Server
	h1, h2 string

	applied atomic.Pointer[model.Model] // what f.srv.appliedFn gives

	writes atomic.Bool
	port   atomic.Int64
	skew   atomic.Int64 // added to the DNS runner's clock
	stop   func()       // ends the DNS runner and DBOS
}

func newDNSOpFx(t *testing.T, h2Named bool) *dnsOpFx {
	t.Helper()
	lf, e, _, _, _ := engineFx(t)
	f := &dnsOpFx{leaseFx: lf, e: e, m: dnsOpModel(t, h2Named), st: sqliteOf(lf.fixture),
		dns: dnstest.Start(t, "k.", "c2VjcmV0", "wired.example.", "0.10.in-addr.arpa.")}
	f.applied.Store(f.m)
	f.srv.appliedFn = func(context.Context) (*model.Model, error) { return f.applied.Load(), nil }
	f.h1, f.h2 = resv(t, f.m, "h1").ID, resv(t, f.m, "h2").ID
	f.writes.Store(true)
	f.port.Store(int64(f.dns.Port))
	f.start(t, f.srv, f.st)
	// Mooring writes, and so owns, the hosts' records.
	if _, err := f.st.DNSJobEnqueue(t.Context(), store.DNSJob{Kind: dnsrec.JobSweep, NotBefore: time.Now()}); err != nil {
		t.Fatal(err)
	}
	f.srv.dns.Wake()
	opWait(t, "the first sweep", func() bool { return f.jobs(t) == 0 })
	if !f.records("h1", "10.0.1.5") {
		t.Fatal("h1 has no records")
	}
	return f
}

// start is a process start on st: DBOS, the DNS runner and their wiring to
// srv. f.stop is its end.
func (f *dnsOpFx) start(t *testing.T, srv *Server, st *store.SQLite) {
	t.Helper()
	ready := make(chan struct{})
	ops, err := durable.Start(t.Context(), durable.Config{DB: st.DB(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Abandoned: func(context.Context, store.SQLTx, string) error { return nil },
		Follow:    map[string]durable.Follow{durable.KindHostDNS: {Ready: ready, Wait: srv.DNSRecordsWait, Close: srv.DNSRecordsClose, Closed: srv.DNSRecordsClosed}}})
	if err != nil {
		t.Fatal(err)
	}
	runner := &dnsrec.Runner{Store: st, Writes: f.writes.Load, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Applied:  func(ctx context.Context) (*model.Model, error) { return srv.appliedFn(ctx) },
		Exclude:  srv.StaleHosts,
		Settings: st.LifecycleSettingsGet,
		Now:      func() time.Time { return time.Now().Add(time.Duration(f.skew.Load())) },
		Client: func(_ semantic.ZoneConf, key dnsclient.Key) dnsrec.DNS {
			return &dnsclient.Client{Server: "127.0.0.1", Port: int(f.port.Load()), Key: key, Timeout: 2 * time.Second}
		}}
	srv.SetDNS(runner)
	srv.SetTransitions(ops, st)
	runner.Ended = srv.DNSJobEnded
	close(ready)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { runner.Run(ctx); close(done) }()
	stopped := false
	f.stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		<-done
		if err := ops.Stop(5 * time.Second); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(f.stop)
}

func opWait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 20s: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *dnsOpFx) jobs(t *testing.T) int {
	t.Helper()
	js, err := f.st.DNSJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(js)
}

// records reports whether the server holds the A and PTR of name at ip.
func (f *dnsOpFx) records(name, ip string) bool {
	last := ip[strings.LastIndexByte(ip, '.')+1:]
	return f.dns.Has(name+".wired.example.", "A", ip) &&
		f.dns.Has(last+".1.0.10.in-addr.arpa.", "PTR", name+".wired.example.")
}

func (f *dnsOpFx) noRecords(name string) bool {
	for _, z := range []string{"wired.example.", "0.10.in-addr.arpa."} {
		if slices.ContainsFunc(f.dns.Records(z), func(r dnsclient.Record) bool {
			return strings.HasPrefix(r.Name, name+".") || strings.HasPrefix(r.Value, name+".")
		}) {
			return false
		}
	}
	return true
}

// opStatuses are the statuses of the host's dns-records operations, oldest first.
func opStatuses(t *testing.T, st *store.SQLite, host string) []string {
	t.Helper()
	rows, err := st.DB().QueryContext(t.Context(),
		"SELECT status FROM operations WHERE kind = 'dns-records' AND subject = ? ORDER BY id", host)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func running(t *testing.T, st *store.SQLite) int {
	t.Helper()
	ops, err := st.OperationsRunning(t.Context(), store.OperationDNSRecords)
	if err != nil {
		t.Fatal(err)
	}
	return len(ops)
}

// openWorkflows counts the followed operations DBOS has not finished.
func openWorkflows(t *testing.T, st *store.SQLite) int {
	t.Helper()
	var n int
	if err := st.DB().QueryRowContext(t.Context(),
		"SELECT count(*) FROM workflow_status WHERE status = 'PENDING' AND name = 'host-dns'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// reasons are the host's lifecycle history reasons, oldest first.
func reasons(t *testing.T, st store.Store, host string) []string {
	t.Helper()
	es, err := st.ListHistory(t.Context(), store.HistoryQuery{Entity: host, Cause: "lifecycle", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range slices.Backward(es) {
		out = append(out, e.Reason)
	}
	return out
}

func wantReasons(t *testing.T, st store.Store, host string, want ...string) {
	t.Helper()
	if got := reasons(t, st, host); !slices.Equal(got, want) {
		t.Fatalf("reasons %q, want %q", got, want)
	}
}

func (f *dnsOpFx) goStale(t *testing.T) {
	t.Helper()
	seedLC(t, f.leaseFx, f.h1, 20*day)
	f.e.pass(t.Context())
	if !staleSet(t, f.leaseFx)[f.h1] {
		t.Fatal("h1 not marked stale")
	}
}

func (f *dnsOpFx) seen(t *testing.T, id, mac string) {
	t.Helper()
	if _, err := f.st.HostSeen(t.Context(), id, time.Now(), mac); err != nil {
		t.Fatal(err)
	}
	f.e.pass(t.Context())
	if staleSet(t, f.leaseFx)[id] {
		t.Fatal("mark not cleared")
	}
}

func (f *dnsOpFx) closed(t *testing.T) {
	t.Helper()
	opWait(t, "the operations end", func() bool { return running(t, f.st) == 0 && openWorkflows(t, f.st) == 0 })
}

// unreachable points the DNS runner at a port nothing listens on.
func (f *dnsOpFx) unreachable(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.port.Store(int64(l.Addr().(*net.TCPAddr).Port))
	l.Close()
}

// failedAll waits until every queued job has failed and backed off, so none is
// in flight.
func (f *dnsOpFx) failedAll(t *testing.T) {
	t.Helper()
	opWait(t, "the jobs fail", func() bool {
		js, err := f.st.DNSJobs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().Add(time.Duration(f.skew.Load()))
		return len(js) > 0 && !slices.ContainsFunc(js, func(j store.DNSJob) bool {
			return j.Attempts == 0 || !j.NotBefore.After(now)
		})
	})
}

// serverBack makes the server reachable and the failed jobs due.
func (f *dnsOpFx) serverBack() {
	f.port.Store(int64(f.dns.Port))
	f.skew.Store(int64(2 * time.Hour))
	f.srv.dns.Wake()
}

func TestDNSOpRemoved(t *testing.T) {
	f := newDNSOpFx(t, false)
	hub := events.NewHub()
	f.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	f.unreachable(t) // so the events of the mark are read before those of the close
	f.goStale(t)
	f.failedAll(t)
	for len(ch) > 0 {
		<-ch
	}
	f.serverBack()
	select {
	case ev := <-ch:
		if ev.Name != "lifecycle" || fmt.Sprint(ev.Data) != fmt.Sprint(map[string]any{"ids": []string{f.h1}}) {
			t.Fatalf("event %s %v", ev.Name, ev.Data)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no lifecycle event after the close")
	}
	f.closed(t)
	if !f.noRecords("h1") {
		t.Fatalf("records left: %v", f.dns.Records("wired.example."))
	}
	wantReasons(t, f.st, f.h1, staleReason, "DNS records removed")
	ns := notes(t, f.st, "host-stale")
	if len(ns) != 1 || ns[0].Title != "h1 not seen for 20 days: its DNS records are being removed" {
		t.Fatalf("notes %+v", ns)
	}
	if ns := notes(t, f.st, "host-dns-left"); len(ns) != 0 {
		t.Fatalf("notes %+v", ns)
	}
	if got := opStatuses(t, f.st, f.h1); !slices.Equal(got, []string{store.OperationDone}) {
		t.Fatalf("operations %v", got)
	}
}

// wantLeft expects both records of h1 reported as left, with why, on the
// history, in one notification on the hub, and still on the server.
func (f *dnsOpFx) wantLeft(t *testing.T, why string) {
	t.Helper()
	got := reasons(t, f.st, f.h1)
	if len(got) != 2 || got[0] != staleReason ||
		!strings.HasPrefix(got[1], "DNS records not all removed, 2 left: A h1.wired.example. → 10.0.1.5: ") ||
		!strings.Contains(got[1], "; PTR 5.1.0.10.in-addr.arpa. → h1.wired.example.: ") ||
		strings.Count(got[1], why) != 2 {
		t.Fatalf("reasons %q", got)
	}
	ns := notes(t, f.st, "host-dns-left")
	if len(ns) != 1 || ns[0].Severity != "warning" || ns[0].Entity != f.h1 ||
		ns[0].Title != "h1 is stale, but 2 of its DNS records are left" {
		t.Fatalf("notes %+v", ns)
	}
	d := decodeBytes(t, string(ns[0].Detail))
	if d["host_id"] != f.h1 || d["host"] != "h1" || len(d["left"].([]any)) != 2 {
		t.Fatalf("detail %s", ns[0].Detail)
	}
	if !f.records("h1", "10.0.1.5") {
		t.Fatal("records gone from the server")
	}
}

func TestDNSOpWritesOff(t *testing.T) {
	f := newDNSOpFx(t, false)
	hub := events.NewHub()
	f.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	f.writes.Store(false)
	f.goStale(t)
	f.closed(t)
	f.wantLeft(t, "would remove ")
	published := 0
	opWait(t, "the close's notification on the hub", func() bool {
		for len(ch) > 0 {
			if ev := <-ch; ev.Name == "notification" && strings.Contains(fmt.Sprint(ev.Data), "host-dns-left") {
				published++
			}
		}
		return published > 0
	})
}

func TestDNSOpRefused(t *testing.T) {
	f := newDNSOpFx(t, false)
	f.dns.SetUpdateRcode(rcodeRefused)
	f.goStale(t)
	f.closed(t)
	f.wantLeft(t, "REFUSED")
}

func TestDNSOpServerBack(t *testing.T) {
	f := newDNSOpFx(t, false)
	f.unreachable(t)
	f.goStale(t)
	f.failedAll(t)
	if got := opStatuses(t, f.st, f.h1); !slices.Equal(got, []string{store.OperationRunning}) {
		t.Fatalf("operations %v", got)
	}
	wantReasons(t, f.st, f.h1, staleReason)
	f.serverBack()
	f.closed(t)
	wantReasons(t, f.st, f.h1, staleReason, "DNS records removed")
}

func TestDNSOpSeenAgain(t *testing.T) {
	f := newDNSOpFx(t, false)
	f.unreachable(t)
	f.goStale(t)
	f.failedAll(t)
	f.seen(t, f.h1, h1MAC)
	want := []string{store.OperationCancelled, store.OperationRunning}
	if got := opStatuses(t, f.st, f.h1); !slices.Equal(got, want) {
		t.Fatalf("operations %v, want %v", got, want)
	}
	f.failedAll(t) // the merged jobs were tried at once
	// The cancelled one ends now, not when some job ends.
	opWait(t, "the cancelled operation's workflow ends", func() bool { return openWorkflows(t, f.st) == 1 })
	f.serverBack()
	f.closed(t)
	wantReasons(t, f.st, f.h1, staleReason, restoringReason, "DNS records restored")
	if !f.records("h1", "10.0.1.5") {
		t.Fatal("records not on the server")
	}
	if ns := notes(t, f.st, "host-active-again"); len(ns) != 1 || ns[0].Title != "h1 is active again: its DNS records are being restored" {
		t.Fatalf("notes %+v", ns)
	}
}

// watchWait signals that an operation is about to wait for its jobs.
func (f *dnsOpFx) watchWait() <-chan struct{} {
	waiting := make(chan struct{}, 1)
	f.srv.dnsOps.waitHook = func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	}
	return waiting
}

func reached(t *testing.T, waiting <-chan struct{}) {
	t.Helper()
	select {
	case <-waiting:
	case <-time.After(20 * time.Second):
		t.Fatal("the operation does not wait")
	}
}

func TestDNSOpRestart(t *testing.T) {
	t.Run("while waiting", func(t *testing.T) {
		f := newDNSOpFx(t, false)
		f.unreachable(t)
		waiting := f.watchWait()
		f.goStale(t)
		f.failedAll(t)
		reached(t, waiting) // the stop comes while it waits, not before
		f.stop()
		f.start(t, f.srv, f.st)
		f.serverBack()
		f.closed(t)
		wantReasons(t, f.st, f.h1, staleReason, "DNS records removed")
	})
	t.Run("copy after the save", func(t *testing.T) {
		f := newDNSOpFx(t, false)
		f.unreachable(t)
		waiting := f.watchWait()
		f.goStale(t)
		reached(t, waiting)
		dir := crashDir(t)
		copyDB(t, f.st.DB(), dir)
		f.stop()
		st, err := store.Open(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		srv := NewServer(Config{}, st, &draft.Pipeline{Store: st}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
		srv.appliedFn = f.srv.appliedFn
		f.port.Store(int64(f.dns.Port))
		f.skew.Store(int64(2 * time.Hour))
		f.start(t, srv, st)
		opWait(t, "the copy's operation ends", func() bool { return running(t, st) == 0 && openWorkflows(t, st) == 0 })
		wantReasons(t, st, f.h1, staleReason, "DNS records removed")
	})
}

func TestDNSOpNoZones(t *testing.T) {
	f := newDNSOpFx(t, false) // h2 has no DNS records
	seedLC(t, f.leaseFx, f.h2, 20*day)
	f.e.pass(t.Context())
	f.seen(t, f.h2, h2MAC)
	wantReasons(t, f.st, f.h2, "stale: not seen for 20 days", "seen again")
	if ns := notes(t, f.st, "host-stale"); len(ns) != 1 || ns[0].Title != "h2 not seen for 20 days" {
		t.Fatalf("notes %+v", ns)
	}
	if ns := notes(t, f.st, "host-active-again"); len(ns) != 1 || ns[0].Title != "h2 is active again" {
		t.Fatalf("notes %+v", ns)
	}
	if got := opStatuses(t, f.st, f.h2); len(got) != 0 || f.jobs(t) != 0 {
		t.Fatalf("operations %v, %d jobs", got, f.jobs(t))
	}
}

func TestDNSOpTwoHosts(t *testing.T) {
	f := newDNSOpFx(t, true)
	f.unreachable(t)
	seedLC(t, f.leaseFx, f.h1, 20*day)
	seedLC(t, f.leaseFx, f.h2, 20*day)
	f.e.pass(t.Context())
	if n := running(t, f.st); n != 2 {
		t.Fatalf("%d operations running", n)
	}
	f.failedAll(t) // both wait
	f.serverBack()
	f.closed(t)
	for _, id := range []string{f.h1, f.h2} {
		wantReasons(t, f.st, id, staleReason, "DNS records removed")
	}
	if !f.noRecords("h1") || !f.noRecords("h2") {
		t.Fatal("records left")
	}
}

// sqlTransitions saves a transition and its operation without following it.
type sqlTransitions struct{ st *store.SQLite }

func (s sqlTransitions) Again(string, string, int, durable.Save) error { return nil }

func (s sqlTransitions) Begin(_, _ string, save durable.Save) error {
	tx, err := s.st.DB().BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := save(context.Background(), tx); err != nil {
		return err
	}
	return tx.Commit()
}

// unfollowed is h1 gone stale with an operation nothing follows and no DNS
// worker: the test decides when the jobs end and the operation closes.
func unfollowed(t *testing.T) (*leaseFx, *store.SQLite, string, string) {
	t.Helper()
	f, e, _, h1, _ := engineFx(t)
	st := sqliteOf(f.fixture)
	f.srv.SetTransitions(sqlTransitions{st}, st)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	ops, err := st.OperationsRunning(t.Context(), store.OperationDNSRecords)
	if err != nil || len(ops) != 1 {
		t.Fatalf("operations %+v, %v", ops, err)
	}
	return f, st, h1, ops[0].ID
}

func endJobs(t *testing.T, st *store.SQLite) {
	t.Helper()
	js, err := st.DNSJobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range js {
		if err := st.DNSJobDone(t.Context(), j.ID, j.Rev); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDNSRecordsWaitNoLostWake(t *testing.T) {
	f, st, _, id := unfollowed(t)
	f.srv.dnsOps.waitHook = func() { // the jobs end between the read and the wait
		f.srv.dnsOps.waitHook = nil
		endJobs(t, st)
		f.srv.DNSJobEnded()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := f.srv.DNSRecordsWait(ctx, id); err != nil {
		t.Fatal(err)
	}
}

// inTx runs run in a transaction of its own and commits it, or not.
func inTx(t *testing.T, st *store.SQLite, commit bool, run func(store.SQLTx) error) {
	t.Helper()
	tx, err := st.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := run(tx); err != nil {
		t.Fatal(err)
	}
	if commit {
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

func notified(ch <-chan events.Event) (n int) {
	for len(ch) > 0 {
		if ev := <-ch; ev.Name == "notification" {
			n++
		}
	}
	return n
}

// closeFx is unfollowed with records left to report and the hub watched.
func closeFx(t *testing.T) (*leaseFx, *store.SQLite, string, string, <-chan events.Event) {
	t.Helper()
	f, st, h1, id := unfollowed(t)
	if err := st.DNSOwnedSet(t.Context(), "wired.example.", []store.DNSOwned{
		{Zone: "wired.example.", Name: "h1.wired.example.", Type: "A", Value: "10.0.1.5", HostID: h1}}); err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub()
	f.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	t.Cleanup(cancel)
	return f, st, h1, id, ch
}

// TestDNSRecordsCloseRepeat: a run after the committed one writes nothing and
// keeps what is still to publish.
func TestDNSRecordsCloseRepeat(t *testing.T) {
	f, st, h1, id, ch := closeFx(t)
	closeOp := func(tx store.SQLTx) error { return f.srv.DNSRecordsClose(t.Context(), tx, id) }
	inTx(t, st, true, closeOp)
	inTx(t, st, true, closeOp)
	f.srv.DNSRecordsClosed(id)
	f.srv.DNSRecordsClosed(id)
	if n := notified(ch); n != 1 {
		t.Fatalf("%d notifications published", n)
	}
	wantReasons(t, st, h1, staleReason, "DNS records not all removed, 1 left: A h1.wired.example. → 10.0.1.5")
	ns := notes(t, st, "host-dns-left")
	if len(ns) != 1 || ns[0].Title != "h1 is stale, but 1 of its DNS records is left" {
		t.Fatalf("notes %+v", ns)
	}
}

// TestDNSRecordsCloseRolledBack: the notification of a close that was rolled
// back is not published.
func TestDNSRecordsCloseRolledBack(t *testing.T) {
	f, st, h1, id, ch := closeFx(t)
	closeOp := func(tx store.SQLTx) error { return f.srv.DNSRecordsClose(t.Context(), tx, id) }
	inTx(t, st, false, closeOp)
	// The host changes before the retry: the operation is cancelled.
	if _, err := st.HostTransitionApply(t.Context(), store.HostTransition{HostID: h1}); err != nil {
		t.Fatal(err)
	}
	inTx(t, st, true, closeOp)
	f.srv.DNSRecordsClosed(id)
	if n := notified(ch); n != 0 {
		t.Fatalf("%d notifications published", n)
	}
}

func TestOutcomeTexts(t *testing.T) {
	four := []string{"a", "b", "c", "d"}
	for _, c := range []struct {
		action        string
		left          []string
		reason, title string
	}{
		{recordsRemove, nil, "DNS records removed", ""},
		{recordsRestore, nil, "DNS records restored", ""},
		{recordsRemove, four, "DNS records not all removed, 4 left: a; b; c; …", "H is stale, but 4 of its DNS records are left"},
		{recordsRestore, four[:3], "DNS records not all restored, 3 missing: a; b; c", "H: 3 of its DNS records are missing"},
		{recordsRestore, four[:1], "DNS records not all restored, 1 missing: a", "H: 1 of its DNS records is missing"},
	} {
		reason, title := outcomeTexts(store.DNSRecordsState{Action: c.action, Host: "H"}, c.left)
		if reason != c.reason || title != c.title {
			t.Errorf("%s %v: %q, %q", c.action, c.left, reason, title)
		}
	}
}
