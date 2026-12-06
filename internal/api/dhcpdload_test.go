package api

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
)

func TestDhcpdLoad(t *testing.T) {
	started := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	run := func(s string) *helperproto.TargetStatus {
		return &helperproto.TargetStatus{Running: true, StartedAt: s}
	}
	sf := started.Format(time.RFC3339Nano)
	cases := []struct {
		name    string
		st      *helperproto.TargetStatus
		changed time.Time
		err     error
		want    string
	}{
		{"nil status", nil, started, nil, "unknown"},
		{"not running", &helperproto.TargetStatus{Running: false, StartedAt: sf}, started, nil, "not_running"},
		{"bad started", run("nonsense"), started, nil, "unknown"},
		{"missing started", run(""), started, nil, "unknown"},
		{"changed before start", run(sf), started.Add(-time.Minute), nil, "loaded"},
		{"changed after start", run(sf), started.Add(time.Minute), nil, "stale"},
		{"entrypoint chown 136ms", run(sf), started.Add(136 * time.Millisecond), nil, "loaded"},
		{"inside grace 9s", run(sf), started.Add(9 * time.Second), nil, "loaded"},
		{"outside grace 11s", run(sf), started.Add(11 * time.Second), nil, "stale"},
		{"ctime error", run(sf), started, os.ErrNotExist, "unknown"},
	}
	for _, c := range cases {
		if got := dhcpdLoad(c.st, c.changed, c.err); got.State != c.want {
			t.Errorf("%s: %q, want %q", c.name, got.State, c.want)
		}
	}
	v := dhcpdLoad(run(sf), started.Add(time.Minute), nil)
	if v.StartedAt != sf || v.FileChangedAt != started.Add(time.Minute).Format(time.RFC3339Nano) {
		t.Errorf("times: %+v", v)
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

func TestDriftDhcpdState(t *testing.T) {
	d := newDepFixture(t)
	dhcpd := func() map[string]any {
		m := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
		v, ok := m["dhcpd"].(map[string]any)
		if !ok {
			t.Fatalf("no dhcpd block: %v", m)
		}
		return v
	}
	if v := dhcpd(); v["state"] != "unknown" {
		t.Errorf("no helper: %v", v)
	}
	now := time.Now()
	d.srv.cfg.HelperSocket = helperSock(t, true, true, now.Add(-time.Hour))
	if v := dhcpd(); v["state"] != "stale" || v["started_at"] == "" || v["file_changed_at"] == "" {
		t.Errorf("stale: %v", v)
	}
	d.srv.cfg.HelperSocket = helperSock(t, true, true, now.Add(time.Minute))
	if v := dhcpd(); v["state"] != "loaded" {
		t.Errorf("loaded: %v", v)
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
