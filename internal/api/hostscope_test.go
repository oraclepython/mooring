package api

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/deploy/deploytest"
)

// hostScopeSrc: subnet A holds host c, subnet B holds host b; host a is at global.
const hostScopeSrc = "subnet 192.0.2.0 netmask 255.255.255.0 {\n" +
	"host c { hardware ethernet 02:00:00:00:00:03; fixed-address 192.0.2.7; }\n}\n" +
	"subnet 198.51.100.0 netmask 255.255.255.0 {\n" +
	"host b { hardware ethernet 02:00:00:00:00:02; fixed-address 198.51.100.5; }\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 192.0.2.5; }\n"

// scopeProblem decodes a refusal's findings.
func scopeProblem(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	var p struct{ Findings []map[string]any }
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	return p.Findings
}

func hasScope(fs []map[string]any, id string) bool {
	return slices.ContainsFunc(fs, func(f map[string]any) bool {
		return f["check"] == "S-host-scope" && f["id"] == id && f["severity"] == "error" &&
			strings.Contains(f["message"].(string), "is declared in subnet") &&
			strings.Contains(f["message"].(string), "fixed address")
	})
}

func TestMoveHostIntoForeignSubnet(t *testing.T) {
	f, tag := hostFixture(t, hostScopeSrc)
	f.byID = true
	subs, _ := f.subnetIDs()
	ids := f.hostIDs()
	w := f.do("PATCH", "/v1/reservations/"+ids["a"], f.authHdr(), `{"parent":"`+subs["198.51.100.0_24"]+`"}`, "If-Match", tag)
	if w.Code != 422 || !hasScope(scopeProblem(t, w.Body.Bytes()), ids["a"]) {
		t.Fatalf("move into foreign subnet: %d %s", w.Code, w.Body.String())
	}
	if m := w.Body.String(); !strings.Contains(m, "host a is declared in subnet 198.51.100.0/24 but its fixed address 192.0.2.5 is not in that subnet") {
		t.Errorf("message: %s", m)
	}
	if code, m := f.write(t, "PATCH", "/v1/reservations/"+ids["b"], tag, `{"parent":"global"}`); code != 200 {
		t.Errorf("move to global: %d %v", code, m)
	}
}

func TestCreateHostInForeignSubnet(t *testing.T) {
	f, tag := hostFixture(t, hostScopeSrc)
	f.byID = true
	subs, _ := f.subnetIDs()
	w := f.do("POST", "/v1/reservations", f.authHdr(),
		`{"name":"n","mac":"02:00:00:00:00:09","fixed_addresses":["192.0.2.9"],"parent":"`+subs["198.51.100.0_24"]+`"}`, "If-Match", tag)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "S-host-scope") {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
}

func TestEditFixedAddressOutOfSubnet(t *testing.T) {
	f, tag := hostFixture(t, hostScopeSrc)
	f.byID = true
	id := f.hostIDs()["c"]
	w := f.do("PATCH", "/v1/reservations/"+id, f.authHdr(), `{"fixed_addresses":["198.51.100.9"]}`, "If-Match", tag)
	if w.Code != 422 || !hasScope(scopeProblem(t, w.Body.Bytes()), id) {
		t.Fatalf("edit: %d %s", w.Code, w.Body.String())
	}
}

func TestBatchHostScope(t *testing.T) {
	f, tag := hostFixture(t, hostScopeSrc)
	f.srv.RegisterBatch()
	f.byID = true
	subs, _ := f.subnetIDs()
	id := f.hostIDs()["a"]
	ops := `{"operations":[{"method":"PATCH","path":"/v1/reservations/` + id + `","body":{"parent":"` + subs["198.51.100.0_24"] + `"}}]}`
	for _, path := range []string{"/v1/draft/batch?dry_run=true", "/v1/draft/batch"} {
		w := f.do("POST", path, f.authHdr(), ops, "If-Match", tag)
		if w.Code != 422 || !hasScope(scopeProblem(t, w.Body.Bytes()), id) {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}

func TestValidateFindings(t *testing.T) {
	// a file already holding the mismatch is accepted and reports it
	src := "subnet 198.51.100.0 netmask 255.255.255.0 { }\nsubnet 192.0.2.0 netmask 255.255.255.0 {\n" +
		"host m { hardware ethernet 02:00:00:00:00:07; fixed-address 198.51.100.5; }\n}\n"
	f, path := liveFixture(t, src)
	w := f.do("POST", "/v1/import/live", f.authHdr(), "")
	if w.Code != 201 || !strings.Contains(w.Body.String(), "S-host-scope") {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	f.byID = true
	f.srv.cfg.DataDir = t.TempDir()
	f.srv.RegisterReservations()
	f.srv.RegisterDeployments(&deploytest.Helper{Dir: filepath.Dir(path), Live: "dhcpd.conf"})
	id := f.hostIDs()["m"]
	w = f.do("POST", "/v1/draft/validate", f.authHdr(), "")
	var v struct {
		Ok       bool
		Findings []map[string]any
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
		t.Fatalf("validate: %d %s", w.Code, w.Body.String())
	}
	if !v.Ok || !hasScope(v.Findings, id) {
		t.Errorf("validate findings: %s", w.Body.String())
	}
}
