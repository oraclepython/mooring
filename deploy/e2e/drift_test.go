package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// renameOver writes content beside the live file and renames it over, the way
// vim saves.
func (e *e2eEnv) renameOver(content []byte) {
	e.t.Helper()
	live := filepath.Join(e.configDir, "dhcpd.conf")
	tmp := live + ".e2e-tmp"
	if err := os.WriteFile(tmp, content, e2eDeployMode); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Rename(tmp, live); err != nil {
		e.t.Fatal(err)
	}
}

// openEvents opens GET /v1/events and returns the data lines of its events
// as "event|data" strings on a channel.
func (e *e2eEnv) openEvents() <-chan string {
	e.t.Helper()
	req, err := http.NewRequest("GET", e.base+"/api/v1/events", nil)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := (&http.Client{Transport: e.client.Transport}).Do(req)
	if err != nil || resp.StatusCode != 200 {
		e.t.Fatalf("GET /v1/events: %v (resp %v)", err, resp)
	}
	e.t.Cleanup(func() { resp.Body.Close() })
	ch := make(chan string, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		ev := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ch <- ev + "|" + strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return ch
}

// waitKind waits up to 5 s for a drift event whose data has "kind":kind.
func (e *e2eEnv) waitKind(ch <-chan string, step, kind string) {
	e.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s, ok := <-ch:
			if !ok {
				e.t.Fatalf("%s: the event stream closed", step)
			}
			if strings.HasPrefix(s, "drift|") && strings.Contains(s, `"kind":"`+kind+`"`) {
				return
			}
		case <-timeout:
			e.t.Fatalf("%s: no drift event with kind %q within 5 s", step, kind)
		}
	}
}

// currentKind returns GET /v1/drift's current.kind and the body.
func (e *e2eEnv) currentKind(step string) (string, string) {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/drift", "", "")
	var v struct {
		Current *struct {
			Kind    string `json:"kind"`
			Changed []any  `json:"changed"`
		} `json:"current"`
		Drift bool `json:"drift"`
	}
	if code != 200 || json.Unmarshal(b, &v) != nil || v.Current == nil {
		e.t.Fatalf("%s: GET /v1/drift = %d %s", step, code, e.scrub(string(b)))
	}
	if v.Current.Kind == "drift" && len(v.Current.Changed) == 0 {
		e.t.Errorf("%s: current.changed is empty: %s", step, e.scrub(string(b)))
	}
	return v.Current.Kind, e.scrub(string(b))
}

