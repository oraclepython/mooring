package driftwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/filewatch"
	"github.com/oraclepython/mooring/internal/store"
)

const baseConf = `ddns-update-style standard;
default-lease-time 600;
subnet 192.168.1.0 netmask 255.255.255.0 { }
host x { hardware ethernet 00:00:00:00:00:01; fixed-address 192.168.1.10; }
host a { hardware ethernet 00:00:00:00:00:02; fixed-address 192.168.1.11; }
`

type fx struct {
	t      *testing.T
	st     store.Store
	p      *draft.Pipeline
	c      *Checker
	hub    *events.Hub
	ev     <-chan events.Event
	mu     sync.Mutex
	live   string
	hostID string
	base   string // the base's rendering
}

func newFx(t *testing.T, seed bool) *fx {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &fx{t: t, st: st, p: &draft.Pipeline{Store: st}, hub: events.NewHub()}
	if seed {
		m, _, err := model.FromFile(baseConf)
		if err != nil {
			t.Fatal(err)
		}
		out, err := render.SelfCheck(m)
		if err != nil {
			t.Fatal(err)
		}
		b, err := m.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(out)
		if _, err := st.Import(ctx, store.Revision{Model: b, ModelVersion: model.ModelVersion,
			RenderedSHA256: hex.EncodeToString(sum[:]), Summary: "import"}); err != nil {
			t.Fatal(err)
		}
		f.base = string(out)
		f.live = f.base
		for _, x := range model.MooringIDs(m) {
			if h, ok := x.Item.(*model.Host); ok && h.Name == "x" {
				f.hostID = *x.ID
			}
		}
		if f.hostID == "" {
			t.Fatal("no host id")
		}
	}
	f.c = &Checker{Store: st, Pipeline: f.p, Hub: f.hub, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		ReadLive: func() ([]byte, error) { f.mu.Lock(); defer f.mu.Unlock(); return []byte(f.live), nil }}
	f.ev, _ = f.hub.Subscribe()
	return f
}

func (f *fx) set(s string) { f.mu.Lock(); f.live = s; f.mu.Unlock() }

func (f *fx) nEvents() int {
	n := 0
	for {
		select {
		case <-f.ev:
			n++
		default:
			return n
		}
	}
}

func TestClassification(t *testing.T) {
	f := newFx(t, true)
	ctx := context.Background()
	e, err := f.c.Check(ctx)
	if err != nil || e.Kind != store.DriftClear || e.BaseRevision == "" || e.LiveSHA256 == "" {
		t.Fatalf("clear: %+v %v", e, err)
	}
	f.set(f.base + "\n\n\n")
	if e, err = f.c.Check(ctx); err != nil || e.Kind != store.DriftReformatted {
		t.Fatalf("reformatted: %+v %v", e, err)
	}
	f.set(strings.Replace(f.base, "default-lease-time 600;", "default-lease-time 600", 1))
	if e, err = f.c.Check(ctx); err != nil || e.Kind != store.DriftUnparseable || e.ParseError == "" {
		t.Fatalf("unparseable: %+v %v", e, err)
	}
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	if e, err = f.c.Check(ctx); err != nil || e.Kind != store.DriftDrift || len(e.Diff) == 0 {
		t.Fatalf("drift: %+v %v", e, err)
	}
	found := false
	for _, c := range e.Changed {
		if c.EntityID == f.hostID && c.Field != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("changed %+v lacks host %s", e.Changed, f.hostID)
	}
}

func TestNoRecordWhenUnchanged(t *testing.T) {
	f := newFx(t, true)
	ctx := context.Background()
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	e1, _ := f.c.Check(ctx)
	if n := f.nEvents(); n != 1 {
		t.Fatalf("events %d", n)
	}
	e2, err := f.c.Check(ctx)
	if err != nil || e2.ID != e1.ID || f.nEvents() != 0 {
		t.Fatalf("second check recorded: %+v %v", e2, err)
	}
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.98", 1))
	if e3, _ := f.c.Check(ctx); e3.ID == e1.ID || f.nEvents() != 1 {
		t.Fatal("changed file not recorded")
	}
}

