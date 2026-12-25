package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
		was     string // sha256 of what dhcpd loaded
		is      string // sha256 of the live file
	}{
		{"nil status", nil, started, nil, loaded, open, "unknown", "", ""},
		{"not running", &helperproto.TargetStatus{Running: false, StartedAt: sf}, started, nil, loaded, open, "not_running", "", ""},
		{"gate open, no event", run(sf), started.Add(time.Minute), nil, time.Time{}, open, "loaded", "", ""},
		{"gate closed", run(sf), started, nil, time.Time{}, closed, "unknown", "", ""},
		{"changed before load", run(sf), started, nil, loaded, open, "loaded", "", ""},
		{"changed after load", run(sf), loaded.Add(time.Second), nil, loaded, open, "stale", "", ""},
		{"stale beats closed gate", run(sf), loaded.Add(time.Second), nil, loaded, closed, "stale", "", ""},
		{"ctime error", run(sf), started, os.ErrNotExist, loaded, closed, "unknown", "", ""},
		{"changed after load, equal hashes", run(sf), loaded.Add(time.Second), nil, loaded, open, "loaded", "aa", "aa"},
		{"changed after load, other hash", run(sf), loaded.Add(time.Second), nil, loaded, open, "stale", "aa", "bb"},
		{"changed after load, no loaded hash", run(sf), loaded.Add(time.Second), nil, loaded, open, "stale", "", "bb"},
		{"changed after load, no hashes", run(sf), loaded.Add(time.Second), nil, loaded, open, "stale", "", ""},
		{"equal hashes, not running", &helperproto.TargetStatus{StartedAt: sf}, loaded.Add(time.Second), nil, loaded, open, "not_running", "aa", "aa"},
	}
	for _, c := range cases {
		if got := dhcpdLoad(c.st, c.changed, c.err, c.loaded, c.gate, c.was, c.is); got.State != c.want {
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

// A deployment moves the draft's base (event draft), then says dhcpd restarted.
func TestDeployPublishesDhcpdEvent(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	body(t, d.deploy(d.tag), 201)
	for _, want := range []string{"draft", "dhcpd"} {
		select {
		case e := <-ch:
			for e.Name == "operation" { // the deployment's own
				e = <-ch
			}
			if e.Name != want {
				t.Fatalf("event %q, want %q", e.Name, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %s event", want)
		}
	}
}

func TestDhcpdBlockLoadedWhileDrift(t *testing.T) {
	d := newDepFixture(t)
	v := dhcpdBlock(t, d, time.Now().Add(-time.Hour), time.Now().Add(time.Minute), dhcpgate.State{Reason: dhcpgate.Drift})
	if v["state"] != "loaded" || v["gate"].(map[string]any)["reason"] != "drift" {
		t.Errorf("%v", v)
	}
}

// loadedFx is a fixture whose live file dhcpd has loaded: a dhcpd-started
// event after the file's ctime. It returns after the clock moved on, so a
// later change of the file has a ctime after the event.
func loadedFx(t *testing.T) *depFixture {
	t.Helper()
	d := newDepFixture(t)
	d.srv.cfg.HelperSocket = helperSock(t, true, true, time.Now().Add(-time.Hour))
	d.srv.gateState = func() dhcpgate.State { return dhcpgate.State{Open: true} }
	startEvent(t, d, "ev-1")
	return d
}

func tick() { time.Sleep(50 * time.Millisecond) }

func startEvent(t *testing.T, d *depFixture, id string) {
	t.Helper()
	tick()
	now := time.Now()
	if _, err := d.srv.store.DhcpEventRecord(t.Context(), store.DhcpEvent{ID: id, Type: "dhcpd-started", Time: now, Source: "docker", ReceivedAt: now}); err != nil {
		t.Fatal(err)
	}
	tick()
}

func rewrite(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o640); err != nil {
		t.Fatal(err)
	}
}

func chmod(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

// wantState checks the drift view's dhcpd state of a file whose ctime is
// after dhcpd's start event.
func wantState(t *testing.T, d *depFixture, want string) {
	t.Helper()
	v := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)["dhcpd"].(map[string]any)
	ch, err1 := time.Parse(time.RFC3339Nano, v["file_changed_at"].(string))
	at, err2 := time.Parse(time.RFC3339Nano, v["loaded_at"].(string))
	if err1 != nil || err2 != nil || !ch.After(at) {
		t.Fatalf("the file did not change after the load: %v", v)
	}
	if v["state"] != want {
		t.Errorf("state %v, want %s", v["state"], want)
	}
}

func eventSHA(t *testing.T, d *depFixture, id string) string {
	t.Helper()
	e, err := d.srv.store.DhcpEventGet(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return loadedFileSHA(e)
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// #169: a change of the file that leaves its content is not stale.
func TestDhcpdLoadedByContent(t *testing.T) {
	other := func(d *depFixture) []byte { return append(bytes.Clone(d.old), "# changed\n"...) }
	for _, c := range []struct {
		name   string
		change func(t *testing.T, d *depFixture)
		want   string
	}{
		{"chmod", func(t *testing.T, d *depFixture) { chmod(t, d.path) }, "loaded"},
		{"identical rewrite", func(t *testing.T, d *depFixture) { rewrite(t, d.path, d.old) }, "loaded"},
		{"other content", func(t *testing.T, d *depFixture) { rewrite(t, d.path, other(d)) }, "stale"},
		{"other content, then the old again", func(t *testing.T, d *depFixture) {
			rewrite(t, d.path, other(d))
			rewrite(t, d.path, d.old)
		}, "loaded"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := loadedFx(t)
			d.srv.NoteLoadedFile(t.Context())
			if got := eventSHA(t, d, "ev-1"); got != shaHex(d.old) {
				t.Fatalf("stored hash %q", got)
			}
			c.change(t, d)
			wantState(t, d, c.want)
		})
	}
}

func TestNoteLoadedFileTooLate(t *testing.T) {
	d := loadedFx(t)
	rewrite(t, d.path, d.old)
	d.srv.NoteLoadedFile(t.Context())
	if got := eventSHA(t, d, "ev-1"); got != "" {
		t.Errorf("stored hash %q", got)
	}
	wantState(t, d, "stale")
}

// A file rewritten while NoteLoadedFile reads it gets no hash: what was read
// may not be what dhcpd loaded.
func TestNoteLoadedFileRewrittenDuringRead(t *testing.T) {
	d := loadedFx(t)
	d.srv.loadedReadHook = func() { rewrite(t, d.path, append(bytes.Clone(d.old), "# changed\n"...)) }
	d.srv.NoteLoadedFile(t.Context())
	if got := eventSHA(t, d, "ev-1"); got != "" {
		t.Errorf("stored hash %q", got)
	}
}

// A second start of dhcpd has its own hash; the first one is not used for it.
func TestNoteLoadedFileSecondStart(t *testing.T) {
	d := loadedFx(t)
	d.srv.NoteLoadedFile(t.Context())
	other := append(bytes.Clone(d.old), "# changed\n"...)
	rewrite(t, d.path, other)
	startEvent(t, d, "ev-2")
	rewrite(t, d.path, d.old)
	wantState(t, d, "stale") // ev-2 has no hash yet; ev-1's equal hash does not count
	rewrite(t, d.path, other)
	startEvent(t, d, "ev-3")
	d.srv.NoteLoadedFile(t.Context())
	if got := eventSHA(t, d, "ev-3"); got != shaHex(other) {
		t.Errorf("stored hash %q", got)
	}
	chmod(t, d.path)
	wantState(t, d, "loaded")
	rewrite(t, d.path, d.old)
	wantState(t, d, "stale")
}

// The hash is in the store, so it outlives the API.
func TestDhcpdLoadedByContentAfterRestart(t *testing.T) {
	d := loadedFx(t)
	d.srv.NoteLoadedFile(t.Context())
	old := d.srv
	d.srv = NewServer(old.cfg, old.store, old.pipeline, old.log)
	d.srv.gateState = old.gateState
	d.srv.RegisterDeployments(d.h)
	chmod(t, d.path)
	wantState(t, d, "loaded")
}

// writesMidView rewrites the live file between the drift view's read of the
// file and its later read of the change time.
type writesMidView struct {
	store.Store
	write func()
}

func (s writesMidView) DriftCurrent(ctx context.Context) (store.DriftEvent, error) {
	s.write()
	return s.Store.DriftCurrent(ctx)
}

// A write while the view is built must not read as loaded: the hash is of
// the content before it.
func TestDriftWriteBetweenReadAndChangeTime(t *testing.T) {
	d := loadedFx(t)
	d.srv.NoteLoadedFile(t.Context())
	d.srv.store = writesMidView{Store: d.srv.store, write: func() {
		rewrite(t, d.path, append(bytes.Clone(d.old), "# changed\n"...))
	}}
	wantState(t, d, "stale")
}

// publishedBefore records how many events were published when the hash was stored.
type publishedBefore struct {
	store.Store
	ch    <-chan events.Event
	calls *[]int
}

func (s publishedBefore) DhcpEventDetailSet(ctx context.Context, id string, detail json.RawMessage) error {
	*s.calls = append(*s.calls, len(s.ch))
	return s.Store.DhcpEventDetailSet(ctx, id, detail)
}

func TestDhcpdEventStoresHashBeforePublishing(t *testing.T) {
	d := loadedFx(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	var calls []int
	d.srv.store = publishedBefore{Store: d.srv.store, ch: ch, calls: &calls}
	d.srv.DhcpdEvent(dhcpevent.Event{Type: dhcpevent.Started})
	if len(calls) != 1 || calls[0] != 0 || len(ch) != 1 {
		t.Errorf("events published at the store call %v, after %d", calls, len(ch))
	}
}
