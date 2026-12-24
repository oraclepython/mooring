package dhcpevent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// DockerAPI is the part of the Docker client the follower uses.
type DockerAPI interface {
	Inspect(ctx context.Context, container string) (helperproto.State, error)
	FollowLogs(ctx context.Context, container string, since time.Time, fn func(line string) bool) error
	Events(ctx context.Context, container string, since time.Time, fn func(helperproto.DockerEvent) bool) error
	LogLines(ctx context.Context, container string, since time.Time, fn func(line string) bool) error
}

// Gap reasons.
const (
	GapNoCursor          = "no-cursor"
	GapContainerRecreate = "container-recreated"
	GapLogRotated        = "log-rotated"
	GapDockerEvents      = "docker-events"
	GapCursorCorrupt     = "cursor-corrupt"
	GapSpoolCorrupt      = "spool-corrupt"
)

// inspectTimeout bounds one Docker inspect, so only the two long streams can block.
var inspectTimeout = 30 * time.Second

// stuckAfter is how long inspect may fail in one loop, or the handling of one
// line or event may take, before Health reports stuck.
var stuckAfter = 2 * time.Minute

// Health is the publisher's state for the events protocol (leg 20). The
// follower fills Stuck and Problem; the server adds Epoch and Last.
type Health struct {
	Epoch   string `json:"epoch"`
	Last    uint64 `json:"last"`
	Stuck   bool   `json:"stuck"`
	Problem string `json:"problem,omitempty"`
}

const (
	cursorSaveEvery = 5 * time.Second
	defaultReplay   = 5 * time.Second
	lateDieWindow   = 2 * time.Second // a streamed die this close to an inspect-built one is the same death (leg 21)
)

// Follower reads dhcpd's container log and Docker's start/die events into
// a Spool. Whatever it could not see becomes a gap event.
type Follower struct {
	Docker     DockerAPI
	Target     string // container name
	Marker     string // start marker
	Spool      *Spool
	Lines      *LogRing // nil: lines are not kept
	CursorPath string
	Now        func() time.Time                // nil = time.Now
	Log        *slog.Logger                    // one line per reconnect/gap, never event contents
	Backoff    func(attempt int) time.Duration // nil = 1s doubling to 30s
	// ReplayWait is how long a Docker events replay may take to show the
	// start of a container started while unwatched; 0 = 5 s.
	ReplayWait time.Duration
	// QuietAfter closes and reopens a log stream that delivered no line for
	// this long, in case it hangs; 0 = off.
	QuietAfter time.Duration

	inspectDie struct { // the last inspect-built die; events loop goroutine only (leg 21)
		id   string
		at   time.Time
		code int
	}

	mu        sync.Mutex
	cur       Cursor
	lastSaved time.Time
	dirty     bool
	wake      chan struct{}        // a Docker start event: reconnect the log now
	failSince map[string]time.Time // per loop: first failed inspect of the current run
	failErr   map[string]string    // per loop: the latest inspect error
	stuck     stuckState           // the log stream delivers nothing
	conn      logConn
	// busy: per loop, when the handling of the line or event under way began.
	busy     map[string]time.Time
	onHandle func(loop string) // test hook, called once that is noted; nil
	// waitingStart: the log loop waits on wake for a stopped dhcpd.
	waitingStart bool
	checkEvents  chan time.Time // inspect showed a change at this time
	reopenEvents chan struct{}
	reopenLog    chan uint64 // number of the log connection to close

	noCursorReason string // reason of the first gap when the cursor is empty; "" = no-cursor
}

func (f *Follower) now() time.Time {
	if f.Now != nil {
		return f.Now().UTC()
	}
	return time.Now().UTC()
}

func (f *Follower) backoff(n int) time.Duration {
	if f.Backoff != nil {
		return f.Backoff(n)
	}
	d := time.Second
	for i := 0; i < n && d < 30*time.Second; i++ {
		d *= 2
	}
	return min(d, 30*time.Second)
}

func (f *Follower) logf(msg string, args ...any) {
	if f.Log != nil {
		f.Log.Info(msg, args...)
	}
}

// sleep waits the back-off for attempt, or until wake fires (when given);
// false when ctx ended.
func (f *Follower) sleep(ctx context.Context, attempt int, wake <-chan struct{}) bool {
	d := f.backoff(attempt)
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
		return true
	case <-t.C:
		return true
	}
}

