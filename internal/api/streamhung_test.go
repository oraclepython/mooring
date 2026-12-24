package api

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/store"
)

func TestDhcpEventsStreamHungListed(t *testing.T) {
	f := newEventsFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	f.putEvent(t, store.DhcpEvent{ID: "a", Seq: 1, Type: "dhcpack", Time: t0})
	f.putEvent(t, store.DhcpEvent{ID: "h", Seq: 2, Type: "stream-hung", Source: "publisher", Time: t0.Add(time.Minute)})
	for q, want := range map[string]string{"": "[h a]", "?type=stream-hung": "[h]"} {
		m := body(t, f.do("GET", "/v1/dhcp-events"+q, f.authHdr(), ""), 200)
		if got := evIDs(m); fmt.Sprint(got) != want {
			t.Errorf("%q: %v, want %s", q, got, want)
		}
	}
}

func TestStreamHungNotifiedDaily(t *testing.T) {
	const logTitle = "the helper had stopped receiving the dhcpd log; it reopened the stream"
	const dockerTitle = "the helper had stopped receiving the Docker events; it reopened the stream"
	s, _, _, _ := lcServer(t)
	now := time.Now()
	s.nowFn = func() time.Time { return now }
	last := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	docker := dhcpevent.StreamHungEvent(last.Add(time.Hour), "docker", last)
	s.StreamHungEvent(docker)
	s.StreamHungEvent(dhcpevent.StreamHungEvent(last.Add(2*time.Hour), "log", last))
	ns := notes(t, s.store, "dhcp-stream-hung")
	if len(ns) != 1 {
		t.Fatalf("within a day: %d notes", len(ns))
	}
	if ns[0].Title != dockerTitle || ns[0].Severity != "warning" {
		t.Errorf("note: %q %q", ns[0].Severity, ns[0].Title)
	}
	var d map[string]any
	if err := json.Unmarshal(ns[0].Detail, &d); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{"stream": "docker", "last": "2026-12-01T09:00:00Z", "found": "2026-12-01T10:00:00Z", "key": "stream-hung"} {
		if d[k] != want {
			t.Errorf("detail %s = %v, want %v", k, d[k], want)
		}
	}

	now = now.Add(25 * time.Hour)
	s.StreamHungEvent(dhcpevent.StreamHungEvent(now, "log", time.Time{}))
	ns = notes(t, s.store, "dhcp-stream-hung")
	if len(ns) != 2 || ns[0].Title != logTitle {
		t.Fatalf("after 25h: %d notes, newest %q", len(ns), ns[0].Title)
	}

	now = now.Add(25 * time.Hour)
	s.StreamHungEvent(dhcpevent.Event{Type: dhcpevent.StreamHung, Detail: json.RawMessage("nonsense")})
	ns = notes(t, s.store, "dhcp-stream-hung")
	if len(ns) != 3 || ns[0].Title != logTitle {
		t.Fatalf("unreadable detail: %d notes, newest %q", len(ns), ns[0].Title)
	}
}

func TestStreamHungOtherTypesIgnored(t *testing.T) {
	s, _, _, _ := lcServer(t)
	for typ := range dhcpEventTypes {
		if typ != dhcpevent.StreamHung {
			s.StreamHungEvent(dhcpevent.Event{Type: typ, Time: time.Now()})
		}
	}
	if n := len(notes(t, s.store, "dhcp-stream-hung")); n != 0 {
		t.Fatalf("%d notes", n)
	}
}
