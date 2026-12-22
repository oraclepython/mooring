package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/store"
)

const stageCheckSrc = `option domain-name-servers 192.168.10.6;
subnet 192.168.10.0 netmask 255.255.255.0 { option routers 192.168.10.1; }
subnet 192.168.40.0 netmask 255.255.255.0 { option routers 192.168.40.1; pool { range 192.168.40.151 192.168.40.253; } }
host t1 { hardware ethernet 02:00:00:00:01:01; fixed-address 192.168.40.101; }
`

// stageFx is the ns10 fixture with subnet 192.168.40.0/24's profile ranges set.
func stageFx(t *testing.T) (f *fixture, tag, sub, pool string) {
	t.Helper()
	f, tag = ns10FixtureSrc(t, stageCheckSrc)
	f.byID = true
	subs, pools := f.subnetIDs()
	sub = subs["192.168.40.0_24"]
	pool = pools["192.168.40.0_24/192.168.40.151-192.168.40.253"]
	if sub == "" || pool == "" {
		t.Fatalf("ids: %v %v", subs, pools)
	}
	code, m, body := f.jsonOf(t, "PUT", "/v1/profile/subnets/"+sub, r40, tag)
	if code != 200 {
		t.Fatalf("profile put: %d %s", code, body)
	}
	tag, _ = m["etag"].(string)
	if tag == "" {
		t.Fatal("no etag")
	}
	return f, tag, sub, pool
}

func (f *fixture) stage(tag, ops string, step string) (int, map[string]any, []byte) {
	body := `{"operations":` + ops
	if step != "" {
		body += `,"step":` + step
	}
	body += `}`
	hdr := []string{}
	if tag != "" {
		hdr = []string{"If-Match", tag}
	}
	w := f.do("POST", "/v1/draft/batch/check", f.authHdr(), body, hdr...)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m, w.Body.Bytes()
}

func poolOp(pool, low, high string) string {
	return `{"method":"PATCH","path":"/v1/pools/` + pool + `","body":{"ranges":[{"low":"` + low + `","high":"` + high + `"}]}}`
}

func profOp(sub, st, res string) string {
	return `{"method":"PUT","path":"/v1/profile/subnets/` + sub + `","body":{"static_range":"` + st + `","reservation_range":"` + res + `"}}`
}

func hasPathCode(t *testing.T, body []byte, path, code string) bool {
	t.Helper()
	var p struct{ Errors []struct{ Path, Code string } }
	_ = json.Unmarshal(body, &p)
	for _, e := range p.Errors {
		if e.Path == path && e.Code == code {
			return true
		}
	}
	return false
}

