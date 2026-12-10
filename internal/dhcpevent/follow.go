package dhcpevent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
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
}

// Gap reasons.
const (
	GapNoCursor          = "no-cursor"
	GapContainerRecreate = "container-recreated"
	GapLogRotated        = "log-rotated"
	GapDockerEvents      = "docker-events"
)

const (
	cursorSaveEvery = 5 * time.Second
	defaultReplay   = 5 * time.Second
)

// Follower reads dhcpd's container log and Docker's start/die events into
// a Spool. Whatever it could not see becomes a gap event.
type Follower struct {
	Docker     DockerAPI
	Target     string // container name
	Marker     string // start marker
	Spool      *Spool
	CursorPath string
	Now        func() time.Time                // nil = time.Now
	Log        *slog.Logger                    // one line per reconnect/gap, never event contents
	Backoff    func(attempt int) time.Duration // nil = 1s doubling to 30s
	// ReplayWait is how long a Docker events replay may take to show the
	// start of a container started while unwatched; 0 = 5 s.
	ReplayWait time.Duration

	mu        sync.Mutex
	cur       Cursor
	lastSaved time.Time
	dirty     bool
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

// sleep waits the back-off for attempt; false when ctx ended.
func (f *Follower) sleep(ctx context.Context, attempt int) bool {
	d := f.backoff(attempt)
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// Run follows until ctx is done (then returns nil). Docker errors are
// retried; a spool or cursor write error is returned.
func (f *Follower) Run(ctx context.Context) error {
	c, _, err := LoadCursor(f.CursorPath)
	if err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	f.mu.Lock()
	f.cur, f.lastSaved, f.dirty = c, time.Now(), false
	f.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	go func() { errs <- f.logsLoop(ctx) }()
	go func() { errs <- f.eventsLoop(ctx) }()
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

// gap stores a gap event; start nil means unknown.
func (f *Follower) gap(start *time.Time, end time.Time, reason string) error {
	now := f.now()
	s := "null"
	var sj any
	if start != nil {
		s = start.UTC().Format(time.RFC3339Nano)
		sj = s
	}
	d, err := json.Marshal(map[string]any{"start": sj, "end": end.UTC().Format(time.RFC3339Nano), "reason": reason})
	if err != nil {
		return err
	}
	f.logf("gap", "reason", reason)
	return f.appendEvent(Event{ID: ID(now, "gap "+reason+" "+s), Type: Gap, Time: now, Source: SourcePublisher, Detail: d})
}

// inspect retries until the target can be inspected; ok is false when ctx
// ended first.
func (f *Follower) inspect(ctx context.Context, what string) (helperproto.State, bool) {
	for attempt := 0; ; attempt++ {
		st, err := f.Docker.Inspect(ctx, f.Target)
		if err == nil {
			return st, true
		}
		if ctx.Err() != nil {
			return st, false
		}
		if attempt == 0 {
			f.logf("docker inspect failed, retrying", "loop", what, "err", err)
		}
		if !f.sleep(ctx, attempt) {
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
	for ctx.Err() == nil {
		st, ok := f.inspect(ctx, "logs")
		if !ok {
			return nil
		}
		since, check, err := f.planLogs(st)
		if err != nil {
			return err
		}
		first, progressed := true, false
		var ferr error
		err = f.Docker.FollowLogs(ctx, f.Target, since, func(line string) bool {
			stamp, msg := helperproto.SplitStamp(line)
			ts, perr := time.Parse(time.RFC3339Nano, stamp)
			if stamp == "" || perr != nil {
				return ctx.Err() == nil
			}
			ts = ts.UTC()
			progressed = true
			c := f.snapshot()
			if first {
				first = false
				if check && ts.After(c.LogTime) {
					start := c.LogTime
					if ferr = f.gap(&start, ts, GapLogRotated); ferr != nil {
						return false
					}
				}
			}
			h := lineHash(msg)
			if ts.Before(c.LogTime) || (ts.Equal(c.LogTime) && h == c.LogHash) {
				return ctx.Err() == nil
			}
			saved := false
			if ev, isEv := Parse(ts, msg, f.Marker); isEv {
				if ferr = f.appendEvent(ev); ferr != nil {
					return false
				}
				saved = true
			}
			if ferr = f.update(saved, func(c *Cursor) { c.LogTime, c.LogHash = ts, h }); ferr != nil {
				return false
			}
			return ctx.Err() == nil
		})
		if ferr != nil {
			return ferr
		}
		if ctx.Err() != nil {
			return nil
		}
		if progressed {
			attempt = 0
		}
		if err != nil {
			f.logf("log stream failed, reconnecting", "err", err)
		} else {
			f.logf("log stream ended, reconnecting")
		}
		if !f.sleep(ctx, attempt) {
			return nil
		}
		attempt++
	}
	return nil
}

// planLogs decides where to read from and appends the gap (if any) that
// the cursor implies. check says the first line received must prove
// continuity.
func (f *Follower) planLogs(st helperproto.State) (since time.Time, check bool, err error) {
	c := f.snapshot()
	now := f.now()
	switch {
	case c.ContainerID == "":
		if err := f.gap(nil, now, GapNoCursor); err != nil {
			return since, false, err
		}
		err := f.update(true, func(c *Cursor) { c.ContainerID, c.LogTime, c.LogHash = st.ID, now, "" })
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

func (f *Follower) eventsLoop(ctx context.Context) error {
	attempt := 0
	for ctx.Err() == nil {
		st, ok := f.inspect(ctx, "events")
		if !ok {
			return nil
		}
		c := f.snapshot()
		since := c.EventTime
		check := !since.IsZero() && st.StartedAt.After(since)
		if since.IsZero() {
			since = f.now()
			if err := f.update(true, func(c *Cursor) { c.EventTime = since }); err != nil {
				return err
			}
		}
		progressed, err := f.streamEvents(ctx, st, since, check)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if progressed {
			attempt = 0
		}
		f.logf("docker event stream ended, reconnecting")
		if !f.sleep(ctx, attempt) {
			return nil
		}
		attempt++
	}
	return nil
}

// streamEvents runs one Events connection. It returns a fatal error only.
func (f *Follower) streamEvents(ctx context.Context, st helperproto.State, since time.Time, check bool) (progressed bool, err error) {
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
	if check {
		w := f.ReplayWait
		if w <= 0 {
			w = defaultReplay
		}
		t := time.NewTimer(w)
		defer t.Stop()
		timer = t.C
	}
	sawStart := false
	for {
		select {
		case e := <-ch:
			progressed = true
			if e.Action == "start" && !e.Time.Before(st.StartedAt) {
				sawStart = true
			}
			if err := f.handleDockerEvent(e); err != nil {
				return progressed, err
			}
		case <-timer:
			timer = nil
			if !sawStart {
				start := since
				if err := f.gap(&start, st.StartedAt, GapDockerEvents); err != nil {
					return progressed, err
				}
				if err := f.update(true, func(c *Cursor) {
					if st.StartedAt.After(c.EventTime) {
						c.EventTime = st.StartedAt
					}
				}); err != nil {
					return progressed, err
				}
			}
		case <-done:
			finished = true
			return progressed, nil
		case <-ctx.Done():
			return progressed, nil
		}
	}
}

func (f *Follower) handleDockerEvent(e helperproto.DockerEvent) error {
	t := e.Time.UTC()
	save := false
	if e.Action == "die" {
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
	return f.update(save, func(c *Cursor) {
		if t.After(c.EventTime) {
			c.EventTime = t
		}
	})
}
