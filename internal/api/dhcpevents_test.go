package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

func newEventsFx(t *testing.T) *leaseFx {
	t.Helper()
	f := newLeaseFx(t)
	f.srv.RegisterDhcpEvents()
	return f
}

func (f *leaseFx) putEvent(t *testing.T, e store.DhcpEvent) {
	t.Helper()
	if e.Source == "" {
		e.Source = "log"
	}
	e.ReceivedAt = e.Time
	if _, err := f.srv.store.DhcpEventRecord(t.Context(), e); err != nil {
		t.Fatal(err)
	}
}

func evIDs(m map[string]any) []string {
	var out []string
	for _, x := range m["items"].([]any) {
		out = append(out, x.(map[string]any)["id"].(string))
	}
	return out
}

func TestDhcpEventsList(t *testing.T) {
	f := newEventsFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := range 5 {
		typ, ip := "dhcpack", "192.168.30.10"
		if i%2 == 1 {
			typ, ip = "dhcprelease", "192.168.30.11"
		}
		f.putEvent(t, store.DhcpEvent{ID: fmt.Sprintf("e%d", i), Seq: uint64(i + 1), Type: typ, Time: t0.Add(time.Duration(i) * time.Minute), IP: ip, MAC: "aa:bb:cc:dd:ee:0" + fmt.Sprint(i%2), Line: "x"})
	}
	list := func(q string) map[string]any {
		return body(t, f.do("GET", "/v1/dhcp-events"+q, f.authHdr(), ""), 200)
	}
	if got := evIDs(list("")); fmt.Sprint(got) != "[e4 e3 e2 e1 e0]" {
		t.Errorf("all: %v", got)
	}
	m := list("")
	if sub := m["subscriber"].(map[string]any); sub["connected"] != false || sub["last_error"] != "events socket not configured" {
		t.Errorf("subscriber: %v", sub)
	}
	it := m["items"].([]any)[0].(map[string]any)
	for _, k := range []string{"seq", "id", "type", "time", "source", "ip", "mac", "name", "line", "detail", "received_at"} {
		if _, ok := it[k]; !ok {
			t.Errorf("view lacks %s: %v", k, it)
		}
	}
	for q, want := range map[string]string{
		"?type=dhcprelease":                   "[e3 e1]",
		"?type=dhcprelease&type=gap":          "[e3 e1]",
		"?ip=192.168.30.10":                   "[e4 e2 e0]",
		"?mac=aa:bb:cc:dd:ee:01":              "[e3 e1]",
		"?since=2026-12-01T10:02:00Z":         "[e4 e3 e2]",
		"?until=2026-12-01T10:02:00Z":         "[e1 e0]",
		"?since=2026-12-01T10:01:00Z&limit=1": "[e4]",
	} {
		if got := evIDs(list(q)); fmt.Sprint(got) != want {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
	// paging
	var all []string
	q := "?limit=2"
	for range 5 {
		p := list(q)
		all = append(all, evIDs(p)...)
		if p["next"] == "" {
			break
		}
		q = "?limit=2&before=" + url.QueryEscape(p["next"].(string))
	}
	if fmt.Sprint(all) != "[e4 e3 e2 e1 e0]" {
		t.Errorf("paged: %v", all)
	}
	bad := base64.RawURLEncoding.EncodeToString([]byte("nonsense"))
	cursor := func(s string) string { return "?before=" + base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for q, code := range map[string]string{
		cursor("2026-12-01T10:00:00Z"):  "invalid_cursor", // no "|"
		cursor("2026-12-01T10:00:00Z|"): "invalid_cursor", // empty id
		cursor("yesterday|e1"):          "invalid_cursor", // bad time
		"?type=bogus":                   "invalid_type", "?since=x": "invalid_since", "?until=x": "invalid_until",
		"?limit=0": "invalid_range", "?limit=1001": "invalid_range", "?limit=x": "invalid_range",
		"?before=" + bad: "invalid_cursor", "?before=***": "invalid_cursor",
	} {
		w := f.do("GET", "/v1/dhcp-events"+q, f.authHdr(), "")
		if w.Code != 400 || problemCode(t, w.Body.String()) != code {
			t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
}

func TestDhcpEventGet(t *testing.T) {
	f := newEventsFx(t)
	f.putEvent(t, store.DhcpEvent{ID: "2026-12-01T10:00:00Z-0123456789abcdef", Seq: 1, Type: "dhcpd-died", Time: time.Now().UTC(), Detail: []byte(`{"exit_code":1}`)})
	m := body(t, f.do("GET", "/v1/dhcp-events/2026-12-01T10:00:00Z-0123456789abcdef", f.authHdr(), ""), 200)
	if m["type"] != "dhcpd-died" || m["detail"].(map[string]any)["exit_code"] != float64(1) {
		t.Errorf("%v", m)
	}
	w := f.do("GET", "/v1/dhcp-events/nope", f.authHdr(), "")
	// notFound() carries no error code: only the title and the status.
	want := `{"type":"about:blank","title":"Not Found","status":404}`
	if w.Code != 404 || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestDhcpEventsLastPageEmpty(t *testing.T) {
	f := newEventsFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := range 4 {
		f.putEvent(t, store.DhcpEvent{ID: fmt.Sprintf("e%d", i), Seq: uint64(i + 1), Type: "dhcpack", Time: t0.Add(time.Duration(i) * time.Minute)})
	}
	q := "?limit=2"
	for _, want := range []string{"[e3 e2]", "[e1 e0]"} {
		m := body(t, f.do("GET", "/v1/dhcp-events"+q, f.authHdr(), ""), 200)
		if got := evIDs(m); fmt.Sprint(got) != want || m["next"] == "" {
			t.Fatalf("%s: %v next %q, want %s and a next", q, got, m["next"], want)
		}
		q = "?limit=2&before=" + url.QueryEscape(m["next"].(string))
	}
	m := body(t, f.do("GET", "/v1/dhcp-events"+q, f.authHdr(), ""), 200)
	items, ok := m["items"].([]any)
	if !ok || len(items) != 0 || m["next"] != "" || m["page"].(map[string]any)["total"] != float64(4) {
		t.Fatalf("%v", m)
	}
}

// pruneFails is a store whose DhcpEventsPrune fails.
type pruneFails struct{ store.Store }

func (pruneFails) DhcpEventsPrune(context.Context, time.Time) (int, error) {
	return 0, errors.New("disk full")
}

// A failed DHCP event retention does not fail the lease sync (B-144).
func TestDhcpEventsPruneFailureKeepsSync(t *testing.T) {
	f := newEventsFx(t)
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 1
	f.srv.store = pruneFails{f.srv.store}
	var logs bytes.Buffer
	f.srv.log = slog.New(slog.NewTextHandler(&logs, nil))
	body(t, f.put(snapBody(t, time.Now().UTC().Truncate(time.Second), false, nil)), 200)
	if !strings.Contains(logs.String(), "dhcp events retention failed") {
		t.Errorf("log: %s", logs.String())
	}
}

func TestDhcpEventsLeasesTokenRefused(t *testing.T) {
	f := newEventsFx(t)
	for _, p := range []string{"/v1/dhcp-events", "/v1/dhcp-events/x"} {
		w := f.do("GET", p, "Bearer "+f.tok, "")
		assertScopeDenied(t, w.Code, w.Body.String())
	}
}

func TestDhcpEventsPruned(t *testing.T) {
	f := newEventsFx(t)
	now := time.Now().UTC()
	f.putEvent(t, store.DhcpEvent{ID: "old", Seq: 1, Type: "dhcpack", Time: now.AddDate(0, 0, -3)})
	f.putEvent(t, store.DhcpEvent{ID: "new", Seq: 2, Type: "dhcpack", Time: now})
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 0
	f.srv.StartLeases(t.Context())
	if got := evIDs(body(t, f.do("GET", "/v1/dhcp-events", f.authHdr(), ""), 200)); len(got) != 2 {
		t.Fatalf("0 days keeps all: %v", got)
	}
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 1
	f.srv.StartLeases(t.Context())
	if got := evIDs(body(t, f.do("GET", "/v1/dhcp-events", f.authHdr(), ""), 200)); fmt.Sprint(got) != "[new]" {
		t.Fatalf("start prune: %v", got)
	}
	// the lease sync prunes too
	f.putEvent(t, store.DhcpEvent{ID: "old2", Seq: 3, Type: "dhcpack", Time: now.AddDate(0, 0, -3)})
	body(t, f.put(snapBody(t, now.Truncate(time.Second), false, nil)), 200)
	if got := evIDs(body(t, f.do("GET", "/v1/dhcp-events", f.authHdr(), ""), 200)); fmt.Sprint(got) != "[new]" {
		t.Fatalf("sync prune: %v", got)
	}
}

func TestDhcpEventsPage(t *testing.T) {
	f := newEventsFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := range 4 {
		typ := "dhcpack"
		if i == 3 {
			typ = "dhcprelease"
		}
		f.putEvent(t, store.DhcpEvent{ID: fmt.Sprintf("e%d", i), Seq: uint64(i + 1), Type: typ, Time: t0.Add(time.Duration(i) * time.Minute), IP: "192.168.30.10", MAC: "aa:bb:cc:dd:ee:00", Line: "x"})
	}
	m := body(t, f.do("GET", "/v1/dhcp-events?type=dhcpack&limit=1", f.authHdr(), ""), 200)
	pg := m["page"].(map[string]any)
	if len(m["items"].([]any)) != 1 || pg["total"] != float64(3) || pg["next"] != m["next"] || m["next"] == "" {
		t.Fatalf("%v", m)
	}
}

func TestDhcpEventsMACAnyCase(t *testing.T) {
	f := newEventsFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := range 2 {
		f.putEvent(t, store.DhcpEvent{ID: fmt.Sprintf("e%d", i), Seq: uint64(i + 1), Type: "dhcpack", Time: t0.Add(time.Duration(i) * time.Minute), IP: "192.168.30.10", MAC: "aa:bb:cc:dd:ee:0" + fmt.Sprint(i), Line: "x"})
	}
	list := func(q string) map[string]any {
		return body(t, f.do("GET", "/v1/dhcp-events"+q, f.authHdr(), ""), 200)
	}
	for _, q := range []string{"?mac=AA:BB:CC:DD:EE:01", "?mac=%20aa:bb:cc:dd:ee:01%20"} {
		if got := evIDs(list(q)); fmt.Sprint(got) != "[e1]" {
			t.Errorf("%s: %v, want [e1]", q, got)
		}
	}
}
