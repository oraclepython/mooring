// Package leasewatch watches dhcpd.leases with inotify and pushes whole
// snapshots of it to the API, but only while dhcpd runs and is ready. It
// never writes the file or the database (leg 9b design, section 6.1).
package leasewatch

import (
	"context"
	"errors"
	"fmt"
	"github.com/oraclepython/mooring/internal/filewatch"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/leases"
)

// Config is the watcher's settings; zero durations take the defaults noted.
type Config struct {
	Dir, File      string        // "/config", "dhcpd.leases"
	Debounce       time.Duration // 2s
	SafetyNet      time.Duration // 5m
	StatusPoll     time.Duration // 10s: how often dhcpd's status is asked, to see starts
	LoopWindow     time.Duration // 30s: a start time changing again within it is a start loop
	TruncatedRetry time.Duration // 500ms
	PushRetry      time.Duration // 30s: wait before a failed push is tried again
	Helper         func(ctx context.Context) (helperproto.TargetStatus, error)
	Push           func(ctx context.Context, s leases.Snapshot) (PushResult, error)
	Now            func() time.Time
	Log            *slog.Logger
}

// PushResult is the API's counts for a stored snapshot.
type PushResult struct {
	Added  int `json:"added"`
	Kept   int `json:"kept"`
	Ended  int `json:"ended"`
	Pruned int `json:"pruned"`
}

// ReadNowRequest asks for an immediate read; the answer goes to Reply.
type ReadNowRequest struct{ Reply chan<- ReadNowResult }

// ReadNowResult is the answer to a read-now.
type ReadNowResult struct {
	Stored   bool                     `json:"stored"`
	Preview  bool                     `json:"preview"` // dhcpd not running: read but not pushed
	Dhcpd    helperproto.TargetStatus `json:"dhcpd"`
	ReadAt   time.Time                `json:"read_at"`
	Counts   *PushResult              `json:"counts,omitempty"`
	Leases   int                      `json:"leases"`
	Snapshot *leases.Snapshot         `json:"snapshot,omitempty"` // with Preview only
	Error    string                   `json:"error,omitempty"`
}

type event struct{ rearm bool }
type events <-chan event

func (c Config) withDefaults() Config {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&c.Debounce, 2*time.Second)
	def(&c.SafetyNet, 5*time.Minute)
	def(&c.StatusPoll, 10*time.Second)
	def(&c.LoopWindow, 30*time.Second)
	def(&c.TruncatedRetry, 500*time.Millisecond)
	def(&c.PushRetry, 30*time.Second)
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	return c
}

// Run watches until ctx ends (it then returns nil) or the watch cannot be
// set up. readNow may be nil.
func Run(ctx context.Context, c Config, readNow <-chan ReadNowRequest) error {
	c = c.withDefaults()
	src, err := filewatch.Watch(ctx, c.Dir, c.File, c.Log)
	if err != nil {
		return err
	}
	evs := make(chan event, 64)
	go func() {
		defer close(evs)
		for e := range src {
			select {
			case evs <- event{rearm: e.Rearm}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return run(ctx, c, evs, readNow)
}

// fstat is the identity of a file state.
type fstat struct {
	ino   uint64
	size  int64
	mtime int64 // UnixNano
}

type loop struct {
	c    Config
	path string

	lastRead, lastPushed fstat

	// notes collected since the last successful push
	edited, rearmed, safety bool
	unpushed                bool // read while dhcpd was not ready: owed a push

	lastStart    string
	lastChange   time.Time // when lastStart was first seen
	inLoop       bool
	pendingStart bool // a start seen and not yet synced

	missingLogged, helperErrLogged bool

	debC, retryC <-chan time.Time
	deb, retry   *time.Timer
}

func run(ctx context.Context, c Config, evs events, readNow <-chan ReadNowRequest) error {
	c = c.withDefaults()
	l := &loop{c: c, path: filepath.Join(c.Dir, c.File)}
	poll := time.NewTicker(c.StatusPoll)
	defer poll.Stop()
	net := time.NewTicker(c.SafetyNet)
	defer net.Stop()
	defer func() {
		for _, t := range []*time.Timer{l.deb, l.retry} {
			if t != nil {
				t.Stop()
			}
		}
	}()
	l.poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-evs:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return errors.New("leases watch stopped")
			}
			if e.rearm {
				l.rearmed = true
			}
			if l.deb != nil {
				l.deb.Stop()
			}
			l.deb = time.NewTimer(c.Debounce)
			l.debC = l.deb.C
		case <-l.debC:
			l.debC = nil
			l.sync(ctx)
		case <-l.retryC:
			l.retryC = nil
			l.sync(ctx)
		case <-poll.C:
			l.poll(ctx)
		case <-net.C:
			l.safetyNet(ctx)
		case rq := <-readNow:
			rq.Reply <- l.sync(ctx)
		}
	}
}

