package dhcpevent

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func ev(id string) Event {
	return Event{ID: id, Type: DHCPAck, Time: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Source: SourceLog, IP: "10.0.0.1"}
}

func openT(t *testing.T, dir string, o SpoolOptions) *Spool {
	t.Helper()
	s, err := OpenSpool(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func opts() SpoolOptions {
	return SpoolOptions{KeepAge: 24 * time.Hour, KeepMax: 1000, SegmentMax: 100,
		Now: func() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) }}
}

func seqs(t *testing.T, s *Spool, after uint64) []uint64 {
	t.Helper()
	var out []uint64
	if err := s.After(after, func(e Event) bool { out = append(out, e.Seq); return true }); err != nil {
		t.Fatal(err)
	}
	return out
}

func fill(t *testing.T, s *Spool, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, added, err := s.Append(ev(fmt.Sprintf("id-%d", s.Last()+1))); err != nil || !added {
			t.Fatalf("append: added=%v err=%v", added, err)
		}
	}
}

func TestSpoolAppendAfter(t *testing.T) {
	s := openT(t, filepath.Join(t.TempDir(), "spool"), opts())
	if s.Last() != 0 || s.Oldest() != 0 {
		t.Fatal("empty spool not zero")
	}
	for i := 1; i <= 3; i++ {
		st, added, err := s.Append(ev(fmt.Sprint("a", i)))
		if err != nil || !added || st.Seq != uint64(i) {
			t.Fatalf("i=%d st=%+v added=%v err=%v", i, st, added, err)
		}
	}
	if got := fmt.Sprint(seqs(t, s, 0)); got != "[1 2 3]" {
		t.Fatal(got)
	}
	if got := fmt.Sprint(seqs(t, s, 2)); got != "[3]" {
		t.Fatal(got)
	}
	if got := seqs(t, s, 3); len(got) != 0 {
		t.Fatal(got)
	}
	n := 0
	s.After(0, func(Event) bool { n++; return false })
	if n != 1 {
		t.Fatalf("fn false did not stop: %d", n)
	}
	if s.Oldest() != 1 || s.Last() != 3 {
		t.Fatalf("oldest %d last %d", s.Oldest(), s.Last())
	}
}

func TestSpoolDedupe(t *testing.T) {
	dir := t.TempDir()
	s := openT(t, dir, opts())
	s.Append(ev("x"))
	_, added, err := s.Append(ev("x"))
	if err != nil || added || s.Last() != 1 {
		t.Fatalf("added=%v err=%v last=%d", added, err, s.Last())
	}
	s.Close()
	s = openT(t, dir, opts())
	_, added, _ = s.Append(ev("x"))
	if added || s.Last() != 1 {
		t.Fatal("dedupe lost across reopen")
	}
	if _, added, _ = s.Append(ev("y")); !added {
		t.Fatal("new id not added")
	}
}

func TestSpoolReopen(t *testing.T) {
	dir := t.TempDir()
	s := openT(t, dir, opts())
	fill(t, s, 3)
	s.Close()
	s = openT(t, dir, opts())
	if s.Last() != 3 || fmt.Sprint(seqs(t, s, 0)) != "[1 2 3]" {
		t.Fatalf("last %d", s.Last())
	}
	st, _, _ := s.Append(ev("new"))
	if st.Seq != 4 {
		t.Fatalf("seq %d", st.Seq)
	}
}

func TestSpoolRollover(t *testing.T) {
	dir := t.TempDir()
	o := opts()
	o.SegmentMax = 3
	s := openT(t, dir, o)
	fill(t, s, 8)
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	if len(files) != 3 {
		t.Fatalf("segments: %v", files)
	}
	if filepath.Base(files[1]) != "seg-00000000000000000004.jsonl" {
		t.Fatalf("name %s", files[1])
	}
	if got := fmt.Sprint(seqs(t, s, 2)); got != "[3 4 5 6 7 8]" {
		t.Fatal(got)
	}
	s.Close()
	s = openT(t, dir, o)
	if got := fmt.Sprint(seqs(t, s, 0)); got != "[1 2 3 4 5 6 7 8]" {
		t.Fatal(got)
	}
	fill(t, s, 1)
	if s.Last() != 9 {
		t.Fatal(s.Last())
	}
}