func TestEventData(t *testing.T) {
	f := newFx(t, true)
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	f.c.Now = func() time.Time { return time.Date(2026, 12, 5, 9, 7, 0, 0, time.UTC) }
	if _, err := f.c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := <-f.ev
	d := e.Data.(map[string]any)
	if e.Name != "drift" || d["kind"] != "drift" || d["id"] == "" || d["changed_count"].(int) < 1 ||
		d["summary"] != "dhcpd.conf changed at 09:07 UTC, not by Mooring" {
		t.Fatalf("%+v", e)
	}
}

func TestNotImported(t *testing.T) {
	f := newFx(t, false)
	if _, err := f.c.Check(context.Background()); err == nil {
		t.Fatal("want error")
	}
	if _, err := f.st.DriftCurrent(context.Background()); err == nil {
		t.Fatal("record written")
	}
}

func TestWatcherStandsDownWhileDeploying(t *testing.T) {
	f := newFx(t, true)
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	w := &Watcher{C: f.c}
	f.p.SetDeployingForTest(true)
	w.Changed(context.Background(), filewatch.Stat{})
	if _, err := f.st.DriftCurrent(context.Background()); err == nil {
		t.Fatal("recorded while deploying")
	}
	f.p.SetDeployingForTest(false)
	w.Rearmed(context.Background())
	if e, err := f.st.DriftCurrent(context.Background()); err != nil || e.Kind != store.DriftDrift {
		t.Fatalf("%+v %v", e, err)
	}
}

// spy records the reasons DriftRecord resolves with.
type spy struct {
	store.Store
	by []string
}

func (s *spy) DriftRecord(ctx context.Context, e store.DriftEvent, by string) (store.DriftEvent, error) {
	if by != "" {
		s.by = append(s.by, by)
	}
	return s.Store.DriftRecord(ctx, e, by)
}

func TestResolveReasons(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(c *Checker)
		by   string
	}{
		{"edit-back", func(c *Checker) { _, _ = c.Check(context.Background()) }, "edit-back"},
		{"deployment", func(c *Checker) { c.CheckAfter(context.Background(), "deployment") }, "deployment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFx(t, true)
			sp := &spy{Store: f.st}
			f.c.Store = sp
			f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
			if _, err := f.c.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(sp.by) != 0 {
				t.Fatalf("resolved on drift: %v", sp.by)
			}
			f.set(f.base)
			tc.run(f.c)
			if e, err := f.st.DriftCurrent(context.Background()); err != nil || e.Kind != store.DriftClear {
				t.Fatalf("%+v %v", e, err)
			}
			if len(sp.by) != 1 || sp.by[0] != tc.by {
				t.Fatalf("resolve calls %v, want [%s]", sp.by, tc.by)
			}
		})
	}
}

// countRead counts the checks through the live-file reads.
func countRead(f *fx) *int {
	n := new(int)
	var mu sync.Mutex
	inner := f.c.ReadLive
	f.c.ReadLive = func() ([]byte, error) { mu.Lock(); *n++; mu.Unlock(); return inner() }
	return n
}

func (f *fx) endDeploy(t *testing.T) {
	t.Helper()
	// a deploy that fails at prepare (empty draft) still runs the hooks
	d, err := f.st.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.p.Deploy(context.Background(), draft.ETag(d.HeadID), nil)
	time.Sleep(200 * time.Millisecond)
}

func TestStartDoesNotRegisterHook(t *testing.T) {
	f := newFx(t, true)
	n := countRead(f)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = Start(ctx, f.c, t.TempDir(), "dhcpd.conf", filewatch.Options{}); close(done) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	before := *n
	f.endDeploy(t)
	if *n != before {
		t.Fatal("Start registered a deploy-end hook")
	}
}

