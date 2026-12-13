package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

var dnsT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestDNSJobEnqueueMerge(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "sweep", Target: "z", NotBefore: dnsT0.Add(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "sweep", Target: "z", NotBefore: dnsT0.Add(5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != a.ID || !b.NotBefore.Equal(dnsT0.Add(5*time.Minute)) {
		t.Fatalf("merge: %+v then %+v", a, b)
	}
	c, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "sweep", Target: "z", NotBefore: dnsT0.Add(20 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != a.ID || !c.NotBefore.Equal(dnsT0.Add(5*time.Minute)) {
		t.Fatalf("later enqueue moved NotBefore: %+v", c)
	}
	js, err := s.DNSJobs(ctx)
	if err != nil || len(js) != 1 {
		t.Fatalf("jobs = %v, %v", js, err)
	}
}

func TestDNSJobNext(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	first, _ := s.DNSJobEnqueue(ctx, DNSJob{Kind: "k", Target: "a", NotBefore: dnsT0.Add(time.Minute)})
	second, _ := s.DNSJobEnqueue(ctx, DNSJob{Kind: "k", Target: "b", NotBefore: dnsT0.Add(2 * time.Minute)})
	if _, ok, err := s.DNSJobNext(ctx, dnsT0); err != nil || ok {
		t.Fatalf("Next(t) = %v, %v", ok, err)
	}
	j, ok, err := s.DNSJobNext(ctx, dnsT0.Add(90*time.Second))
	if err != nil || !ok || j.ID != first.ID {
		t.Fatalf("Next(90s) = %+v %v %v", j, ok, err)
	}
	if err := s.DNSJobDone(ctx, j.ID, j.Rev); err != nil {
		t.Fatal(err)
	}
	if err := s.DNSJobDone(ctx, j.ID, j.Rev); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second Done = %v", err)
	}
	j, ok, err = s.DNSJobNext(ctx, dnsT0.Add(3*time.Minute))
	if err != nil || !ok || j.ID != second.ID {
		t.Fatalf("Next(3m) = %+v %v %v", j, ok, err)
	}
}

func TestDNSJobFailedRetry(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	j, _ := s.DNSJobEnqueue(ctx, DNSJob{Kind: "k", Target: "a", NotBefore: dnsT0})
	retry := dnsT0.Add(time.Hour)
	if err := s.DNSJobFailed(ctx, j.ID, "boom", retry); err != nil {
		t.Fatal(err)
	}
	js, _ := s.DNSJobs(ctx)
	if len(js) != 1 || js[0].Attempts != 1 || js[0].LastError != "boom" || !js[0].NotBefore.Equal(retry) {
		t.Fatalf("jobs = %+v", js)
	}
	if _, ok, _ := s.DNSJobNext(ctx, dnsT0.Add(time.Minute)); ok {
		t.Fatal("job due before retryAt")
	}
	if err := s.DNSJobFailed(ctx, "nope", "x", retry); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown Failed = %v", err)
	}
}

func TestDNSJobsSurviveReopen(t *testing.T) {
	s, dir := openTest(t)
	ctx := context.Background()
	if _, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "k", Target: "a", Actor: "tok", NotBefore: dnsT0}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	js, err := s2.DNSJobs(ctx)
	if err != nil || len(js) != 1 || js[0].Actor != "tok" {
		t.Fatalf("jobs = %+v, %v", js, err)
	}
}

func dnsF(name, kind string, at time.Time) DNSFinding {
	return DNSFinding{Zone: "a.", Name: name, Type: "A", Value: "10.0.0.1", Kind: kind, LastSeen: at}
}