func TestSpoolRetentionCount(t *testing.T) {
	dir := t.TempDir()
	o := opts()
	o.SegmentMax, o.KeepMax = 2, 5
	s := openT(t, dir, o)
	fill(t, s, 10)
	// segments [1,2]..[9,10]; dropping whole segments while total > 5 leaves [7,8][9,10]
	if s.Last() != 10 {
		t.Fatal(s.Last())
	}
	if s.Oldest() != 7 {
		t.Fatalf("oldest %d", s.Oldest())
	}
	if got := fmt.Sprint(seqs(t, s, 0)); got != "[7 8 9 10]" {
		t.Fatal(got)
	}
}

func TestSpoolRetentionAge(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	o := SpoolOptions{KeepAge: time.Hour, KeepMax: 1000, SegmentMax: 2, Now: func() time.Time { return now }}
	s := openT(t, dir, o)
	fill(t, s, 4) // two segments, all stamped "now"
	now = now.Add(2 * time.Hour)
	e := ev("fresh")
	e.Time = now
	if _, _, err := s.Append(e); err != nil { // seq 5, new segment
		t.Fatal(err)
	}
	if s.Oldest() != 5 || s.Last() != 5 {
		t.Fatalf("oldest %d last %d", s.Oldest(), s.Last())
	}
	// the segment being written is never dropped, even when old
	now = now.Add(5 * time.Hour)
	e = ev("fresh2")
	e.Time = now.Add(-10 * time.Hour)
	if _, _, err := s.Append(e); err != nil {
		t.Fatal(err)
	}
	if s.Last() != 6 || s.Oldest() != 5 {
		t.Fatalf("oldest %d last %d", s.Oldest(), s.Last())
	}
	// Last survives all old segments going and a reopen
	s.Close()
	s = openT(t, dir, o)
	if s.Last() != 6 {
		t.Fatal(s.Last())
	}
}

func TestSpoolLastSurvivesTotalDrop(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	o := SpoolOptions{KeepAge: time.Hour, KeepMax: 1000, SegmentMax: 2, Now: func() time.Time { return now }}
	s := openT(t, dir, o)
	fill(t, s, 4)
	s.Close()
	// remove the newest segment file by hand to leave only dropped history
	// via last-seq: simulate by retention on reopen+append after long time.
	now = now.Add(10 * time.Hour)
	s = openT(t, dir, o)
	e := ev("late")
	e.Time = now
	st, _, err := s.Append(e)
	if err != nil || st.Seq != 5 {
		t.Fatalf("st %+v err %v", st, err)
	}
	if s.Oldest() != 5 {
		t.Fatalf("oldest %d", s.Oldest())
	}
	// now delete the only segment: Last must still come from last-seq
	s.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	for _, f := range files {
		os.Remove(f)
	}
	s = openT(t, dir, o)
	if s.Last() < 4 {
		t.Fatalf("last went back: %d", s.Last())
	}
	st, _, _ = s.Append(ev("after"))
	if st.Seq <= 4 {
		t.Fatalf("seq reused: %d", st.Seq)
	}
}

func TestSpoolTornWrite(t *testing.T) {
	dir := t.TempDir()
	s := openT(t, dir, opts())
	fill(t, s, 3)
	s.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	f, err := os.OpenFile(files[len(files)-1], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"seq":4,"id":"half","ty`)
	f.Close()
	s = openT(t, dir, opts())
	if got := fmt.Sprint(seqs(t, s, 0)); got != "[1 2 3]" {
		t.Fatal(got)
	}
	st, _, _ := s.Append(ev("four"))
	if st.Seq != 4 {
		t.Fatalf("seq %d", st.Seq)
	}
	b, _ := os.ReadFile(files[len(files)-1])
	if strings.Contains(string(b), "half") {
		t.Fatal("garbage still in file")
	}
	if n := strings.Count(string(b), "\n"); n != 4 {
		t.Fatalf("lines %d", n)
	}
}

func TestSpoolTornCompleteGarbageLine(t *testing.T) {
	dir := t.TempDir()
	s := openT(t, dir, opts())
	fill(t, s, 2)
	s.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	f, _ := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("garbage\n")
	f.Close()
	s = openT(t, dir, opts())
	if s.Last() != 2 {
		t.Fatal(s.Last())
	}
}

func TestSpoolBadEarlierSegment(t *testing.T) {
	dir := t.TempDir()
	o := opts()
	o.SegmentMax = 2
	s := openT(t, dir, o)
	fill(t, s, 5)
	s.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	f, _ := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("garbage\n")
	f.Close()
	if _, err := OpenSpool(dir, o); err == nil {
		t.Fatal("expected error")
	}
}

func TestSpoolNotify(t *testing.T) {
	s := openT(t, t.TempDir(), opts())
	ch := s.Notify()
	select {
	case <-ch:
		t.Fatal("closed early")
	default:
	}
	s.Append(ev("a"))
	select {
	case <-ch:
	default:
		t.Fatal("not closed after add")
	}
	ch2 := s.Notify()
	s.Append(ev("a")) // dup
	select {
	case <-ch2:
		t.Fatal("closed on dup")
	default:
	}
}

func TestSpoolPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sp")
	s := openT(t, dir, opts())
	fill(t, s, 1)
	st, _ := os.Stat(dir)
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("dir %v", st.Mode().Perm())
	}
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	st, _ = os.Stat(files[0])
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("file %v", st.Mode().Perm())
	}
}