// Run follows until ctx is done (then returns nil). Docker errors are
// retried; a spool or cursor write error is returned.
func (f *Follower) Run(ctx context.Context) error {
	c, _, err := LoadCursor(f.CursorPath)
	if errors.Is(err, ErrCursorCorrupt) {
		if f.Log != nil {
			f.Log.Error("cursor damaged; moved aside and starting without it", "err", err.Error())
		}
		if rerr := os.Rename(f.CursorPath, f.CursorPath+".corrupt"); rerr != nil {
			return fmt.Errorf("follow: %w", rerr)
		}
		c, err, f.noCursorReason = Cursor{}, nil, GapCursorCorrupt
	}
	if err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	dirty := false
	if c.EventTime.IsZero() && !c.LogTime.IsZero() {
		// A crash between the loops' first saves: the log position is the
		// best baseline for what Docker events may have been missed.
		c.EventTime, dirty = c.LogTime, true
	}
	f.mu.Lock()
	f.cur, f.lastSaved, f.dirty = c, time.Now(), dirty
	f.wake = make(chan struct{}, 1)
	f.checkEvents = make(chan time.Time, 1)
	f.reopenEvents = make(chan struct{}, 1)
	f.reopenLog = make(chan uint64, 1)
	f.busy = map[string]time.Time{}
	f.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	go func() { errs <- f.logsLoop(ctx) }()
	go func() { errs <- f.eventsLoop(ctx, c.ContainerID) }()
	var first error
	for range 2 {
		if err := <-errs; err != nil && first == nil {
			first = err
			cancel()
		}
	}
	f.mu.Lock()
	err = f.saveLocked()
	f.mu.Unlock()
	if first != nil {
		return first
	}
	return err
}

// update changes the cursor under the lock and saves it when save is set
// or the last save is older than 5 s.
func (f *Follower) update(save bool, fn func(*Cursor)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.cur)
	f.dirty = true
	if save || time.Since(f.lastSaved) >= cursorSaveEvery {
		return f.saveLocked()
	}
	return nil
}

func (f *Follower) saveLocked() error {
	if !f.dirty {
		return nil
	}
	if err := SaveCursor(f.CursorPath, f.cur); err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	f.dirty, f.lastSaved = false, time.Now()
	return nil
}

func (f *Follower) snapshot() Cursor {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}

func (f *Follower) appendEvent(e Event) error {
	if _, _, err := f.Spool.Append(e); err != nil {
		return fmt.Errorf("follow: spool: %w", err)
	}
	return nil
}

// GapEvent builds a gap event (seq set by the spool); start nil = unknown.
func GapEvent(now time.Time, start *time.Time, end time.Time, reason string) Event {
	s := "null"
	var sj any
	if start != nil {
		s = start.UTC().Format(time.RFC3339Nano)
		sj = s
	}
	d, _ := json.Marshal(map[string]any{"start": sj, "end": end.UTC().Format(time.RFC3339Nano), "reason": reason})
	return Event{ID: ID(now, "gap "+reason+" "+s), Type: Gap, Time: now, Source: SourcePublisher, Detail: d}
}

// gap stores a gap event; start nil means unknown.
func (f *Follower) gap(start *time.Time, end time.Time, reason string) error {
	f.logf("gap", "reason", reason)
	return f.appendEvent(GapEvent(f.now(), start, end, reason))
}

// inspect retries until the target can be inspected; ok is false when ctx
// ended first.
func (f *Follower) inspect(ctx context.Context, what string) (helperproto.State, bool) {
	for attempt := 0; ; attempt++ {
		ictx, cancel := context.WithTimeout(ctx, inspectTimeout)
		st, err := f.Docker.Inspect(ictx, f.Target)
		cancel()
		if err == nil {
			f.mu.Lock()
			delete(f.failSince, what)
			delete(f.failErr, what)
			f.mu.Unlock()
			return st, true
		}
		if ctx.Err() != nil {
			return st, false
		}
		f.mu.Lock()
		if f.failSince == nil {
			f.failSince, f.failErr = map[string]time.Time{}, map[string]string{}
		}
		if _, ok := f.failSince[what]; !ok {
			f.failSince[what] = f.now()
		}
		f.failErr[what] = err.Error()
		f.mu.Unlock()
		if attempt == 0 {
			f.logf("docker inspect failed, retrying", "loop", what, "err", err)
		}
		if !f.sleep(ctx, attempt, nil) {
			return st, false
		}
	}
}