func TestStageDansCase(t *testing.T) {
	f, tag, sub, pool := stageFx(t)
	op1 := poolOp(pool, "192.168.40.112", "192.168.40.253")
	code, m, body := f.stage(tag, `[`+op1+`]`, "0")
	if code != 200 {
		t.Fatalf("stage: %d %s", code, body)
	}
	if w, ok := m["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings %v", m["warnings"])
	}
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":[`+op1+`]}`, "If-Match", tag)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "ns10-C3") {
		t.Fatalf("dry run alone: %d %s", w.Code, w.Body.String())
	}
	op2 := profOp(sub, "192.168.40.2-192.168.40.19", "192.168.40.20-192.168.40.111")
	code, _, body = f.stage(tag, `[`+op1+`,`+op2+`]`, "1")
	if code != 200 {
		t.Fatalf("stage 2: %d %s", code, body)
	}
	w = f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":[`+op1+`,`+op2+`]}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("dry run both: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestStageOwnValuesRefused(t *testing.T) {
	f, tag, sub, pool := stageFx(t)
	code, _, body := f.stage(tag, `[`+poolOp(pool, "192.168.40.151", "192.168.40.255")+`]`, "0")
	if code != 422 || !hasPathCode(t, body, "operations[0].ranges[0]", "range_broadcast_address") {
		t.Fatalf("broadcast: %d %s", code, body)
	}
	ops := `[` + poolOp(pool, "192.168.40.151", "192.168.40.253") + `,` + profOp(sub, "192.168.40.0-192.168.40.19", "192.168.40.20-192.168.40.150") + `]`
	code, _, body = f.stage(tag, ops, "1")
	if code != 422 || !hasPathCode(t, body, "operations[1].static_range", "range_network_address") {
		t.Fatalf("network: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

func TestStageOtherStepRefused(t *testing.T) {
	f, tag, sub, pool := stageFx(t)
	bad := strings.Replace(pool, pool[strings.Index(pool, "=")+1:], "00000000-0000-0000-0000-000000000000", 1)
	ops := `[` + poolOp(bad, "192.168.40.151", "192.168.40.253") + `,` + profOp(sub, "192.168.40.2-192.168.40.19", "192.168.40.20-192.168.40.150") + `]`
	code, _, body := f.stage(tag, ops, "1")
	paths, _ := problemOf(t, body)
	if code != 404 && code != 422 {
		t.Fatalf("status %d %s", code, body)
	}
	if len(paths) == 0 || !strings.HasPrefix(paths[0], "operations[0]") {
		t.Fatalf("paths %v %s", paths, body)
	}
	f.unchanged(t, tag)
}

func TestStageStepValidation(t *testing.T) {
	f, tag, sub, _ := stageFx(t)
	ops := `[` + profOp(sub, "192.168.40.2-192.168.40.19", "192.168.40.20-192.168.40.150") + `]`
	code, _, body := f.stage(tag, ops, "")
	if code != 400 || !hasPathCode(t, body, "step", "required") {
		t.Fatalf("missing: %d %s", code, body)
	}
	for _, s := range []string{"2", "-1"} {
		code, _, body = f.stage(tag, ops, s)
		if code != 400 || !hasPathCode(t, body, "step", "invalid_value") {
			t.Fatalf("step %s: %d %s", s, code, body)
		}
	}
	f.unchanged(t, tag)
}

func TestStageIfMatch(t *testing.T) {
	f, tag, sub, _ := stageFx(t)
	ops := `[` + profOp(sub, "192.168.40.2-192.168.40.19", "192.168.40.20-192.168.40.150") + `]`
	if code, _, body := f.stage("", ops, "0"); code != 428 {
		t.Fatalf("no If-Match: %d %s", code, body)
	}
	if code, _, body := f.stage(`"stale"`, ops, "0"); code != 412 {
		t.Fatalf("stale: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

func TestStageDrift(t *testing.T) {
	stageOp := func(pool string) string {
		return `[` + poolOp(pool, "10.0.0.201", "10.0.0.210") + `]`
	}
	t.Run("elsewhere warns", func(t *testing.T) {
		f, tag, pool, sub := gateFixture(t, editSubnet1)
		recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: sub, Field: "option"}}})
		code, m, body := f.stage(tag, stageOp(pool), "0")
		if code != 200 {
			t.Fatalf("%d %s", code, body)
		}
		ws, _ := m["warnings"].([]any)
		if len(ws) != 1 || ws[0].(map[string]any)["check"] != "drift" {
			t.Fatalf("warnings %v", m["warnings"])
		}
		f.unchanged(t, tag)
	})
	t.Run("overlap", func(t *testing.T) {
		f, tag, pool, _ := gateFixture(t, editPoolRange)
		recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
		code, _, body := f.stage(tag, stageOp(pool), "0")
		if code != 409 || problemCode(t, string(body)) != "drift_overlap" {
			t.Fatalf("%d %s", code, body)
		}
		f.unchanged(t, tag)
	})
	t.Run("unparseable", func(t *testing.T) {
		f, tag, pool, _ := gateFixture(t, editPoolRange)
		recordDrift(t, f, store.DriftEvent{Kind: store.DriftUnparseable, ParseError: "x"})
		code, _, body := f.stage(tag, stageOp(pool), "0")
		if code != 409 || problemCode(t, string(body)) != "live_unparseable" {
			t.Fatalf("%d %s", code, body)
		}
		f.unchanged(t, tag)
	})
}

func TestStageStaleTagFirst(t *testing.T) {
	f, tag, _, _ := stageFx(t)
	refused := `[{"method":"DELETE","path":"/v1/nope"}]`
	if code, _, body := f.stage(`"stale"`, refused, "0"); code != 412 {
		t.Errorf("refused at planning: %d %s", code, body)
	}
	if code, _, body := f.stage(`"stale"`, refused, ""); code != 412 {
		t.Errorf("no step: %d %s", code, body)
	}
	if w := f.do("POST", "/v1/draft/batch/check", f.authHdr(), "not json", "If-Match", `"stale"`); w.Code != 412 {
		t.Errorf("not JSON: %d %s", w.Code, w.Body.String())
	}
	if code, _, body := f.stage(tag, refused, "0"); code != 422 {
		t.Errorf("fresh tag: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestStageBaseIDTaken: Stage refuses what the dry run refuses (R7-c).
func TestStageBaseIDTaken(t *testing.T) {
	f, tag, sub, pool := stageFx(t)
	del := `{"method":"DELETE","path":"/v1/pools/` + pool + `"}`
	add := `{"method":"POST","path":"/v1/pools","body":{"id":"` + pool + `","subnet":"` + sub + `","ranges":[{"low":"192.168.40.151","high":"192.168.40.253"}]}}`
	for _, tc := range []struct{ name, ops, step string }{
		{"base holds the id", `[` + del + `,` + add + `]`, "1"},
		{"in-batch and base refusals", `[` + del + `,` + add + `,` + add + `]`, "2"},
	} {
		code, m, body := f.stage(tag, tc.ops, tc.step)
		w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+tc.ops+`}`, "If-Match", tag)
		var dry map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &dry)
		if code != 409 || !hasPathCode(t, body, "operations[1]", "id_taken") {
			t.Errorf("%s: %d %s", tc.name, code, body)
		}
		if code != w.Code || !reflect.DeepEqual(m["errors"], dry["errors"]) {
			t.Errorf("%s: stage %d %s, dry run %d %s", tc.name, code, body, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}

func TestStageLaterStepRefused(t *testing.T) {
	f, tag, sub, pool := stageFx(t)
	bad := poolOp(strings.Replace(pool, pool[strings.Index(pool, "=")+1:], "00000000-0000-0000-0000-000000000000", 1), "192.168.40.151", "192.168.40.253")
	good := poolOp(pool, "192.168.40.151", "192.168.40.253")

	code, _, body := f.stage(tag, `[`+good+`,`+bad+`]`, "0")
	paths, _ := problemOf(t, body)
	if (code != 404 && code != 422) || len(paths) == 0 || !strings.HasPrefix(paths[0], "operations[1]") {
		t.Errorf("later step: %d %s", code, body)
	}

	code, _, body = f.stage(tag, `[`+poolOp(pool, "192.168.40.151", "192.168.40.255")+`,`+bad+`]`, "0")
	if code != 422 || !hasPathCode(t, body, "operations[0].ranges[0]", "range_broadcast_address") || strings.Contains(string(body), "operations[1]") {
		t.Errorf("own errors first: %d %s", code, body)
	}

	other := profOp(sub, "192.168.40.2-192.168.40.19", "192.168.40.20-192.168.40.150")
	if code, _, body = f.stage(tag, `[`+good+`,`+other+`]`, "0"); code != 200 {
		t.Errorf("both good: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestStageNoBodyAsBatch: an operation without a body is the same to Stage as
// to the batch.
func TestStageNoBodyAsBatch(t *testing.T) {
	f, tag, _, pool := stageFx(t)
	for _, tc := range []struct{ method, path string }{
		{"POST", "/v1/pools"},
		{"PATCH", "/v1/pools/" + pool},
		{"DELETE", "/v1/pools/" + pool},
	} {
		ops := `[{"method":"` + tc.method + `","path":"` + tc.path + `"}]`
		code, m, body := f.stage(tag, ops, "0")
		w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+ops+`}`, "If-Match", tag)
		var dry map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &dry)
		if code != w.Code {
			t.Errorf("%s: stage %d %s, dry run %d %s", tc.method, code, body, w.Code, w.Body.String())
		}
		if code >= 300 && !reflect.DeepEqual(m["errors"], dry["errors"]) {
			t.Errorf("%s: stage errors %s, dry run %s", tc.method, body, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}