func TestSpoolConcurrent(t *testing.T) {
	o := opts()
	o.SegmentMax = 50
	s := openT(t, t.TempDir(), o)
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		for i := 0; i < 1000; i++ {
			if _, _, err := s.Append(ev(fmt.Sprint("c", i))); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			var prev uint64
			err := s.After(0, func(e Event) bool {
				if e.Seq != prev+1 && prev != 0 || e.Seq <= prev {
					t.Errorf("seq %d after %d", e.Seq, prev)
					return false
				}
				prev = e.Seq
				return true
			})
			if err != nil {
				t.Error(err)
				return
			}
			select {
			case <-done:
				return
			default:
			}
		}
	}()
	wg.Wait()
	if s.Last() != 1000 {
		t.Fatal(s.Last())
	}
}

func TestSpoolEpochStable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spool")
	s, err := OpenSpool(dir, opts())
	if err != nil {
		t.Fatal(err)
	}
	ep := s.Epoch()
	if _, err := uuid.Parse(ep); err != nil {
		t.Fatalf("epoch %q: %v", ep, err)
	}
	fill(t, s, 1) // an empty spool is new on every open
	s.Close()
	s2 := openT(t, dir, opts())
	if s2.Epoch() != ep {
		t.Errorf("epoch changed: %s -> %s", ep, s2.Epoch())
	}
}

func TestSpoolEpochNewSpool(t *testing.T) {
	a := openT(t, filepath.Join(t.TempDir(), "a"), opts())
	b := openT(t, filepath.Join(t.TempDir(), "b"), opts())
	if a.Epoch() == b.Epoch() {
		t.Error("two spools share an epoch")
	}
}

func TestSpoolEpochBadFileReplaced(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spool")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "epoch"), []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openT(t, dir, opts())
	if _, err := uuid.Parse(s.Epoch()); err != nil || s.Epoch() == "garbage" {
		t.Fatalf("epoch %q", s.Epoch())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "epoch")); string(b) != s.Epoch()+"\n" {
		t.Errorf("file = %q", b)
	}
}

