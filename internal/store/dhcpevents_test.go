package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

var evT0 = time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

func ev(id string, seq uint64, typ string, at time.Time) DhcpEvent {
	return DhcpEvent{ID: id, Seq: seq, Type: typ, Time: at, Source: "log", IP: "192.168.30.5",
		MAC: "aa:bb:cc:dd:ee:ff", Name: "h", Line: "l", Detail: json.RawMessage(`{"k":1}`)}
}

func mustRecord(t *testing.T, s *SQLite, e DhcpEvent) bool {
	t.Helper()
	ok, err := s.DhcpEventRecord(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func mustCursor(t *testing.T, s *SQLite) uint64 {
	t.Helper()
	c, err := s.DhcpEventCursor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func evIDs(es []DhcpEvent) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func TestDhcpEventRecordDuplicate(t *testing.T) {
	s, _ := openTest(t)
	if !mustRecord(t, s, ev("a", 1, "dhcpack", evT0)) {
		t.Fatal("first: want stored")
	}
	if mustRecord(t, s, ev("a", 1, "dhcpack", evT0)) {
		t.Fatal("second: want not stored")
	}
	es, err := s.DhcpEvents(context.Background(), DhcpEventQuery{Limit: 10})
	if err != nil || len(es) != 1 {
		t.Fatalf("rows = %d, err %v", len(es), err)
	}
	g := es[0]
	if g.Seq != 1 || g.Source != "log" || g.IP != "192.168.30.5" || string(g.Detail) != `{"k":1}` || g.ReceivedAt.IsZero() || !g.Time.Equal(evT0) {
		t.Fatalf("round trip: %+v", g)
	}
}

func TestDhcpEventCursorFollowsSeq(t *testing.T) {
	s, _ := openTest(t)
	if c := mustCursor(t, s); c != 0 {
		t.Fatalf("empty cursor = %d", c)
	}
	mustRecord(t, s, ev("a", 5, "dhcpack", evT0))
	mustRecord(t, s, ev("b", 6, "dhcpack", evT0))
	mustRecord(t, s, ev("g", 0, "gap", evT0))
	if c := mustCursor(t, s); c != 6 {
		t.Fatalf("after gap cursor = %d, want 6", c)
	}
	mustRecord(t, s, ev("c", 1, "dhcpack", evT0))
	if c := mustCursor(t, s); c != 1 {
		t.Fatalf("after reset cursor = %d, want 1", c)
	}
}

func TestDhcpEventCursorOnDuplicate(t *testing.T) {
	s, _ := openTest(t)
	mustRecord(t, s, ev("a", 3, "dhcpack", evT0))
	if mustRecord(t, s, ev("a", 9, "dhcpack", evT0)) {
		t.Fatal("duplicate stored")
	}
	if c := mustCursor(t, s); c != 9 {
		t.Fatalf("cursor = %d, want 9", c)
	}
}

func TestDhcpEventsQuery(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	at := func(m int) time.Time { return evT0.Add(time.Duration(m) * time.Minute) }
	mustRecord(t, s, ev("e1", 1, "dhcpack", at(1)))
	mustRecord(t, s, ev("e2", 2, "decline", at(2)))
	x := ev("e3", 3, "dhcpack", at(3))
	x.IP, x.MAC = "192.168.30.6", "11:22:33:44:55:66"
	mustRecord(t, s, x)
	mustRecord(t, s, ev("e4a", 4, "abandoned", at(4)))
	mustRecord(t, s, ev("e4b", 5, "abandoned", at(4)))
	mustRecord(t, s, ev("e5", 6, "dhcpack", at(5)))

	q := func(q DhcpEventQuery) []string {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 100
		}
		es, err := s.DhcpEvents(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return evIDs(es)
	}
	check := func(name string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
	check("all", q(DhcpEventQuery{}), []string{"e5", "e4b", "e4a", "e3", "e2", "e1"})
	check("types", q(DhcpEventQuery{Types: []string{"decline", "abandoned"}}), []string{"e4b", "e4a", "e2"})
	check("ip", q(DhcpEventQuery{IP: "192.168.30.6"}), []string{"e3"})
	check("mac", q(DhcpEventQuery{MAC: "11:22:33:44:55:66"}), []string{"e3"})
	check("since/until", q(DhcpEventQuery{Since: at(2), Until: at(4)}), []string{"e3", "e2"})
	check("limit", q(DhcpEventQuery{Limit: 2}), []string{"e5", "e4b"})

	var all []string
	var bt time.Time
	var bid string
	for p := 0; p < 3; p++ {
		es, err := s.DhcpEvents(ctx, DhcpEventQuery{Limit: 2, BeforeTime: bt, BeforeID: bid})
		if err != nil || len(es) != 2 {
			t.Fatalf("page %d: %d rows, err %v", p, len(es), err)
		}
		all = append(all, evIDs(es)...)
		bt, bid = es[1].Time, es[1].ID
	}
	check("paged", all, []string{"e5", "e4b", "e4a", "e3", "e2", "e1"})

	for _, l := range []int{0, 1001, -1} {
		if _, err := s.DhcpEvents(ctx, DhcpEventQuery{Limit: l}); err == nil {
			t.Fatalf("limit %d: want error", l)
		}
	}
}

func TestDhcpEventGet(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	mustRecord(t, s, ev("a", 1, "dhcpack", evT0))
	if g, err := s.DhcpEventGet(ctx, "a"); err != nil || g.ID != "a" {
		t.Fatalf("get: %+v %v", g, err)
	}
	if _, err := s.DhcpEventGet(ctx, "zz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestDhcpEventLatest(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	mustRecord(t, s, ev("a", 1, "dhcpd-started", evT0))
	mustRecord(t, s, ev("b", 2, "dhcpd-started", evT0.Add(time.Hour)))
	mustRecord(t, s, ev("c", 3, "dhcpd-died", evT0.Add(2*time.Hour)))
	g, ok, err := s.DhcpEventLatest(ctx, "dhcpd-started", evT0.Add(time.Minute))
	if err != nil || !ok || g.ID != "b" {
		t.Fatalf("latest: %+v %v %v", g, ok, err)
	}
	g, ok, err = s.DhcpEventLatest(ctx, "dhcpd-started", evT0.Add(time.Hour))
	if err != nil || !ok || g.ID != "b" {
		t.Fatalf("inclusive: %+v %v %v", g, ok, err)
	}
	if _, ok, err = s.DhcpEventLatest(ctx, "dhcpd-started", evT0.Add(90*time.Minute)); err != nil || ok {
		t.Fatalf("too new: ok %v err %v", ok, err)
	}
	if _, ok, err = s.DhcpEventLatest(ctx, "nope", time.Time{}); err != nil || ok {
		t.Fatalf("no type: ok %v err %v", ok, err)
	}
}

func TestDhcpEventsPrune(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	for i := range 4 {
		mustRecord(t, s, ev(fmt.Sprintf("e%d", i), uint64(i+1), "dhcpack", evT0.Add(time.Duration(i)*time.Hour)))
	}
	n, err := s.DhcpEventsPrune(ctx, evT0.Add(2*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, err %v", n, err)
	}
	es, _ := s.DhcpEvents(ctx, DhcpEventQuery{Limit: 10})
	if !slices.Equal(evIDs(es), []string{"e3", "e2"}) {
		t.Fatalf("left %v", evIDs(es))
	}
	if c := mustCursor(t, s); c != 4 {
		t.Fatalf("cursor = %d", c)
	}
}

func TestDhcpEventsPruneKeepsNewestStarted(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	mustRecord(t, s, ev("s1", 1, "dhcpd-started", evT0))
	mustRecord(t, s, ev("s2", 2, "dhcpd-started", evT0.Add(time.Hour)))
	mustRecord(t, s, ev("a1", 3, "dhcpack", evT0.Add(2*time.Hour)))
	mustRecord(t, s, ev("a2", 4, "dhcpack", evT0.Add(5*time.Hour)))
	n, err := s.DhcpEventsPrune(ctx, evT0.Add(3*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, err %v", n, err)
	}
	es, _ := s.DhcpEvents(ctx, DhcpEventQuery{Limit: 10})
	if !slices.Equal(evIDs(es), []string{"a2", "s2"}) {
		t.Fatalf("left %v", evIDs(es))
	}
	n, err = s.DhcpEventsPrune(ctx, evT0.Add(10*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("second prune %d, err %v", n, err)
	}
	es, _ = s.DhcpEvents(ctx, DhcpEventQuery{Limit: 10})
	if !slices.Equal(evIDs(es), []string{"s2"}) {
		t.Fatalf("left %v", evIDs(es))
	}
}

func TestDhcpEventBefore(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	mustRecord(t, s, ev("a", 1, "dhcpack", evT0))
	time.Sleep(5 * time.Millisecond)
	mustRecord(t, s, ev("b", 2, "gap", evT0))
	a, _ := s.DhcpEventGet(ctx, "a")
	b, _ := s.DhcpEventGet(ctx, "b")
	g, ok, err := s.DhcpEventBefore(ctx, b.ReceivedAt)
	if err != nil || !ok || g.ID != "a" {
		t.Fatalf("before b: %+v %v %v", g, ok, err)
	}
	if _, ok, err = s.DhcpEventBefore(ctx, a.ReceivedAt); err != nil || ok {
		t.Fatalf("before a: ok %v err %v", ok, err)
	}
}

func TestDhcpEventsCount(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	mustRecord(t, s, ev("c1", 1, "dhcpack", evT0.Add(time.Minute)))
	mustRecord(t, s, ev("c2", 2, "dhcpack", evT0.Add(2*time.Minute)))
	mustRecord(t, s, ev("c3", 3, "decline", evT0.Add(3*time.Minute)))
	n, err := s.DhcpEventsCount(ctx, DhcpEventQuery{Types: []string{"dhcpack"}, BeforeTime: evT0.Add(2 * time.Minute), BeforeID: "c2", Limit: 1})
	if err != nil || n != 2 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

const (
	epochE1 = "0190a1b2-0000-7000-8000-000000000001"
	epochE2 = "0190a1b2-0000-7000-8000-000000000002"
)

func mustHelperCursor(t *testing.T, s *SQLite) HelperCursor {
	t.Helper()
	c, err := s.DhcpEventHelperCursor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustRecordAt(t *testing.T, s *SQLite, e DhcpEvent, cur *HelperCursor) bool {
	t.Helper()
	ok, err := s.DhcpEventRecordAt(context.Background(), e, cur)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestHelperCursorEpoch(t *testing.T) {
	s, _ := openTest(t)
	if c := mustHelperCursor(t, s); c != (HelperCursor{}) {
		t.Fatalf("fresh %+v", c)
	}
	mustRecordAt(t, s, ev("a", 5, "lease", evT0), &HelperCursor{epochE1, 5})
	if c := mustHelperCursor(t, s); c != (HelperCursor{epochE1, 5}) {
		t.Fatalf("after e1 %+v", c)
	}
	mustRecordAt(t, s, ev("gap", 0, "gap", evT0), nil)
	if c := mustHelperCursor(t, s); c != (HelperCursor{epochE1, 5}) {
		t.Fatalf("after gap %+v", c)
	}
	mustRecordAt(t, s, ev("gap2", 0, "gap", evT0), &HelperCursor{epochE2, 0})
	if c := mustHelperCursor(t, s); c != (HelperCursor{epochE2, 0}) {
		t.Fatalf("after gap2 %+v", c)
	}
	if n := mustCursor(t, s); n != 0 {
		t.Fatalf("cursor %d", n)
	}
}

func TestHelperCursorSet(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for _, want := range []HelperCursor{{epochE1, 7}, {epochE2, 3}} {
		if err := s.DhcpEventCursorSet(ctx, want); err != nil {
			t.Fatal(err)
		}
		if c := mustHelperCursor(t, s); c != want {
			t.Fatalf("got %+v want %+v", c, want)
		}
	}
}

func TestDhcpEventRecordKeepsEpoch(t *testing.T) {
	s, _ := openTest(t)
	if err := s.DhcpEventCursorSet(context.Background(), HelperCursor{epochE1, 5}); err != nil {
		t.Fatal(err)
	}
	mustRecord(t, s, ev("a", 6, "lease", evT0))
	if c := mustHelperCursor(t, s); c != (HelperCursor{epochE1, 6}) {
		t.Fatalf("seq 6 %+v", c)
	}
	mustRecord(t, s, ev("b", 0, "gap", evT0))
	if c := mustHelperCursor(t, s); c != (HelperCursor{epochE1, 6}) {
		t.Fatalf("seq 0 %+v", c)
	}
}

func TestRecordAtDuplicateMovesCursor(t *testing.T) {
	s, _ := openTest(t)
	if !mustRecordAt(t, s, ev("a", 1, "lease", evT0), &HelperCursor{epochE1, 1}) {
		t.Fatal("first not stored")
	}
	if mustRecordAt(t, s, ev("a", 1, "lease", evT0), &HelperCursor{epochE1, 9}) {
		t.Fatal("duplicate stored")
	}
	if c := mustHelperCursor(t, s); c != (HelperCursor{epochE1, 9}) {
		t.Fatalf("got %+v", c)
	}
}

func TestMigrate0018KeepsCursor(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 17)
	db := openRaw(t, dir)
	if _, err := db.ExecContext(ctx, `INSERT INTO event_cursors (id, after, updated_at) VALUES ('helper', 42, '2026-12-18T10:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 18) {
		t.Fatalf("versions %v", v)
	}
	if c := mustHelperCursor(t, s); c != (HelperCursor{"", 42}) {
		t.Fatalf("cursor %+v", c)
	}
}

func TestDhcpEventReceivedAtKept(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	e := ev("kept", 1, "dhcpack", evT0)
	e.ReceivedAt = evT0.Add(time.Hour)
	mustRecord(t, s, e)
	got, err := s.DhcpEventGet(ctx, "kept")
	if err != nil {
		t.Fatal(err)
	}
	if !got.ReceivedAt.Equal(e.ReceivedAt) {
		t.Fatalf("ReceivedAt %v, want %v", got.ReceivedAt, e.ReceivedAt)
	}
	mustRecord(t, s, ev("zero", 2, "dhcpack", evT0))
	got, err = s.DhcpEventGet(ctx, "zero")
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(got.ReceivedAt); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("zero ReceivedAt stored as %v", got.ReceivedAt)
	}
}

func TestDhcpEventSeqBeyondInt64(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	big := uint64(math.MaxInt64) + 1
	if _, err := s.DhcpEventRecordAt(ctx, ev("big", big, "dhcpack", evT0), nil); err == nil || !strings.Contains(err.Error(), "beyond int64") {
		t.Errorf("record: %v", err)
	}
	if _, err := s.DhcpEventGet(ctx, "big"); !errors.Is(err, ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if err := s.DhcpEventCursorSet(ctx, HelperCursor{After: big}); err == nil || !strings.Contains(err.Error(), "beyond int64") {
		t.Errorf("cursor set: %v", err)
	}
}

func TestDhcpEventDetailSet(t *testing.T) {
	s, _ := openTest(t)
	mustRecord(t, s, ev("d1", 0, "dhcpd-started", time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)))
	if err := s.DhcpEventDetailSet(context.Background(), "d1", json.RawMessage(`{"file_sha256":"ab"}`)); err != nil {
		t.Fatal(err)
	}
	e, err := s.DhcpEventGet(context.Background(), "d1")
	if err != nil || string(e.Detail) != `{"file_sha256":"ab"}` {
		t.Fatalf("%q %v", e.Detail, err)
	}
	if err := s.DhcpEventDetailSet(context.Background(), "none", json.RawMessage(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: %v", err)
	}
}