func lineHash(msg string) string {
	h := sha256.Sum256([]byte(msg))
	return hex.EncodeToString(h[:])[:16]
}

func (f *Follower) logsLoop(ctx context.Context) error {
	attempt := 0
	// closedAt: when we closed the last connection that told us anything; zero
	// when we did not.
	var closedAt time.Time
	unchecked := false // a connection ended with an error: check at the next inspect
	for ctx.Err() == nil {
		st, ok := f.inspect(ctx, "logs")
		if !ok {
			return nil
		}
		if unchecked {
			unchecked = false
			f.checkWitness(st)
		}
		// The container-recreated gap reports this period: the new container's
		// old lines are no proof of a hang.
		if id := f.snapshot().ContainerID; id != "" && id != st.ID {
			closedAt = time.Time{}
		}
		since, check, err := f.planLogs(st)
		if err != nil {
			return err
		}
		first, progressed, judged := true, false, false
		var ferr error
		cctx, cancel := context.WithCancelCause(ctx)
		opened := f.now()
		g := f.guardLog(cctx, cancel, f.logOpened(opened), since, opened)
		err = f.Docker.FollowLogs(cctx, f.Target, since, func(line string) bool {
			g.heard()
			defer g.handled()
			defer f.began("logs")()
			stamp, msg := helperproto.SplitStamp(line)
			ts, perr := time.Parse(time.RFC3339Nano, stamp)
			if stamp == "" || perr != nil {
				return cctx.Err() == nil
			}
			ts = ts.UTC()
			c := f.snapshot()
			h := lineHash(msg)
			seen := ts.Before(c.LogTime) || (ts.Equal(c.LogTime) && h == c.LogHash)
			// A new line that was already there when we closed the stream
			// before is one it should have delivered. The reopening may be
			// much later, so it proves nothing.
			if !closedAt.IsZero() && !seen && !judged {
				judged = true
				if closedAt.Sub(ts) > hungProof {
					f.warnf("log stream had stopped delivering")
					if ferr = f.appendEvent(StreamHungEvent(f.now(), "log", c.LogTime)); ferr != nil {
						return false
					}
				}
			}
			if first {
				first = false
				if check && ts.After(c.LogTime) {
					start := c.LogTime
					if ferr = f.gap(&start, ts, GapLogRotated); ferr != nil {
						return false
					}
				}
			}
			if seen {
				return cctx.Err() == nil
			}
			// Lines at the cursor's own timestamp are re-read and
			// re-processed; that is harmless only because the spool
			// dedupes events by ID (a window of recent IDs), so two
			// byte-identical lines at one nanosecond collapse to one.
			progressed = true
			if f.Lines != nil {
				f.Lines.Add(ts, msg)
			}
			saved := c.LogHash == "" // first line after a synthetic cursor
			if ev, isEv := Parse(ts, msg, f.Marker); isEv {
				if ferr = f.appendEvent(ev); ferr != nil {
					return false
				}
				saved = true
			}
			if ferr = f.update(saved, func(c *Cursor) { c.LogTime, c.LogHash = ts, h }); ferr != nil {
				return false
			}
			return cctx.Err() == nil
		})
		f.logEnded()
		cancel(nil)
		<-g.done
		cause := context.Cause(cctx) // the first cancel: ours, if the guard closed it
		if ferr != nil {
			return ferr
		}
		if ctx.Err() != nil {
			return nil
		}
		if progressed {
			attempt = 0
		}
		reopen := errors.Is(cause, errQuiet) || errors.Is(cause, errWitness)
		closed := reopen || errors.Is(cause, errStuck)
		if closed {
			closedAt = g.closedAt
		} else if g.called || g.empty {
			closedAt = time.Time{}
		}
		if err == nil && !closed {
			f.clearStuck()
		}
		if reopen {
			f.logf("reopening the log stream", "cause", cause)
			continue
		}
		if errors.Is(cause, errStuck) {
			f.warnStuck()
		} else if err != nil {
			unchecked = true
			f.logf("log stream failed, reconnecting", "err", err)
		} else if st, ok := f.inspect(ctx, "logs"); !ok {
			return nil
		} else if !st.Running {
			f.checkWitness(st)
			// A stopped container is never re-streamed on a timer: only a
			// Docker start event (or ctx) ends the wait. A start missed
			// meanwhile is replayed when the events stream reconnects.
			f.logf("dhcpd not running, waiting for a Docker start event")
			if !f.awaitStart(ctx) {
				return nil
			}
			attempt = 0
			continue
		} else {
			f.checkWitness(st)
			f.logf("log stream ended, reconnecting")
		}
		// A stream error or an end while running backs off, growing while
		// nothing new arrives; a Docker start event cuts it short.
		if !f.sleep(ctx, attempt, f.wake) {
			return nil
		}
		attempt++
	}
	return nil
}

