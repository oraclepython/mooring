// Package logsub follows the helper's dhcpd log stream, keeps the last lines
// (masked) for GET /v1/log and streams each new one to the GUI hub.
package logsub

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/events"
)

// Back-off between connection attempts; package vars so tests can shorten them.
var (
	backoffMin = time.Second
	backoffMax = 60 * time.Second
)

// stableAfter is how long a connection must stay up to reset the back-off.
const stableAfter = 5 * time.Minute

const defaultSize = 1000

// Line is one kept log line; Seq rises with each line and across API restarts (seeded from the clock).
type Line struct {
	Seq  uint64    `json:"seq"`
	Time time.Time `json:"time"`
	Line string    `json:"line"`
}

// Subscriber follows the helper's log stream and keeps the last Size lines.
type Subscriber struct {
	Socket string
	Mask   func(string) string // extra masking with the API's secrets; nil = none
	Hub    *events.Hub         // SSE "log-line", Data: Line; may be nil
	Log    *slog.Logger        // may be nil
	Size   int                 // 0: 1000

	mu    sync.Mutex
	lines []Line
	ks    []string // dedup key of each kept line, parallel to lines
	seq   uint64
	keys  map[string]struct{}
}

func (s *Subscriber) size() int {
	if s.Size > 0 {
		return s.Size
	}
	return defaultSize
}

func key(l dhcpevent.LogLine) string { return strconv.FormatInt(l.Time.UnixNano(), 10) + "|" + l.Line }

// Feed adds one line as if the helper had sent it (used by Run and tests).
func (s *Subscriber) Feed(l dhcpevent.LogLine) { s.add(l) }

func (s *Subscriber) add(l dhcpevent.LogLine) {
	k := key(l)
	s.mu.Lock()
	if s.keys == nil {
		s.keys = map[string]struct{}{}
	}
	if _, dup := s.keys[k]; dup { // the helper resends its ring after a reconnect
		s.mu.Unlock()
		return
	}
	text := l.Line
	if s.Mask != nil {
		text = s.Mask(text)
	}
	if s.seq == 0 { // seeded from the clock: seq keeps rising across API restarts, below 2^53 (JS-safe)
		s.seq = uint64(time.Now().UnixMicro())
	}
	s.seq++
	out := Line{Seq: s.seq, Time: l.Time, Line: text}
	s.lines = append(s.lines, out)
	s.ks = append(s.ks, k)
	s.keys[k] = struct{}{}
	if len(s.lines) > s.size() {
		delete(s.keys, s.ks[0])
		s.lines, s.ks = s.lines[1:], s.ks[1:]
	}
	s.mu.Unlock()
	if s.Hub != nil {
		s.Hub.Publish(events.Event{Name: "log-line", Data: out, Lossy: true})
	}
}

// Page returns up to limit lines, newest first, with Seq below before (0:
// from the newest) after skipping offset of them, the number of lines kept, and next: the Seq of the last
// line returned when older ones exist, else 0.
func (s *Subscriber) Page(before uint64, offset, limit int) (lines []Line, total int, next uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	total = len(s.lines)
	lines = []Line{}
	i := len(s.lines) - 1
	for ; i >= 0 && len(lines) < limit; i-- {
		if before != 0 && s.lines[i].Seq >= before {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		lines = append(lines, s.lines[i])
	}
	if len(lines) > 0 && i >= 0 {
		next = lines[len(lines)-1].Seq
	}
	return lines, total, next
}

func (s *Subscriber) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Run follows the log stream until ctx is done, reconnecting with back-off
// (1 s up to 60 s, reset after a connection that delivered or stayed up); it
// returns nil then.
func (s *Subscriber) Run(ctx context.Context) error {
	delay := backoffMin
	for ctx.Err() == nil {
		start := time.Now()
		delivered := false
		err := dhcpevent.FollowLog(ctx, s.Socket, nil, func(l dhcpevent.LogLine) error {
			delivered = true
			s.add(l)
			return nil
		})
		if ctx.Err() != nil {
			break
		}
		s.logger().Warn("helper log: disconnected", "err", err)
		wait := delay
		if delivered || time.Since(start) >= stableAfter {
			wait = backoffMin
		}
		delay = min(wait*2, backoffMax)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		t.Stop()
	}
	return nil
}
