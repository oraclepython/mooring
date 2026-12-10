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
	mu        sync.Mutex
	status    helperproto.TargetStatus
	statusErr error
	kind      store.DriftKind
	haveKind  bool
	kindErr   error
	dep       store.Deployment
	haveDep   bool
	deploying bool
	changes   []dhcpgate.State
	logs      strings.Builder
	g         *dhcpgate.Gate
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
		Status: func(context.Context) (*helperproto.TargetStatus, error) {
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
		Deploying: func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.deploying },
		Now:       func() time.Time { return t0.Add(2 * time.Minute) },
		OnChange:  func(s dhcpgate.State) { f.changes = append(f.changes, s) },
		Log:       slog.New(slog.NewTextHandler(&f.logs, nil)),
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
	f.g.DeployStarted()
	f.want(t, false, dhcpgate.Deploying)
	f.g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Started, Time: t0.Add(time.Second)})
	f.want(t, false, dhcpgate.Deploying)
	f.deploying = false
	f.dep.Started = t0.Add(30 * time.Second)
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
