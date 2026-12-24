package dhcpevent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// A Docker log stream can hang without an error or an end. These limits
// bound how long that stays unnoticed; variables so tests can shorten them.
var (
	silentAfter    = 30 * time.Second // no callback since the opening: check the log
	confirmTimeout = 30 * time.Second // bound of that check
	hungProof      = 2 * time.Second  // a new line this much older than its connection proves a hang
)

// Why the follower itself closed a log connection.
var (
	errQuiet = errors.New("log stream quiet")
	errStuck = errors.New("log stream stuck")
)

// stuckState is the current run of connections that delivered nothing
// although the log could not be shown to be empty. Under Follower.mu.
type stuckState struct {
	since   time.Time // opening of the first stuck connection
	problem string    // "" = not stuck
	warned  bool
}

// logGuard watches one FollowLogs connection and owns its timers.
type logGuard struct {
	f      *Follower
	since  time.Time // of the connection, and so of the bounded read
	opened time.Time
	beat   chan struct{}
	done   chan struct{} // closed once the guard and its read have ended

	called bool // the stream called back; under f.mu
	empty  bool // the bounded read found nothing; read after done
}

// guardLog starts the guard of the connection whose context is ctx.
func (f *Follower) guardLog(ctx context.Context, cancel context.CancelCauseFunc, since, opened time.Time) *logGuard {
	g := &logGuard{f: f, since: since, opened: opened, beat: make(chan struct{}, 1), done: make(chan struct{})}
	go g.run(ctx, cancel)
	return g
}

// heard is called on every line callback; it never blocks on the guard.
func (g *logGuard) heard() {
	g.f.mu.Lock()
	g.called = true
	g.f.stuck = stuckState{}
	g.f.mu.Unlock()
	select {
	case g.beat <- struct{}{}:
	default:
	}
}

type readResult struct {
	found bool
	err   error
}

func (g *logGuard) run(ctx context.Context, cancel context.CancelCauseFunc) {
	defer close(g.done)
	silent := time.NewTimer(silentAfter)
	defer silent.Stop()
	var quiet *time.Timer
	var quietC <-chan time.Time
	if g.f.QuietAfter > 0 {
		quiet = time.NewTimer(g.f.QuietAfter)
		defer quiet.Stop()
		quietC = quiet.C
	}
	var read chan readResult // nil unless the bounded read is running
	defer func() {
		if read != nil {
			<-read // ctx is done by now, which ends the read
		}
	}()
	for {
		// A third cause, the other stream's witness, will be a case here.
		select {
		case <-ctx.Done():
			return
		case <-g.beat:
			silent.Stop()
			if quiet != nil {
				quiet.Reset(g.f.QuietAfter)
			}
		case <-quietC:
			cancel(errQuiet)
			return
		case <-silent.C:
			g.f.mu.Lock()
			called := g.called
			g.f.mu.Unlock()
			if !called {
				read = make(chan readResult, 1)
				go func(res chan<- readResult) { res <- g.readLog(ctx) }(read)
			}
		case r := <-read:
			read = nil
			g.judge(ctx, cancel, r)
		}
	}
}

// readLog asks Docker, outside the stream, whether there is a line to deliver.
func (g *logGuard) readLog(ctx context.Context) (r readResult) {
	rctx, cancel := context.WithTimeout(ctx, confirmTimeout)
	defer cancel()
	r.err = g.f.Docker.LogLines(rctx, g.f.Target, g.since, func(string) bool {
		r.found = true
		return false
	})
	if r.err == nil {
		r.err = rctx.Err()
	}
	return r
}

// judge turns the bounded read into healthy or stuck. A stream that called
// back meanwhile, or a connection already closed, makes the result moot.
func (g *logGuard) judge(ctx context.Context, cancel context.CancelCauseFunc, r readResult) {
	f := g.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if g.called || ctx.Err() != nil {
		return
	}
	if !r.found && r.err == nil {
		f.stuck, g.empty = stuckState{}, true
		return
	}
	if f.stuck.since.IsZero() {
		f.stuck.since = g.opened
	}
	why := "though Docker has lines"
	if !r.found {
		why = "and reading the log failed: " + r.err.Error()
	}
	f.stuck.problem = fmt.Sprintf("the log stream of %s delivers nothing since %s, %s",
		f.Target, f.stuck.since.UTC().Format(time.RFC3339), why)
	cancel(errStuck)
}

func (f *Follower) clearStuck() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stuck = stuckState{}
}

// warnStuck logs the problem once per stuck period.
func (f *Follower) warnStuck() {
	f.mu.Lock()
	problem, warned := f.stuck.problem, f.stuck.warned
	f.stuck.warned = problem != ""
	f.mu.Unlock()
	if problem != "" && !warned {
		f.warnf("log stream stuck", "problem", problem)
	}
}

func (f *Follower) warnf(msg string, args ...any) {
	if f.Log != nil {
		f.Log.Warn(msg, args...)
	}
}

// StreamHungEvent builds the event for a stream ("log" or "docker") that had
// stopped delivering; last is its last delivery, zero when unknown.
func StreamHungEvent(now time.Time, stream string, last time.Time) Event {
	now = now.UTC()
	raw, text := "null", "unknown"
	var lj any
	if !last.IsZero() {
		raw = last.UTC().Format(time.RFC3339Nano)
		text, lj = last.UTC().Format(time.RFC3339), raw
	}
	what := "the dhcpd log stream"
	if stream == "docker" {
		what = "the Docker event stream"
	}
	d, _ := json.Marshal(map[string]any{"stream": stream, "last": lj, "found": now.Format(time.RFC3339Nano)})
	return Event{ID: ID(now, "stream-hung "+stream+" "+raw), Type: StreamHung, Time: now, Source: SourcePublisher,
		Detail: d, Line: what + " had stopped delivering; last delivery " + text + "; reopened"}
}
