package dhcpevent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// A Docker log stream can hang without an error or an end. These limits
// bound how long that stays unnoticed; variables so tests can shorten them.
var (
	silentAfter    = 30 * time.Second // no callback since the opening: check the log
	confirmTimeout = 30 * time.Second // bound of that check
	// A new line this much older than the close of the stream before proves a
	// hang; also how long a stream has to deliver a line the read found.
	hungProof   = 2 * time.Second
	witnessWait = 5 * time.Second // how long one stream has to show what the other one saw
)

// Why the follower itself closed a log connection.
var (
	errQuiet = errors.New("log stream quiet")
	errStuck = errors.New("log stream stuck")
	// errWitness: the event stream saw dhcpd stop and the log did not end.
	errWitness = errors.New("log stream outlived dhcpd")
)

// stuckState is the current run of connections that delivered nothing
// although the log could not be shown to be empty. Under Follower.mu.
type stuckState struct {
	since   time.Time // opening of the first stuck connection
	problem string    // "" = not stuck
	warned  bool
}

// The two streams check each other: what one sees, the other has witnessWait
// to show, else it is closed and opened again.

// logConn is the current log connection. Under Follower.mu.
type logConn struct {
	n      uint64 // grows, never reused
	opened time.Time
	open   bool
}

// offer puts v on a channel of one, replacing an unread value. Each channel
// used with it has one sender.
func offer[T any](ch chan T, v T) {
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- v:
	default:
	}
}

// reopenEventStream asks the events loop to close its connection and resume.
func (f *Follower) reopenEventStream() {
	select {
	case f.reopenEvents <- struct{}{}:
	default:
	}
}

func (f *Follower) logOpened(opened time.Time) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.conn = logConn{n: f.conn.n + 1, opened: opened, open: true}
	return f.conn.n
}

func (f *Follower) logEnded() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.conn.open = false
}

// openLogBefore returns the number of the open log connection, if it was
// opened before t: a stop at t should end it.
func (f *Follower) openLogBefore(t time.Time) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conn.n, f.conn.open && t.After(f.conn.opened)
}

func (f *Follower) stillOpen(n uint64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conn.open && f.conn.n == n
}

// checkWitness tells the events loop of a start or stop that inspect shows and
// the event stream has not delivered yet.
func (f *Follower) checkWitness(st helperproto.State) {
	x := st.StartedAt
	if st.FinishedAt.After(x) {
		x = st.FinishedAt
	}
	if seen := f.snapshot().EventTime; !seen.IsZero() && x.After(seen) {
		offer(f.checkEvents, x)
	}
}

func (f *Follower) setWaiting(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waitingStart = v
}

func (f *Follower) isWaiting() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitingStart
}

// awaitStart waits for a start of the stopped dhcpd; false when ctx ended. A
// hung event stream would hide it, so the stream is reopened every QuietAfter.
func (f *Follower) awaitStart(ctx context.Context) bool {
	f.setWaiting(true)
	defer f.setWaiting(false)
	var quiet *time.Timer
	var quietC <-chan time.Time
	if f.QuietAfter > 0 {
		quiet = time.NewTimer(f.QuietAfter)
		defer quiet.Stop()
		quietC = quiet.C
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case <-f.wake:
			return true
		case <-quietC:
			f.reopenEventStream()
			quiet.Reset(f.QuietAfter)
		}
	}
}

// logGuard watches one FollowLogs connection and owns its timers.
type logGuard struct {
	f      *Follower
	n      uint64    // number of the connection
	since  time.Time // of the connection, and so of the bounded read
	opened time.Time
	beat   chan struct{}
	done   chan struct{} // closed once the guard and its read have ended

	called bool // the stream called back; under f.mu
	busy   bool // a callback is running; under f.mu
	empty  bool // the bounded read found nothing; read after done

	closedAt time.Time // when the guard closed the connection; read after done
}

// guardLog starts the guard of the connection whose context is ctx.
func (f *Follower) guardLog(ctx context.Context, cancel context.CancelCauseFunc, n uint64, since, opened time.Time) *logGuard {
	g := &logGuard{f: f, n: n, since: since, opened: opened, beat: make(chan struct{}, 1), done: make(chan struct{})}
	go g.run(ctx, cancel)
	return g
}

// heard is called when a line callback begins, handled when it ends.
func (g *logGuard) heard() {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	g.called, g.busy = true, true
	g.f.stuck = stuckState{}
}

// handled signals the end of a callback; it never blocks on the guard.
func (g *logGuard) handled() {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	g.busy = false
	select {
	case g.beat <- struct{}{}:
	default:
	}
}

// closeIdle closes the connection unless a callback is running, or has ended
// and the guard has yet to see it: that beat starts the limits over. A follower
// busy with a line is not a quiet stream.
func (g *logGuard) closeIdle(cancel context.CancelCauseFunc, cause error) bool {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	if g.busy || len(g.beat) > 0 {
		return false
	}
	g.closedAt = g.f.now()
	cancel(cause)
	return true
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
	owed := false            // a witness close waits for a callback to end
	var late <-chan time.Time
	var held readResult // a read to judge when grace fires
	var grace <-chan time.Time
	defer func() {
		if read != nil {
			<-read // ctx is done by now, which ends the read
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-g.beat:
			silent.Stop()
			if quiet != nil {
				quiet.Reset(g.f.QuietAfter)
			}
			if owed {
				late = time.After(witnessWait) // the stream's time to end
			}
		case <-quietC:
			if g.closeIdle(cancel, errQuiet) {
				g.f.reopenEventStream() // it may hang as this one may
				return
			}
		case n := <-g.f.reopenLog:
			if n == g.n {
				if g.closeIdle(cancel, errWitness) {
					return
				}
				owed = true
			}
		case <-late:
			if g.closeIdle(cancel, errWitness) {
				return
			}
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
			if !r.found && r.err == nil {
				g.judge(ctx, cancel, r)
			} else {
				// The line may have been written during the read, with the
				// callback still on its way.
				held, grace = r, time.After(hungProof)
			}
		case <-grace:
			g.judge(ctx, cancel, held)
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
		f.Target, f.stuck.since.UTC().Format(shownTime), why)
	g.closedAt = f.now()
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

// shownTime is how a UTC moment reads in a text for people.
const shownTime = "02 Jan 2006, 15:04:05 MST"

// StreamHungEvent builds the event for a stream ("log" or "docker") that had
// stopped delivering; last is its last delivery, zero when unknown.
func StreamHungEvent(now time.Time, stream string, last time.Time) Event {
	now = now.UTC()
	raw, text := "null", "unknown"
	var lj any
	if !last.IsZero() {
		raw = last.UTC().Format(time.RFC3339Nano)
		text, lj = last.UTC().Format(shownTime), raw
	}
	what := "the dhcpd log stream"
	if stream == "docker" {
		what = "the Docker event stream"
	}
	d, _ := json.Marshal(map[string]any{"stream": stream, "last": lj, "found": now.Format(time.RFC3339Nano)})
	return Event{ID: ID(now, "stream-hung "+stream+" "+raw), Type: StreamHung, Time: now, Source: SourcePublisher,
		Detail: d, Line: what + " had stopped delivering; last delivery " + text + "; reopened"}
}