// Health reports stuck when docker inspect has failed in one loop for at
// least stuckAfter (logs checked first, then events), computed from the
// stamps on each call, or when the log stream is stuck, or a loop has been
// handling one line or event that long.
func (f *Follower) Health() Health {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	for _, loop := range []string{"logs", "events"} {
		since, ok := f.failSince[loop]
		if ok && now.Sub(since) >= stuckAfter {
			return Health{Stuck: true, Problem: fmt.Sprintf("docker inspect of %s failing since %s (%s loop): %s",
				f.Target, since.UTC().Format(time.RFC3339), loop, f.failErr[loop])}
		}
	}
	if f.stuck.problem != "" {
		return Health{Stuck: true, Problem: f.stuck.problem}
	}
	for _, b := range []struct{ loop, what string }{{"logs", "a log line"}, {"events", "a Docker event"}} {
		since, ok := f.busy[b.loop]
		if ok && now.Sub(since) >= stuckAfter {
			return Health{Stuck: true, Problem: fmt.Sprintf("the follower is blocked on %s since %s",
				b.what, since.UTC().Format(time.RFC3339))}
		}
	}
	return Health{}
}

// began notes that loop handles a line or event; the returned func that it is
// done. A follower blocked in between keeps its streams open and looks healthy.
func (f *Follower) began(loop string) (done func()) {
	f.mu.Lock()
	f.busy[loop] = f.now()
	f.mu.Unlock()
	if f.onHandle != nil {
		f.onHandle(loop)
	}
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.busy, loop)
	}
}

// planLogs decides where to read from and appends the gap (if any) that
// the cursor implies. check says the first line received must prove
// continuity.
func (f *Follower) planLogs(st helperproto.State) (since time.Time, check bool, err error) {
	c := f.snapshot()
	now := f.now()
	switch {
	case c.ContainerID == "":
		reason := GapNoCursor
		if f.noCursorReason != "" {
			reason = f.noCursorReason
		}
		if err := f.gap(nil, now, reason); err != nil {
			return since, false, err
		}
		err := f.update(true, func(c *Cursor) {
			c.ContainerID, c.LogTime, c.LogHash = st.ID, now, ""
			if c.EventTime.IsZero() {
				c.EventTime = now // one saved baseline for both loops
			}
		})
		return now, false, err
	case c.ContainerID != st.ID:
		start := c.LogTime
		var sp *time.Time
		if !start.IsZero() {
			sp = &start
		}
		if err := f.gap(sp, st.StartedAt, GapContainerRecreate); err != nil {
			return since, false, err
		}
		err := f.update(true, func(c *Cursor) { c.ContainerID, c.LogTime, c.LogHash = st.ID, time.Time{}, "" })
		return time.Time{}, false, err
	}
	if c.LogTime.IsZero() {
		return time.Time{}, false, nil
	}
	return c.LogTime.Add(-time.Second), c.LogHash != "", nil
}