func TestSpoolCorruptErrors(t *testing.T) {
	mk := func() string {
		d := filepath.Join(t.TempDir(), "spool")
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := mk()
	os.WriteFile(filepath.Join(d, "last-seq"), []byte("x\n"), 0o600)
	if _, err := OpenSpool(d, opts()); !errors.Is(err, ErrSpoolCorrupt) {
		t.Errorf("last-seq: %v", err)
	}
	d = mk()
	os.WriteFile(filepath.Join(d, "seg-abc.jsonl"), []byte("x\n"), 0o600)
	if _, err := OpenSpool(d, opts()); !errors.Is(err, ErrSpoolCorrupt) {
		t.Errorf("segment name: %v", err)
	}
	d = mk()
	o := opts()
	o.SegmentMax = 2
	s, err := OpenSpool(d, o)
	if err != nil {
		t.Fatal(err)
	}
	fill(t, s, 5)
	s.Close()
	names, _ := filepath.Glob(filepath.Join(d, "seg-*.jsonl"))
	sort.Strings(names)
	b, _ := os.ReadFile(names[0])
	lines := strings.SplitAfter(string(b), "\n")
	if err := os.WriteFile(names[0], []byte("not json\n"+lines[1]), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSpool(d, o); !errors.Is(err, ErrSpoolCorrupt) {
		t.Errorf("bad line: %v", err)
	}
	if os.Getuid() != 0 {
		d = mk()
		if err := os.Chmod(d, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(d, 0o700) })
		_, err := OpenSpool(d, opts())
		if err == nil || errors.Is(err, ErrSpoolCorrupt) {
			t.Errorf("unreadable dir: %v", err)
		}
	}
}

func TestSpoolEpochNewWhenEmptied(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spool")
	s, err := OpenSpool(dir, opts())
	if err != nil {
		t.Fatal(err)
	}
	fill(t, s, 3)
	ep := s.Epoch()
	s.Close()
	names, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	for _, n := range names {
		os.Remove(n)
	}
	os.Remove(filepath.Join(dir, "last-seq"))
	s2 := openT(t, dir, opts())
	if s2.Epoch() == ep || s2.Last() != 0 {
		t.Errorf("epoch %s -> %s, last %d", ep, s2.Epoch(), s2.Last())
	}
}

func TestSpoolRolloverSyncFailRetries(t *testing.T) {
	dir := t.TempDir()
	o := opts()
	o.SegmentMax = 2
	s := openT(t, dir, o)
	fill(t, s, 2)
	old := spoolSyncDir
	spoolSyncDir = func(string) error { return errors.New("sync failed") }
	t.Cleanup(func() { spoolSyncDir = old })
	if _, _, err := s.Append(ev("x3")); err == nil {
		t.Fatal("want error")
	}
	spoolSyncDir = old
	st, _, err := s.Append(ev("x3"))
	if err != nil || st.Seq != 3 {
		t.Fatalf("seq %d err %v", st.Seq, err)
	}
	s.Close()
	s = openT(t, dir, o)
	if got := fmt.Sprint(seqs(t, s, 0)); got != "[1 2 3]" {
		t.Fatal(got)
	}
}

func TestSpoolTornWriteLogged(t *testing.T) {
	dir := t.TempDir()
	s := openT(t, dir, opts())
	fill(t, s, 3)
	s.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	f, err := os.OpenFile(files[len(files)-1], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"seq":4,"id":"half","ty`)
	f.Close()
	var buf bytes.Buffer
	o := opts()
	o.Log = slog.New(slog.NewTextHandler(&buf, nil))
	s = openT(t, dir, o)
	if !strings.Contains(buf.String(), "spool: cut a damaged final line") || !strings.Contains(buf.String(), "seg-") {
		t.Fatalf("log: %q", buf.String())
	}
	s.Close()
	buf.Reset()
	openT(t, dir, o)
	if buf.Len() != 0 {
		t.Fatalf("logged again: %q", buf.String())
	}
}

// spoolSegFile returns the only segment file of dir.
func spoolSegFile(t *testing.T, dir string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "seg-*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("segments %v", files)
	}
	return files[0]
}

func closedCh(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestSpoolDamageWhileReading(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	o := opts()
	o.Log = slog.New(slog.NewTextHandler(&buf, nil))
	s := openT(t, dir, o)
	fill(t, s, 3)
	p := spoolSegFile(t, dir)
	b, _ := os.ReadFile(p)
	lines := bytes.SplitAfter(b, []byte("\n"))
	bad := bytes.Repeat([]byte("x"), len(lines[1])-1)
	copy(lines[1], bad)
	if err := os.WriteFile(p, bytes.Join(lines, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.After(0, func(Event) bool { return true })
	if !errors.Is(err, ErrSpoolCorrupt) {
		t.Fatalf("err %v", err)
	}
	if !closedCh(s.Damaged()) || s.DamageErr() == nil {
		t.Fatal("not marked damaged")
	}
	if err := s.After(0, func(Event) bool { return true }); !errors.Is(err, ErrSpoolCorrupt) {
		t.Fatalf("second err %v", err)
	}
	if n := strings.Count(buf.String(), "spool damaged while reading"); n != 1 {
		t.Fatalf("logged %d: %q", n, buf.String())
	}
}

func TestSpoolDamageShortSegment(t *testing.T) {
	dir := t.TempDir()
	s := openT(t, dir, opts())
	fill(t, s, 3)
	p := spoolSegFile(t, dir)
	b, _ := os.ReadFile(p)
	if err := os.Truncate(p, int64(bytes.IndexByte(b, '\n')+1)); err != nil {
		t.Fatal(err)
	}
	if err := s.After(0, func(Event) bool { return true }); !errors.Is(err, ErrSpoolCorrupt) {
		t.Fatalf("err %v", err)
	}
	if !closedCh(s.Damaged()) {
		t.Fatal("not damaged")
	}
}

func TestSpoolNoDamageOnHealthyRead(t *testing.T) {
	s := openT(t, t.TempDir(), opts())
	fill(t, s, 3)
	if err := s.After(0, func(Event) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if closedCh(s.Damaged()) || s.DamageErr() != nil {
		t.Fatal("damaged")
	}
}