func toStat(fi fs.FileInfo) fstat {
	s := fstat{size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		s.ino = st.Ino
	}
	return s
}

// poll asks dhcpd's status, to see starts and to catch up a read that
// waited for dhcpd.
func (l *loop) poll(ctx context.Context) {
	st, err := l.c.Helper(ctx)
	if err != nil {
		if !l.helperErrLogged {
			l.c.Log.Warn("dhcpd status unavailable", "err", err)
			l.helperErrLogged = true
		}
		return
	}
	l.helperErrLogged = false
	now := l.c.Now()
	if st.StartedAt != "" && st.StartedAt != l.lastStart {
		if !l.lastChange.IsZero() && now.Sub(l.lastChange) < l.c.LoopWindow && !l.inLoop {
			l.inLoop = true
			l.c.Log.Warn("dhcpd start loop: waiting")
		}
		l.lastStart, l.lastChange, l.pendingStart = st.StartedAt, now, true
	} else if l.inLoop && now.Sub(l.lastChange) >= l.c.LoopWindow {
		l.inLoop = false
		l.c.Log.Info("dhcpd start loop over")
	}
	ready := st.Running && st.Ready && !l.inLoop
	switch {
	case l.pendingStart && ready:
		l.pendingStart = false
		l.sync(ctx)
	case l.unpushed && ready:
		l.sync(ctx)
	}
}

// safetyNet runs every SafetyNet period. A file that differs from what was
// last read means an event was missed: it is synced with the safety-net
// note. An unchanged file is pushed too while dhcpd runs and is ready, as a
// heartbeat: the API's L-stale finding rests on a snapshot arriving every
// period, and a quiet network leaves the file untouched for hours.
func (l *loop) safetyNet(ctx context.Context) {
	fi, err := os.Stat(l.path)
	if err != nil {
		l.noteMissing(err)
		return
	}
	if toStat(fi) != l.lastRead {
		l.safety = true
		l.sync(ctx)
		return
	}
	if st, err := l.c.Helper(ctx); err == nil && st.Running && st.Ready && !l.inLoop {
		l.sync(ctx)
	}
}

func (l *loop) noteMissing(err error) {
	if errors.Is(err, fs.ErrNotExist) && !l.missingLogged {
		l.c.Log.Warn("leases file missing; waiting for it to appear", "path", l.path)
		l.missingLogged = true
	}
}

