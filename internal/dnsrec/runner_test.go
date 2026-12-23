package dnsrec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

const rSecret = "cnVubmVyLXNlY3JldC1ydW5uZXItc2VjcmV0"

const rConf = "ddns-update-style standard;\nupdate-static-leases on;\n" +
	"key rk { algorithm hmac-sha256; secret \"" + rSecret + "\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key rk; }\n" +
	"zone 30.168.192.in-addr.arpa. { primary 192.0.2.1; key rk; }\n" +
	"subnet 192.168.30.0 netmask 255.255.255.0 { ddns-domainname \"wired.example\"; ddns-hostname \"h1\"; " +
	"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 192.168.30.10; } }\n"

const rConfNoRev = "ddns-update-style standard;\nupdate-static-leases on;\n" +
	"key rk { algorithm hmac-sha256; secret \"" + rSecret + "\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key rk; }\n" +
	"subnet 192.168.30.0 netmask 255.255.255.0 { ddns-domainname \"wired.example\"; ddns-hostname \"h1\"; " +
	"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 192.168.30.10; } }\n"

const (
	zFwd = "wired.example."
	zRev = "30.168.192.in-addr.arpa."
	pTR  = "10.30.168.192.in-addr.arpa."
)

var rNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type fakeDNS struct {
	mu      sync.Mutex
	recs    map[string][]dnsclient.Record // zone -> records
	updates int
	xferErr error
	xfers   int
	updErrs []error // popped one per Update call; nil entry: proceed
	queries []string
	onXfer  func() // called by Transfer, outside the lock
}

func newFake() *fakeDNS { return &fakeDNS{recs: map[string][]dnsclient.Record{}} }

func (f *fakeDNS) put(zone string, r dnsclient.Record) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recs[zone] = append(f.recs[zone], r)
}

func (f *fakeDNS) all() []dnsclient.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []dnsclient.Record
	for _, rs := range f.recs {
		out = append(out, rs...)
	}
	return out
}

func (f *fakeDNS) Transfer(_ context.Context, zone string) ([]dnsclient.Record, error) {
	if f.onXfer != nil {
		f.onXfer()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.xfers++
	if f.xferErr != nil {
		return nil, f.xferErr
	}
	return append([]dnsclient.Record(nil), f.recs[zone]...), nil
}

func (f *fakeDNS) Query(_ context.Context, name, typ string) ([]dnsclient.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, name+"|"+typ)
	var out []dnsclient.Record
	for _, rs := range f.recs {
		for _, x := range rs {
			if x.Name == name && x.Type == typ {
				out = append(out, x)
			}
		}
	}
	return out, nil
}

func same(a, b dnsclient.Record) bool {
	return a.Name == b.Name && a.Type == b.Type && a.Value == b.Value
}

func (f *fakeDNS) Update(_ context.Context, ch dnsclient.Change) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates++
	if len(f.updErrs) > 0 {
		e := f.updErrs[0]
		f.updErrs = f.updErrs[1:]
		if e != nil {
			return e
		}
	}
	rs := f.recs[ch.Zone]
	for _, a := range ch.Absent {
		for _, x := range rs {
			if x.Name == a.Name && x.Type == a.Type {
				return dnsclient.ErrPrereq
			}
		}
	}
	// RFC 2136 §2.4.2: Present names the whole RRset at its name+type.
	want := map[[2]string]map[string]bool{}
	for _, p := range ch.Present {
		k := [2]string{p.Name, p.Type}
		if want[k] == nil {
			want[k] = map[string]bool{}
		}
		want[k][p.Value] = true
	}
	for k, vals := range want {
		got := map[string]bool{}
		for _, x := range rs {
			if x.Name == k[0] && x.Type == k[1] {
				got[x.Value] = true
			}
		}
		if len(got) != len(vals) {
			return dnsclient.ErrPrereq
		}
		for v := range vals {
			if !got[v] {
				return dnsclient.ErrPrereq
			}
		}
	}
	for _, d := range ch.Delete {
		var keep []dnsclient.Record
		for _, x := range rs {
			if !same(x, d) {
				keep = append(keep, x)
			}
		}
		rs = keep
	}
	rs = append(rs, ch.Add...)
	f.recs[ch.Zone] = rs
	return nil
}

type rig struct {
	st     store.Store
	fake   *fakeDNS
	r      *Runner
	gate   atomic.Bool
	writes atomic.Bool
	logs   *bytes.Buffer
	hub    *events.Hub
	m      *model.Model
}

