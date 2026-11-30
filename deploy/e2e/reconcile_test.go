package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// e2eHandHost is the host a person adds to the live file by hand on the
// host, outside Mooring.
const e2eHandHost = "\nhost e2e-hand {\n\thardware ethernet 02:00:00:00:e2:10;\n\tfixed-address 192.168.30.210;\n}\n"

// drift reads GET /v1/drift and returns drift and rendered_equal, with the
// body for messages.
func (e *e2eEnv) drift(step string) (drift, rendered bool, body string) {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/drift", "", "")
	var v struct {
		Drift         *bool `json:"drift"`
		RenderedEqual *bool `json:"rendered_equal"`
	}
	if code != 200 || json.Unmarshal(b, &v) != nil || v.Drift == nil || v.RenderedEqual == nil {
		e.t.Fatalf("%s: GET /v1/drift = %d %s", step, code, e.scrub(string(b)))
	}
	return *v.Drift, *v.RenderedEqual, e.scrub(string(b))
}

// TestEndToEndReconcile runs the e2e project and walks README §8b: a
// deployment, a hand edit of the live file on the host (a new host), drift
// reported and a deployment refused, the reconcile that records the hand
// edit as the base, a further deployment that keeps it, and the semantic
// rule: a layout-only re-indent of the live file is not drift, a comment
// change is. It never touches ns10.
func TestEndToEndReconcile(t *testing.T) {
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
		t.Fatalf("step 1: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}

	// 1. A deployment.
	e.addReservation("step 1", "e2e-host", "02:00:00:00:e2:01", "192.168.30.201")
	e.deploy("step 1", "/v1/deployments")

	// 2. A hand edit on the host: a host appended to the live file.
	live := filepath.Join(e.configDir, "dhcpd.conf")
	good, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, append(append([]byte{}, good...), e2eHandHost...), e2eDeployMode); err != nil {
		t.Fatal(err)
	}

	// 3. Drift, with the host in the masked diff; a deployment of a pending
	// change is refused with 409 drift and leaves the folder alone.
	if d, _, b := e.drift("step 3"); !d || !strings.Contains(b, "e2e-hand") || strings.Contains(b, e2eSecret) {
		t.Fatalf("step 3: want drift true naming e2e-hand without the secret: %s", b)
	}
	e.addReservation("step 3", "e2e-pending", "02:00:00:00:e2:03", "192.168.30.203")
	ls3 := e.configListing()
	sum3, _ := e.liveState()
	if code, _, b := e.call("POST", "/v1/deployments", e.etag("step 3"), ""); code != 409 || !bytes.Contains(b, []byte(`"drift"`)) {
		t.Errorf("step 3: deploy while drifted = %d %s, want 409 drift", code, e.scrub(string(b)))
	}
	if s, _ := e.liveState(); s != sum3 || fmt.Sprint(e.configListing()) != fmt.Sprint(ls3) {
		t.Error("step 3: the refused deployment changed the config folder")
	}

	// 4. Reconcile needs an empty draft: 409 draft_not_empty, then reset
	// the draft and reconcile: 201 changed, a reconcile revision is the
	// base, nothing installed or restarted, and drift is false.
	if code, _, b := e.call("POST", "/v1/reconcile", e.etag("step 4"), ""); code != 409 || !bytes.Contains(b, []byte(`"draft_not_empty"`)) {
		t.Errorf("step 4: reconcile with a pending draft = %d %s, want 409 draft_not_empty", code, e.scrub(string(b)))
	}
	if code, _, b := e.call("DELETE", "/v1/draft", e.etag("step 4"), ""); code != 200 {
		t.Fatalf("step 4: DELETE /v1/draft = %d %s", code, e.scrub(string(b)))
	}
	started0, _ := docker(t, "inspect", "-f", "{{.State.StartedAt}}", e2eDhcpd)
	code, h, b := e.call("POST", "/v1/reconcile", e.etag("step 4"), "")
	if code != 201 || !bytes.Contains(b, []byte(`"changed":true`)) || !bytes.Contains(b, []byte("e2e-hand")) ||
		bytes.Contains(b, []byte(e2eSecret)) || h.Get("ETag") == "" {
		t.Fatalf("step 4: reconcile = %d %s, want 201 changed true naming e2e-hand, with an ETag", code, e.scrub(string(b)))
	}
	if s, _ := e.liveState(); s != sum3 || fmt.Sprint(e.configListing()) != fmt.Sprint(ls3) {
		t.Error("step 4: the reconcile changed the config folder")
	}
	if started, _ := docker(t, "inspect", "-f", "{{.State.StartedAt}}", e2eDhcpd); started != started0 {
		t.Errorf("step 4: the reconcile restarted isc-dhcpd (%s → %s)", started0, started)
	}
	if d, _, b := e.drift("step 4"); d {
		t.Errorf("step 4: drift after the reconcile: %s", b)
	}
	_, _, b = e.call("GET", "/v1/revisions", "", "")
	if !bytes.Contains(b, []byte(`"cause":"reconcile"`)) {
		t.Errorf("step 4: no reconcile revision in GET /v1/revisions: %s", e.scrub(string(b)))
	}
	if code, _, b := e.call("POST", "/v1/reconcile", e.etag("step 4"), ""); code != 200 || !bytes.Contains(b, []byte(`"changed":false`)) {
		t.Errorf("step 4: a second reconcile = %d %s, want 200 changed false", code, e.scrub(string(b)))
	}

	// 5. A further deployment works and keeps the reconciled host.
	e.addReservation("step 5", "e2e-host5", "02:00:00:00:e2:05", "192.168.30.205")
	e.deploy("step 5", "/v1/deployments")
	deployed, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(deployed, []byte("host e2e-hand")) || !bytes.Contains(deployed, []byte("e2e-host5")) {
		t.Error("step 5: the deployed file lacks the reconciled host or the new reservation")
	}

	// 6. Layout only (every tab indent re-indented to four spaces) is not
	// drift, though the bytes differ; a comment change is drift.
	reindented := bytes.ReplaceAll(deployed, []byte("\n\t"), []byte("\n    "))
	if bytes.Equal(reindented, deployed) {
		t.Fatal("step 6: the re-indent changed nothing")
	}
	if err := os.WriteFile(live, reindented, e2eDeployMode); err != nil {
		t.Fatal(err)
	}
	if d, same, b := e.drift("step 6"); d || same {
		t.Errorf("step 6: re-indented file: want drift false, rendered_equal false: %s", b)
	}
	commented := bytes.Replace(deployed, []byte("# comment 3"), []byte("# comment 3, edited by hand"), 1)
	if bytes.Equal(commented, deployed) {
		t.Fatal("step 6: the fixture has no '# comment 3'")
	}
	if err := os.WriteFile(live, commented, e2eDeployMode); err != nil {
		t.Fatal(err)
	}
	if d, _, b := e.drift("step 6"); !d {
		t.Errorf("step 6: a comment change: want drift true: %s", b)
	}
	if err := os.WriteFile(live, deployed, e2eDeployMode); err != nil {
		t.Fatal(err)
	}
}
