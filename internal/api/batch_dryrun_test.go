package api

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// sn35 is the id the tests give the subnet 192.168.35.0/24 they create, so
// a pool can be created in it in the same batch.
const sn35 = "subnet=01950000-3500-7000-8000-000000003500"

const dryOps = `{"operations":[
	{"method":"POST","path":"/v1/subnets","body":{"id":"` + sn35 + `","network":"192.168.35.0/24"}},
	{"method":"POST","path":"/v1/pools","body":{"subnet":"` + sn35 + `","ranges":[{"low":"192.168.35.10","high":"192.168.35.20"}]}}]}`

func (d *depFixture) dry(body, tag string) (int, map[string]any, string, string) {
	w := d.do("POST", "/v1/draft/batch?dry_run=true", d.authHdr(), body, "If-Match", tag)
	return w.Code, decodeMaybe(w.Body.Bytes()), w.Body.String(), w.Header().Get("ETag")
}

func TestDryRunEqualsBatch(t *testing.T) {
	d := newDepFixture(t)
	code, m, raw, _ := d.dry(dryOps, d.tag)
	if code != 200 || m["dry_run"] != true || m["changed"] != true {
		t.Fatalf("dry run: %d %s", code, raw)
	}
	w := d.do("POST", "/v1/draft/batch", d.authHdr(), dryOps, "If-Match", d.tag)
	r := body(t, w, 200)
	// An entity the batch creates gets a fresh id on each run: its added
	// effect names it, so compare those effects without the id.
	for _, x := range []map[string]any{m, r} {
		for _, e := range x["effects"].([]any) {
			if e := e.(map[string]any); e["kind"] == "added" {
				delete(e, "id")
			}
		}
	}
	for _, k := range []string{"results", "effects", "warnings", "pre_existing"} {
		if mustJSON(t, m[k]) != mustJSON(t, r[k]) {
			t.Errorf("%s differ: %s vs %s", k, mustJSON(t, m[k]), mustJSON(t, r[k]))
		}
	}
	if _, ok := m["diff"].(map[string]any)["text"]; !ok {
		t.Errorf("no diff text: %s", raw)
	}
}

func TestDryRunStoresNothing(t *testing.T) {
	d := newDepFixture(t)
	before := d.do("GET", "/v1/draft", d.authHdr(), "")
	_, _, raw, tag := d.dry(dryOps, d.tag)
	after := d.do("GET", "/v1/draft", d.authHdr(), "")
	if tag == "" || tag != before.Header().Get("ETag") || tag != after.Header().Get("ETag") || after.Body.String() != before.Body.String() {
		t.Errorf("draft changed or ETag differs: %q %q %q\n%s", tag, before.Header().Get("ETag"), after.Header().Get("ETag"), raw)
	}
}

func TestDryRunRefusalSameAsBatch(t *testing.T) {
	d := newDepFixture(t)
	bad := `{"operations":[
		{"method":"POST","path":"/v1/subnets","body":{"id":"` + sn35 + `","network":"192.168.35.0/24"}},
		{"method":"POST","path":"/v1/reservations","body":{"name":"n1","mac":"zz","fixed_addresses":["192.168.30.32"]}}]}`
	cd, md, _, _ := d.dry(bad, d.tag)
	w := d.do("POST", "/v1/draft/batch", d.authHdr(), bad, "If-Match", d.tag)
	mb := body(t, w, w.Code)
	if cd != w.Code || cd < 400 || mustJSON(t, md["errors"]) != mustJSON(t, mb["errors"]) ||
		!strings.Contains(mustJSON(t, md["errors"]), "operations[1].") {
		t.Errorf("dry %d %v, batch %d %v", cd, md["errors"], w.Code, mb["errors"])
	}
}

func TestDryRunStale(t *testing.T) {
	d := newDepFixture(t)
	if code, _, raw, _ := d.dry(dryOps, `"stale"`); code != 412 {
		t.Errorf("stale: %d %s", code, raw)
	}
}

func TestDryRunTest(t *testing.T) {
	d := newDepFixture(t)
	testOf := func() map[string]any {
		code, m, raw, _ := d.dry(dryOps, d.tag)
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		return m["test"].(map[string]any)
	}
	if tt := testOf(); tt["ran"] != true || tt["ok"] != true {
		t.Errorf("ok: %v", tt)
	}
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad line\n"}
	if tt := testOf(); tt["ran"] != true || tt["ok"] != false || len(tt["problems"].([]any)) != 1 {
		t.Errorf("problem: %v", tt)
	}
	d.h.TestResp = helperproto.Response{}
	d.h.TestErr = errExec
	if tt := testOf(); tt["ran"] != false || tt["reason"] != "helper_failed" {
		t.Errorf("helper failed: %v", tt)
	}
	d.h.TestErr = nil
	if os.Getuid() != 0 {
		// A read-only config folder: the test file cannot be written.
		if err := os.Chmod(d.dir, 0o500); err != nil {
			t.Fatal(err)
		}
		tt := testOf()
		os.Chmod(d.dir, 0o700)
		if tt["ran"] != false || tt["reason"] != "files_failed" {
			t.Errorf("files failed: %v", tt)
		}
	}
	h := d.srv.helper
	d.srv.helper = nil
	if tt := testOf(); tt["ran"] != false || tt["reason"] != "no_helper" {
		t.Errorf("no helper: %v", tt)
	}
	d.srv.helper = h

	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.Started, d.h.Release = started, release
	done := make(chan struct{})
	go func() { d.deploy(d.tag); close(done) }()
	<-started
	if tt := testOf(); tt["ran"] != false || tt["reason"] != "deployment_running" {
		t.Errorf("deploying: %v", tt)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("deployment did not finish")
	}
}

func TestDryRunMasksSecret(t *testing.T) {
	d := newDepFixture(t)
	ops := `{"operations":[{"method":"POST","path":"/v1/keys","body":{"name":"k9","algorithm":"hmac-sha256","secret":"` + fakeSecretA + `"}}]}`
	code, m, raw, _ := d.dry(ops, d.tag)
	if code != 200 || strings.Contains(raw, fakeSecretA) || !strings.Contains(mustJSON(t, m["diff"]), "[REDACTED]") {
		t.Errorf("%d %s", code, raw)
	}
}

func TestDryRunBadParam(t *testing.T) {
	d := newDepFixture(t)
	w := d.do("POST", "/v1/draft/batch?dry_run=yes", d.authHdr(), dryOps, "If-Match", d.tag)
	m := body(t, w, 400)
	e := m["errors"].([]any)[0].(map[string]any)
	if e["path"] != "dry_run" || e["code"] != "invalid_value" {
		t.Errorf("%v", m)
	}
	if code, _, _, _ := d.dry(dryOps, d.tag); code != 200 {
		t.Error("true refused")
	}
	w = d.do("POST", "/v1/draft/batch?dry_run=false", d.authHdr(), dryOps, "If-Match", d.tag)
	if w.Code != 200 || w.Header().Get("ETag") == d.tag {
		t.Errorf("false: %d", w.Code)
	}
}

var errExec = errors.New("exec failed")

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func decodeMaybe(b []byte) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}
