package dhcpevent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// dedupeWindow is how many of the newest stored IDs Append checks.
const dedupeWindow = 10000

const lastSeqFile = "last-seq"

const epochFile = "epoch"

// ErrSpoolCorrupt wraps every OpenSpool error that means the files are damaged (not an I/O error).
var ErrSpoolCorrupt = errors.New("spool damaged")

// Spool is an append-only, bounded, on-disk event log: JSON lines in
// segment files "seg-<first seq, 20 digits zero-padded>.jsonl" in dir.
type Spool struct {
	dir   string
	o     SpoolOptions
	epoch string

	mu     sync.RWMutex
	segs   []*segment // oldest first; the last one is being written
	total  int        // events across segs
	last   uint64     // newest seq ever stored
	cur    *os.File   // open handle of the last segment
	ids    map[string]struct{}
	ring   []string // insertion order of ids, at most dedupeWindow
	ringAt int
	notify chan struct{}
	closed bool

	damaged    chan struct{}
	damageOnce sync.Once
	damageErr  error // under mu
}

// SpoolOptions bounds a Spool.
type SpoolOptions struct {
	KeepAge    time.Duration    // 7*24h in the helper
	KeepMax    int              // 100000 in the helper
	SegmentMax int              // events per segment, 10000 in the helper
	Now        func() time.Time // nil = time.Now
	Log        *slog.Logger     // nil = slog.Default(); one Warn per cut torn tail, one Error on damage found while reading (leg 21)
}

type segment struct {
	first  uint64
	count  int
	newest time.Time // time of the newest event in it
	path   string
}

func (g *segment) lastSeq() uint64 { return g.first + uint64(g.count) - 1 }

func segName(first uint64) string { return fmt.Sprintf("seg-%020d.jsonl", first) }

// OpenSpool opens or creates the spool in dir. A torn final line in the
// last segment is cut off; an invalid line anywhere else is an error.
func OpenSpool(dir string, o SpoolOptions) (*Spool, error) {
	if o.SegmentMax < 1 {
		o.SegmentMax = 10000
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Spool{dir: dir, o: o, ids: map[string]struct{}{}, notify: make(chan struct{}), damaged: make(chan struct{})}
	ep, err := loadEpoch(dir, spoolIsEmpty(dir))
	if err != nil {
		return nil, err
	}
	s.epoch = ep

	if b, err := os.ReadFile(filepath.Join(dir, lastSeqFile)); err == nil {
		n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: bad %s: %v", ErrSpoolCorrupt, lastSeqFile, err)
		}
		s.last = n
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	names, err := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	for i, p := range names {
		first, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "seg-"), ".jsonl"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: bad segment name %s", ErrSpoolCorrupt, filepath.Base(p))
		}
		g := &segment{first: first, path: p}
		isLast := i == len(names)-1
		valid, bad, err := scanSegment(p, first, func(e Event) {
			g.count++
			g.newest = e.Time
			s.remember(e.ID)
		})
		if err != nil {
			return nil, err
		}
		if bad {
			if !isLast {
				return nil, fmt.Errorf("%w: invalid line in %s", ErrSpoolCorrupt, filepath.Base(p))
			}
			fi, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if err := os.Truncate(p, valid); err != nil {
				return nil, err
			}
			o.Log.Warn("spool: cut a damaged final line", "segment", filepath.Base(p), "bytes", fi.Size()-valid)
		}
		if g.count == 0 {
			// nothing stored (e.g. only a torn first line): the file is useless
			if err := os.Remove(p); err != nil {
				return nil, err
			}
			continue
		}
		if len(s.segs) > 0 && s.segs[len(s.segs)-1].lastSeq()+1 != first {
			return nil, fmt.Errorf("%w: gap before %s", ErrSpoolCorrupt, filepath.Base(p))
		}
		s.segs = append(s.segs, g)
		s.total += g.count
	}
	if n := len(s.segs); n > 0 {
		if l := s.segs[n-1].lastSeq(); l > s.last {
			s.last = l
		}
		f, err := os.OpenFile(s.segs[n-1].path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, err
		}
		s.cur = f
	}
	return s, nil
}

