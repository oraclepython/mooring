package logsub

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/events"
)

var t0 = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func ll(i int) dhcpevent.LogLine {
	return dhcpevent.LogLine{Time: t0.Add(time.Duration(i) * time.Second), Line: fmt.Sprintf("line %d", i)}
}

// base is the seq before the first line added: Seq is clock-seeded.
func base(s *Subscriber, n uint64) uint64 { return s.seq - n }

func TestRingKeepsLast(t *testing.T) {
	s := &Subscriber{Size: 3}
	for i := 1; i <= 5; i++ {
		s.add(ll(i))
	}
	lines, total, next := s.Page(0, 0, 10)
	if total != 3 || next != 0 || len(lines) != 3 {
		t.Fatalf("total %d next %d lines %v", total, next, lines)
	}
	if lines[0].Line != "line 5" || lines[2].Line != "line 3" || lines[0].Seq != base(s, 5)+5 {
		t.Errorf("lines %v", lines)
	}
}

func TestDedup(t *testing.T) {
	s := &Subscriber{Size: 10}
	for i := 1; i <= 3; i++ {
		s.add(ll(i))
	}
	for i := 1; i <= 4; i++ { // the helper resends its ring after a reconnect
		s.add(ll(i))
	}
	lines, total, _ := s.Page(0, 0, 10)
	if total != 4 || lines[0].Line != "line 4" || lines[0].Seq != base(s, 4)+4 {
		t.Fatalf("total %d lines %v", total, lines)
	}
}

func TestDedupEvicted(t *testing.T) {
	s := &Subscriber{Size: 2}
	for i := 1; i <= 4; i++ {
		s.add(ll(i))
	}
	s.add(ll(1)) // evicted long ago: kept again
	if _, total, _ := s.Page(0, 0, 10); total != 2 {
		t.Fatalf("total %d", total)
	}
	lines, _, _ := s.Page(0, 0, 1)
	if lines[0].Line != "line 1" {
		t.Errorf("%v", lines)
	}
}

func TestPage(t *testing.T) {
	s := &Subscriber{Size: 10}
	for i := 1; i <= 5; i++ {
		s.add(ll(i))
	}
	lines, total, next := s.Page(0, 0, 2)
	if total != 5 || len(lines) != 2 || lines[0].Seq != base(s, 5)+5 || lines[1].Seq != base(s, 5)+4 || next != base(s, 5)+4 {
		t.Fatalf("%v %d %d", lines, total, next)
	}
	lines, _, next = s.Page(next, 0, 2)
	if len(lines) != 2 || lines[0].Seq != base(s, 5)+3 || lines[1].Seq != base(s, 5)+2 || next != base(s, 5)+2 {
		t.Fatalf("%v %d", lines, next)
	}
	lines, _, next = s.Page(next, 0, 2)
	if len(lines) != 1 || lines[0].Seq != base(s, 5)+1 || next != 0 {
		t.Fatalf("%v %d", lines, next)
	}
}

func TestPageOffset(t *testing.T) {
	s := &Subscriber{Size: 10}
	for i := 1; i <= 5; i++ {
		s.add(ll(i))
	}
	b := base(s, 5)
	lines, total, next := s.Page(0, 2, 2)
	if total != 5 || len(lines) != 2 || lines[0].Seq != b+3 || lines[1].Seq != b+2 || next != b+2 {
		t.Fatalf("%v %d %d", lines, total, next)
	}
	lines, total, next = s.Page(0, 99, 2)
	if total != 5 || lines == nil || len(lines) != 0 || next != 0 {
		t.Fatalf("past the end: %v %d %d", lines, total, next)
	}
}

func TestMaskAndPublish(t *testing.T) {
	hub := events.NewHub()
	ch, cancel := hub.Subscribe()
	defer cancel()
	s := &Subscriber{Hub: hub, Mask: func(l string) string { return strings.ReplaceAll(l, "SECRET", "***") }}
	s.add(dhcpevent.LogLine{Time: t0, Line: "key SECRET here"})
	lines, _, _ := s.Page(0, 0, 1)
	if lines[0].Line != "key *** here" {
		t.Fatalf("%v", lines)
	}
	select {
	case e := <-ch:
		l, ok := e.Data.(Line)
		if e.Name != "log-line" || !ok || l.Line != "key *** here" {
			t.Fatalf("event %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
}

// Seq rises across API restarts: a new Subscriber starts above an old one's lines.
func TestSeqSeededFromClock(t *testing.T) {
	a := &Subscriber{}
	a.add(ll(1))
	a.add(ll(2))
	time.Sleep(2 * time.Millisecond)
	b := &Subscriber{}
	b.add(ll(1))
	la, _, _ := a.Page(0, 0, 1)
	lb, _, _ := b.Page(0, 0, 1)
	if la[0].Seq < 1e15 || la[0].Seq >= 1<<53 {
		t.Fatalf("seq %d not clock-seeded and JS-safe", la[0].Seq)
	}
	if lb[0].Seq <= la[0].Seq {
		t.Fatalf("restart seq %d not above %d", lb[0].Seq, la[0].Seq)
	}
}
