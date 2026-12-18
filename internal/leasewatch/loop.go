// Package leasewatch watches dhcpd.leases with inotify and pushes whole
// snapshots of it to the API, but only while dhcpd runs and is ready. It
// never writes the file or the database (leg 9b design, section 6.1).
package leasewatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/filewatch"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/leases"
)

// Config is the watcher's settings; zero durations take the defaults noted.
type Config struct {
	Dir, File      string        // "/config", "dhcpd.leases"
	Debounce       time.Duration // 2s
	SafetyNet      time.Duration // 5m
	TruncatedRetry time.Duration // 500ms
	PushRetry      time.Duration // 30s: wait before a failed push is tried again
	Helper         func(ctx context.Context) (helperproto.TargetStatus, error)
	Push           func(ctx context.Context, s leases.Snapshot) (PushResult, error)
	Now            func() time.Time
	Log            *slog.Logger
}

// PushResult is the API's counts for a stored snapshot.
// PushSettings is the timing the API hands back with a push.
type PushSettings struct {
	DebounceMs       int `json:"debounce_ms"`
	SafetyNetSeconds int `json:"safety_net_seconds"`
}

type PushResult struct {
	Added  int `json:"added"`
	Kept   int `json:"kept"`
	Ended  int `json:"ended"`
	Pruned int `json:"pruned"`
	// Settings is what the API answered; never part of the read-now JSON.
	Settings *PushSettings `json:"-"`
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

	// editedRun is the dhcpd StartedAt of the run whose pushes carry the
	// edited-while-stopped note (#97); "" when none.
	editedRun string

	missingLogged, helperErrLogged bool

	debC, retryC <-chan time.Time
	deb, retry   *time.Timer
	net          *time.Ticker
}

func run(ctx context.Context, c Config, evs events, readNow <-chan ReadNowRequest) error {
	c = c.withDefaults()
	l := &loop{c: c, path: filepath.Join(c.Dir, c.File)}
	l.net = time.NewTicker(c.SafetyNet)
	defer l.net.Stop()
	defer func() {
		for _, t := range []*time.Timer{l.deb, l.retry} {
			if t != nil {
				t.Stop()
			}
		}
	}()
	l.sync(ctx)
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
			l.deb = time.NewTimer(l.c.Debounce)
			l.debC = l.deb.C
		case <-l.debC:
			l.debC = nil
			l.sync(ctx)
		case <-l.retryC:
			l.retryC = nil
			l.sync(ctx)
		case <-l.net.C:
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
	if st, err := l.c.Helper(ctx); err == nil && st.Running && st.Ready {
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

func (l *loop) notes(healthy bool) []string {
	n := []string{}
	if l.edited || (healthy && l.editedRun != "") {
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

	if herr == nil && l.helperErrLogged {
		l.c.Log.Info("dhcpd status available again")
		l.helperErrLogged = false
	}
	healthy := herr == nil && st.Running && st.Ready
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
	if healthy {
		switch {
		case l.edited:
			l.editedRun = st.StartedAt
		case l.editedRun != st.StartedAt:
			l.editedRun = "" // a new dhcpd run with no fresh edit
		}
	}
	snap := leases.Snapshot{
		Source:             leases.Source{Inode: stat.ino, Size: stat.size, MTime: time.Unix(0, stat.mtime).UTC(), ReadAt: &now},
		AuthoringByteOrder: file.AuthoringByteOrder,
		ServerDUID:         file.ServerDUID,
		Truncated:          file.Truncated,
		Leases:             file.Leases,
		Findings:           file.Findings,
		Notes:              l.notes(healthy),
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
		res.Preview = true
		res.Snapshot = &snap
		return res
	}

	counts, err := l.c.Push(ctx, snap)
	switch {
	case err == nil || errors.Is(err, ErrStale):
		l.edited, l.rearmed, l.safety = false, false, false
		l.lastPushed = stat
		if l.retry != nil {
			l.retry.Stop()
		}
		l.retryC = nil
		res.Stored = true
		if err == nil {
			res.Counts = &counts
			l.applySettings(counts.Settings)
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

// applySettings takes the debounce and safety-net timing the API answered; a
// value outside its range is ignored with a warning.
func (l *loop) applySettings(ps *PushSettings) {
	if ps == nil {
		return
	}
	changed := false
	if ms := ps.DebounceMs; ms >= 100 && ms <= 60000 {
		if d := time.Duration(ms) * time.Millisecond; d != l.c.Debounce {
			l.c.Debounce, changed = d, true
		}
	} else {
		l.c.Log.Warn("leases settings ignored", "debounce_ms", ms)
	}
	if n := ps.SafetyNetSeconds; n >= 30 && n <= 3600 {
		if d := time.Duration(n) * time.Second; d != l.c.SafetyNet {
			l.c.SafetyNet, changed = d, true
			if l.net != nil {
				l.net.Reset(d)
			}
		}
	} else {
		l.c.Log.Warn("leases settings ignored", "safety_net_s", n)
	}
	if changed {
		l.c.Log.Info("leases settings changed", "debounce_ms", l.c.Debounce.Milliseconds(), "safety_net_s", int(l.c.SafetyNet/time.Second))
	}
}