func (f *Follower) eventsLoop(ctx context.Context, lastID string) error {
	attempt := 0
	var closedAt time.Time // as in logsLoop
	for ctx.Err() == nil {
		// Signals sent before this opening are moot: it resumes from EventTime
		// and compares with the inspect below. Later ones must survive it.
		select {
		case <-f.checkEvents:
		default:
		}
		select {
		case <-f.reopenEvents:
		default:
		}
		st, ok := f.inspect(ctx, "events")
		if !ok {
			return nil
		}
		if st.Running && f.isWaiting() {
			// A start only inspect shows must wake the log loop too.
			select {
			case f.wake <- struct{}{}:
			default:
			}
		}
		recreated := lastID != "" && lastID != st.ID
		lastID = st.ID
		c := f.snapshot()
		since := c.EventTime
		// Replay check: a start or a stop after the baseline must show up
		// in Docker's replay, else it is reported from inspect.
		chk := replayCheck{
			start: !since.IsZero() && st.StartedAt.After(since),
			died:  !since.IsZero() && st.FinishedAt.After(since),
		}
		if recreated {
			// The logs loop reports container-recreated for this period; a
			// docker-events gap would repeat it (B-141).
			chk.start = false
			// 1 s slack: a start event stamped at or just before StartedAt
			// must still be replayed (as in planLogs).
			from := st.StartedAt.Add(-time.Second)
			if from.After(since) {
				since = from
				if err := f.update(true, func(c *Cursor) {
					if from.After(c.EventTime) {
						c.EventTime = from
					}
				}); err != nil {
					return err
				}
			}
		}
		if since.IsZero() {
			since = f.now()
			if err := f.update(true, func(c *Cursor) {
				if c.EventTime.IsZero() { // the log loop may have set a baseline
					c.EventTime = since
				}
			}); err != nil {
				return err
			}
		}
		res, err := f.streamEvents(ctx, st, since, chk, closedAt, c.EventTime)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if res.progressed {
			attempt = 0
		}
		if res.reopen {
			closedAt = f.now()
			f.logf("reopening the Docker event stream")
			continue
		}
		if res.settled {
			closedAt = time.Time{}
		}
		if !f.sleep(ctx, attempt, nil) {
			return nil
		}
		attempt++
	}
	return nil
}

// replayCheck says which downtime facts inspect shows that the replayed
// Docker events must confirm.
type replayCheck struct{ start, died bool }

// eventsResult is how one Events connection went.
type eventsResult struct {
	progressed bool // it delivered something new
	settled    bool // it delivered, or nothing was left to check
	reopen     bool // we closed it: reopen at once
}

