// Package dhcpgate is the dhcpd-ready gate: open only while dhcpd is known
// to be running the deployed configuration (design §4.6, §13 #5). It is a
// gate, not a trigger: it re-checks only on its inputs (connect, dhcpd
// events, deployment start and end, drift records), never on a timer.
package dhcpgate

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// Reason says why the gate is closed; "" when open.
type Reason string

// The closed set of reasons.
const (
	Deploying         Reason = "deploying"
	Restarting        Reason = "restarting" // dhcpd is only being restarted (leg 21)
	Died              Reason = "dhcpd-died"
	ConfigError       Reason = "dhcpd-config-error"
	NotRunning        Reason = "not-running"
	NotReady          Reason = "not-ready" // running, start marker not seen since StartedAt (leg 21)
	Drift             Reason = "drift"
	EventsUnavailable Reason = "events-unavailable"
	Unknown           Reason = "unknown"
)

var checkTimeout = 10 * time.Second // bound of one gate evaluation; a stall reads as unknown (leg 21)

// State is the gate's state. Since is when the current Open/Reason began;
// CheckedAt is the last check.
type State struct {
	Open      bool
	Reason    Reason
	Since     time.Time
	CheckedAt time.Time
}

// Inputs are what the gate reads and where it reports.
type Inputs struct {
	Status         func(context.Context) (*helperproto.TargetStatus, error)
	DriftKind      func(context.Context) (store.DriftKind, bool, error)  // false: no record yet
	LastDeployment func(context.Context) (store.Deployment, bool, error) // latest applied, not record-only
	Deploying      func() bool
	Restarting     func() bool // the running operation is a restart; nil: never
	Now            func() time.Time
	OnChange       func(State) // called on every Open/Reason change, outside the lock
	Log            *slog.Logger
}

// Gate is the dhcpd-ready gate.
type Gate struct {
	in Inputs
	// opMu serialises every operation (Connected, Disconnected, Event,
	// DeployStarted, Recheck) for its whole run, Inputs and OnChange calls
	// included, so results land and are reported in order. OnChange must
	// not call back into the gate's operations; State is fine.
	opMu      sync.Mutex
	mu        sync.Mutex // guards the fields below; never held across Inputs or OnChange
	connected bool
	basis     time.Time
	st        State
}

// New returns a gate that starts closed, events-unavailable.
func New(in Inputs) *Gate {
	if in.Now == nil {
		in.Now = time.Now
	}
	if in.Log == nil {
		in.Log = slog.Default()
	}
	g := &Gate{in: in}
	now := in.Now().UTC()
	g.st = State{Reason: EventsUnavailable, Since: now, CheckedAt: now}
	return g
}

// State returns the current state.
func (g *Gate) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.st
}

// Connected records the event stream as up, with at as the basis for
// ignoring older events, and checks.
func (g *Gate) Connected(ctx context.Context, at time.Time) {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.mu.Lock()
	g.connected = true
	g.basis = at
	g.mu.Unlock()
	g.check(ctx, "connected")
}

// Disconnected closes the gate, events-unavailable.
func (g *Gate) Disconnected() {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.mu.Lock()
	g.connected = false
	g.mu.Unlock()
	g.set(false, EventsUnavailable, "disconnected")
}

// Event moves the gate for dhcpd-started, -died, -config-error and gap;
// events older than the connection basis and other types are ignored.
func (g *Gate) Event(ctx context.Context, e dhcpevent.Event) {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	switch e.Type {
	case dhcpevent.Started, dhcpevent.Died, dhcpevent.ConfigError, dhcpevent.Gap:
	default:
		return
	}
	g.mu.Lock()
	old := !g.connected || e.Time.Before(g.basis)
	g.mu.Unlock()
	if old {
		return
	}
	switch e.Type {
	case dhcpevent.Died:
		g.set(false, Died, e.Type)
	case dhcpevent.ConfigError:
		g.set(false, ConfigError, e.Type)
	default:
		g.check(ctx, e.Type)
	}
}

// restartKind is the start hook's kind for a restart (draft.KindRestart).
const restartKind = "restart"

// DeployStarted closes the gate: restarting for kind "restart", else
// deploying.
func (g *Gate) DeployStarted(kind string) {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.mu.Lock()
	connected := g.connected
	g.mu.Unlock()
	if !connected { // events-unavailable is checked first of all
		return
	}
	if kind == restartKind {
		g.set(false, Restarting, "restart-start")
		return
	}
	g.set(false, Deploying, "deploy-start")
}

// Recheck re-evaluates the gate (deployment end, drift record).
func (g *Gate) Recheck(ctx context.Context) {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.check(ctx, "recheck")
}

func (g *Gate) check(ctx context.Context, cause string) {
	g.mu.Lock()
	connected := g.connected
	g.mu.Unlock()
	if !connected {
		g.set(false, EventsUnavailable, cause)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	open, reason := g.evaluate(ctx)
	g.set(open, reason, cause)
}

func (g *Gate) evaluate(ctx context.Context) (bool, Reason) {
	if g.in.Deploying() {
		if g.in.Restarting != nil && g.in.Restarting() {
			return false, Restarting
		}
		return false, Deploying
	}
	ts, err := g.in.Status(ctx)
	if err != nil || ts == nil {
		g.in.Log.Warn("dhcpd gate: status failed", "err", err)
		return false, Unknown
	}
	if !ts.Running {
		return false, NotRunning
	}
	if !ts.Ready { // Ready: the start marker was seen since StartedAt
		return false, NotReady
	}
	kind, have, err := g.in.DriftKind(ctx)
	if err != nil {
		g.in.Log.Warn("dhcpd gate: drift kind failed", "err", err)
		return false, Unknown
	}
	if have && (kind == store.DriftDrift || kind == store.DriftUnparseable) {
		return false, Drift
	}
	dep, haveDep, err := g.in.LastDeployment(ctx)
	if err != nil {
		g.in.Log.Warn("dhcpd gate: last deployment failed", "err", err)
		return false, Unknown
	}
	if haveDep {
		started, perr := time.Parse(time.RFC3339Nano, ts.StartedAt)
		if perr != nil || !started.After(dep.Started) {
			return false, Unknown
		}
	}
	return true, ""
}

// set stores the result; on an Open/Reason change it logs and calls OnChange
// (callers hold opMu, not mu).
func (g *Gate) set(open bool, reason Reason, cause string) {
	now := g.in.Now().UTC()
	g.mu.Lock()
	changed := g.st.Open != open || g.st.Reason != reason
	g.st.CheckedAt = now
	if changed {
		g.st.Open, g.st.Reason, g.st.Since = open, reason, now
	}
	s := g.st
	g.mu.Unlock()
	if !changed {
		return
	}
	g.in.Log.Info("dhcpd gate", "open", open, "reason", string(reason), "cause", cause)
	if g.in.OnChange != nil {
		g.in.OnChange(s)
	}
}