func TestDNSFindingUpsertKeepsFirstSeen(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a, err := s.DNSFindingUpsert(ctx, dnsF("x", "stale", dnsT0))
	if err != nil {
		t.Fatal(err)
	}
	if !a.FirstSeen.Equal(dnsT0) || a.ID == "" {
		t.Fatalf("new = %+v", a)
	}
	if err := s.DNSFindingsResolveExcept(ctx, "a.", nil, dnsT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	f := dnsF("x", "stale", dnsT0.Add(time.Hour))
	f.Detail = "d"
	b, err := s.DNSFindingUpsert(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != a.ID || !b.FirstSeen.Equal(dnsT0) || !b.LastSeen.Equal(dnsT0.Add(time.Hour)) || b.ResolvedAt != nil || b.Detail != "d" {
		t.Fatalf("upsert = %+v", b)
	}
	got, err := s.DNSFindingGet(ctx, a.ID)
	if err != nil || got.ResolvedAt != nil {
		t.Fatalf("get = %+v %v", got, err)
	}
	if _, err := s.DNSFindingGet(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown get = %v", err)
	}
}

func TestDNSFindingsResolveExcept(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	var ids []string
	for _, n := range []string{"a", "b", "c"} {
		f, _ := s.DNSFindingUpsert(ctx, dnsF(n, "k", dnsT0))
		ids = append(ids, f.ID)
	}
	fb := dnsF("a", "k", dnsT0)
	fb.Zone = "b."
	other, _ := s.DNSFindingUpsert(ctx, fb)
	at := dnsT0.Add(time.Hour)
	if err := s.DNSFindingsResolveExcept(ctx, "a.", ids[:1], at); err != nil {
		t.Fatal(err)
	}
	open, err := s.DNSFindings(ctx, DNSFindingQuery{Open: true, Limit: 10})
	if err != nil || len(open) != 2 {
		t.Fatalf("open = %+v %v", open, err)
	}
	g, _ := s.DNSFindingGet(ctx, ids[1])
	if g.ResolvedAt == nil || !g.ResolvedAt.Equal(at) {
		t.Fatalf("resolved = %+v", g)
	}
	o, _ := s.DNSFindingGet(ctx, other.ID)
	if o.ResolvedAt != nil {
		t.Fatal("zone b touched")
	}
}

func TestDNSFindingsPaging(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		f := dnsF(fmt.Sprintf("n%d", i), "k", dnsT0.Add(time.Duration(i/2)*time.Minute))
		if i == 4 {
			f.Kind, f.Zone = "other", "z."
		}
		if _, err := s.DNSFindingUpsert(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	var sizes []int
	q := DNSFindingQuery{Limit: 2}
	seen := map[string]bool{}
	for {
		rows, err := s.DNSFindings(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			break
		}
		sizes = append(sizes, len(rows))
		for _, r := range rows {
			seen[r.ID] = true
		}
		last := rows[len(rows)-1]
		q.BeforeTime, q.BeforeID = last.LastSeen, last.ID
	}
	if fmt.Sprint(sizes) != "[2 2 1]" || len(seen) != 5 {
		t.Fatalf("sizes %v seen %d", sizes, len(seen))
	}
	if rows, _ := s.DNSFindings(ctx, DNSFindingQuery{Kind: "other", Limit: 10}); len(rows) != 1 {
		t.Fatalf("kind filter: %d", len(rows))
	}
	if rows, _ := s.DNSFindings(ctx, DNSFindingQuery{Zone: "a.", Limit: 10}); len(rows) != 4 {
		t.Fatalf("zone filter: %d", len(rows))
	}
	if _, err := s.DNSFindings(ctx, DNSFindingQuery{Limit: 0}); err == nil {
		t.Fatal("limit 0 accepted")
	}
}

func TestDNSOwnedSetReplaces(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	o := func(zone, name string) DNSOwned {
		return DNSOwned{Zone: zone, Name: name, Type: "A", Value: "10.0.0.1", HostID: "h"}
	}
	if err := s.DNSOwnedSet(ctx, "a.", []DNSOwned{o("a.", "x"), o("a.", "y")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DNSOwnedSet(ctx, "b.", []DNSOwned{o("ignored", "q")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DNSOwnedSet(ctx, "a.", []DNSOwned{o("a.", "z"), o("a.", "y")}); err != nil {
		t.Fatal(err)
	}
	a, err := s.DNSOwned(ctx, "a.")
	if err != nil || len(a) != 2 || a[0].Name != "y" || a[1].Name != "z" {
		t.Fatalf("a = %+v %v", a, err)
	}
	b, _ := s.DNSOwned(ctx, "b.")
	if len(b) != 1 || b[0].Zone != "b." {
		t.Fatalf("b = %+v", b)
	}
}

func TestDNSFindingResolve(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	f, _ := s.DNSFindingUpsert(ctx, dnsF("a", "k", dnsT0))
	other, _ := s.DNSFindingUpsert(ctx, dnsF("b", "k", dnsT0))
	at := dnsT0.Add(time.Hour)
	if err := s.DNSFindingResolve(ctx, f.ID, at); err != nil {
		t.Fatal(err)
	}
	g, _ := s.DNSFindingGet(ctx, f.ID)
	if g.ResolvedAt == nil || !g.ResolvedAt.Equal(at) {
		t.Fatalf("resolved = %+v", g)
	}
	o, _ := s.DNSFindingGet(ctx, other.ID)
	if o.ResolvedAt != nil {
		t.Fatal("other touched")
	}
	if err := s.DNSFindingResolve(ctx, "dns-finding=nope", at); err != nil {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestDNSJobDoneRev(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "sweep", Target: "z", NotBefore: dnsT0.Add(time.Hour)})
	if err != nil || a.Rev != 0 {
		t.Fatalf("enqueue: %+v %v", a, err)
	}
	b, err := s.DNSJobEnqueue(ctx, DNSJob{Kind: "sweep", Target: "z", NotBefore: dnsT0.Add(2 * time.Hour)})
	if err != nil || b.Rev != 1 || b.ID != a.ID {
		t.Fatalf("merge: %+v %v", b, err)
	}
	// a trigger merged while the job ran: Done with the old rev keeps the row, due now
	if err := s.DNSJobDone(ctx, a.ID, a.Rev); err != nil {
		t.Fatal(err)
	}
	js, _ := s.DNSJobs(ctx)
	if len(js) != 1 || js[0].NotBefore.After(time.Now()) {
		t.Fatalf("row should stay and be due: %+v", js)
	}
	if err := s.DNSJobDone(ctx, b.ID, b.Rev); err != nil {
		t.Fatal(err)
	}
	if js, _ := s.DNSJobs(ctx); len(js) != 0 {
		t.Fatalf("row should be gone: %+v", js)
	}
}

func TestDNSFindingsResolveZonesExcept(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	mk := func(zone, name string) DNSFinding {
		f := dnsF(name, "k", dnsT0)
		f.Zone = zone
		f, err := s.DNSFindingUpsert(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	fa, fb, fn, fd := mk("a.", "x"), mk("b.", "x"), mk("", "x"), mk("b.", "done")
	if err := s.DNSFindingResolve(ctx, fd.ID, dnsT0); err != nil {
		t.Fatal(err)
	}
	at := dnsT0.Add(time.Hour)
	if err := s.DNSFindingsResolveZonesExcept(ctx, []string{"a."}, at); err != nil {
		t.Fatal(err)
	}
	get := func(id string) DNSFinding {
		g, err := s.DNSFindingGet(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if g := get(fb.ID); g.ResolvedAt == nil || !g.ResolvedAt.Equal(at) {
		t.Fatalf("b = %+v", g)
	}
	if get(fa.ID).ResolvedAt != nil || get(fn.ID).ResolvedAt != nil {
		t.Fatal("a or zone-less touched")
	}
	if g := get(fd.ID); g.ResolvedAt == nil || !g.ResolvedAt.Equal(dnsT0) {
		t.Fatalf("already resolved changed: %+v", g)
	}
	if err := s.DNSFindingsResolveZonesExcept(ctx, nil, at); err != nil {
		t.Fatal(err)
	}
	if get(fa.ID).ResolvedAt == nil {
		t.Fatal("a still open")
	}
	if get(fn.ID).ResolvedAt != nil {
		t.Fatal("zone-less touched")
	}
}

func TestDNSFindingsCountAndHost(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for i, h := range []string{"host=a", "host=a", "host=b"} {
		f := dnsF(fmt.Sprintf("c%d", i), "k", dnsT0.Add(time.Duration(i)*time.Minute))
		f.HostID = h
		if _, err := s.DNSFindingUpsert(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.DNSFindings(ctx, DNSFindingQuery{HostID: "host=a", Limit: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("host filter: %d, %v", len(rows), err)
	}
	last := rows[0]
	n, err := s.DNSFindingsCount(ctx, DNSFindingQuery{HostID: "host=a", BeforeTime: last.LastSeen, BeforeID: last.ID, Limit: 1})
	if err != nil || n != 2 {
		t.Fatalf("count = %d, %v", n, err)
	}
}
