package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var hT0 = time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

func hent(id string, at time.Time) HistoryEntry {
	return HistoryEntry{ID: id, Time: at, Cause: "apply", By: "dan", Entity: "host:" + id, Kind: "host", Action: "create"}
}

func hrec(t *testing.T, s *SQLite, es ...HistoryEntry) {
	t.Helper()
	if err := s.RecordHistory(context.Background(), es); err != nil {
		t.Fatal(err)
	}
}

func hids(t *testing.T, s *SQLite, q HistoryQuery) []string {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 100
	}
	es, err := s.ListHistory(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func jsonEq(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

func TestHistoryRoundTrip(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	e := HistoryEntry{ID: "h1", Time: hT0, DeploymentID: "d1", RevisionID: "r1", Cause: "apply", By: "dan",
		Actor: "tok1", Via: "api", Entity: "host:1", Kind: "host", Name: "web01",
		IPs: []string{"10.0.0.5", "10.0.0.6"}, MAC: "aa:bb:cc:dd:ee:ff", Action: "update",
		Changes: []HistoryChange{{"ip", "changed", "10.0.0.4", "10.0.0.5"}, {"name", "changed", "a", "web01"}},
		Before:  json.RawMessage(`{"a":1}`), After: json.RawMessage(`{"a":2}`), Reason: "why"}
	hrec(t, s, e)
	g, err := s.GetHistory(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if !g.Time.Equal(e.Time) || !slices.Equal(g.IPs, e.IPs) || !slices.Equal(g.Changes, e.Changes) ||
		!jsonEq(t, g.Before, e.Before) || !jsonEq(t, g.After, e.After) {
		t.Fatalf("round trip: %+v", g)
	}
	g.Time, g.IPs, g.Changes, g.Before, g.After = time.Time{}, nil, nil, nil, nil
	w := e
	w.Time, w.IPs, w.Changes, w.Before, w.After = time.Time{}, nil, nil, nil, nil
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("scalars: %+v vs %+v", g, w)
	}
	hrec(t, s, hent("h2", hT0))
	g, err = s.GetHistory(ctx, "h2")
	if err != nil {
		t.Fatal(err)
	}
	if g.IPs == nil || len(g.IPs) != 0 || g.Changes == nil || len(g.Changes) != 0 || g.Before != nil || g.After != nil {
		t.Fatalf("nil round trip: %#v", g)
	}
}

func TestHistoryGetNotFound(t *testing.T) {
	s, _ := openTest(t)
	if _, err := s.GetHistory(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestHistoryFilters(t *testing.T) {
	s, _ := openTest(t)
	a := hent("a", hT0)
	a.Name, a.IPs, a.MAC, a.DeploymentID = "web01", []string{"10.0.0.5"}, "aa:bb:cc:dd:ee:01", "d1"
	b := hent("b", hT0.Add(time.Hour))
	b.Entity, b.By, b.Cause, b.Name, b.IPs = "subnet:2", "ann", "rollback", "db", []string{"10.0.1.9"}
	c := hent("c", hT0.Add(2*time.Hour))
	c.DeploymentID, c.MAC = "d1", "11:22:33:44:55:66"
	hrec(t, s, a, b, c)
	tests := []struct {
		name string
		q    HistoryQuery
		want []string
	}{
		{"all", HistoryQuery{}, []string{"c", "b", "a"}},
		{"entity", HistoryQuery{Entity: "subnet:2"}, []string{"b"}},
		{"by", HistoryQuery{By: "ann"}, []string{"b"}},
		{"cause", HistoryQuery{Cause: "rollback"}, []string{"b"}},
		{"deployment", HistoryQuery{DeploymentID: "d1"}, []string{"c", "a"}},
		{"since inclusive", HistoryQuery{Since: hT0.Add(time.Hour)}, []string{"c", "b"}},
		{"until exclusive", HistoryQuery{Until: hT0.Add(time.Hour)}, []string{"a"}},
		{"q name fold", HistoryQuery{Q: "WEB"}, []string{"a"}},
		{"q ip", HistoryQuery{Q: "10.0.0.5"}, []string{"a"}},
		{"q mac fold", HistoryQuery{Q: "AA:BB"}, []string{"a"}},
		{"q none", HistoryQuery{Q: "zzz"}, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := hids(t, s, tc.q); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestHistoryPagingEqualTimes(t *testing.T) {
	s, _ := openTest(t)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		hrec(t, s, hent(id, hT0))
	}
	q := HistoryQuery{Limit: 2}
	var pages [][]string
	for {
		ids := hids(t, s, q)
		if len(ids) == 0 {
			break
		}
		pages = append(pages, ids)
		q.BeforeTime, q.BeforeID = hT0, ids[len(ids)-1]
	}
	want := [][]string{{"e", "d"}, {"c", "b"}, {"a"}}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("pages %v", pages)
	}
}

func TestHistoryQLiteral(t *testing.T) {
	s, _ := openTest(t)
	for _, n := range []string{"a%b", "axb", "a_c", "abc"} {
		e := hent("id-"+n, hT0)
		e.Name = n
		hrec(t, s, e)
	}
	if got := hids(t, s, HistoryQuery{Q: "%"}); !slices.Equal(got, []string{"id-a%b"}) {
		t.Fatalf("%% -> %v", got)
	}
	if got := hids(t, s, HistoryQuery{Q: "_"}); !slices.Equal(got, []string{"id-a_c"}) {
		t.Fatalf("_ -> %v", got)
	}
	e := hent("bs", hT0)
	e.Name = `x\y`
	hrec(t, s, e)
	if got := hids(t, s, HistoryQuery{Q: `\`}); !slices.Equal(got, []string{"bs"}) {
		t.Fatalf("backslash -> %v", got)
	}
}

func TestHistoryPrune(t *testing.T) {
	s, _ := openTest(t)
	hrec(t, s, hent("a", hT0.Add(-2*time.Hour)), hent("b", hT0.Add(-time.Hour)), hent("c", hT0))
	n, err := s.PruneHistory(context.Background(), hT0.Add(-90*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := hids(t, s, HistoryQuery{}); !slices.Equal(got, []string{"c", "b"}) {
		t.Fatalf("left %v", got)
	}
}

func TestHistoryRecordAtomic(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if err := s.RecordHistory(ctx, []HistoryEntry{hent("x", hT0), hent("y", hT0), hent("x", hT0)}); err == nil {
		t.Fatal("duplicate in batch: want error")
	}
	if got := hids(t, s, HistoryQuery{}); len(got) != 0 {
		t.Fatalf("after failed batch: %v", got)
	}
	hrec(t, s, hent("x", hT0))
	if err := s.RecordHistory(ctx, []HistoryEntry{hent("n1", hT0), hent("x", hT0), hent("n2", hT0)}); err == nil {
		t.Fatal("existing id: want error")
	}
	if got := hids(t, s, HistoryQuery{}); !slices.Equal(got, []string{"x"}) {
		t.Fatalf("after existing-id batch: %v", got)
	}
	if err := s.RecordHistory(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryEmpty(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if e, err := s.HistoryEmpty(ctx); err != nil || !e {
		t.Fatalf("new: %v %v", e, err)
	}
	hrec(t, s, hent("a", hT0))
	if e, err := s.HistoryEmpty(ctx); err != nil || e {
		t.Fatalf("after: %v %v", e, err)
	}
}

func TestHistoryLimit(t *testing.T) {
	s, _ := openTest(t)
	for _, l := range []int{0, 1001} {
		if _, err := s.ListHistory(context.Background(), HistoryQuery{Limit: l}); err == nil {
			t.Fatalf("limit %d: want error", l)
		}
	}
}

func TestHistoryCount(t *testing.T) {
	s, _ := openTest(t)
	a, b, c := hent("a", hT0), hent("b", hT0.Add(time.Hour)), hent("c", hT0.Add(2*time.Hour))
	c.By = "ann"
	hrec(t, s, a, b, c)
	n, err := s.HistoryCount(context.Background(), HistoryQuery{By: "dan", BeforeTime: hT0.Add(time.Hour), BeforeID: "b", Limit: 1})
	if err != nil || n != 2 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestLatestHistory(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	mk := func(id, entity string, at time.Time) HistoryEntry {
		e := hent(id, at)
		e.Entity = entity
		e.Changes = []HistoryChange{{Path: "p", Kind: "set", Before: "x", After: "y"}}
		return e
	}
	hrec(t, s, mk("a0", "A", hT0), mk("a1", "A", hT0.Add(time.Hour)), mk("a2", "A", hT0.Add(time.Hour)), mk("b1", "B", hT0))
	got, err := s.LatestHistory(ctx, []string{"A", "B", "C"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["A"].ID != "a2" || got["B"].ID != "b1" {
		t.Fatalf("got %+v", got)
	}
	if _, ok := got["C"]; ok {
		t.Fatal("C should be absent")
	}
	if got["A"].Changes != nil || len(got["A"].Before) != 0 || len(got["A"].After) != 0 {
		t.Fatalf("LatestHistory loaded the heavy columns: %+v", got["A"])
	}
	got, err = s.LatestHistory(ctx, nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
}

func addGaps(t *testing.T, s *SQLite) []HistoryGap {
	t.Helper()
	ctx := context.Background()
	g1, err := s.HistoryGapAdd(ctx, HistoryGap{Kind: HistoryGapHookFailed, DeploymentID: "d1", RevisionID: "r1", Time: hT0, Detail: strings.Repeat("é", 300)})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := s.HistoryGapAdd(ctx, HistoryGap{Kind: HistoryGapNotRecorded, RevisionID: "r2"})
	if err != nil {
		t.Fatal(err)
	}
	return []HistoryGap{g1, g2}
}

func TestHistoryGaps(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if gs, err := s.HistoryGaps(ctx, 10); err != nil || len(gs) != 0 {
		t.Fatalf("fresh %v, %v", gs, err)
	}
	added := addGaps(t, s)
	gs, err := s.HistoryGaps(ctx, 10)
	if err != nil || len(gs) != 2 {
		t.Fatalf("list %v, %v", gs, err)
	}
	if gs[0].RevisionID != "r2" || gs[1].RevisionID != "r1" {
		t.Fatalf("order %+v", gs)
	}
	if gs[0].ID == "" || gs[1].ID == "" || gs[0].ID == gs[1].ID || added[0].ID != gs[1].ID {
		t.Fatalf("ids %+v", gs)
	}
	if len(gs[1].Detail) > 512 || !utf8.ValidString(gs[1].Detail) {
		t.Fatalf("detail %d", len(gs[1].Detail))
	}
	if _, err := s.HistoryGaps(ctx, 0); err == nil {
		t.Fatal("limit 0 accepted")
	}
}

func TestHistoryGapExists(t *testing.T) {
	s, _ := openTest(t)
	addGaps(t, s)
	for _, c := range []struct {
		d, r string
		want bool
	}{{"d1", "", true}, {"d2", "", false}, {"", "r2", true}, {"", "r9", false}, {"", "", false}} {
		got, err := s.HistoryGapExists(context.Background(), c.d, c.r)
		if err != nil || got != c.want {
			t.Fatalf("%q %q -> %v, %v", c.d, c.r, got, err)
		}
	}
}

func TestHistoryPruneGaps(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for _, at := range []time.Time{hT0, hT0.Add(48 * time.Hour)} {
		if _, err := s.HistoryGapAdd(ctx, HistoryGap{Kind: HistoryGapNotRecorded, Time: at}); err != nil {
			t.Fatal(err)
		}
	}
	hrec(t, s, hent("a", hT0))
	n, err := s.PruneHistory(ctx, hT0.Add(24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	gs, _ := s.HistoryGaps(ctx, 10)
	if len(gs) != 1 || !gs[0].Time.Equal(hT0.Add(48*time.Hour)) {
		t.Fatalf("gaps %+v", gs)
	}
}

func TestHistoryRevisionFilter(t *testing.T) {
	s, _ := openTest(t)
	a, b := hent("a", hT0), hent("b", hT0)
	a.RevisionID, b.RevisionID = "r1", "r2"
	hrec(t, s, a, b)
	q := HistoryQuery{RevisionID: "r1"}
	if got := hids(t, s, q); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("got %v", got)
	}
	if n, err := s.HistoryCount(context.Background(), q); err != nil || n != 1 {
		t.Fatalf("count %d, %v", n, err)
	}
}

func TestHistoryQSkipsIPsPunctuation(t *testing.T) {
	s, _ := openTest(t)
	e := hent("x", hT0)
	e.Name = "n1"
	e.IPs = []string{"10.0.0.1", "10.0.0.2"}
	hrec(t, s, e)
	for _, q := range []string{",", `"`} {
		if got := hids(t, s, HistoryQuery{Q: q}); len(got) != 0 {
			t.Fatalf("%q -> %v", q, got)
		}
	}
	if got := hids(t, s, HistoryQuery{Q: "10.0.0.2"}); !slices.Equal(got, []string{"x"}) {
		t.Fatalf("ip -> %v", got)
	}
}

func TestHistoryPagingDifferentTimes(t *testing.T) {
	s, _ := openTest(t)
	hrec(t, s, hent("a", hT0), hent("b", hT0.Add(time.Minute)), hent("c", hT0.Add(time.Minute)), hent("d", hT0.Add(2*time.Minute)))
	q := HistoryQuery{Limit: 2}
	var pages [][]string
	for {
		es, err := s.ListHistory(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if len(es) == 0 {
			break
		}
		var ids []string
		for _, e := range es {
			ids = append(ids, e.ID)
		}
		pages = append(pages, ids)
		last := es[len(es)-1]
		q.BeforeTime, q.BeforeID = last.Time, last.ID
	}
	want := [][]string{{"d", "c"}, {"b", "a"}}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("pages %v", pages)
	}
}

func TestMigrate0019AddsHistoryGaps(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 18)
	openRaw(t, dir).Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 19) {
		t.Fatalf("versions %v", v)
	}
	if gs, err := s.HistoryGaps(ctx, 10); err != nil || len(gs) != 0 {
		t.Fatalf("gaps %v, %v", gs, err)
	}
}