func newRig(t *testing.T, conf string, writes bool) *rig {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m, _, err := model.FromFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	g := &rig{m: m, st: st, fake: newFake(), logs: &bytes.Buffer{}, hub: events.NewHub()}
	g.gate.Store(true)
	g.writes.Store(writes)
	g.r = &Runner{
		Store:    st,
		Applied:  func(context.Context) (*model.Model, error) { return m, nil },
		GateOpen: g.gate.Load,
		Client:   func(semantic.ZoneConf, dnsclient.Key) DNS { return g.fake },
		Writes:   g.writes.Load,
		Hub:      g.hub,
		Log:      slog.New(slog.NewTextHandler(&lockedBuf{b: g.logs}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:      func() time.Time { return rNow },
	}
	return g
}

type lockedBuf struct{ b *bytes.Buffer }

var logMu sync.Mutex

func (l *lockedBuf) Write(p []byte) (int, error) {
	logMu.Lock()
	defer logMu.Unlock()
	return l.b.Write(p)
}

func (g *rig) logText() string {
	logMu.Lock()
	defer logMu.Unlock()
	return g.logs.String()
}

// runOne enqueues a full sweep and runs the worker until the queue holds no
// due job and the sweep ran.
func (g *rig) runOne(t *testing.T) { g.runJob(t, JobSweep, "", "") }

func (g *rig) runJob(t *testing.T, kind, target, actor string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	sub, unsub := g.hub.Subscribe()
	defer unsub()
	if _, err := g.r.Enqueue(ctx, kind, target, actor, rNow); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sub:
	case <-time.After(5 * time.Second):
		t.Fatal("no dns event")
	}
	time.Sleep(20 * time.Millisecond)
}

func (g *rig) findings(t *testing.T) []store.DNSFinding {
	t.Helper()
	fs, err := g.st.DNSFindings(context.Background(), store.DNSFindingQuery{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func (g *rig) history(t *testing.T) []store.HistoryEntry {
	t.Helper()
	hs, err := g.st.ListHistory(context.Background(), store.HistoryQuery{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return hs
}

func kinds(fs []store.DNSFinding) string {
	var s []string
	for _, f := range fs {
		s = append(s, f.Kind)
	}
	return strings.Join(s, ",")
}

func TestSweepWritesMissing(t *testing.T) {
	g := newRig(t, rConf, true)
	g.runOne(t)
	if n := len(g.fake.all()); n != 2 {
		t.Fatalf("fake holds %d records: %v", n, g.fake.all())
	}
	hs := g.history(t)
	if len(hs) != 2 {
		t.Fatalf("history %d", len(hs))
	}
	kk := map[string]bool{}
	for _, h := range hs {
		if h.By != "automatic" || h.Actor != "mooring" || h.Cause != "dns" || h.Action != "created" || h.Reason != ReasonMissing {
			t.Fatalf("entry %+v", h)
		}
		if h.Entity == "" || len(h.IPs) != 1 || h.IPs[0] != "192.168.30.10" || len(h.After) == 0 {
			t.Fatalf("entry %+v", h)
		}
		kk[h.Kind] = true
	}
	if !kk["dns-a"] || !kk["dns-ptr"] {
		t.Fatalf("kinds %v", kk)
	}
	fs := g.findings(t)
	if len(fs) != 2 || fs[0].Kind != ReasonMissing || fs[1].Kind != ReasonMissing {
		t.Fatalf("findings %s", kinds(fs))
	}
	own := 0
	for _, z := range []string{zFwd, zRev} {
		o, _ := g.st.DNSOwned(context.Background(), z)
		own += len(o)
	}
	if own != 2 {
		t.Fatalf("owned %d", own)
	}
	if js, _ := g.st.DNSJobs(context.Background()); len(js) != 0 {
		t.Fatalf("jobs %v", js)
	}
}

// TestSweepWritesFlips: the Writes func is read at each run, so flipping its
// result between two runs changes whether a write is sent.
func TestSweepWritesFlips(t *testing.T) {
	g := newRig(t, rConf, false)
	g.runOne(t)
	if g.fake.updates != 0 {
		t.Fatalf("updates %d with writes off", g.fake.updates)
	}
	g.writes.Store(true)
	g.runOne(t)
	if g.fake.updates == 0 || len(g.fake.all()) != 2 {
		t.Fatalf("updates %d records %v after flip", g.fake.updates, g.fake.all())
	}
}

func TestSweepWritesOff(t *testing.T) {
	g := newRig(t, rConf, false)
	g.runOne(t)
	if g.fake.updates != 0 {
		t.Fatalf("updates %d", g.fake.updates)
	}
	fs := g.findings(t)
	if len(fs) != 2 || fs[0].Kind != FindingWouldWrite || fs[1].Kind != FindingWouldWrite {
		t.Fatalf("findings %s", kinds(fs))
	}
	if !strings.Contains(fs[0].Detail+fs[1].Detail, "would write A h1.wired.example. → 192.168.30.10") {
		t.Fatalf("detail %q %q", fs[0].Detail, fs[1].Detail)
	}
	if len(g.history(t)) != 0 {
		t.Fatal("history written")
	}
}

func TestGateClosed(t *testing.T) {
	g := newRig(t, rConf, true)
	g.gate.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	if _, err := g.r.Enqueue(ctx, JobSweep, "", "", rNow); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if js, _ := g.st.DNSJobs(ctx); len(js) != 1 {
		t.Fatalf("jobs %d", len(js))
	}
	if g.fake.xfers != 0 {
		t.Fatal("transfer with gate closed")
	}
	g.gate.Store(true)
	g.r.GateChanged(true)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if js, _ := g.st.DNSJobs(ctx); len(js) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("job not done after gate opened")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUnreachable(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.xferErr = errors.New("dial tcp 192.0.2.1:53: i/o timeout")
	g.runOne(t)
	js, _ := g.st.DNSJobs(context.Background())
	if len(js) != 1 || js[0].Attempts != 1 || js[0].LastError == "" || !js[0].NotBefore.Equal(rNow.Add(time.Minute)) {
		t.Fatalf("jobs %+v", js)
	}
	fs := g.findings(t)
	if len(fs) == 0 || fs[0].Kind != FindingZoneUnreachable || !strings.Contains(fs[0].Detail, "i/o timeout") {
		t.Fatalf("findings %s", kinds(fs))
	}
	if !strings.Contains(g.logText(), "level=WARN") || !strings.Contains(g.logText(), "dns job failed") {
		t.Fatalf("no WARN: %s", g.logText())
	}
}

func TestRename(t *testing.T) {
	g := newRig(t, rConf, true)
	ctx := context.Background()
	a := dnsclient.Record{Name: "old.wired.example.", Type: "A", Value: "192.168.30.10", TTL: 3600}
	p := dnsclient.Record{Name: pTR, Type: "PTR", Value: "old.wired.example.", TTL: 3600}
	g.fake.put(zFwd, a)
	g.fake.put(zRev, p)
	if err := g.st.DNSOwnedSet(ctx, zFwd, []store.DNSOwned{{Zone: zFwd, Name: a.Name, Type: "A", Value: a.Value}}); err != nil {
		t.Fatal(err)
	}
	if err := g.st.DNSOwnedSet(ctx, zRev, []store.DNSOwned{{Zone: zRev, Name: p.Name, Type: "PTR", Value: p.Value}}); err != nil {
		t.Fatal(err)
	}
	g.runOne(t)
	got := map[string]bool{}
	for _, r := range g.fake.all() {
		got[r.Type+" "+r.Name+" "+r.Value] = true
	}
	if len(got) != 2 || !got["A h1.wired.example. 192.168.30.10"] || !got["PTR "+pTR+" h1.wired.example."] {
		t.Fatalf("fake %v", got)
	}
	deleted := false
	for _, h := range g.history(t) {
		if h.Action == "deleted" && h.Name == "old.wired.example." && h.Kind == "dns-a" && h.Reason == ReasonLeftover {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("no deleted entry: %+v", g.history(t))
	}
}

func TestSecretNeverLeaks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		writes bool
		err    error
	}{{"on", true, nil}, {"off", false, nil}, {"unreachable", true, errors.New("boom")}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t, rConf, tc.writes)
			g.fake.xferErr = tc.err
			sub, unsub := g.hub.Subscribe()
			defer unsub()
			var evs []string
			g.runOne(t)
		drain:
			for {
				select {
				case e := <-sub:
					evs = append(evs, fmt.Sprintf("%v", e))
				default:
					break drain
				}
			}
			all := g.logText() + strings.Join(evs, "\n")
			for _, f := range g.findings(t) {
				all += fmt.Sprintf("%+v", f)
			}
			for _, h := range g.history(t) {
				all += fmt.Sprintf("%+v %s %s", h, h.Before, h.After)
			}
			js, _ := g.st.DNSJobs(context.Background())
			all += fmt.Sprintf("%+v", js)
			if strings.Contains(all, rSecret) || strings.Contains(all, "cnVubmVy") {
				t.Fatal("secret leaked")
			}
		})
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	g := newRig(t, rConf, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.r.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return")
	}
}

func TestStatus(t *testing.T) {
	g := newRig(t, rConf, true)
	g.runOne(t)
	st := g.r.Status()
	if len(st.Zones) != 2 || st.Zones[0].Name != zRev && st.Zones[0].Name != zFwd {
		t.Fatalf("status %+v", st)
	}
	for _, z := range st.Zones {
		if z.Mode != "transfer" || z.Updates != "conditional" || !z.LastCheck.Equal(rNow) || z.LastError != "" {
			t.Fatalf("zone %+v", z)
		}
	}
	if !st.LastSweep.Equal(rNow) {
		t.Fatalf("last sweep %v", st.LastSweep)
	}
}

type doneFails struct{ store.Store }

func (doneFails) DNSJobDone(context.Context, string, int) error { return errors.New("disk full") }

func TestNoHotLoopOnStoreError(t *testing.T) {
	g := newRig(t, rConf, false)
	g.r.Store = doneFails{g.st}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	if _, err := g.r.Enqueue(ctx, JobSweep, "", "", rNow); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	g.fake.mu.Lock()
	n := g.fake.xfers
	g.fake.mu.Unlock()
	if n != 2 { // one sweep = one transfer per zone, exactly once
		t.Fatalf("transfers = %d, want 2", n)
	}
}

type cancelOnUpdate struct {
	*fakeDNS
	cancel context.CancelFunc
}

func (c cancelOnUpdate) Update(ctx context.Context, ch dnsclient.Change) error {
	err := c.fakeDNS.Update(ctx, ch)
	c.cancel()
	return err
}

func TestBookkeepingSurvivesCancel(t *testing.T) {
	g := newRig(t, rConf, true)
	ctx, cancel := context.WithCancel(context.Background())
	g.r.Client = func(semantic.ZoneConf, dnsclient.Key) DNS { return cancelOnUpdate{g.fake, cancel} }
	done := make(chan struct{})
	go func() { g.r.Run(ctx); close(done) }()
	if _, err := g.r.Enqueue(ctx, JobSweep, "", "", rNow); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if len(g.history(t)) == 0 {
		t.Fatal("history lost")
	}
	if fs := g.findings(t); len(fs) == 0 || fs[0].Kind != ReasonMissing {
		t.Fatalf("findings %s", kinds(fs))
	}
}

var rPTR = dnsclient.Record{Name: pTR, Type: "PTR", Value: "h1.wired.example.", TTL: 3600}

func hasRec(g *rig, name, typ string) bool {
	for _, r := range g.fake.all() {
		if r.Name == name && r.Type == typ {
			return true
		}
	}
	return false
}

func zoneStatus(g *rig, name string) ZoneStatus {
	for _, z := range g.r.Status().Zones {
		if z.Name == name {
			return z
		}
	}
	return ZoneStatus{}
}

func TestPrereqRetrySucceeds(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.put(zRev, rPTR)
	g.fake.updErrs = []error{dnsclient.ErrPrereq}
	g.runOne(t)
	if !hasRec(g, "h1.wired.example.", "A") || g.fake.updates != 2 {
		t.Fatalf("recs %v updates %d", g.fake.all(), g.fake.updates)
	}
	if hs := g.history(t); len(hs) != 1 {
		t.Fatalf("history %d", len(hs))
	}
	for _, f := range g.findings(t) {
		if f.Kind == FindingChangedMeanwhile {
			t.Fatal("changed_meanwhile")
		}
	}
}

func TestPrereqTwiceChangedMeanwhile(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.put(zRev, rPTR)
	g.fake.updErrs = []error{dnsclient.ErrPrereq, dnsclient.ErrPrereq}
	g.runOne(t)
	if g.fake.updates != 2 {
		t.Fatalf("updates %d", g.fake.updates)
	}
	fs := g.findings(t)
	if len(fs) != 1 || fs[0].Kind != FindingChangedMeanwhile ||
		fs[0].Detail != "dhcpd or someone changed A h1.wired.example. meanwhile; not overwritten" {
		t.Fatalf("findings %+v", fs)
	}
	if len(g.history(t)) != 0 {
		t.Fatal("history written")
	}
	if !strings.Contains(g.logText(), "level=WARN") {
		t.Fatal("no WARN")
	}
}

func TestTransferRefusedPerName(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.xferErr = dnsclient.ErrTransferRefused
	g.fake.put(zFwd, dnsclient.Record{Name: "stray.wired.example.", Type: "A", Value: "192.168.30.99", TTL: 60})
	g.runOne(t)
	if len(g.fake.queries) == 0 || !hasRec(g, "h1.wired.example.", "A") || !hasRec(g, pTR, "PTR") {
		t.Fatalf("queries %v recs %v", g.fake.queries, g.fake.all())
	}
	var tr int
	for _, f := range g.findings(t) {
		switch f.Kind {
		case FindingTransferRefused:
			tr++
		case ReasonUnattributed:
			t.Fatal("unattributed in per-name mode")
		}
	}
	if tr != 2 {
		t.Fatalf("transfer_refused %d", tr)
	}
	if z := zoneStatus(g, zFwd); z.Mode != "per-name" {
		t.Fatalf("status %+v", z)
	}
	if js, _ := g.st.DNSJobs(context.Background()); len(js) != 0 {
		t.Fatalf("jobs %v", js)
	}
}

func TestUnsupportedUnconditional(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.put(zRev, rPTR)
	g.fake.updErrs = []error{dnsclient.ErrUnsupported}
	g.runOne(t)
	if !hasRec(g, "h1.wired.example.", "A") {
		t.Fatalf("recs %v", g.fake.all())
	}
	if z := zoneStatus(g, zFwd); z.Updates != "unconditional" {
		t.Fatalf("status %+v", z)
	}
	if len(g.history(t)) != 1 {
		t.Fatalf("history %d", len(g.history(t)))
	}
}

func TestHostJob(t *testing.T) {
	conf := strings.Replace(rConf, "} }\n", "}\n host h2 { hardware ethernet 00:11:22:33:44:66; fixed-address 192.168.30.11; ddns-hostname \"h2\"; } }\n", 1)
	g := newRig(t, conf, true)
	ds, _, err := semantic.DNSDesired(g.m)
	if err != nil {
		t.Fatal(err)
	}
	var h1 string
	for _, d := range ds {
		if d.Record.Name == "h1.wired.example." {
			h1 = d.HostID
		}
	}
	if h1 == "" || len(ds) != 4 {
		t.Fatalf("desired %v", ds)
	}
	ctx := context.Background()
	pre := []store.DNSOwned{{Zone: zFwd, Name: "h2.wired.example.", Type: "A", Value: "192.168.30.11", HostID: "other"}}
	if err := g.st.DNSOwnedSet(ctx, zFwd, pre); err != nil {
		t.Fatal(err)
	}
	g.runJob(t, JobHost, h1, "")
	if !hasRec(g, "h1.wired.example.", "A") || !hasRec(g, pTR, "PTR") || hasRec(g, "h2.wired.example.", "A") {
		t.Fatalf("recs %v", g.fake.all())
	}
	for _, q := range g.fake.queries {
		if strings.Contains(q, "h2") || strings.HasPrefix(q, "11.") {
			t.Fatalf("queried %s", q)
		}
	}
	if len(g.fake.queries) == 0 {
		t.Fatal("no queries")
	}
	got, _ := g.st.DNSOwned(ctx, zFwd)
	if len(got) != 1 || got[0] != pre[0] {
		t.Fatalf("owned %v", got)
	}
	if g.fake.xfers != 0 {
		t.Fatal("transfer in host job")
	}
}

func removeRig(t *testing.T) (*rig, store.DNSFinding) {
	g := newRig(t, rConf, true)
	f, err := g.st.DNSFindingUpsert(context.Background(), store.DNSFinding{Zone: zFwd, Name: "stray.wired.example.",
		Type: "A", Value: "192.168.30.99", Kind: ReasonUnattributed, FirstSeen: rNow, LastSeen: rNow})
	if err != nil {
		t.Fatal(err)
	}
	return g, f
}

func TestRemoveJob(t *testing.T) {
	g, f := removeRig(t)
	g.fake.put(zFwd, dnsclient.Record{Name: f.Name, Type: "A", Value: f.Value, TTL: 60})
	g.runJob(t, JobRemove, f.ID, "tok-1")
	if hasRec(g, f.Name, "A") {
		t.Fatal("record still there")
	}
	got, _ := g.st.DNSFindingGet(context.Background(), f.ID)
	if got.ResolvedAt == nil {
		t.Fatal("finding open")
	}
	hs := g.history(t)
	if len(hs) != 1 || hs[0].By != "manual" || hs[0].Actor != "tok-1" || hs[0].Action != "deleted" ||
		hs[0].Reason != "removed_by_user" || hs[0].Entity != f.ID {
		t.Fatalf("history %+v", hs)
	}
}

func TestRemoveJobRefusesGlue(t *testing.T) {
	g := newRig(t, rConf, true)
	f, err := g.st.DNSFindingUpsert(context.Background(), store.DNSFinding{Zone: zFwd, Name: "ns.example.",
		Type: "A", Value: "192.0.2.53", Kind: ReasonUnattributed, FirstSeen: rNow, LastSeen: rNow})
	if err != nil {
		t.Fatal(err)
	}
	g.fake.put(zFwd, dnsclient.Record{Name: f.Name, Type: "A", Value: f.Value, TTL: 60})
	g.runJob(t, JobRemove, f.ID, "tok-1")
	if !hasRec(g, f.Name, "A") {
		t.Fatal("glue record removed")
	}
	got, _ := g.st.DNSFindingGet(context.Background(), f.ID)
	if got.ResolvedAt != nil {
		t.Fatal("finding resolved")
	}
	if len(g.history(t)) != 0 {
		t.Fatal("history written")
	}
}

func TestRemoveJobAlreadyGone(t *testing.T) {
	g, f := removeRig(t)
	g.fake.updErrs = []error{dnsclient.ErrPrereq}
	g.runJob(t, JobRemove, f.ID, "tok-1")
	got, _ := g.st.DNSFindingGet(context.Background(), f.ID)
	if got.ResolvedAt == nil {
		t.Fatal("finding open")
	}
	if len(g.history(t)) != 0 {
		t.Fatal("history written")
	}
}

const multiConf = "ddns-update-style standard;\nupdate-static-leases on;\n" +
	"key rk { algorithm hmac-sha256; secret \"" + rSecret + "\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key rk; }\n" +
	"zone 30.168.192.in-addr.arpa. { primary 192.0.2.1; key rk; }\n" +
	"subnet 192.168.30.0 netmask 255.255.255.0 { ddns-domainname \"wired.example\"; ddns-hostname \"h1\"; " +
	"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 192.168.30.10, 192.168.30.11, 192.168.30.12; } }\n"

func values(g *rig, name, typ string) []string {
	var out []string
	for _, r := range g.fake.all() {
		if r.Name == name && r.Type == typ {
			out = append(out, r.Value)
		}
	}
	slices.Sort(out)
	return out
}

func TestSweepWholeRRsetSequential(t *testing.T) {
	g := newRig(t, multiConf, true)
	g.fake.put(zFwd, rec1("h1.wired.example.", "A", "192.168.30.10"))
	g.fake.put(zFwd, rec1("h1.wired.example.", "A", "192.168.30.99"))
	g.runOne(t)
	got := values(g, "h1.wired.example.", "A")
	if !slices.Equal(got, []string{"192.168.30.10", "192.168.30.11", "192.168.30.12"}) {
		t.Fatalf("A set %v", got)
	}
	for _, f := range g.findings(t) {
		if f.Kind == FindingChangedMeanwhile {
			t.Fatalf("changed_meanwhile: %+v", f)
		}
	}
}

func rec1(n, ty, v string) dnsclient.Record {
	return dnsclient.Record{Name: n, Type: ty, Value: v, TTL: 60}
}

func TestRemoveJobSiblingValue(t *testing.T) {
	g, f := removeRig(t)
	g.fake.put(zFwd, dnsclient.Record{Name: f.Name, Type: "A", Value: f.Value, TTL: 60})
	g.fake.put(zFwd, dnsclient.Record{Name: f.Name, Type: "A", Value: "192.168.30.98", TTL: 60})
	g.runJob(t, JobRemove, f.ID, "tok-1")
	if got := values(g, f.Name, "A"); !slices.Equal(got, []string{"192.168.30.98"}) {
		t.Fatalf("A set %v", got)
	}
	if got, _ := g.st.DNSFindingGet(context.Background(), f.ID); got.ResolvedAt == nil {
		t.Fatal("finding open")
	}
}

const noDDNSConf = "update-static-leases on;\n" +
	"key rk { algorithm hmac-sha256; secret \"" + rSecret + "\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key rk; }\n" +
	"subnet 192.168.30.0 netmask 255.255.255.0 { " +
	"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 192.168.30.10; } }\n"

func TestMassRemovalGuard(t *testing.T) {
	g := newRig(t, noDDNSConf, true)
	a := rec1("h1.wired.example.", "A", "192.168.30.10")
	g.fake.put(zFwd, a)
	if err := g.st.DNSOwnedSet(context.Background(), zFwd, []store.DNSOwned{{Zone: zFwd, Name: a.Name, Type: "A", Value: a.Value, HostID: "x"}}); err != nil {
		t.Fatal(err)
	}
	g.runOne(t)
	if g.fake.updates != 0 || !hasRec(g, a.Name, "A") {
		t.Fatalf("updates %d recs %v", g.fake.updates, g.fake.all())
	}
	fs := g.findings(t)
	if len(fs) != 1 || fs[0].Kind != FindingWouldRemove || fs[0].Detail != "not removed: the applied config yields no DNS records (DDNS off or no zones?)" {
		t.Fatalf("findings %+v", fs)
	}
	if !strings.Contains(g.logText(), "level=WARN") {
		t.Fatal("no WARN")
	}
}

func TestUpdateNetworkErrorRetries(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.updErrs = []error{&net.OpError{Op: "write", Err: errors.New("i/o timeout")}}
	g.runOne(t)
	js, _ := g.st.DNSJobs(context.Background())
	if len(js) != 1 || js[0].Attempts != 1 || js[0].LastError == "" {
		t.Fatalf("jobs %+v", js)
	}
	for _, f := range g.findings(t) {
		if f.Kind == FindingUpdateRefused {
			t.Fatalf("update_refused: %+v", f)
		}
	}
}

func TestTriggerDuringJobNotLost(t *testing.T) {
	g := newRig(t, rConf, false)
	g.r.Now = time.Now // the store makes a re-run job due at the real now
	var once sync.Once
	g.fake.onXfer = func() {
		once.Do(func() { _, _ = g.r.Enqueue(context.Background(), JobSweep, "", "", rNow) })
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	if _, err := g.r.Enqueue(ctx, JobSweep, "", "", rNow); err != nil {
		t.Fatal(err)
	}
	// the merged trigger must run a second sweep (2 zones x 2 sweeps)
	deadline := time.Now().Add(3 * time.Second)
	for {
		g.fake.mu.Lock()
		n := g.fake.xfers
		g.fake.mu.Unlock()
		js, _ := g.st.DNSJobs(context.Background())
		if n >= 4 && len(js) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("xfers %d jobs %+v", n, js)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func openFor(g *rig, zone string) (n, open int) {
	fs, _ := g.st.DNSFindings(context.Background(), store.DNSFindingQuery{Limit: 100})
	for _, f := range fs {
		if f.Zone == zone {
			n++
			if f.ResolvedAt == nil {
				open++
			}
		}
	}
	return
}

func TestSweepForgetsRemovedZone(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.xferErr = dnsclient.ErrTransferRefused
	g.runOne(t)
	if n, open := openFor(g, zRev); n == 0 || open == 0 || zoneStatus(g, zRev).Name != zRev {
		t.Fatalf("setup: n=%d open=%d", n, open)
	}
	m2, _, err := model.FromFile(rConfNoRev)
	if err != nil {
		t.Fatal(err)
	}
	g.r.Applied = func(context.Context) (*model.Model, error) { return m2, nil }
	g.runOne(t)
	if n, open := openFor(g, zRev); n == 0 || open != 0 {
		t.Fatalf("rev findings n=%d open=%d", n, open)
	}
	if zs := zoneStatus(g, zRev); zs != (ZoneStatus{}) {
		t.Fatalf("rev status kept: %+v", zs)
	}
	if zoneStatus(g, zFwd).Name != zFwd {
		t.Fatal("fwd status gone")
	}
	if _, open := openFor(g, zFwd); open == 0 {
		t.Fatal("fwd finding resolved")
	}
}

func TestTargetedSweepKeepsOtherZones(t *testing.T) {
	g := newRig(t, rConf, true)
	g.fake.xferErr = dnsclient.ErrTransferRefused
	g.runOne(t)
	g.runJob(t, JobSweep, zFwd, "")
	if _, open := openFor(g, zRev); open == 0 || zoneStatus(g, zRev).Name != zRev {
		t.Fatal("targeted sweep pruned rev")
	}
}

func TestRunnerGraceFromSettings(t *testing.T) {
	g := newRig(t, rConf, true)
	dyn := dnsclient.Record{Name: "dyn-192-168-30-50.wired.example.", Type: "A", Value: "192.168.30.50", TTL: 60}
	g.fake.put(zFwd, dyn)
	ended := rNow.Add(-6 * time.Minute)
	_, err := g.st.LeasesApply(context.Background(), store.LeaseSync{At: rNow, ReadAt: rNow, MTime: rNow},
		nil, []store.LeaseRow{{ID: "l1", Address: "192.168.30.50", ClientKey: "k", Statements: []byte("[]"),
			FirstSeen: ended.Add(-time.Hour), LastSeen: ended, EndedAt: &ended, EndState: "expired"}}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// Default grace (60 min): the lease ended 6 minutes ago, so the record stays.
	g.runOne(t)
	if !hasRec(g, dyn.Name, "A") {
		t.Fatal("removed inside the default grace")
	}
	// Grace 5 minutes, clean-up on: removed.
	g.r.Settings = func(context.Context) (store.LifecycleSettings, error) {
		s := store.DefaultLifecycleSettings()
		s.DynamicGraceMinutes, s.DynamicCleanupEnabled = 5, true
		return s, nil
	}
	g.runOne(t)
	if hasRec(g, dyn.Name, "A") {
		t.Fatal("record kept past the stored grace")
	}
}

func TestRunnerExcludeRemovesOwned(t *testing.T) {
	for _, writes := range []bool{true, false} {
		g := newRig(t, rConf, writes)
		ctx := context.Background()
		ds, _, err := semantic.DNSDesired(g.m)
		if err != nil || len(ds) != 2 {
			t.Fatalf("desired %v %v", ds, err)
		}
		h1 := ds[0].HostID
		a := dnsclient.Record{Name: "h1.wired.example.", Type: "A", Value: "192.168.30.10", TTL: 3600}
		p := dnsclient.Record{Name: pTR, Type: "PTR", Value: "h1.wired.example.", TTL: 3600}
		g.fake.put(zFwd, a)
		g.fake.put(zRev, p)
		if err := g.st.DNSOwnedSet(ctx, zFwd, []store.DNSOwned{{Zone: zFwd, Name: a.Name, Type: "A", Value: a.Value, HostID: h1}}); err != nil {
			t.Fatal(err)
		}
		if err := g.st.DNSOwnedSet(ctx, zRev, []store.DNSOwned{{Zone: zRev, Name: p.Name, Type: "PTR", Value: p.Value, HostID: h1}}); err != nil {
			t.Fatal(err)
		}
		g.r.Exclude = func(context.Context) (map[string]bool, error) { return map[string]bool{h1: true}, nil }
		g.runOne(t)
		if writes {
			if n := len(g.fake.all()); n != 0 {
				t.Fatalf("fake holds %v", g.fake.all())
			}
			removed := 0
			for _, h := range g.history(t) {
				if h.Action == "deleted" && h.Reason == ReasonLeftover {
					removed++
				}
			}
			if removed != 2 {
				t.Fatalf("history %+v", g.history(t))
			}
		} else {
			if n := len(g.fake.all()); n != 2 {
				t.Fatalf("fake holds %v", g.fake.all())
			}
			fs := g.findings(t)
			if len(fs) != 2 || fs[0].Kind != FindingWouldRemove || fs[1].Kind != FindingWouldRemove {
				t.Fatalf("findings %s", kinds(fs))
			}
		}
	}
}

// failStore fails the store method named in fail; hook, when set, runs first.
type failStore struct {
	store.Store
	fail string
	hook func()
}

func (s *failStore) err(method string) error {
	if s.fail != method {
		return nil
	}
	if s.hook != nil {
		s.hook()
	}
	return errors.New(method + " broke")
}

func (s *failStore) DNSOwned(ctx context.Context, zone string) ([]store.DNSOwned, error) {
	if err := s.err("DNSOwned"); err != nil {
		return nil, err
	}
	return s.Store.DNSOwned(ctx, zone)
}

func (s *failStore) DNSOwnedSet(ctx context.Context, zone string, set []store.DNSOwned) error {
	if err := s.err("DNSOwnedSet"); err != nil {
		return err
	}
	return s.Store.DNSOwnedSet(ctx, zone, set)
}

func (s *failStore) DNSFindingsResolveExcept(ctx context.Context, zone string, keep []string, at time.Time) error {
	if err := s.err("DNSFindingsResolveExcept"); err != nil {
		return err
	}
	return s.Store.DNSFindingsResolveExcept(ctx, zone, keep, at)
}

func (s *failStore) DNSFindingUpsert(ctx context.Context, f store.DNSFinding) (store.DNSFinding, error) {
	if err := s.err("DNSFindingUpsert"); err != nil {
		return store.DNSFinding{}, err
	}
	return s.Store.DNSFindingUpsert(ctx, f)
}

func TestZoneStatusShowsEveryFailure(t *testing.T) {
	for _, method := range []string{"DNSOwned", "DNSOwnedSet", "DNSFindingsResolveExcept", "DNSFindingUpsert"} {
		t.Run(method, func(t *testing.T) {
			g := newRig(t, rConf, false)
			fs := &failStore{Store: g.st, fail: method}
			g.r.Store = fs
			g.runOne(t)
			z := zoneStatus(g, zFwd)
			if !strings.Contains(z.LastError, method+" broke") || !z.LastCheck.Equal(rNow) ||
				z.Server != "192.0.2.1" || z.Mode != "transfer" || z.Updates != "conditional" {
				t.Fatalf("status %+v", z)
			}
			fs.fail = ""
			g.runOne(t)
			if z := zoneStatus(g, zFwd); z.LastError != "" || !z.LastCheck.Equal(rNow) {
				t.Fatalf("status after recovery %+v", z)
			}
		})
	}
}

func TestZoneStatusErrorKeepsMode(t *testing.T) {
	g := newRig(t, rConf, false)
	fs := &failStore{Store: g.st}
	g.r.Store = fs
	g.fake.xferErr = dnsclient.ErrTransferRefused
	g.runOne(t)
	g.r.setUncond(zFwd)
	g.runOne(t)
	fs.fail = "DNSOwned"
	g.runOne(t)
	if z := zoneStatus(g, zFwd); z.LastError == "" || z.Mode != "per-name" || z.Updates != "unconditional" {
		t.Fatalf("status %+v", z)
	}
}

func TestZoneStatusUnchangedOnShutdown(t *testing.T) {
	g := newRig(t, rConf, false)
	g.runOne(t)
	before := g.r.Status().Zones
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.r.Store = &failStore{Store: g.st, fail: "DNSOwned", hook: cancel}
	g.r.Now = func() time.Time { return rNow.Add(time.Hour) }
	if _, err := g.r.sweepJob(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if after := g.r.Status().Zones; !slices.Equal(before, after) {
		t.Fatalf("status %+v, was %+v", after, before)
	}
}

// historyFails fails RecordHistory and the upsert that notes it on the finding.
type historyFails struct{ store.Store }

func (historyFails) RecordHistory(context.Context, []store.HistoryEntry) error {
	return errors.New("history broke")
}

func (s historyFails) DNSFindingUpsert(ctx context.Context, f store.DNSFinding) (store.DNSFinding, error) {
	if strings.Contains(f.Detail, "history not recorded") {
		return store.DNSFinding{}, errors.New("upsert broke")
	}
	return s.Store.DNSFindingUpsert(ctx, f)
}

func TestHistoryAndFindingFailureLogged(t *testing.T) {
	g := newRig(t, rConf, true)
	g.r.Store = historyFails{g.st}
	g.runOne(t)
	log := g.logText()
	for _, want := range []string{`msg="dns history not recorded"`, `msg="dns finding not stored"`, `error="upsert broke"`} {
		if !strings.Contains(log, want) {
			t.Fatalf("log lacks %s: %s", want, log)
		}
	}
	if js, err := g.st.DNSJobs(context.Background()); err != nil || len(js) != 0 {
		t.Fatalf("jobs %+v %v", js, err)
	}
	if z := zoneStatus(g, zFwd); z.LastError != "" {
		t.Fatalf("status %+v", z)
	}
}
