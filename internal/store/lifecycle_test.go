package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

var lcT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestWatchCRUD(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a, err := s.WatchCreate(ctx, Watch{Type: "lease", TargetKind: "host", Target: "h1", Notify: true})
	if err != nil || a.ID == "" || a.Created.IsZero() {
		t.Fatalf("create a = %+v, %v", a, err)
	}
	b, err := s.WatchCreate(ctx, Watch{Type: "mac", TargetKind: "host", Target: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WatchCreate(ctx, Watch{Type: "lease", TargetKind: "host", Target: "h1"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate create = %v", err)
	}
	b.Type = "lease"
	if _, err := s.WatchUpdate(ctx, b); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate update = %v", err)
	}
	b.Type, b.Notify = "seen", true
	u, err := s.WatchUpdate(ctx, b)
	if err != nil || u.Type != "seen" || !u.Notify {
		t.Fatalf("update = %+v, %v", u, err)
	}
	if _, err := s.WatchUpdate(ctx, Watch{ID: "watch=nope", Type: "x", TargetKind: "y", Target: "z"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown = %v", err)
	}
	got, err := s.WatchGet(ctx, a.ID)
	if err != nil || got.Target != "h1" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := s.WatchGet(ctx, "watch=nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get unknown = %v", err)
	}
	all, err := s.WatchList(ctx, WatchQuery{})
	if err != nil || len(all) != 2 || all[0].ID != a.ID || all[1].ID != b.ID {
		t.Fatalf("list = %+v, %v", all, err)
	}
	f, err := s.WatchList(ctx, WatchQuery{Type: "seen"})
	if err != nil || len(f) != 1 || f[0].ID != b.ID {
		t.Fatalf("filtered list = %+v, %v", f, err)
	}
	if err := s.WatchDelete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.WatchDelete(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again = %v", err)
	}
}

func TestWatchDeleteTarget(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	x, _ := s.WatchCreate(ctx, Watch{Type: "lease", TargetKind: "host", Target: "h1"})
	y, _ := s.WatchCreate(ctx, Watch{Type: "mac", TargetKind: "host", Target: "h1"})
	z, _ := s.WatchCreate(ctx, Watch{Type: "lease", TargetKind: "host", Target: "h2"})
	del, err := s.WatchDeleteTarget(ctx, "host", "h1")
	if err != nil || len(del) != 2 {
		t.Fatalf("deleted = %+v, %v", del, err)
	}
	ids := map[string]bool{del[0].ID: true, del[1].ID: true}
	if !ids[x.ID] || !ids[y.ID] {
		t.Fatalf("deleted wrong rows: %+v", del)
	}
	left, _ := s.WatchList(ctx, WatchQuery{})
	if len(left) != 1 || left[0].ID != z.ID {
		t.Fatalf("left = %+v", left)
	}
}

func TestHostSeenForwardOnly(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	t1, t2 := lcT0, lcT0.Add(time.Hour)
	if _, err := s.HostSeen(ctx, "h", t2, "aa:aa"); err != nil {
		t.Fatal(err)
	}
	moved, err := s.HostSeen(ctx, "h", t1, "bb:bb")
	if err != nil || moved {
		t.Fatalf("older seen moved = %v, %v", moved, err)
	}
	hs, _ := s.HostLifecycles(ctx)
	if len(hs) != 1 || hs[0].LastSeen == nil || !hs[0].LastSeen.Equal(t2) || hs[0].LastMAC != "aa:aa" {
		t.Fatalf("lifecycle = %+v", hs)
	}
	moved, err = s.HostSeen(ctx, "h", t2.Add(time.Minute), "cc:cc")
	if err != nil || !moved {
		t.Fatalf("newer seen moved = %v, %v", moved, err)
	}
}

func TestHostSeenCreatesRow(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.HostSeen(ctx, "new", lcT0, "aa"); err != nil {
		t.Fatal(err)
	}
	hs, _ := s.HostLifecycles(ctx)
	if len(hs) != 1 || hs[0].HostID != "new" || !hs[0].TrackedSince.Equal(lcT0) {
		t.Fatalf("lifecycle = %+v", hs)
	}
	if err := s.HostLifecycleDelete(ctx, "new"); err != nil {
		t.Fatal(err)
	}
	if hs, _ = s.HostLifecycles(ctx); len(hs) != 0 {
		t.Fatalf("after delete = %+v", hs)
	}
}

func TestHostLifecycleEnsureKeeps(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	h, err := s.HostLifecycleEnsure(ctx, "h", lcT0)
	if err != nil || !h.TrackedSince.Equal(lcT0) {
		t.Fatalf("ensure = %+v, %v", h, err)
	}
	if _, err := s.HostSeen(ctx, "h", lcT0.Add(time.Hour), "aa"); err != nil {
		t.Fatal(err)
	}
	mk := lcT0.Add(2 * time.Hour)
	if err := s.HostMarkStale(ctx, "h", &mk); err != nil {
		t.Fatal(err)
	}
	h, err = s.HostLifecycleEnsure(ctx, "h", lcT0.Add(24*time.Hour))
	if err != nil || !h.TrackedSince.Equal(lcT0) || h.LastSeen == nil || h.StaleMarked == nil {
		t.Fatalf("ensure existing = %+v, %v", h, err)
	}
	since := lcT0.Add(48 * time.Hour)
	if err := s.HostLifecycleRetrack(ctx, "h", since); err != nil {
		t.Fatal(err)
	}
	hs, _ := s.HostLifecycles(ctx)
	// the stale mark stays: only the engine clears it (#261)
	if len(hs) != 1 || !hs[0].TrackedSince.Equal(since) || hs[0].LastSeen != nil || hs[0].StaleMarked == nil || !hs[0].StaleMarked.Equal(mk) {
		t.Fatalf("after retrack = %+v", hs)
	}
	if err := s.HostMarkStale(ctx, "h", &mk); err != nil {
		t.Fatal(err)
	}
	if err := s.HostMarkStale(ctx, "h", nil); err != nil {
		t.Fatal(err)
	}
	if hs, _ = s.HostLifecycles(ctx); hs[0].StaleMarked != nil {
		t.Fatalf("clear = %+v", hs)
	}
}

func TestOutageOpenClose(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if err := s.OutageOpen(ctx, lcT0, "down"); err != nil {
		t.Fatal(err)
	}
	if err := s.OutageOpen(ctx, lcT0.Add(time.Minute), "again"); err != nil {
		t.Fatal(err)
	}
	os, err := s.Outages(ctx, lcT0.Add(-time.Hour))
	if err != nil || len(os) != 1 || os[0].End != nil || os[0].Reason != "down" {
		t.Fatalf("open = %+v, %v", os, err)
	}
	if err := s.OutageClose(ctx, lcT0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.OutageClose(ctx, lcT0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	os, _ = s.Outages(ctx, lcT0.Add(-time.Hour))
	if len(os) != 1 || os[0].End == nil || !os[0].End.Equal(lcT0.Add(time.Hour)) {
		t.Fatalf("closed = %+v", os)
	}
	if err := s.OutageAdd(ctx, lcT0.Add(5*time.Hour), lcT0.Add(5*time.Hour), "empty"); err != nil {
		t.Fatal(err)
	}
	if err := s.OutageAdd(ctx, lcT0.Add(6*time.Hour), lcT0.Add(5*time.Hour), "backwards"); err != nil {
		t.Fatal(err)
	}
	if os, _ = s.Outages(ctx, lcT0.Add(-time.Hour)); len(os) != 1 {
		t.Fatalf("empty adds made rows: %+v", os)
	}
	if err := s.OutageAdd(ctx, lcT0.Add(10*time.Hour), lcT0.Add(11*time.Hour), "later"); err != nil {
		t.Fatal(err)
	}
	if err := s.OutageOpen(ctx, lcT0.Add(20*time.Hour), "open"); err != nil {
		t.Fatal(err)
	}
	os, _ = s.Outages(ctx, lcT0.Add(2*time.Hour))
	if len(os) != 2 || os[0].Reason != "later" || os[1].End != nil {
		t.Fatalf("since filter = %+v", os)
	}
	n, err := s.OutagePrune(ctx, lcT0.Add(12*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	if os, _ = s.Outages(ctx, lcT0.Add(-time.Hour)); len(os) != 1 || os[0].End != nil {
		t.Fatalf("after prune = %+v", os)
	}
}

func TestLastWatched(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, ok, err := s.LastWatched(ctx); err != nil || ok {
		t.Fatalf("empty = %v, %v", ok, err)
	}
	if _, err := s.DhcpEventRecord(ctx, DhcpEvent{ID: "e1", Type: "commit", Time: lcT0}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LastWatched(ctx)
	if err != nil || !ok || time.Since(got) > time.Minute || got.After(time.Now().Add(time.Minute)) {
		t.Fatalf("event = %v %v %v", got, ok, err)
	}
	future := time.Now().Add(48 * time.Hour).UTC()
	if err := s.OutageAdd(ctx, future.Add(-time.Hour), future, "x"); err != nil {
		t.Fatal(err)
	}
	got, ok, err = s.LastWatched(ctx)
	if err != nil || !ok || !got.Equal(future) {
		t.Fatalf("outage = %v %v %v", got, ok, err)
	}
}

func TestLifecycleSettingsDefaultsAndVersion(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	g, err := s.LifecycleSettingsGet(ctx)
	d := DefaultLifecycleSettings()
	if err != nil || g != d || g.Version != 0 || g.Seeded || g.StaleAfterDays != 14 || g.DeleteAfterDays != 90 || g.DeleteEnabled || g.DynamicGraceMinutes != 60 {
		t.Fatalf("defaults = %+v, %v", g, err)
	}
	in := d
	in.StaleAfterDays, in.Seeded = 30, true
	p, err := s.LifecycleSettingsPut(ctx, in, 0)
	if err != nil || p.Version != 1 || p.StaleAfterDays != 30 || !p.Seeded || p.UpdatedAt.IsZero() {
		t.Fatalf("put = %+v, %v", p, err)
	}
	if _, err := s.LifecycleSettingsPut(ctx, in, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("stale put = %v", err)
	}
	p, err = s.LifecycleSettingsPut(ctx, in, 1)
	if err != nil || p.Version != 2 {
		t.Fatalf("second put = %+v, %v", p, err)
	}
	if g, _ = s.LifecycleSettingsGet(ctx); g.Version != 2 || g.StaleAfterDays != 30 {
		t.Fatalf("get = %+v", g)
	}
}

func TestNotificationsPaging(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	var ids []string
	for i := range 5 {
		n, err := s.NotificationAdd(ctx, Notification{Type: "t", Title: fmt.Sprint("n", i), Time: lcT0.Add(time.Duration(i) * time.Hour), Detail: json.RawMessage(`{"a":1}`)})
		if err != nil || n.ID == "" {
			t.Fatalf("add = %+v, %v", n, err)
		}
		ids = append(ids, n.ID)
	}
	var titles []string
	after := ""
	for page, want := range []int{2, 2, 1} {
		items, next, unread, err := s.Notifications(ctx, NotificationQuery{Limit: 2, After: after})
		if err != nil || len(items) != want || unread != 5 {
			t.Fatalf("page %d = %d items, unread %d, %v", page, len(items), unread, err)
		}
		for _, it := range items {
			titles = append(titles, it.Title)
		}
		if page == 2 && next != "" {
			t.Fatalf("last next = %q", next)
		}
		if page < 2 && next == "" {
			t.Fatalf("page %d next empty", page)
		}
		after = next
	}
	if fmt.Sprint(titles) != "[n4 n3 n2 n1 n0]" {
		t.Fatalf("order = %v", titles)
	}
	if err := s.NotificationRead(ctx, ids[0], lcT0); err != nil {
		t.Fatal(err)
	}
	if err := s.NotificationRead(ctx, "notification=nope", lcT0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read unknown = %v", err)
	}
	items, _, unread, _ := s.Notifications(ctx, NotificationQuery{Unread: true, Limit: 10})
	if len(items) != 4 || unread != 4 {
		t.Fatalf("unread = %d / %d", len(items), unread)
	}
	n, err := s.NotificationReadAll(ctx, lcT0.Add(time.Hour))
	if err != nil || n != 4 {
		t.Fatalf("readall = %d, %v", n, err)
	}
	if _, _, unread, _ = s.Notifications(ctx, NotificationQuery{Limit: 1}); unread != 0 {
		t.Fatalf("unread after readall = %d", unread)
	}
	l, ok, err := s.NotificationLatest(ctx, "t")
	if err != nil || !ok || l.Title != "n4" {
		t.Fatalf("latest = %+v %v %v", l, ok, err)
	}
	if _, ok, _ = s.NotificationLatest(ctx, "zz"); ok {
		t.Fatal("latest of unknown type")
	}
	n, err = s.NotificationPrune(ctx, lcT0.Add(2*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	items, _, _, _ = s.Notifications(ctx, NotificationQuery{Limit: 10})
	if len(items) != 3 {
		t.Fatalf("after prune = %d", len(items))
	}
}

func TestNotificationsDefaultPage(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for i := range 101 {
		if _, err := s.NotificationAdd(ctx, Notification{Type: "t", Title: fmt.Sprint(i), Time: lcT0.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	items, next, _, err := s.Notifications(ctx, NotificationQuery{})
	if err != nil || len(items) != 100 || next == "" {
		t.Fatalf("default page = %d items, next %q, %v", len(items), next, err)
	}
	if _, _, _, err := s.Notifications(ctx, NotificationQuery{Limit: 1001}); err == nil {
		t.Fatal("limit 1001 accepted")
	}
}

func TestNotificationsCount(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	for i, typ := range []string{"t", "t", "u"} {
		if _, err := s.NotificationAdd(ctx, Notification{Type: typ, Title: "n", Time: lcT0.Add(time.Duration(i) * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	_, next, _, err := s.Notifications(ctx, NotificationQuery{Type: "t", Limit: 1})
	if err != nil || next == "" {
		t.Fatalf("next = %q, %v", next, err)
	}
	n, err := s.NotificationsCount(ctx, NotificationQuery{Type: "t", After: next, Limit: 1})
	if err != nil || n != 2 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestLifecycleStaged(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, ok, err := s.LifecycleStagedGet(ctx); ok || err != nil {
		t.Fatalf("empty = %v, %v", ok, err)
	}
	in := LifecycleStaged{ETag: "e1", IDs: []string{"a", "b"}, Names: []string{"na", "nb"},
		Reasons: map[string]string{"a": "stale"}, Days: 90, StagedAt: lcT0.In(time.FixedZone("x", 3600))}
	if err := s.LifecycleStagedPut(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LifecycleStagedGet(ctx)
	if err != nil || !ok || got.ETag != "e1" || len(got.IDs) != 2 || got.IDs[1] != "b" ||
		got.Names[0] != "na" || got.Reasons["a"] != "stale" || got.Days != 90 || !got.StagedAt.Equal(lcT0) {
		t.Fatalf("got = %+v, %v, %v", got, ok, err)
	}
	in2 := LifecycleStaged{ETag: "e2", IDs: []string{"c"}, Names: []string{"nc"},
		Reasons: map[string]string{}, Days: 30, StagedAt: lcT0.Add(time.Hour)}
	if err := s.LifecycleStagedPut(ctx, in2); err != nil {
		t.Fatal(err)
	}
	got, ok, _ = s.LifecycleStagedGet(ctx)
	if !ok || got.ETag != "e2" || len(got.IDs) != 1 || got.IDs[0] != "c" || got.Days != 30 {
		t.Fatalf("replaced = %+v", got)
	}
	if n, _ := s.client.LifecycleStaged.Query().Count(ctx); n != 1 {
		t.Fatalf("rows = %d", n)
	}
	if err := s.LifecycleStagedClear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ = s.LifecycleStagedGet(ctx); ok {
		t.Fatal("still there")
	}
	if err := s.LifecycleStagedClear(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestOutageCompact(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	h := time.Hour
	for i := 0; i < 3; i++ {
		st := lcT0.Add(time.Duration(i) * 10 * h)
		if err := s.OutageAdd(ctx, st, st.Add(h), "r"); err != nil {
			t.Fatal(err)
		}
	}
	b := time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)
	if err := s.OutageAdd(ctx, b, b.Add(h), "keep"); err != nil {
		t.Fatal(err)
	}
	before := b.Add(2 * h)
	late := lcT0.Add(200 * h) // month A, but it ends after before
	if err := s.OutageAdd(ctx, late, before.Add(h), "late"); err != nil {
		t.Fatal(err)
	}
	if err := s.OutageOpen(ctx, lcT0.Add(2000*h), "open"); err != nil {
		t.Fatal(err)
	}
	n, err := s.OutageCompact(ctx, before)
	if err != nil || n != 2 {
		t.Fatalf("removed = %d, %v", n, err)
	}
	os, _ := s.Outages(ctx, time.Time{})
	if len(os) != 4 {
		t.Fatalf("rows = %+v", os)
	}
	if os[0].Reason != "compacted" || !os[0].Start.Equal(lcT0) || !os[0].End.Equal(lcT0.Add(21*h)) {
		t.Fatalf("merged = %+v", os[0])
	}
	reasons := map[string]bool{}
	for _, o := range os[1:] {
		reasons[o.Reason] = true
	}
	for _, r := range []string{"keep", "late", "open"} {
		if !reasons[r] {
			t.Fatalf("lost %q: %+v", r, os)
		}
	}
	if n, err = s.OutageCompact(ctx, before); err != nil || n != 0 {
		t.Fatalf("again = %d, %v", n, err)
	}
	if os2, _ := s.Outages(ctx, time.Time{}); len(os2) != 4 {
		t.Fatalf("again rows = %+v", os2)
	}
}

func TestOutageCompactDayGap(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	h := time.Hour
	t0 := lcT0
	for _, o := range [][2]time.Duration{{0, h}, {24 * h, 25 * h}, {50 * h, 51 * h}, {50*h + 30*time.Minute, 52 * h}} {
		if err := s.OutageAdd(ctx, t0.Add(o[0]), t0.Add(o[1]), "r"); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.OutageCompact(ctx, t0.Add(100*h))
	if err != nil || n != 2 {
		t.Fatalf("removed = %d, %v", n, err)
	}
	os, _ := s.Outages(ctx, time.Time{})
	if len(os) != 2 {
		t.Fatalf("rows = %+v", os)
	}
	if os[0].Reason != "compacted" || !os[0].Start.Equal(t0) || !os[0].End.Equal(t0.Add(25*h)) {
		t.Fatalf("first = %+v", os[0])
	}
	if os[1].Reason != "compacted" || !os[1].Start.Equal(t0.Add(50*h)) || !os[1].End.Equal(t0.Add(52*h)) {
		t.Fatalf("second = %+v", os[1])
	}
}

func TestWatchCreateRejectsEmpty(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.WatchCreate(ctx, Watch{}); err == nil {
		t.Error("empty watch accepted")
	}
	if _, err := s.WatchCreate(ctx, Watch{Type: "dhcpack", TargetKind: "ip"}); err == nil {
		t.Error("ip watch without target accepted")
	}
	if _, err := s.WatchCreate(ctx, Watch{Type: "dhcpack", TargetKind: "all"}); err != nil {
		t.Errorf("all watch: %v", err)
	}
}

func TestWatchUpdateAuto(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a, err := s.WatchCreate(ctx, Watch{Type: "lease", TargetKind: "host", Target: "h1", Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	a.Auto = false
	if _, err := s.WatchUpdate(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := s.WatchGet(ctx, a.ID)
	if err != nil || got.Auto {
		t.Fatalf("auto = %v, %v", got.Auto, err)
	}
}