func TestHookDeployEnd(t *testing.T) {
	f := newFx(t, true)
	n := countRead(f)
	f.c.HookDeployEnd(context.Background())
	f.endDeploy(t)
	if *n != 1 {
		t.Fatalf("checks %d, want 1", *n)
	}
}

// TestHookRestartResolvesDrift: a file put back during a restart (the
// watcher stands down meanwhile) is resolved by the check at its end, as an
// edit back: a restart writes no file.
func TestHookRestartResolvesDrift(t *testing.T) {
	f := newFx(t, true)
	ctx := context.Background()
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	if e, err := f.c.Check(ctx); err != nil || e.Kind != store.DriftDrift {
		t.Fatalf("%+v %v", e, err)
	}
	f.nEvents()
	recorded := make(chan store.DriftEvent, 1)
	f.c.OnRecord = func(e store.DriftEvent) { recorded <- e }
	var by atomic.Value
	f.c.Store = resolveLog{f.st, &by}
	f.c.HookDeployEnd(ctx)
	f.set(f.base)
	if _, err := f.p.Restart(ctx, &deploy.Deployer{Helper: &deploytest.Helper{}}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-recorded:
		if e.Kind != store.DriftClear {
			t.Errorf("recorded %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the check after the restart reported nothing")
	}
	if by.Load() != ReasonEditBack {
		t.Errorf("resolved by %v", by.Load())
	}
}

// resolveLog notes the reason of each resolving DriftRecord.
type resolveLog struct {
	store.Store
	by *atomic.Value
}

func (s resolveLog) DriftRecord(ctx context.Context, e store.DriftEvent, by string) (store.DriftEvent, error) {
	if by != "" {
		s.by.Store(by)
	}
	return s.Store.DriftRecord(ctx, e, by)
}

// failOnce fails the first DriftRecord.
type failOnce struct {
	store.Store
	failed bool
}

func (s *failOnce) DriftRecord(ctx context.Context, e store.DriftEvent, by string) (store.DriftEvent, error) {
	if !s.failed {
		s.failed = true
		return store.DriftEvent{}, io.ErrUnexpectedEOF
	}
	return s.Store.DriftRecord(ctx, e, by)
}

// TestRecordFailureAnnouncesNothing: a check that cannot record (and resolve)
// runs no OnRecord and publishes nothing; the next check does it all.
func TestRecordFailureAnnouncesNothing(t *testing.T) {
	f := newFx(t, true)
	ctx := context.Background()
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	if _, err := f.c.Check(ctx); err != nil {
		t.Fatal(err)
	}
	f.nEvents()
	records := 0
	f.c.OnRecord = func(store.DriftEvent) { records++ }
	f.c.Store = &failOnce{Store: f.st}
	f.set(f.base)
	if _, err := f.c.Check(ctx); !errors.Is(err, io.ErrUnexpectedEOF) || !strings.HasPrefix(err.Error(), "drift check: record: ") {
		t.Fatalf("err = %v", err)
	}
	if n := f.nEvents(); records != 0 || n != 0 {
		t.Fatalf("after a failed record: %d OnRecord, %d events", records, n)
	}
	if e, err := f.st.DriftCurrent(ctx); err != nil || e.Kind != store.DriftDrift || e.ResolvedAt != nil {
		t.Fatalf("%+v %v", e, err)
	}
	if e, err := f.c.Check(ctx); err != nil || e.Kind != store.DriftClear {
		t.Fatalf("%+v %v", e, err)
	}
	if n := f.nEvents(); records != 1 || n != 1 {
		t.Fatalf("next check: %d OnRecord, %d events", records, n)
	}
}

func TestWatcherChangedReportsFailureForRetry(t *testing.T) {
	f := newFx(t, true)
	f.c.Store = &failOnce{Store: f.st}
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	w := &Watcher{C: f.c}
	if w.Changed(context.Background(), filewatch.Stat{}) {
		t.Fatal("Changed returned true after a failed check")
	}
	if !w.Changed(context.Background(), filewatch.Stat{}) {
		t.Fatal("Changed returned false after a good check")
	}
	if e, err := f.st.DriftCurrent(context.Background()); err != nil || e.Kind != store.DriftDrift {
		t.Fatalf("%+v %v", e, err)
	}
	f.p.SetDeployingForTest(true)
	if !w.Changed(context.Background(), filewatch.Stat{}) {
		t.Fatal("Changed must return true when standing down for a deployment")
	}
}

func TestCheckDiscardsResultWhenDeploymentStartsMidCheck(t *testing.T) {
	f := newFx(t, true)
	inner := f.c.ReadLive
	f.c.ReadLive = func() ([]byte, error) {
		f.p.SetDeployingForTest(true)
		return inner()
	}
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	if _, err := f.c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DriftCurrent(context.Background()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("record written mid-deployment: %v", err)
	}
	if n := f.nEvents(); n != 0 {
		t.Fatalf("%d events published", n)
	}
}

func TestStartFirstCheckRunsAfterWatchArmed(t *testing.T) {
	f := newFx(t, true)
	n := countRead(f)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = Start(ctx, f.c, t.TempDir(), "dhcpd.conf", filewatch.Options{}); close(done) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	if *n != 1 {
		t.Fatalf("initial checks %d, want 1", *n)
	}
}

func TestStartRetriesFailedFirstCheck(t *testing.T) {
	f := newFx(t, true)
	f.c.Store = &failOnce{Store: f.st}
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dhcpd.conf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = Start(ctx, f.c, dir, "dhcpd.conf", filewatch.Options{SafetyPoll: 30 * time.Millisecond})
		close(done)
	}()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if e, err := f.st.DriftCurrent(context.Background()); err == nil && e.Kind == store.DriftDrift {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("failed first check was not retried on the poll")
}

func TestOnRecordCalled(t *testing.T) {
	f := newFx(t, true)
	ctx := context.Background()
	var got []store.DriftEvent
	f.c.OnRecord = func(e store.DriftEvent) { got = append(got, e) }
	f.set(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1))
	e1, _ := f.c.Check(ctx)
	if len(got) != 1 || got[0].ID != e1.ID {
		t.Fatalf("OnRecord calls %+v", got)
	}
	if _, err := f.c.Check(ctx); err != nil || len(got) != 1 {
		t.Fatalf("OnRecord called for an unchanged check: %d %v", len(got), err)
	}
}