// TestEndToEndDriftWatch walks leg 14a on the e2e stack: the watcher catches
// a hand edit (rename-over) and pushes it on /v1/events, the batch is gated,
// reconcile rebases a pending draft, and a deployment is not drift. It never
// touches ns10.
func TestEndToEndDriftWatch(t *testing.T) {
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	e.addReservation("setup", "e2e-host", "02:00:00:00:e2:01", "192.168.30.201")
	e.deploy("setup", "/v1/deployments")
	live := filepath.Join(e.configDir, "dhcpd.conf")
	good, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}

	// 1. The event stream.
	ch := e.openEvents()

	// 2. A hand edit by rename-over is caught within 5 s.
	// The host goes inside the 192.168.30.0/24 block, so the subnet entity
	// counts as changed too (a parent changes when a child does).
	at := bytes.Index(good, []byte("subnet 192.168.30.0"))
	if at < 0 {
		t.Fatal("step 2: no subnet 192.168.30.0 in the live file")
	}
	end := at + bytes.Index(good[at:], []byte("\n}")) + 1
	if end <= at {
		t.Fatal("step 2: no closing brace after subnet 192.168.30.0")
	}
	edited := append(append(append([]byte{}, good[:end]...), e2eHandHost[1:]...), good[end:]...)
	e.renameOver(edited)
	e.waitKind(ch, "step 2", "drift")
	if k, b := e.currentKind("step 2"); k != "drift" {
		t.Fatalf("step 2: current.kind = %q: %s", k, b)
	}

	// 3. A batch that does not overlap the hand edit: 200 with a drift warning.
	noOverlap := `{"operations":[{"method":"POST","path":"/v1/reservations","body":{"name":"e2e-pending","mac":"02:00:00:00:e2:03","fixed_addresses":["192.168.40.203"]}}]}`
	code, _, b := e.call("POST", "/v1/draft/batch?dry_run=true", e.etag("step 3"), noOverlap)
	if code != 200 || !bytes.Contains(b, []byte(`"check":"drift"`)) {
		t.Fatalf("step 3: dry-run batch = %d %s, want 200 with a drift warning", code, e.scrub(string(b)))
	}

	// 4. A batch that overlaps (the subnet holding e2e-hand): 409
	// drift_overlap at operations[0], the draft unchanged.
	_, _, b = e.call("GET", "/v1/subnets", "", "")
	var sl struct {
		Subnets []map[string]any `json:"subnets"`
	}
	if err := json.Unmarshal(b, &sl); err != nil {
		t.Fatal(err)
	}
	subnetID := ""
	for _, s := range sl.Subnets {
		if s["network"] == "192.168.30.0/24" {
			subnetID, _ = s["id"].(string)
		}
	}
	if subnetID == "" {
		t.Fatalf("step 4: no subnet 192.168.30.0/24 in %s", e.scrub(string(b)))
	}
	overlap := `{"operations":[{"method":"PUT","path":"/v1/subnets/` + subnetID + `/options/routers","body":{"value":"192.168.30.254"}}]}`
	tag := e.etag("step 4")
	code, _, b = e.call("POST", "/v1/draft/batch", tag, overlap)
	if code != 409 || !bytes.Contains(b, []byte(`"drift_overlap"`)) || !bytes.Contains(b, []byte(`operations[0]`)) {
		t.Fatalf("step 4: overlapping batch = %d %s, want 409 drift_overlap at operations[0]", code, e.scrub(string(b)))
	}
	if after := e.etag("step 4"); after != tag {
		t.Errorf("step 4: the refused batch changed the draft (ETag %s -> %s)", tag, after)
	}

	// 5. An unparseable live file: an unparseable event; a batch is refused.
	e.renameOver(bytes.Replace(good, []byte(";"), nil, 1))
	e.waitKind(ch, "step 5", "unparseable")
	code, _, b = e.call("POST", "/v1/draft/batch", e.etag("step 5"), noOverlap)
	if code != 409 || !bytes.Contains(b, []byte(`"live_unparseable"`)) {
		t.Fatalf("step 5: batch on an unparseable live file = %d %s, want 409 live_unparseable", code, e.scrub(string(b)))
	}

	// 6. Back to the hand edit.
	e.renameOver(edited)
	e.waitKind(ch, "step 6", "drift")

	// 7. Reconcile with a pending draft rebases it.
	if code, _, b := e.call("POST", "/v1/draft/batch", e.etag("step 7"), noOverlap); code != 200 {
		t.Fatalf("step 7: stage the batch = %d %s", code, e.scrub(string(b)))
	}
	code, _, b = e.call("POST", "/v1/reconcile", e.etag("step 7"), "")
	if code != 201 || !bytes.Contains(b, []byte(`"changed":true`)) {
		t.Fatalf("step 7: reconcile = %d %s, want 201 changed true", code, e.scrub(string(b)))
	}
	if _, _, b := e.call("GET", "/v1/draft", "", ""); !bytes.Contains(b, []byte("e2e-pending")) {
		t.Errorf("step 7: the draft lost e2e-pending: %s", e.scrub(string(b)))
	}
	// The base now equals the live file semantically; its bytes are the
	// operator's layout, not Mooring's rendering, so the kind is
	// "reformatted" (not drift), and "clear" only after our own deployment.
	e.waitKind(ch, "step 7", "reformatted")
	if k, b := e.currentKind("step 7"); k != "reformatted" {
		t.Errorf("step 7: current.kind = %q, want reformatted: %s", k, b)
	}
	if d, _, b := e.drift("step 7"); d {
		t.Errorf("step 7: drift after the reconcile: %s", b)
	}

	// 8. Our own deployment is not drift.
	e.deploy("step 8", "/v1/deployments")
	deadline := time.After(5 * time.Second)
