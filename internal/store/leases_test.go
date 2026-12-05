package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
)

var leaseT0 = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

func lrow(id, addr string) LeaseRow {
	s, e := leaseT0, leaseT0.Add(time.Hour)
	return LeaseRow{ID: "lease=" + id, Address: addr, ClientKey: "ck-" + id, SubnetID: "sn1",
		Statements: json.RawMessage(`{"a":1}`), Starts: &s, Ends: &e,
		FirstSeen: leaseT0, LastSeen: leaseT0}
}

func lsync(at time.Time) LeaseSync {
	return LeaseSync{At: at, ReadAt: at, MTime: at, Inode: 42, Size: 100, AuthoringByteOrder: "little", ServerDUID: "00:01",
		Counts: json.RawMessage(`{"n":1}`), Findings: json.RawMessage(`[]`)}
}

func leaseIDs(rows []LeaseRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func TestLeasesApply(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	a, b := lrow("a", "192.168.30.10"), lrow("b", "192.168.30.9")
	if _, err := s.LeasesApply(ctx, lsync(leaseT0), []LeaseRow{a, b}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Leases(ctx, "")
	if err != nil || !slices.Equal(leaseIDs(got), []string{"lease=b", "lease=a"}) {
		t.Fatalf("leases %v %v", leaseIDs(got), err)
	}
	if got[0].Starts == nil || !got[0].Starts.Equal(leaseT0) || got[0].Cltt != nil || string(got[0].Statements) != `{"a":1}` {
		t.Fatalf("row %+v", got[0])
	}
	later := leaseT0.Add(time.Minute)
	ended := lrow("b", "192.168.30.9")
	ended.EndedAt, ended.EndState = &later, "expired"
	if _, err := s.LeasesApply(ctx, lsync(later), []LeaseRow{a}, []LeaseRow{ended}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Leases(ctx, ""); len(got) != 1 || got[0].ID != "lease=a" {
		t.Fatalf("leases %v", leaseIDs(got))
	}
	if got, _ = s.Leases(ctx, "other"); len(got) != 0 {
		t.Fatalf("other subnet %v", leaseIDs(got))
	}
	h, err := s.LeaseHistory(ctx, "", time.Time{})
	if err != nil || len(h) != 1 || h[0].EndedAt == nil || !h[0].EndedAt.Equal(later) || h[0].EndState != "expired" {
		t.Fatalf("history %+v %v", h, err)
	}
	row, hist, err := s.LeaseGet(ctx, "lease=b")
	if err != nil || !hist || row.EndState != "expired" {
		t.Fatalf("get %+v %v %v", row, hist, err)
	}
	row, hist, err = s.LeaseGet(ctx, "lease=a")
	if err != nil || hist || row.Address != "192.168.30.10" {
		t.Fatalf("get a %+v %v %v", row, hist, err)
	}
	if _, _, err := s.LeaseGet(ctx, "lease=zz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get missing: %v", err)
	}
	ls, ok, err := s.LeaseSyncLatest(ctx)
	if err != nil || !ok || !ls.At.Equal(later) || ls.Inode != 42 || string(ls.Counts) != `{"n":1}` || ls.AuthoringByteOrder != "little" || ls.ServerDUID != "00:01" {
		t.Fatalf("sync %+v %v %v", ls, ok, err)
	}
}

func TestLeaseSyncLatestNone(t *testing.T) {
	s, _ := openTest(t)
	if _, ok, err := s.LeaseSyncLatest(context.Background()); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
}

func endedRow(id string, at time.Time) LeaseRow {
	r := lrow(id, "192.168.30.1")
	r.EndedAt, r.EndState = &at, "expired"
	return r
}

func TestLeasesApplyPrunes(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	now := leaseT0
	old, recent := endedRow("old", now.AddDate(0, 0, -100)), endedRow("new", now.AddDate(0, 0, -10))
	if n, err := s.LeasesApply(ctx, lsync(now), nil, []LeaseRow{old, recent}, now.AddDate(0, 0, -90)); err != nil || n != 1 {
		t.Fatalf("pruned %d %v", n, err)
	}
	h, _ := s.LeaseHistory(ctx, "", time.Time{})
	if !slices.Equal(leaseIDs(h), []string{"lease=new"}) {
		t.Fatalf("history %v", leaseIDs(h))
	}
}

func TestLeaseHistoryPrune(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	now := leaseT0
	if _, err := s.LeasesApply(ctx, lsync(now), nil, []LeaseRow{endedRow("old", now.AddDate(0, 0, -100)), endedRow("new", now.AddDate(0, 0, -10))}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	n, err := s.LeaseHistoryPrune(ctx, now.AddDate(0, 0, -90))
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	h, _ := s.LeaseHistory(ctx, "", now.AddDate(0, 0, -50))
	if !slices.Equal(leaseIDs(h), []string{"lease=new"}) {
		t.Fatalf("history %v", leaseIDs(h))
	}
	if h, _ = s.LeaseHistory(ctx, "", now); len(h) != 0 {
		t.Fatalf("since filter %v", leaseIDs(h))
	}
}

func TestLeaseHistoryOrder(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	e1, e2 := endedRow("e1", leaseT0.Add(-2*time.Hour)), endedRow("e2", leaseT0.Add(-time.Hour))
	if _, err := s.LeasesApply(ctx, lsync(leaseT0), nil, []LeaseRow{e1, e2}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	h, _ := s.LeaseHistory(ctx, "sn1", time.Time{})
	if !slices.Equal(leaseIDs(h), []string{"lease=e2", "lease=e1"}) {
		t.Fatalf("history %v", leaseIDs(h))
	}
}

func TestLeasesSetSubnets(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if _, err := s.LeasesApply(ctx, lsync(leaseT0), []LeaseRow{lrow("a", "10.0.0.1"), lrow("b", "10.0.0.2")}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := s.LeasesSetSubnets(ctx, map[string]string{"lease=a": "sn2", "lease=nope": "sn3"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Leases(ctx, "sn2")
	if !slices.Equal(leaseIDs(got), []string{"lease=a"}) {
		t.Fatalf("sn2 %v", leaseIDs(got))
	}
	if got, _ = s.Leases(ctx, "sn1"); !slices.Equal(leaseIDs(got), []string{"lease=b"}) {
		t.Fatalf("sn1 %v", leaseIDs(got))
	}
}

func TestLeasesApplyAtomic(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if _, err := s.LeasesApply(ctx, lsync(leaseT0), []LeaseRow{lrow("a", "10.0.0.1")}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	dup := []LeaseRow{lrow("x", "10.0.0.5"), lrow("x", "10.0.0.6")}
	if _, err := s.LeasesApply(ctx, lsync(leaseT0.Add(time.Hour)), dup, []LeaseRow{endedRow("e", leaseT0)}, time.Time{}); err == nil {
		t.Fatal("duplicate id accepted")
	}
	got, _ := s.Leases(ctx, "")
	if !slices.Equal(leaseIDs(got), []string{"lease=a"}) {
		t.Fatalf("leases %v", leaseIDs(got))
	}
	if h, _ := s.LeaseHistory(ctx, "", time.Time{}); len(h) != 0 {
		t.Fatalf("history %v", leaseIDs(h))
	}
	if ls, _, _ := s.LeaseSyncLatest(ctx); !ls.At.Equal(leaseT0) {
		t.Fatalf("sync %v", ls.At)
	}
}

func TestTokenScope(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	full, _, err := s.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, plain, err := s.TokenCreateScoped(ctx, "leases")
	if err != nil || plain == "" {
		t.Fatal(err)
	}
	if sc, err := s.TokenScope(ctx, id); err != nil || sc != "leases" {
		t.Fatalf("scope %q %v", sc, err)
	}
	if sc, err := s.TokenScope(ctx, full); err != nil || sc != "" {
		t.Fatalf("full scope %q %v", sc, err)
	}
	if _, err := s.TokenScope(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	toks, _ := s.TokenList(ctx)
	m := map[string]string{}
	for _, tk := range toks {
		m[tk.ID] = tk.Scope
	}
	if len(m) != 2 || m[id] != "leases" || m[full] != "" {
		t.Fatalf("list %v", m)
	}
	if got, ok, _ := s.TokenCheck(ctx, plain); !ok || got != id {
		t.Fatal("scoped token does not check")
	}
}

func TestMigrate0008KeepsTokens(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 7)
	db := openRaw(t, dir)
	sum := make([]byte, 32)
	sum[0] = 9
	if _, err := db.ExecContext(ctx, `INSERT INTO tokens (id, hash, created_at) VALUES ('t1', ?, '2026-11-29T10:00:00Z')`, sum); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 8) {
		t.Fatalf("versions %v", v)
	}
	if sc, err := s.TokenScope(ctx, "t1"); err != nil || sc != "" {
		t.Fatalf("scope %q %v", sc, err)
	}
}

func syncCount(t *testing.T, s *SQLite) int {
	t.Helper()
	n, err := s.client.LeaseSync.Query().Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLeaseSyncPruned(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	now := leaseT0
	for _, d := range []int{-100, -95, -10} {
		if _, err := s.LeasesApply(ctx, lsync(now.AddDate(0, 0, d)), nil, nil, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.LeaseHistoryPrune(ctx, now.AddDate(0, 0, -90)); err != nil {
		t.Fatal(err)
	}
	if n := syncCount(t, s); n != 1 {
		t.Fatalf("%d sync rows, want only the newer", n)
	}
	if l, ok, _ := s.LeaseSyncLatest(ctx); !ok || !l.ReadAt.Equal(now.AddDate(0, 0, -10)) {
		t.Fatalf("latest %v", l.ReadAt)
	}
}

func TestLeaseSyncPruneKeepsLatest(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	now := leaseT0
	for _, d := range []int{-100, -95} {
		if _, err := s.LeasesApply(ctx, lsync(now.AddDate(0, 0, d)), nil, nil, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.LeasesApply(ctx, lsync(now.AddDate(0, 0, -94)), nil, nil, now.AddDate(0, 0, -90)); err != nil {
		t.Fatal(err)
	}
	if n := syncCount(t, s); n != 1 {
		t.Fatalf("%d sync rows, want the latest only", n)
	}
	// retention 0 keeps all
	if _, err := s.LeasesApply(ctx, lsync(now), nil, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if n := syncCount(t, s); n != 2 {
		t.Fatalf("%d sync rows with no pruning", n)
	}
}
