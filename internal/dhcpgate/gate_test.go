package dhcpgate_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/dhcpsub"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

var _ dhcpsub.Gate = (*dhcpgate.Gate)(nil)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type fx struct {
	mu         sync.Mutex
	status     helperproto.TargetStatus
	statusErr  error
	kind       store.DriftKind
	haveKind   bool
	kindErr    error
	dep        store.Deployment
	haveDep    bool
	deploying  bool
	restarting bool
	changes    []dhcpgate.State
	logs       strings.Builder
	g          *dhcpgate.Gate
	blockCtx   bool          // when set, Status blocks until its context ends
	hold       chan struct{} // when set, Status waits for it to close
	entered    chan struct{} // closed when Status starts waiting
}

func newFx() *fx {
	f := &fx{
		status:   helperproto.TargetStatus{Running: true, StartedAt: t0.Add(time.Minute).Format(time.RFC3339), Ready: true},
		kind:     store.DriftClear,
		haveKind: true,
		dep:      store.Deployment{Started: t0},
		haveDep:  true,
	}
	f.g = dhcpgate.New(dhcpgate.Inputs{
		Status: func(ctx context.Context) (*helperproto.TargetStatus, error) {
			f.mu.Lock()
			block, hold, entered := f.blockCtx, f.hold, f.entered
			f.mu.Unlock()
			if block {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if hold != nil {
				close(entered)
				<-hold
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.statusErr != nil {
				return nil, f.statusErr
			}
			s := f.status
			return &s, nil
		},
		DriftKind: func(context.Context) (store.DriftKind, bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.kind, f.haveKind, f.kindErr
		},
		LastDeployment: func(context.Context) (store.Deployment, bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.dep, f.haveDep, nil
		},
		Deploying:  func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.deploying },
		Restarting: func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.restarting },
		Now:        func() time.Time { return t0.Add(2 * time.Minute) },
		OnChange:   func(s dhcpgate.State) { f.mu.Lock(); f.changes = append(f.changes, s); f.mu.Unlock() },
		Log:        slog.New(slog.NewTextHandler(&f.logs, nil)),
	})
	return f
}

func (f *fx) want(t *testing.T, open bool, r dhcpgate.Reason) {
	t.Helper()
	s := f.g.State()
	if s.Open != open || s.Reason != r {
		t.Fatalf("state %+v, want open=%v reason=%q", s, open, r)
	}
}

var ctx = context.Background()

func TestStartClosed(t *testing.T) {
	f := newFx()
	f.want(t, false, dhcpgate.EventsUnavailable)
}

func TestConnectedOpens(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.want(t, true, "")
	if s := f.g.State(); s.Since.IsZero() || s.CheckedAt.IsZero() {
		t.Fatalf("times unset %+v", s)
	}
}

func TestStartedBeforeDeployment(t *testing.T) {
	f := newFx()
	f.status.StartedAt = t0.Add(-time.Minute).Format(time.RFC3339)
	f.g.Connected(ctx, t0)
	f.want(t, false, dhcpgate.Unknown)
}

func TestDiedClosesStartedReopens(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Died, Time: t0.Add(time.Second)})
	f.want(t, false, dhcpgate.Died)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Started, Time: t0.Add(2 * time.Second)})
	f.want(t, true, "")
}

func TestConfigError(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.ConfigError, Time: t0.Add(time.Second)})
	f.want(t, false, dhcpgate.ConfigError)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Gap, Time: t0.Add(time.Second)})
	f.want(t, true, "")
}

func TestDeployWindow(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.deploying = true
	f.g.DeployStarted("deployment")
	f.want(t, false, dhcpgate.Deploying)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Started, Time: t0.Add(time.Second)})
	f.want(t, false, dhcpgate.Deploying)
	f.deploying = false
	f.dep.Started = t0.Add(30 * time.Second)
	f.g.Recheck(ctx)
	f.want(t, true, "")
}

func TestRestartWindow(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.deploying, f.restarting = true, true
	f.g.DeployStarted("restart")
	f.want(t, false, dhcpgate.Restarting)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Started, Time: t0.Add(time.Second)})
	f.want(t, false, dhcpgate.Restarting)
	f.deploying, f.restarting = false, false
	f.g.Recheck(ctx)
	f.want(t, true, "")
}

func TestDriftCloses(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.kind = store.DriftDrift
	f.g.Recheck(ctx)
	f.want(t, false, dhcpgate.Drift)
	f.kind = store.DriftReformatted
	f.g.Recheck(ctx)
	f.want(t, true, "")
}

func TestOldEventIgnored(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Died, Time: t0.Add(-time.Second)})
	f.want(t, true, "")
}

