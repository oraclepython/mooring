package api

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

func TestDhcpdLoad(t *testing.T) {
	started := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	run := func(s string) *helperproto.TargetStatus {
		return &helperproto.TargetStatus{Running: true, StartedAt: s}
	}
	sf := started.Format(time.RFC3339Nano)
	open := dhcpgate.State{Open: true}
	closed := dhcpgate.State{Reason: dhcpgate.Died}
	loaded := started.Add(time.Second)
	cases := []struct {
		name    string
		st      *helperproto.TargetStatus
		changed time.Time
		err     error
		loaded  time.Time
		gate    dhcpgate.State
		want    string
	}{
		{"nil status", nil, started, nil, loaded, open, "unknown"},
		{"not running", &helperproto.TargetStatus{Running: false, StartedAt: sf}, started, nil, loaded, open, "not_running"},
		{"gate open, no event", run(sf), started.Add(time.Minute), nil, time.Time{}, open, "loaded"},
		{"gate closed", run(sf), started, nil, time.Time{}, closed, "unknown"},
		{"changed before load", run(sf), started, nil, loaded, open, "loaded"},
		{"changed after load", run(sf), loaded.Add(time.Second), nil, loaded, open, "stale"},
		{"stale beats closed gate", run(sf), loaded.Add(time.Second), nil, loaded, closed, "stale"},
		{"ctime error", run(sf), started, os.ErrNotExist, loaded, closed, "unknown"},
	}
	for _, c := range cases {
		if got := dhcpdLoad(c.st, c.changed, c.err, c.loaded, c.gate); got.State != c.want {
			t.Errorf("%s: %q, want %q", c.name, got.State, c.want)
		}
	}
}

func TestFileChangedAtIsCtime(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ctime is Linux only")
	}
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	got, err := fileChangedAt(p)
	if err != nil || time.Since(got) > time.Minute {
		t.Fatalf("%v %v", got, err)
	}
}

// dhcpdBlock sets the helper to report dhcpd started at started, stores a
// dhcpd-started event at loaded (zero: none) and returns the drift view's block.
func dhcpdBlock(t *testing.T, d *depFixture, started, loaded time.Time, gate dhcpgate.State) map[string]any {
	t.Helper()
	d.srv.cfg.HelperSocket = helperSock(t, true, true, started)
	if !loaded.IsZero() {
		if _, err := d.srv.store.DhcpEventRecord(t.Context(), store.DhcpEvent{ID: "ev-started", Type: "dhcpd-started", Time: loaded, Source: "docker", ReceivedAt: loaded}); err != nil {
			t.Fatal(err)
		}
	}
	d.srv.gateState = func() dhcpgate.State { return gate }
	m := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
	v, ok := m["dhcpd"].(map[string]any)
	if !ok {
		t.Fatalf("no dhcpd block: %v", m)
	}
	return v
}

func TestDriftDhcpdNoHelper(t *testing.T) {
	d := newDepFixture(t)
	m := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
	v := m["dhcpd"].(map[string]any)
	g := v["gate"].(map[string]any)
	if v["state"] != "unknown" || g["open"] != false || g["reason"] != "events-unavailable" {
		t.Errorf("%v", v)
	}
}

// B-123: the file changed after StartedAt + 3 s, no dhcpd-started event, the gate is open: loaded, never stale.
func TestDhcpdBlockNoStartEvent(t *testing.T) {
	d := newDepFixture(t)
	v := dhcpdBlock(t, d, time.Now().Add(-time.Hour), time.Time{}, dhcpgate.State{Open: true, Since: time.Now()})
	if v["state"] != "loaded" || v["loaded_at"] != "" || v["gate"].(map[string]any)["open"] != true {
		t.Errorf("%v", v)
	}
}

func TestDhcpdBlockStale(t *testing.T) {
	d := newDepFixture(t)
	// the live file's ctime is now; the started event is an hour old
	v := dhcpdBlock(t, d, time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour), dhcpgate.State{Open: true})
	if v["state"] != "stale" || v["loaded_at"] == "" || v["started_at"] == "" || v["file_changed_at"] == "" {
		t.Errorf("%v", v)
	}
}

func TestDhcpdBlockLoadedEventOlderThanFile(t *testing.T) {
	d := newDepFixture(t)
	v := dhcpdBlock(t, d, time.Now().Add(-time.Hour), time.Now().Add(time.Minute), dhcpgate.State{Open: true})
	if v["state"] != "loaded" {
		t.Errorf("%v", v)
	}
}

func TestDhcpdBlockGateClosed(t *testing.T) {
	d := newDepFixture(t)
	v := dhcpdBlock(t, d, time.Now().Add(-time.Hour), time.Time{}, dhcpgate.State{Reason: dhcpgate.Died})
	if v["state"] != "unknown" || v["gate"].(map[string]any)["reason"] != "dhcpd-died" {
		t.Errorf("%v", v)
	}
}

func TestGateChangedPublishes(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	d.srv.GateChanged(dhcpgate.State{Reason: dhcpgate.Drift, Since: time.Now()})
	got := map[string]bool{}
	for range 2 {
		select {
		case e := <-ch:
			got[e.Name] = true
			if e.Name == "dhcpd-gate" && e.Data.(map[string]any)["reason"] != "drift" {
				t.Errorf("%v", e.Data)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("events: %v", got)
		}
	}
	if !got["dhcpd"] || !got["dhcpd-gate"] {
		t.Errorf("%v", got)
	}
}

func TestDhcpdEventPublishes(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	d.srv.DhcpdEvent(dhcpevent.Event{Type: dhcpevent.Started})
	select {
	case e := <-ch:
		if e.Name != "dhcpd" {
			t.Fatalf("event %q", e.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no dhcpd event")
	}
	d.srv.DhcpdEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck})
	select {
	case e := <-ch:
		t.Fatalf("event %q for a DHCPACK", e.Name)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestDeployPublishesDhcpdEvent(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	body(t, d.deploy(d.tag), 201)
	select {
	case e := <-ch:
		if e.Name != "dhcpd" {
			t.Fatalf("event %q", e.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no dhcpd event")
	}
}

func TestDhcpdBlockLoadedWhileDrift(t *testing.T) {
	d := newDepFixture(t)
	v := dhcpdBlock(t, d, time.Now().Add(-time.Hour), time.Now().Add(time.Minute), dhcpgate.State{Reason: dhcpgate.Drift})
	if v["state"] != "loaded" || v["gate"].(map[string]any)["reason"] != "drift" {
		t.Errorf("%v", v)
	}
}
