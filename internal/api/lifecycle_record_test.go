package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/store"
)

const lcSrc = dnsWireHead + "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; " +
	"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.1.5; } " +
	"host h2 { hardware ethernet 00:11:22:33:44:66; option dhcp-client-identifier \"cid\"; fixed-address 10.0.1.6; } " +
	"range 10.0.2.10 10.0.2.20; }\n"

func lcServer(t *testing.T) (*Server, store.Store, *model.Model, *bytes.Buffer) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m, _, err := model.FromFileNoSemantic(lcSrc)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	s := NewServer(Config{}, st, nil, slog.New(slog.NewJSONHandler(logs, nil)))
	s.appliedFn = func(context.Context) (*model.Model, error) { return m, nil }
	return s, st, m, logs
}

func resv(t *testing.T, m *model.Model, name string) semantic.Reservation {
	t.Helper()
	for _, r := range semantic.Reservations(m) {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no host %s", name)
	return semantic.Reservation{}
}

func notes(t *testing.T, st store.Store, typ string) []store.Notification {
	t.Helper()
	ns, _, _, err := st.Notifications(context.Background(), store.NotificationQuery{Type: typ, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func ack(ip, mac string) dhcpevent.Event {
	return dhcpevent.Event{ID: "e-" + ip + mac, Type: dhcpevent.DHCPAck, Time: time.Now(), IP: ip, MAC: mac}
}

func lastSeen(t *testing.T, st store.Store, id string) *time.Time {
	t.Helper()
	hs, err := st.HostLifecycles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hs {
		if h.HostID == id {
			return h.LastSeen
		}
	}
	return nil
}

func TestLastSeenMACMatch(t *testing.T) {
	s, st, m, _ := lcServer(t)
	s.LifecycleEvent(ack("10.0.1.5", "00:11:22:33:44:55"))
	if lastSeen(t, st, resv(t, m, "h1").ID) == nil {
		t.Fatal("last seen not set")
	}
	if n := notes(t, st, "ip-mac-mismatch"); len(n) != 0 {
		t.Fatalf("mismatch %+v", n)
	}
}

func TestLastSeenClientID(t *testing.T) {
	s, st, m, _ := lcServer(t)
	s.LifecycleEvent(ack("10.0.1.6", "aa:bb:cc:dd:ee:ff"))
	if lastSeen(t, st, resv(t, m, "h2").ID) == nil {
		t.Fatal("last seen not set")
	}
}

func TestLastSeenMismatch(t *testing.T) {
	s, st, m, _ := lcServer(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	s.LifecycleEvent(ack("10.0.1.5", "aa:bb:cc:dd:ee:ff"))
	if lastSeen(t, st, resv(t, m, "h1").ID) != nil {
		t.Fatal("last seen moved")
	}
	n := notes(t, st, "ip-mac-mismatch")
	if len(n) != 1 || n[0].Severity != "warning" || n[0].Title != "10.0.1.5 answered to aa:bb:cc:dd:ee:ff, reserved for h1" {
		t.Fatalf("got %+v", n)
	}
	s.LifecycleEvent(ack("10.0.1.5", "aa:bb:cc:dd:ee:ff"))
	if n := notes(t, st, "ip-mac-mismatch"); len(n) != 1 {
		t.Fatalf("repeat within a day: %d notes", len(n))
	}
	s.LifecycleEvent(ack("10.0.1.5", "aa:bb:cc:dd:ee:00"))
	if n := notes(t, st, "ip-mac-mismatch"); len(n) != 2 {
		t.Fatalf("other MAC: %d notes", len(n))
	}
	s.nowFn = func() time.Time { return now.Add(25 * time.Hour) }
	s.LifecycleEvent(ack("10.0.1.5", "aa:bb:cc:dd:ee:ff"))
	if n := notes(t, st, "ip-mac-mismatch"); len(n) != 3 {
		t.Fatalf("after 25h: %d notes", len(n))
	}
}

func TestWatchMatchNotifies(t *testing.T) {
	s, st, m, _ := lcServer(t)
	ctx := context.Background()
	h1 := resv(t, m, "h1")
	subs, _, _, _ := semantic.Places(m)
	subID := subs[0].Subnet.ID
	mk := func(typ, kind, target string, notify bool) string {
		w, err := st.WatchCreate(ctx, store.Watch{Type: typ, TargetKind: kind, Target: target, Notify: notify})
		if err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	wHost := mk("dhcpack", "host", h1.ID, true)
	wIP := mk("dhcpack", "ip", "10.0.1.5", true)
	wMAC := mk("dhcpack", "mac", "00:11:22:33:44:55", true)
	wSub := mk("dhcpack", "subnet", subID, true)
	wAll := mk("dhcpack", "all", "", true)
	wNet := mk("no-free-leases", "subnet", subID, true)
	mk("dhcpack", "host", h1.ID+"x", false) // other watch, quiet
	wQuiet := mk("decline", "all", "", false)
	s.LifecycleEvent(ack("10.0.1.5", "00:11:22:33:44:55"))
	s.LifecycleEvent(dhcpevent.Event{ID: "d", Type: dhcpevent.Decline, IP: "10.0.1.5", MAC: "00:11:22:33:44:55"})
	s.LifecycleEvent(dhcpevent.Event{ID: "n", Type: dhcpevent.NoFreeLeases, MAC: "aa:bb:cc:dd:ee:ff",
		Detail: json.RawMessage(`{"network":"10.0.0.0/16"}`)})
	got := map[string]int{}
	for _, n := range notes(t, st, "watch-match") {
		got[n.Entity]++
		if n.Severity != "info" {
			t.Fatalf("severity %q", n.Severity)
		}
		if n.Entity == wIP && n.Title != "dhcpack 10.0.1.5 (10.0.1.5)" {
			t.Fatalf("title %q", n.Title)
		}
	}
	for _, id := range []string{wHost, wIP, wMAC, wSub, wAll, wNet} {
		if got[id] != 1 {
			t.Fatalf("watch %s got %d (%v)", id, got[id], got)
		}
	}
	if got[wQuiet] != 0 || len(got) != 6 {
		t.Fatalf("quiet matched: %v", got)
	}
}

func TestMatchWatchTable(t *testing.T) {
	hosts := []semantic.Reservation{{ID: "h", Name: "h", MAC: "aa:aa:aa:aa:aa:aa", Addresses: []string{"10.0.0.5"}},
		{ID: "c", Name: "c", MAC: "cc:cc:cc:cc:cc:cc", ClientID: true, Addresses: []string{"10.0.0.7"}}}
	subOf := func(a netip.Addr) string {
		if netip.MustParsePrefix("10.0.0.0/24").Contains(a) {
			return "s1"
		}
		return ""
	}
	cidr := func(id string) string {
		if id == "s1" {
			return "10.0.0.0/24"
		}
		return ""
	}
	e := dhcpevent.Event{Type: "dhcpack", IP: "10.0.0.5", MAC: "aa:aa:aa:aa:aa:aa"}
	for _, c := range []struct {
		w    store.Watch
		e    dhcpevent.Event
		want bool
	}{
		{store.Watch{Type: "dhcpack", TargetKind: "host", Target: "h"}, e, true},
		{store.Watch{Type: "dhcpack", TargetKind: "host", Target: "x"}, e, false},
		{store.Watch{Type: "dhcpack", TargetKind: "host", Target: "h"},
			dhcpevent.Event{Type: "dhcpack", IP: "10.0.0.9", MAC: "AA:AA:AA:AA:AA:AA"}, true},
		{store.Watch{Type: "dhcpack", TargetKind: "host", Target: "h"},
			dhcpevent.Event{Type: "dhcpack", IP: "10.0.0.9", MAC: "bb:bb:bb:bb:bb:bb"}, false},
		{store.Watch{Type: "dhcpack", TargetKind: "host", Target: "c"},
			dhcpevent.Event{Type: "dhcpack", IP: "10.0.0.9", MAC: "cc:cc:cc:cc:cc:cc"}, false},
		{store.Watch{Type: "decline", TargetKind: "all"}, e, false},
		{store.Watch{Type: "dhcpack", TargetKind: "mac", Target: "AA:AA:AA:AA:AA:AA"}, e, true},
		{store.Watch{Type: "dhcpack", TargetKind: "ip", Target: "10.0.0.6"}, e, false},
		{store.Watch{Type: "dhcpack", TargetKind: "subnet", Target: "s1"}, e, true},
		{store.Watch{Type: "dhcpack", TargetKind: "subnet", Target: "s2"}, e, false},
		{store.Watch{Type: "no-free-leases", TargetKind: "subnet", Target: "s1"},
			dhcpevent.Event{Type: "no-free-leases", Detail: json.RawMessage(`{"network":"10.0.0.0/24"}`)}, true},
		{store.Watch{Type: "no-free-leases", TargetKind: "subnet", Target: "s1"},
			dhcpevent.Event{Type: "no-free-leases", Detail: json.RawMessage(`{"network":"10.1.0.0/24"}`)}, false},
	} {
		if got := matchWatch(c.w, c.e, hosts, subOf, cidr); got != c.want {
			t.Errorf("%+v: got %v", c.w, got)
		}
	}
}

func TestGateOutages(t *testing.T) {
	s, st, _, _ := lcServer(t)
	ctx := context.Background()
	s.LifecycleGate(dhcpgate.State{Open: false, Reason: dhcpgate.EventsUnavailable})
	time.Sleep(5 * time.Millisecond)
	s.LifecycleGate(dhcpgate.State{Open: true})
	os, err := st.Outages(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(os) != 1 || os[0].End == nil || os[0].Reason != string(dhcpgate.EventsUnavailable) {
		t.Fatalf("outages %+v %v", os, err)
	}
}

func TestStartOutage(t *testing.T) {
	s, st, _, _ := lcServer(t)
	ctx := context.Background()
	now := time.Now()
	if err := st.OutageAdd(ctx, now.Add(-100*time.Hour), now.Add(-72*time.Hour), "old"); err != nil {
		t.Fatal(err)
	}
	s.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	if err := s.LifecycleStart(ctx); err != nil {
		t.Fatal(err)
	}
	os, _ := st.Outages(ctx, now.Add(-80*time.Hour))
	var found bool
	for _, o := range os {
		if o.Reason == "mooring-down" {
			found = true
			if d := o.End.Sub(o.Start); d < 71*time.Hour || d > 73*time.Hour {
				t.Fatalf("duration %v", d)
			}
		}
	}
	if !found || len(os) != 2 {
		t.Fatalf("outages %+v", os)
	}
}

func TestStartOutageGateClosed(t *testing.T) {
	s, st, _, _ := lcServer(t)
	if err := s.LifecycleStart(context.Background()); err != nil { // no events socket: gate closed
		t.Fatal(err)
	}
	os, _ := st.Outages(context.Background(), time.Now().Add(-time.Hour))
	if len(os) != 1 || os[0].End != nil || os[0].Reason != "starting" {
		t.Fatalf("outages %+v", os)
	}
}

func TestGapOutageNullStart(t *testing.T) {
	s, st, _, _ := lcServer(t)
	ctx := context.Background()
	if _, err := st.DhcpEventRecord(ctx, store.DhcpEvent{ID: "prev", Seq: 1, Type: "dhcpack", Time: time.Now(), Source: "log"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	end := time.Now().UTC()
	detail := json.RawMessage(`{"start":null,"end":"` + end.Format(time.RFC3339Nano) + `","reason":"x"}`)
	if _, err := st.DhcpEventRecord(ctx, store.DhcpEvent{ID: "gap1", Seq: 2, Type: "gap", Time: end, Source: "log", Detail: detail}); err != nil {
		t.Fatal(err)
	}
	prev, _ := st.DhcpEventGet(ctx, "prev")
	s.LifecycleEvent(dhcpevent.Event{ID: "gap1", Type: dhcpevent.Gap, Time: end, Detail: detail})
	os, _ := st.Outages(ctx, time.Now().Add(-time.Hour))
	if len(os) != 1 || os[0].Reason != "gap" || !os[0].Start.Equal(prev.ReceivedAt) || !os[0].End.Equal(end) {
		t.Fatalf("outages %+v prev %v", os, prev.ReceivedAt)
	}
	if n := notes(t, st, "gap"); len(n) != 1 || n[0].Severity != "warning" {
		t.Fatalf("notes %+v", n)
	}
}

func TestServerEventNotifications(t *testing.T) {
	s, st, _, _ := lcServer(t)
	s.LifecycleEvent(dhcpevent.Event{ID: "d", Type: dhcpevent.Died, Time: time.Now()})
	s.LifecycleEvent(dhcpevent.Event{ID: "c", Type: dhcpevent.ConfigError, Time: time.Now()})
	if n := notes(t, st, "dhcpd-died"); len(n) != 1 || n[0].Severity != "error" {
		t.Fatalf("died %+v", n)
	}
	if n := notes(t, st, "dhcpd-config-error"); len(n) != 1 || n[0].Severity != "error" {
		t.Fatalf("cfg %+v", n)
	}
}

type failNotes struct{ store.Store }

func (failNotes) NotificationAdd(context.Context, store.Notification) (store.Notification, error) {
	return store.Notification{}, errors.New("boom")
}

func TestNotifyStoreErrorLogs(t *testing.T) {
	logs := &bytes.Buffer{}
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := NewServer(Config{}, failNotes{st}, nil, slog.New(slog.NewJSONHandler(logs, nil)))
	s.Notify(context.Background(), "t", "info", "title", "", nil)
	if !strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("log %q", logs.String())
	}
}

func mustLcModel(t *testing.T) *model.Model {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(lcSrc)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// seedLC makes the host tracked, first tracked 30 days ago and last seen ago ago.
func seedLC(t *testing.T, f *leaseFx, id string, ago time.Duration) {
	t.Helper()
	ctx := t.Context()
	now := time.Now()
	if _, err := f.srv.store.WatchCreate(ctx, store.Watch{Type: "dhcpack", TargetKind: "host", Target: id, Notify: false, Auto: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.store.HostLifecycleEnsure(ctx, id, now.Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.store.HostSeen(ctx, id, now.Add(-ago), "00:11:22:33:44:55"); err != nil {
		t.Fatal(err)
	}
}

func decodeBytes(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return m
}

func idsOf(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(map[string]any)["id"].(string))
	}
	return out
}