func TestStatusError(t *testing.T) {
	f := newFx()
	f.statusErr = errors.New("helper down")
	f.g.Connected(ctx, t0)
	f.want(t, false, dhcpgate.Unknown)
	if !strings.Contains(f.logs.String(), "dhcpd gate") {
		t.Fatalf("not logged: %s", f.logs.String())
	}
}

func TestNotRunningAndDisconnect(t *testing.T) {
	f := newFx()
	f.status.Running = false
	f.g.Connected(ctx, t0)
	f.want(t, false, dhcpgate.NotRunning)
	f.status.Running = true
	f.g.Recheck(ctx)
	f.want(t, true, "")
	f.g.Disconnected()
	f.want(t, false, dhcpgate.EventsUnavailable)
	f.g.Recheck(ctx)
	f.want(t, false, dhcpgate.EventsUnavailable)
}

func TestOnChangeOnlyOnChange(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.g.Recheck(ctx)
	if len(f.changes) != 1 || !f.changes[0].Open {
		t.Fatalf("changes %+v", f.changes)
	}
}

// duringCheck holds a Recheck (dhcpd running) mid-check, runs op from
// another goroutine, releases the check and waits for both.
func duringCheck(t *testing.T, f *fx, op func()) {
	t.Helper()
	f.g.Connected(ctx, t0)
	f.mu.Lock()
	f.hold, f.entered = make(chan struct{}), make(chan struct{})
	hold, entered := f.hold, f.entered
	f.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); f.g.Recheck(ctx) }()
	<-entered
	go func() { defer wg.Done(); op() }()
	time.Sleep(20 * time.Millisecond) // let op reach the gate
	f.mu.Lock()
	f.hold = nil
	f.mu.Unlock()
	close(hold)
	wg.Wait()
}

func TestDiedDuringCheckStaysClosed(t *testing.T) {
	f := newFx()
	duringCheck(t, f, func() {
		f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Died, Time: t0.Add(time.Second)})
	})
	f.want(t, false, dhcpgate.Died)
}

func TestDisconnectedDuringCheck(t *testing.T) {
	f := newFx()
	duringCheck(t, f, f.g.Disconnected)
	f.want(t, false, dhcpgate.EventsUnavailable)
}

func TestConfigErrorDuringCheck(t *testing.T) {
	f := newFx()
	duringCheck(t, f, func() {
		f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.ConfigError, Time: t0.Add(time.Second)})
	})
	f.want(t, false, dhcpgate.ConfigError)
}

func TestOnChangeOrdered(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch i % 4 {
			case 0:
				f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Died, Time: t0.Add(time.Second)})
			case 1:
				f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Started, Time: t0.Add(time.Second)})
			case 2:
				f.g.Recheck(ctx)
			default:
				f.g.DeployStarted("deployment")
			}
		}()
	}
	wg.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	last := f.g.State()
	if n := len(f.changes); n == 0 || f.changes[n-1].Open != last.Open || f.changes[n-1].Reason != last.Reason {
		t.Fatalf("last change %+v, state %+v", f.changes, last)
	}
	for i := 1; i < len(f.changes); i++ {
		a, b := f.changes[i-1], f.changes[i]
		if a.Open == b.Open && a.Reason == b.Reason {
			t.Fatalf("consecutive equal changes at %d: %+v", i, f.changes)
		}
	}
}

func TestUnknownEventIgnored(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.DHCPAck, Time: t0.Add(time.Second)})
	f.g.Event(ctx, dhcpevent.Event{Type: "future-type", Time: t0.Add(time.Second)})
	f.want(t, true, "")
}

func TestGapChecks(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.mu.Lock()
	f.status.Running = false
	f.mu.Unlock()
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Gap, Time: t0.Add(time.Second)})
	f.want(t, false, dhcpgate.NotRunning)
}

func TestDeployStartedWhileDisconnected(t *testing.T) {
	f := newFx()
	f.g.DeployStarted("deployment")
	f.want(t, false, dhcpgate.EventsUnavailable)
}

func TestRunningNotReadyStaysClosed(t *testing.T) {
	f := newFx()
	f.status.Ready = false
	f.g.Connected(ctx, t0)
	f.want(t, false, dhcpgate.NotReady)
	f.status.Ready = true
	f.g.Recheck(ctx)
	f.want(t, true, "")
}

func TestCheckBounded(t *testing.T) {
	defer dhcpgate.SetCheckTimeout(50 * time.Millisecond)()
	f := newFx()
	f.blockCtx = true
	done := make(chan struct{})
	go func() {
		f.g.Connected(ctx, t0)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("check did not return within 1s")
	}
	f.want(t, false, dhcpgate.Unknown)
}

func TestStreamHungMovesNothing(t *testing.T) {
	f := newFx()
	f.g.Connected(ctx, t0)
	f.mu.Lock()
	f.status.Running = false // a check would close the gate
	f.mu.Unlock()
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.StreamHung, Time: t0.Add(time.Second)})
	f.want(t, true, "")
}