// streamEvents runs one Events connection. It returns a fatal error only.
// closedAt is when we closed the connection before, zero when we did not; last
// is the EventTime at this opening.
func (f *Follower) streamEvents(ctx context.Context, st helperproto.State, since time.Time, chk replayCheck, closedAt, last time.Time) (res eventsResult, err error) {
	reported := false
	// hung stores, once, that the stream before this one had stopped delivering.
	hung := func() error {
		if closedAt.IsZero() || reported {
			return nil
		}
		reported = true
		f.warnf("Docker event stream had stopped delivering")
		return f.appendEvent(StreamHungEvent(f.now(), "docker", last))
	}
	// old: a fact from t should have reached the stream before this one.
	old := func(t time.Time) bool { return closedAt.Sub(t) > hungProof }
	sctx, cancel := context.WithCancel(ctx)
	ch := make(chan helperproto.DockerEvent)
	done := make(chan error, 1)
	go func() {
		done <- f.Docker.Events(sctx, f.Target, since, func(e helperproto.DockerEvent) bool {
			select {
			case ch <- e:
				return true
			case <-sctx.Done():
				return false
			}
		})
	}()
	finished := false
	defer func() {
		cancel()
		if !finished {
			<-done
		}
	}()

	var timer <-chan time.Time
	if chk.start || chk.died {
		w := f.ReplayWait
		if w <= 0 {
			w = defaultReplay
		}
		t := time.NewTimer(w)
		defer t.Stop()
		timer = t.C
	}
	res.settled = !chk.start && !chk.died
	sawStart, sawDie := false, false
	var want time.Time               // change the stream has to show
	var wantC, dieC <-chan time.Time // witness waits
	var dieConn uint64               // log connection a delivered die should end
	for {
		select {
		case e := <-ch:
			done := f.began("events")
			res.progressed = res.progressed || e.Time.After(since) // a replayed old event is no progress
			res.settled = true
			if e.Time.After(since) && old(e.Time) {
				if err := hung(); err != nil {
					return res, err
				}
			}
			if e.Action == "start" && !e.Time.Before(st.StartedAt) {
				sawStart = true
			}
			if e.Action == "die" && !e.Time.Before(st.FinishedAt) {
				sawDie = true
			}
			err := f.handleDockerEvent(e)
			done()
			if err != nil {
				return res, err
			}
			if e.Action == "die" {
				if n, ok := f.openLogBefore(e.Time); ok {
					dieConn, dieC = n, time.After(witnessWait)
				}
			}
		case x := <-f.checkEvents:
			if x.After(want) {
				want, wantC = x, time.After(witnessWait)
			}
		case <-wantC:
			wantC = nil
			// A pending replay check reports by itself.
			if timer == nil && f.snapshot().EventTime.Before(want) {
				res.reopen = true
				return res, nil
			}
		case <-dieC:
			dieC = nil
			if f.stillOpen(dieConn) {
				offer(f.reopenLog, dieConn)
			}
		case <-f.reopenEvents:
			res.reopen = true
			return res, nil
		case <-timer:
			timer = nil
			res.settled = true
			if (chk.start && !sawStart && old(st.StartedAt)) || (chk.died && !sawDie && old(st.FinishedAt)) {
				if err := hung(); err != nil {
					return res, err
				}
			}
			if chk.start && !sawStart {
				start := since
				if err := f.gap(&start, st.StartedAt, GapDockerEvents); err != nil {
					return res, err
				}
			}
			if chk.died && !sawDie {
				// A late streamed die for the same death is dropped (lateDie).
				code := strconv.Itoa(st.ExitCode)
				ev := Event{Type: Died, Time: st.FinishedAt, Source: SourceDocker,
					ID:     ID(st.FinishedAt, "docker die "+st.ID+" "+code),
					Detail: json.RawMessage(`{"exit_code":` + code + `,"from_inspect":true}`)}
				if err := f.appendEvent(ev); err != nil {
					return res, err
				}
				f.inspectDie.id, f.inspectDie.at, f.inspectDie.code = st.ID, st.FinishedAt, st.ExitCode
				f.logf("died event from inspect")
			}
			if err := f.update(true, func(c *Cursor) {
				for _, t := range []time.Time{st.StartedAt, st.FinishedAt} {
					if t.After(c.EventTime) {
						c.EventTime = t
					}
				}
			}); err != nil {
				return res, err
			}
		case derr := <-done:
			finished = true
			if derr != nil && ctx.Err() == nil {
				f.logf("docker event stream failed, reconnecting", "err", derr)
			} else {
				f.logf("docker event stream ended, reconnecting")
			}
			return res, nil
		case <-ctx.Done():
			return res, nil
		}
	}
}

func (f *Follower) handleDockerEvent(e helperproto.DockerEvent) error {
	t := e.Time.UTC()
	save := false
	if e.Action == "die" && f.lateDie(e, t) {
		f.logf("late docker die already reported from inspect")
	} else if e.Action == "die" {
		code := "-"
		ev := Event{Type: Died, Time: t, Source: SourceDocker}
		if e.HasExit {
			code = strconv.Itoa(e.ExitCode)
			ev.Detail = json.RawMessage(`{"exit_code":` + code + `}`)
		}
		ev.ID = ID(t, "docker die "+e.ContainerID+" "+code)
		if err := f.appendEvent(ev); err != nil {
			return err
		}
		save = true
	}
	if e.Action == "start" {
		if t.After(f.inspectDie.at) {
			f.inspectDie.id = "" // started again: the next die is a new death
		}
		select { // a start cuts the log loop's back-off short
		case f.wake <- struct{}{}:
		default:
		}
	}
	return f.update(save, func(c *Cursor) {
		if t.After(c.EventTime) {
			c.EventTime = t
		}
	})
}

// lateDie reports whether a streamed die is the death already reported from
// inspect (same container, within lateDieWindow, same exit code when it has
// one). A match clears the remembered die: at most one drop per inspect die.
// A later start clears it too: the next die is a new death.
func (f *Follower) lateDie(e helperproto.DockerEvent, t time.Time) bool {
	d := t.Sub(f.inspectDie.at)
	if d < 0 {
		d = -d
	}
	if f.inspectDie.id == "" || e.ContainerID != f.inspectDie.id || d > lateDieWindow ||
		(e.HasExit && e.ExitCode != f.inspectDie.code) {
		return false
	}
	f.inspectDie.id = ""
	return true
}