// TestHookExclusive: the watcher stands down during an exclusive hold; the
// check at its end records an edit made meanwhile, and resolves one put
// back as an edit back.
func TestHookExclusive(t *testing.T) {
	f := newFx(t, true)
	ctx := context.Background()
	recorded := make(chan store.DriftEvent, 1)
	f.c.OnRecord = func(e store.DriftEvent) { recorded <- e }
	var by atomic.Value
	f.c.Store = resolveLog{f.st, &by}
	f.c.HookDeployEnd(ctx)
	w := &Watcher{C: f.c}
	during := func(live string, want store.DriftKind) {
		t.Helper()
		if !f.p.Exclusive(func() {
			f.set(live)
			w.Rearmed(ctx)
			if len(recorded) != 0 {
				t.Error("recorded during the hold")
			}
		}) {
			t.Fatal("refused")
		}
		select {
		case e := <-recorded:
			if e.Kind != want {
				t.Fatalf("recorded %+v, want %v", e, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the check after the hold reported nothing")
		}
	}
	during(strings.Replace(f.base, "192.168.1.10", "192.168.1.99", 1), store.DriftDrift)
	during(f.base, store.DriftClear)
	if by.Load() != ReasonEditBack {
		t.Errorf("resolved by %v", by.Load())
	}
}
