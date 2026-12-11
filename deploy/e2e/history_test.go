package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// TestHistoryEndToEnd walks leg 15c on the e2e stack: deployments record the
// change history, GET /v1/history finds a renamed and re-addressed host and a
// deleted one, and POST /v1/history/{id}/restore puts the deleted host back
// into the draft. It never touches ns10.
func TestHistoryEndToEnd(t *testing.T) {
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2")

	// 1. Import, add two hosts, deploy.
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("step 1: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	const ipA, ipB = "192.168.30.211", "192.168.30.212"
	add := func(name, mac, ip string) string {
		body := fmt.Sprintf(`{"name":%q,"mac":%q,"fixed_addresses":[%q]}`, name, mac, ip)
		code, _, b := e.call("POST", "/v1/reservations", e.etag("step 1"), body)
		var r struct {
			ID string `json:"id"`
		}
		if code != 201 || json.Unmarshal(b, &r) != nil || r.ID == "" {
			t.Fatalf("step 1: add %s = %d %s", name, code, e.scrub(string(b)))
		}
		return r.ID
	}
	id1 := add("hist01", "02:00:00:00:e2:11", ipA)
	id2 := add("hist02", "02:00:00:00:e2:12", "192.168.30.213")
	e.deploy("step 1", "/v1/deployments")

	// 2. Rename and re-address hist01, delete hist02, deploy.
	patch := fmt.Sprintf(`{"name":"hist01b","fixed_addresses":[%q]}`, ipB)
	if code, _, b := e.call("PATCH", "/v1/reservations/"+id1, e.etag("step 2"), patch); code != 200 {
		t.Fatalf("step 2: PATCH = %d %s", code, e.scrub(string(b)))
	}
	if code, _, b := e.call("DELETE", "/v1/reservations/"+id2, e.etag("step 2"), ""); code != 200 && code != 204 {
		t.Fatalf("step 2: DELETE = %d %s", code, e.scrub(string(b)))
	}
	e.deploy("step 2", "/v1/deployments")

	// 3. The history.
	type entry struct {
		ID      string   `json:"id"`
		Entity  string   `json:"entity"`
		Action  string   `json:"action"`
		Name    string   `json:"name"`
		IPs     []string `json:"ips"`
		Changes []struct {
			Before string `json:"before"`
			After  string `json:"after"`
		} `json:"changes"`
	}
	list := func(q string) []entry {
		code, _, b := e.call("GET", "/v1/history?q="+q, "", "")
		var p struct {
			Items []entry `json:"items"`
		}
		if code != 200 || json.Unmarshal(b, &p) != nil {
			t.Fatalf("step 3: GET /v1/history?q=%s = %d %s", q, code, e.scrub(string(b)))
		}
		return p.Items
	}
	found := false
	for _, it := range list("hist01") {
		if it.Action != "changed" || it.Entity != id1 {
			continue
		}
		if len(it.IPs) != 1 || it.IPs[0] != ipB {
			t.Errorf("step 3: changed entry ips = %v, want [%s]", it.IPs, ipB)
		}
		for _, c := range it.Changes {
			if strings.Contains(c.Before, ipA) && strings.Contains(c.After, ipB) {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("step 3: no changed entry for %s with a change from %s to %s", id1, ipA, ipB)
	}
	delID := ""
	for _, it := range list("hist02") {
		if it.Action == "deleted" {
			delID = it.ID
		}
	}
	if delID == "" {
		t.Fatal("step 3: no deleted entry for hist02")
	}

	// 4. Restore the deleted host as a draft change.
	code, _, b := e.call("POST", "/v1/history/"+delID+"/restore", e.etag("step 4"), "")
	if code != 201 {
		t.Fatalf("step 4: restore = %d %s", code, e.scrub(string(b)))
	}
	if code, _, b := e.call("GET", "/v1/draft/diff", "", ""); code != 200 || !strings.Contains(string(b), "hist02") {
		t.Errorf("step 4: draft diff = %d, want it to mention hist02: %s", code, e.scrub(string(b)))
	}
}
