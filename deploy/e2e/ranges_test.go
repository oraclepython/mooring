package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// poolOf returns the id of the first pool of the subnet with that network.
func (e *e2eEnv) poolOf(network string) (subnetID, poolID string) {
	e.t.Helper()
	_, _, b := e.call("GET", "/v1/subnets", "", "")
	var sl struct {
		Subnets []map[string]any `json:"subnets"`
	}
	if err := json.Unmarshal(b, &sl); err != nil {
		e.t.Fatal(err)
	}
	for _, s := range sl.Subnets {
		if s["network"] == network {
			subnetID, _ = s["id"].(string)
		}
	}
	if subnetID == "" {
		e.t.Fatalf("no subnet %s", network)
	}
	_, _, b = e.call("GET", "/v1/pools?subnet="+subnetID, "", "")
	var pl struct {
		Pools []map[string]any `json:"pools"`
	}
	if err := json.Unmarshal(b, &pl); err != nil || len(pl.Pools) == 0 {
		e.t.Fatalf("no pool in %s: %s", network, e.scrub(string(b)))
	}
	poolID, _ = pl.Pools[0]["id"].(string)
	return subnetID, poolID
}

// TestEndToEndRangesPanel walks leg 14b on the e2e stack under the ns10
// profile: the Stage check, the batch refusal ns10-C3 and its way out, the
// broadcast refusal, the draft-overlap refusal (B-112), then the Playwright
// ranges spec. It never touches ns10.
func TestEndToEndRangesPanel(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not on PATH; the ranges panel end-to-end test needs Node")
	}
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2", "MOORING_PROFILE=ns10")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: import = %d %s", code, e.scrub(string(b)))
	}
	sub40, pool40 := e.poolOf("192.168.40.0/24")
	_, pool30 := e.poolOf("192.168.30.0/24")
	profile := func(res string) string {
		return `{"method":"PUT","path":"/v1/profile/subnets/` + sub40 + `","body":{"static_range":"192.168.40.2-192.168.40.19","reservation_range":"192.168.40.20-` + res + `"}}`
	}
	if code, _, b := e.call("PUT", "/v1/profile/subnets/"+sub40, e.etag("setup"), `{"static_range":"192.168.40.2-192.168.40.19","reservation_range":"192.168.40.20-192.168.40.150"}`); code != 200 {
		t.Fatalf("setup: PUT profile = %d %s", code, e.scrub(string(b)))
	}
	// The ranges are profile data, not dhcpd.conf text: a record-only deployment.
	if code, _, b := e.call("POST", "/v1/deployments", e.etag("setup"), ""); code != 201 || !bytes.Contains(b, []byte(`"status":"applied"`)) {
		t.Fatalf("setup: deploy = %d %s", code, e.scrub(string(b)))
	}
	live := filepath.Join(e.configDir, "dhcpd.conf")
	good, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}

	poolOp := func(id, low, high string) string {
		return `{"method":"PATCH","path":"/v1/pools/` + id + `","body":{"ranges":[{"low":"` + low + `","high":"` + high + `"}]}}`
	}
	check := func(step string, ops string, n int, want int) []byte {
		t.Helper()
		body := `{"operations":[` + ops + `],"step":` + string(rune('0'+n)) + `}`
		code, _, b := e.call("POST", "/v1/draft/batch/check", e.etag(step), body)
		if code != want {
			t.Fatalf("%s: check = %d %s, want %d", step, code, e.scrub(string(b)), want)
		}
		return b
	}
	dry := func(step, ops string, want int) []byte {
		t.Helper()
		code, _, b := e.call("POST", "/v1/draft/batch?dry_run=true", e.etag(step), `{"operations":[`+ops+`]}`)
		if code != want {
			t.Fatalf("%s: dry run = %d %s, want %d", step, code, e.scrub(string(b)), want)
		}
		return b
	}

	// 1-2. Moving the pool to .112 is accepted at Stage; the batch test refuses it.
	move := poolOp(pool40, "192.168.40.112", "192.168.40.253")
	check("step 1", move, 0, 200)
	if b := dry("step 2", move, 422); !bytes.Contains(b, []byte("ns10-C3")) {
		t.Fatalf("step 2: no ns10-C3 in %s", e.scrub(string(b)))
	}
	// 3. With the reservation shrink staged too, it passes.
	both := move + "," + profile("192.168.40.111")
	check("step 3", both, 1, 200)
	dry("step 3", both, 200)
	// 4. A pool high at the broadcast address.
	if b := check("step 4", poolOp(pool40, "192.168.40.151", "192.168.40.255"), 0, 422); !bytes.Contains(b, []byte("range_broadcast_address")) {
		t.Fatalf("step 4: no range_broadcast_address in %s", e.scrub(string(b)))
	}

	// 5. B-112: a draft that overlaps a hand edit.
	draftOp := poolOp(pool30, "192.168.30.160", "192.168.30.253")
	if code, _, b := e.call("POST", "/v1/draft/batch", e.etag("step 5"), `{"operations":[`+draftOp+`]}`); code != 200 {
		t.Fatalf("step 5: apply to the draft = %d %s", code, e.scrub(string(b)))
	}
	ch := e.openEvents()
	e.renameOver(bytes.Replace(good, []byte("range 192.168.30.151 192.168.30.253;"), []byte("range 192.168.30.170 192.168.30.253;"), 1))
	e.waitKind(ch, "step 5", "drift")
	_, _, b := e.call("GET", "/v1/drift", "", "")
	var dv struct {
		Current struct {
			DraftOverlap []struct {
				Index  int    `json:"index"`
				Reason string `json:"reason"`
			} `json:"draft_overlap"`
		} `json:"current"`
	}
	if err := json.Unmarshal(b, &dv); err != nil || len(dv.Current.DraftOverlap) == 0 {
		t.Fatalf("step 5: current.draft_overlap is empty: %s", e.scrub(string(b)))
	}
	code, _, b := e.call("POST", "/v1/draft/batch/check", e.etag("step 5"), `{"operations":[`+poolOp(pool40, "192.168.40.151", "192.168.40.252")+`],"step":0}`)
	if code != 409 || !bytes.Contains(b, []byte(`draft[0]`)) || !bytes.Contains(b, []byte("discard the draft or edit dhcpd.conf back")) {
		t.Fatalf("step 5: check on an overlapping draft = %d %s, want 409 at draft[0]", code, e.scrub(string(b)))
	}
	e.renameOver(good)
	// The restore is a change too; wait for the stream to leave drift.
	e.waitNotDrift(ch, "step 5")
	if code, _, b := e.call("DELETE", "/v1/draft", e.etag("step 5"), ""); code/100 != 2 {
		t.Fatalf("step 5: discard = %d %s", code, e.scrub(string(b)))
	}

	// 6. The browser.
	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("npx", args...)
		cmd.Dir = "../../web"
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("npx %v: %v\n%s", args, err, e.scrub(string(out)))
		}
		t.Logf("npx %v:\n%s", args, e.scrub(string(out)))
	}
	run(nil, "playwright", "install", "chromium")
	run([]string{"MOORING_E2E_URL=" + e.base, "MOORING_E2E_TOKEN=" + e.token, "MOORING_E2E_CONFIG_DIR=" + e.configDir, "MOORING_E2E_PROFILE=ns10"}, "playwright", "test", "e2e/ranges.spec.ts")
}

// waitNotDrift waits up to 5 s for a drift event whose kind is not "drift".
func (e *e2eEnv) waitNotDrift(ch <-chan string, step string) {
	e.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s, ok := <-ch:
			if !ok {
				e.t.Fatalf("%s: the event stream closed", step)
			}
			if strings.HasPrefix(s, "drift|") && !strings.Contains(s, `"kind":"drift"`) {
				return
			}
		case <-timeout:
			e.t.Fatalf("%s: no non-drift event within 5 s", step)
		}
	}
}