collect:
	for {
		select {
		case s, ok := <-ch:
			if !ok {
				t.Fatal("step 8: the event stream closed")
			}
			if strings.HasPrefix(s, "drift|") && !strings.Contains(s, `"kind":"clear"`) {
				t.Errorf("step 8: event after our own deployment: %s", e.scrub(s))
			}
		case <-deadline:
			break collect
		}
	}
	if k, b := e.currentKind("step 8"); k != "clear" {
		t.Errorf("step 8: current.kind = %q: %s", k, b)
	}
}

// dhcpdState is dhcpd.state of GET /v1/drift.
func (e *e2eEnv) dhcpdState() string {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/drift", "", "")
	var v struct {
		Dhcpd struct {
			State string `json:"state"`
		} `json:"dhcpd"`
	}
	if code != 200 || json.Unmarshal(b, &v) != nil {
		e.t.Fatalf("GET /v1/drift = %d %s", code, e.scrub(string(b)))
	}
	return v.Dhcpd.State
}

// waitDhcpd waits up to 30 s for dhcpd.state to be want.
func (e *e2eEnv) waitDhcpd(step, want string) {
	e.t.Helper()
	var got string
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if got = e.dhcpdState(); got == want {
			return
		}
	}
	e.t.Fatalf("%s: dhcpd.state = %q, want %q", step, got, want)
}

// waitGate waits up to 30 s for dhcpd.gate to be closed with reason,
// loaded_at to be set and dhcpd.state to be loaded.
func (e *e2eEnv) waitGate(step, reason string) {
	e.t.Helper()
	var got, loadedAt, state string
	var open bool
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		code, _, b := e.call("GET", "/v1/drift", "", "")
		var v struct {
			Dhcpd struct {
				LoadedAt string `json:"loaded_at"`
				State    string `json:"state"`
				Gate     struct {
					Open   bool   `json:"open"`
					Reason string `json:"reason"`
				} `json:"gate"`
			} `json:"dhcpd"`
		}
		if code != 200 || json.Unmarshal(b, &v) != nil {
			e.t.Fatalf("GET /v1/drift = %d %s", code, e.scrub(string(b)))
		}
		open, got, loadedAt, state = v.Dhcpd.Gate.Open, v.Dhcpd.Gate.Reason, v.Dhcpd.LoadedAt, v.Dhcpd.State
		if !open && got == reason && loadedAt != "" && v.Dhcpd.State == "loaded" {
			return
		}
	}
	e.t.Fatalf("%s: gate open=%v reason=%q loaded_at=%q state=%q, want closed %q, loaded_at set, state loaded", step, open, got, loadedAt, state, reason)
}

// TestEndToEndDhcpdLoaded: a deployment restarts dhcpd (loaded), a hand edit
// makes the file newer than dhcpd (stale), a container restart loads it.
func TestEndToEndDhcpdLoaded(t *testing.T) {
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	e.addReservation("setup", "e2e-host", "02:00:00:00:e2:01", "192.168.30.201")
	e.deploy("setup", "/v1/deployments")
	good, err := os.ReadFile(filepath.Join(e.configDir, "dhcpd.conf"))
	if err != nil {
		t.Fatal(err)
	}
	e.waitDhcpd("step 1", "loaded")
	e.renameOver(append([]byte("# hand edit\n"), good...))
	e.waitDhcpd("step 2", "stale")
	e.sh(e.configDir, `docker restart `+e2eDhcpd+` >/dev/null`)
	// The hand edit is drift: the gate stays closed with reason drift, but
	// dhcpd runs the live file, so the state is loaded.
	e.waitGate("step 3", "drift")
	e.renameOver(good)
}