// scanSegment streams the events of one segment file to visit. Lines must be
// complete, valid JSON and carry the expected consecutive seq. At the first
// bad line it stops and reports bad=true with valid = bytes of good lines
// before it. If good data follows the bad line, that is an error (damage in
// the middle, not a torn tail).
func scanSegment(path string, first uint64, visit func(Event)) (valid int64, bad bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	want := first
	for {
		line, rerr := r.ReadBytes('\n')
		if len(line) == 0 && rerr == io.EOF {
			return valid, bad, nil
		}
		if rerr != nil && rerr != io.EOF {
			return valid, bad, rerr
		}
		var e Event
		ok := rerr == nil && json.Unmarshal(line, &e) == nil && e.Seq == want
		if bad {
			if ok {
				return valid, true, fmt.Errorf("%w: invalid line before valid data in %s", ErrSpoolCorrupt, filepath.Base(path))
			}
			continue
		}
		if !ok {
			bad = true
			continue
		}
		visit(e)
		want++
		valid += int64(len(line))
	}
}

// remember records id in the dedupe window. Caller holds the lock or is Open.
func (s *Spool) remember(id string) {
	if _, dup := s.ids[id]; dup {
		return
	}
	if len(s.ring) < dedupeWindow {
		s.ring = append(s.ring, id)
	} else {
		delete(s.ids, s.ring[s.ringAt])
		s.ring[s.ringAt] = id
		s.ringAt = (s.ringAt + 1) % dedupeWindow
	}
	s.ids[id] = struct{}{}
}

// Append assigns Seq = Last()+1, writes the event as one JSON line, fsyncs,
// and returns it. If an event with the same ID is among the newest 10000
// stored, nothing is written and added=false.
func (s *Spool) Append(e Event) (stored Event, added bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Event{}, false, errors.New("spool: closed")
	}
	if _, dup := s.ids[e.ID]; dup {
		return e, false, nil
	}
	e.Seq = s.last + 1
	line, err := json.Marshal(e)
	if err != nil {
		return Event{}, false, err
	}
	line = append(line, '\n')

	if s.cur == nil || s.segs[len(s.segs)-1].count >= s.o.SegmentMax {
		if err := s.rollover(e.Seq); err != nil {
			return Event{}, false, err
		}
	}
	if _, err := s.cur.Write(line); err != nil {
		return Event{}, false, s.repair(err)
	}
	if err := s.cur.Sync(); err != nil {
		return Event{}, false, s.repair(err)
	}
	g := s.segs[len(s.segs)-1]
	g.count++
	g.newest = e.Time
	s.total++
	s.last = e.Seq
	s.remember(e.ID)
	if err := s.retain(); err != nil {
		// the event is stored; report the housekeeping failure loudly
		close(s.notify)
		s.notify = make(chan struct{})
		return e, true, err
	}
	close(s.notify)
	s.notify = make(chan struct{})
	return e, true, nil
}

// repair is called after a failed write: it cuts the segment back to its
// last known good size so a partial line cannot linger, and returns err.
func (s *Spool) repair(err error) error {
	g := s.segs[len(s.segs)-1]
	// the size of the good lines is unknown here; rescan to find it.
	valid, _, serr := scanSegment(g.path, g.first, func(Event) {})
	if serr == nil {
		_ = os.Truncate(g.path, valid)
	}
	return err
}

var spoolSyncDir = syncDir // a seam for tests (leg 21)

func (s *Spool) rollover(first uint64) error {
	if s.cur != nil {
		if err := s.cur.Close(); err != nil {
			return err
		}
		s.cur = nil
	}
	p := filepath.Join(s.dir, segName(first))
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := spoolSyncDir(s.dir); err != nil {
		f.Close()
		os.Remove(p)
		return err
	}
	s.cur = f
	s.segs = append(s.segs, &segment{first: first, path: p})
	return nil
}