func (l *loop) readOnce() (*leases.File, fstat, error) {
	f, err := os.Open(l.path)
	if err != nil {
		return nil, fstat{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, fstat{}, err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, fstat{}, err
	}
	file, err := leases.Parse(b)
	if err != nil {
		return nil, fstat{}, err
	}
	return file, toStat(fi), nil
}

func (l *loop) read(ctx context.Context) (*leases.File, fstat, error) {
	file, st, err := l.readOnce()
	if err != nil {
		return nil, fstat{}, err
	}
	if file.Truncated {
		l.c.Log.Info("leases file truncated: reading again", "after", l.c.TruncatedRetry)
		select {
		case <-time.After(l.c.TruncatedRetry):
		case <-ctx.Done():
			return nil, fstat{}, ctx.Err()
		}
		if file, st, err = l.readOnce(); err != nil {
			return nil, fstat{}, err
		}
	}
	return file, st, nil
}

func (l *loop) notes() []string {
	n := []string{}
	if l.edited {
		n = append(n, leases.NoteEditedWhileStopped)
	}
	if l.rearmed {
		n = append(n, leases.NoteWatchRearmed)
	}
	if l.safety {
		n = append(n, leases.NoteSafetyNet)
	}
	return n
}

// sync reads the file and, when dhcpd runs and is ready, pushes it. The
// result is what a read-now is told.
func (l *loop) sync(ctx context.Context) ReadNowResult {
	now := l.c.Now()
	res := ReadNowResult{ReadAt: now}
	st, herr := l.c.Helper(ctx)
	res.Dhcpd = st
	if herr != nil {
		res.Error = "dhcpd status: " + herr.Error()
		if !l.helperErrLogged {
			l.c.Log.Warn("dhcpd status unavailable", "err", herr)
			l.helperErrLogged = true
		}
	}
	file, stat, err := l.read(ctx)
	if err != nil {
		l.noteMissing(err)
		if !errors.Is(err, fs.ErrNotExist) {
			l.c.Log.Error("leases file unreadable", "err", err)
		}
		res.Error = "leases file: " + err.Error()
		return res
	}
	l.missingLogged = false
	l.lastRead = stat
	res.Leases = len(file.Leases)

	healthy := herr == nil && st.Running && st.Ready && !l.inLoop
	if healthy {
		// Ask again now the file is read (the read may have waited for a
		// truncated retry): a dhcpd stopped or restarted meanwhile makes it
		// not ready, and the edit is remembered as for any stopped read.
		st2, err2 := l.c.Helper(ctx)
		if err2 != nil || !st2.Running || !st2.Ready || st2.StartedAt != st.StartedAt {
			healthy = false
			if err2 == nil {
				res.Dhcpd = st2
			}
		}
	}
	if !healthy && l.lastPushed != (fstat{}) && stat != l.lastPushed {
		l.edited = true
	}
	snap := leases.Snapshot{
		Source:             leases.Source{Inode: stat.ino, Size: stat.size, MTime: time.Unix(0, stat.mtime).UTC(), ReadAt: &now},
		AuthoringByteOrder: file.AuthoringByteOrder,
		ServerDUID:         file.ServerDUID,
		Truncated:          file.Truncated,
		Leases:             file.Leases,
		Findings:           file.Findings,
		Notes:              l.notes(),
	}
	if snap.Leases == nil {
		snap.Leases = []leases.Lease{}
	}
	if snap.Findings == nil {
		snap.Findings = []leases.Finding{}
	}
	if t, err := time.Parse(time.RFC3339, st.StartedAt); err == nil {
		t = t.UTC()
		snap.Source.DhcpdStartedAt = &t
	}
	if !healthy {
		l.unpushed = true
		res.Preview = true
		res.Snapshot = &snap
		return res
	}

	counts, err := l.c.Push(ctx, snap)
	switch {
	case err == nil || errors.Is(err, ErrStale):
		l.edited, l.rearmed, l.safety, l.unpushed = false, false, false, false
		l.lastPushed = stat
		if l.retry != nil {
			l.retry.Stop()
		}
		l.retryC = nil
		res.Stored = true
		if err == nil {
			res.Counts = &counts
		}
		l.c.Log.Info("leases pushed", "leases", len(snap.Leases), "stale", err != nil)
	default:
		l.c.Log.Error("leases push failed; retrying", "err", err, "in", l.c.PushRetry)
		if l.retry != nil {
			l.retry.Stop()
		}
		l.retry = time.NewTimer(l.c.PushRetry)
		l.retryC = l.retry.C
		res.Error = fmt.Sprintf("push: %v", err)
	}
	return res
}
