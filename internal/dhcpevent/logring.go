package dhcpevent

import (
	"strings"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

const (
	defaultLogRing = 500
	maxLogLine     = 512
)

// LogLine is one dhcpd log line as streamed by op "log": masked, cut to 512 bytes.
type LogLine struct {
	Time time.Time `json:"time"` // UTC
	Line string    `json:"line"`
}

// LogRing keeps the last Size lines in memory (500 when 0) and wakes readers
// on each Add. The zero value is usable.
type LogRing struct {
	Size int

	mu    sync.Mutex
	lines []LogLine
	total uint64
	wake  chan struct{}
}

func (r *LogRing) wakeLocked() chan struct{} {
	if r.wake == nil {
		r.wake = make(chan struct{})
	}
	return r.wake
}

// Add masks and cuts msg and appends it, waking every waiting reader.
func (r *LogRing) Add(ts time.Time, msg string) {
	msg = helperproto.Mask(msg)
	if len(msg) > maxLogLine {
		msg = strings.ToValidUTF8(msg[:maxLogLine], "")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	size := r.Size
	if size <= 0 {
		size = defaultLogRing
	}
	r.lines = append(r.lines, LogLine{Time: ts.UTC(), Line: msg})
	if over := len(r.lines) - size; over > 0 {
		r.lines = append([]LogLine(nil), r.lines[over:]...)
	}
	r.total++
	close(r.wakeLocked())
	r.wake = make(chan struct{})
}

// Since returns the lines with ordinal > n (ordinals run 1..total; only those
// still in the ring) and the ordinal of the last line added.
func (r *LogRing) Since(n uint64) (lines []LogLine, next uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	first := r.total - uint64(len(r.lines)) // ordinal before the oldest kept
	if n < first {
		n = first
	}
	if n < r.total {
		lines = append(lines, r.lines[n-first:]...)
	}
	return lines, r.total
}

// Notify returns a channel closed by the next Add.
func (r *LogRing) Notify() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.wakeLocked()
}