// retain drops whole oldest segments past KeepMax or KeepAge, never the one
// being written. The last seq is saved first so Last() cannot go back.
func (s *Spool) retain() error {
	cutoff := s.o.Now().Add(-s.o.KeepAge)
	for len(s.segs) > 1 {
		g := s.segs[0]
		if !(s.total > s.o.KeepMax || (s.o.KeepAge > 0 && g.newest.Before(cutoff))) {
			return nil
		}
		if err := writeFileAtomic(filepath.Join(s.dir, lastSeqFile), []byte(strconv.FormatUint(g.lastSeq(), 10)+"\n")); err != nil {
			return err
		}
		if err := os.Remove(g.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		s.total -= g.count
		s.segs = s.segs[1:]
	}
	return nil
}

// After calls fn, in seq order, for each stored event with Seq > after,
// until fn returns false. It reads a snapshot of what was stored at the
// call, so it is safe while Append runs and never holds the lock during fn.
// A segment that retention removed after the snapshot is skipped without error.
// Damage found while reading returns an error wrapping ErrSpoolCorrupt and
// marks the spool damaged (see Damaged).
func (s *Spool) After(after uint64, fn func(Event) bool) error {
	s.mu.RLock()
	snap := make([]segment, len(s.segs))
	for i, g := range s.segs {
		snap[i] = *g
	}
	s.mu.RUnlock()

	for _, g := range snap {
		if g.count == 0 || g.lastSeq() <= after {
			continue
		}
		cont, err := readSegment(g, after, fn)
		if err != nil {
			if errors.Is(err, ErrSpoolCorrupt) {
				s.markDamaged(err)
			}
			return err
		}
		if !cont {
			return nil
		}
	}
	return nil
}

// markDamaged records the first damage found while reading: one Error log,
// DamageErr set, Damaged closed (leg 21, B-182.3).
func (s *Spool) markDamaged(err error) {
	s.damageOnce.Do(func() {
		s.mu.Lock()
		s.damageErr = err
		s.mu.Unlock()
		s.o.Log.Error("spool damaged while reading; the publisher must restart to move it aside", "err", err.Error())
		close(s.damaged)
	})
}

// Damaged is closed once damage was found while reading; the publisher then
// restarts, and OpenSpool's ErrSpoolCorrupt quarantines the spool (leg 21).
func (s *Spool) Damaged() <-chan struct{} { return s.damaged }

// DamageErr is the damage Damaged reports; nil before.
func (s *Spool) DamageErr() error { s.mu.RLock(); defer s.mu.RUnlock(); return s.damageErr }

func readSegment(g segment, after uint64, fn func(Event) bool) (bool, error) {
	f, err := os.Open(g.path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil // dropped by retention meanwhile
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	for i := 0; i < g.count; i++ { // only what was complete at snapshot time
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return false, fmt.Errorf("%w: %s shorter than expected", ErrSpoolCorrupt, filepath.Base(g.path))
		}
		if err != nil {
			return false, fmt.Errorf("spool: reading %s: %w", filepath.Base(g.path), err)
		}
		if g.first+uint64(i) <= after {
			continue
		}
		var e Event
		if err := json.Unmarshal(bytes.TrimSpace(line), &e); err != nil {
			return false, fmt.Errorf("%w: invalid line in %s", ErrSpoolCorrupt, filepath.Base(g.path))
		}
		if !fn(e) {
			return false, nil
		}
	}
	return true, nil
}

// Oldest returns the seq of the oldest stored event, 0 if empty.
func (s *Spool) Oldest() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.segs) == 0 {
		return 0
	}
	return s.segs[0].first
}

// Last returns the seq of the newest event ever stored, 0 if none. It
// survives reopen and retention.
func (s *Spool) Last() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.last
}

// Notify returns a channel that is closed at the next Append that adds an
// event. To not miss an Append, take the channel before calling After and wait
// on it after After returns.
func (s *Spool) Notify() <-chan struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.notify
}

// Close closes the spool. Append fails afterwards.
func (s *Spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.cur != nil {
		return s.cur.Close()
	}
	return nil
}

// spoolIsEmpty: no segment files and no last-seq, so the seqs restart at 1
// and an old epoch file must not be reused (an emptied spool is a new one).
func spoolIsEmpty(dir string) bool {
	if names, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl")); len(names) > 0 {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, lastSeqFile))
	return errors.Is(err, fs.ErrNotExist)
}

// loadEpoch returns the spool's epoch (leg 20): the UUID in dir/epoch, or a
// new UUIDv7 written there when the file is missing or does not hold a UUID.
func loadEpoch(dir string, fresh bool) (string, error) {
	p := filepath.Join(dir, epochFile)
	var b []byte
	var err error
	if !fresh {
		b, err = os.ReadFile(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	} else {
		err = fs.ErrNotExist
	}
	if err == nil {
		if u, perr := uuid.Parse(strings.TrimSpace(string(b))); perr == nil {
			return u.String(), nil
		}
	}
	ep := uuid.Must(uuid.NewV7()).String()
	if err := writeFileAtomic(p, []byte(ep+"\n")); err != nil {
		return "", err
	}
	return ep, nil
}

// Epoch identifies this spool: a new spool (volume recreated, spool moved
// aside, epoch file lost) has a new epoch, so a subscriber can tell its
// seqs apart from an older spool's (leg 20, B-139).
func (s *Spool) Epoch() string { return s.epoch }
