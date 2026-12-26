package api

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/logsub"
	"github.com/oraclepython/mooring/internal/store"
)

// offsetCommon runs the offset checks of a list with a cursor. path carries
// the query that filters the list, order is field of the filtered rows, newest
// first (five of them), and cursor is the name of the cursor parameter.
func offsetCommon(t *testing.T, f *fixture, path, key, field, cursor string, order []string) {
	t.Helper()
	get := func(q string, status int) map[string]any {
		t.Helper()
		return body(t, f.do("GET", path+q, f.authHdr(), ""), status)
	}
	m := get("limit=2&offset=2", 200)
	if got := pageField(t, m, key, field); !slices.Equal(got, order[2:4]) {
		t.Fatalf("window: %v want %v", got, order[2:4])
	}
	wantPage(t, m, 5, 2, float64(2))
	next, _ := m["page"].(map[string]any)["next"].(string)
	if next == "" || next != m["next"] {
		t.Fatalf("next with offset: %v", m)
	}
	// The cursor of an offset page goes on where the page ended, and a cursor
	// alone works as before; offset=0 beside it is no offset.
	for _, q := range []string{"limit=2&" + cursor + "=" + next, "limit=2&offset=0&" + cursor + "=" + next} {
		m = get(q, 200)
		if got := pageField(t, m, key, field); !slices.Equal(got, order[4:]) {
			t.Fatalf("%s: %v want %v", q, got, order[4:])
		}
		wantPage(t, m, 5, 0, float64(2))
	}
	m = get("limit=2&offset=99", 200)
	if rows, ok := m[key].([]any); !ok || len(rows) != 0 || m["next"] != "" {
		t.Fatalf("past the end: %v", m)
	}
	wantPage(t, m, 5, 99, float64(2))
	wantPage(t, get("", 200), 5, 0, float64(100))
	for _, q := range []string{"offset=-1", "offset=x"} {
		if e := get(q, 400); errCode(e) != "invalid_range" {
			t.Errorf("%s: %v", q, e)
		}
	}
	if e := get("offset=1&"+cursor+"="+next, 400); errCode(e) != "invalid_combination" {
		t.Errorf("offset with %s: %v", cursor, e)
	}
}

func TestDhcpEventsOffset(t *testing.T) {
	f := newEventsFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := range 7 {
		typ := "dhcpack"
		if i == 2 || i == 5 {
			typ = "dhcprelease"
		}
		f.putEvent(t, store.DhcpEvent{ID: fmt.Sprintf("e%d", i), Seq: uint64(i + 1), Type: typ, Time: t0.Add(time.Duration(i) * time.Minute), IP: "192.168.30.10", MAC: "aa:bb:cc:dd:ee:00", Line: "x"})
	}
	offsetCommon(t, f.fixture, "/v1/dhcp-events?type=dhcpack&", "items", "id", "before", []string{"e6", "e4", "e3", "e1", "e0"})
}

func TestHistoryOffset(t *testing.T) {
	f := newHistoryFx(t)
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for i := range 7 {
		by := "manual"
		if i == 2 || i == 5 {
			by = "automatic"
		}
		f.putHistory(t, store.HistoryEntry{ID: fmt.Sprintf("q%d", i), Cause: "deploy", By: by, Entity: "subnet", Name: "n", Action: "changed", Time: t0.Add(time.Duration(i) * time.Minute)})
	}
	offsetCommon(t, f.fixture, "/v1/history?by=manual&", "items", "id", "before", []string{"q6", "q4", "q3", "q1", "q0"})
}

func TestNotificationsOffset(t *testing.T) {
	f, _, _ := lifecycleFx(t)
	base := time.Now().Add(-time.Hour)
	for i := range 7 {
		typ := "host-stale"
		if i == 2 || i == 5 {
			typ = "other"
		}
		if _, err := f.srv.store.NotificationAdd(t.Context(), store.Notification{Type: typ, Severity: "warning", Title: "n" + strconv.Itoa(i), Entity: "e", Time: base.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	offsetCommon(t, f.fixture, "/v1/notifications?type=host-stale&", "items", "title", "next", []string{"n6", "n4", "n3", "n1", "n0"})
	m := body(t, f.do("GET", "/v1/notifications?type=host-stale&offset=99", f.authHdr(), ""), 200)
	if m["unread"] != float64(7) {
		t.Errorf("unread counts every notification: %v", m["unread"])
	}
}

func TestDNSFindingsOffset(t *testing.T) {
	f, _ := newDNSFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var order []string
	for i := range 7 {
		zone := "z1."
		if i == 2 || i == 5 {
			zone = "z2."
		}
		id := f.putFinding(t, fmt.Sprintf("dns-finding=0190a000-0000-7000-8000-00000000020%d", i), zone, "unattributed", t0.Add(time.Duration(i)*time.Minute), nil)
		if zone == "z1." {
			order = append(order, id)
		}
	}
	slices.Reverse(order)
	offsetCommon(t, f.fixture, "/v1/dns/findings?zone=z1.&", "items", "id", "before", order)
}

func TestLogOffset(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterDhcpEvents()
	sub := &logsub.Subscriber{}
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i := range 5 {
		sub.Feed(dhcpevent.LogLine{Time: t0.Add(time.Duration(i) * time.Second), Line: fmt.Sprintf("l%d", i+1)})
	}
	f.srv.SetLogSource(sub)
	get := func(q string, status int) map[string]any {
		t.Helper()
		return body(t, f.do("GET", "/v1/log?"+q, f.authHdr(), ""), status)
	}
	m := get("limit=2&offset=2", 200)
	if got := pageField(t, m, "lines", "line"); !slices.Equal(got, []string{"l3", "l2"}) {
		t.Fatalf("window: %v", got)
	}
	wantPage(t, m, 5, 2, float64(2))
	next := int64(m["page"].(map[string]any)["next"].(float64))
	m = get(fmt.Sprintf("limit=2&before=%d", next), 200)
	if got := pageField(t, m, "lines", "line"); !slices.Equal(got, []string{"l1"}) {
		t.Fatalf("cursor: %v", got)
	}
	wantPage(t, m, 5, 0, float64(2))
	m = get("limit=2&offset=99", 200)
	if rows, ok := m["lines"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("past the end: %v", m)
	}
	wantPage(t, m, 5, 99, float64(2))
	if _, ok := m["page"].(map[string]any)["next"]; ok {
		t.Errorf("next past the end: %v", m)
	}
	for _, q := range []string{"offset=-1", "offset=x"} {
		if e := get(q, 400); errCode(e) != "invalid_range" {
			t.Errorf("%s: %v", q, e)
		}
	}
	if e := get(fmt.Sprintf("offset=1&before=%d", next), 400); errCode(e) != "invalid_combination" {
		t.Errorf("offset with before: %v", e)
	}
}
