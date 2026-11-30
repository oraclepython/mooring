package api

import (
	"net/http"
	"strings"
	"testing"
)

const poolSrc = "failover peer \"fp\" {\nprimary;\naddress 192.0.2.1;\nport 647;\npeer address 192.0.2.2;\npeer port 647;\n" +
	"max-response-delay 60;\nmax-unacked-updates 10;\nmclt 3600;\nsplit 128;\nload balance max seconds 3;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\toption routers 10.0.0.1;\n" +
	"\tpool {\n\t\tfailover peer \"fp\";\n\t\tallow unknown-clients;\n\t\trange 10.0.0.100 10.0.0.150;\n\t\trange dynamic-bootp 10.0.0.160;\n\t\tmax-lease-time 600;\n\t}\n" +
	"\tpool {\n\t\trange 10.0.0.200 10.0.0.210;\n\t}\n}\n" +
	"subnet 10.0.1.0 netmask 255.255.255.0 {\n}\n"

const pool1 = "/v1/subnets/10.0.0.0_24/pools/10.0.0.100-10.0.0.150"

func TestPoolListAndGet(t *testing.T) {
	f, _ := subnetFixture(t, poolSrc)
	w := f.do("GET", "/v1/subnets/10.0.0.0_24/pools", f.authHdr(), "")
	m := decodeObject(t, w)
	if l, _ := m["pools"].([]any); w.Code != 200 || len(l) != 2 {
		t.Fatalf("list: %d %v", w.Code, m)
	}
	w = f.do("GET", pool1, f.authHdr(), "")
	m = decodeObject(t, w)
	rs, _ := m["ranges"].([]any)
	if w.Code != 200 || m["key"] != "10.0.0.100-10.0.0.150" || m["failover_peer"] != "fp" || len(rs) != 2 || w.Header().Get("ETag") == "" {
		t.Fatalf("get: %d %v", w.Code, m)
	}
	if r := rs[1].(map[string]any); r["low"] != "10.0.0.160" || r["high"] != "10.0.0.160" || r["dynamic_bootp"] != true {
		t.Errorf("single range: %v", r)
	}
	if p, _ := m["permits"].([]any); len(p) != 1 || p[0] != "allow unknown-clients" {
		t.Errorf("permits %v", m["permits"])
	}
	if !hasStatement(m, "max-lease-time 600") {
		t.Errorf("statements %v", m["statements"])
	}
	for _, p := range []string{"/v1/subnets/10.0.0.0_24/pools/10.0.0.101-10.0.0.150", "/v1/subnets/10.0.1.0_24/pools/10.0.0.100-10.0.0.150", "/v1/subnets/10.0.9.0_24/pools", "/v1/subnets/10.0.0.0_24/pools/nonsense"} {
		if w := f.do("GET", p, f.authHdr(), ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	// A single-address key finds the pool too.
	f.write(t, "POST", "/v1/subnets/10.0.1.0_24/pools", f.etagNow(t), `{"ranges":[{"low":"10.0.1.5","high":"10.0.1.5"}]}`)
	if w := f.do("GET", "/v1/subnets/10.0.1.0_24/pools/10.0.1.5-10.0.1.5", f.authHdr(), ""); w.Code != 200 {
		t.Errorf("single key: %d", w.Code)
	}
}

func TestPoolPostAndPlacement(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	w := f.do("POST", "/v1/subnets/10.0.0.0_24/pools", f.authHdr(),
		`{"ranges":[{"low":"10.0.0.50","high":"10.0.0.60","dynamic_bootp":true}],"permits":["allow known-clients"],"failover_peer":"fp","options":[{"name":"routers","op":"option","value":"10.0.0.2"}],"statements":[{"text":"default-lease-time 300"}]}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 201 || m["key"] != "10.0.0.50-10.0.0.60" || w.Header().Get("Location") != "/v1/subnets/10.0.0.0_24/pools/10.0.0.50-10.0.0.60" {
		t.Fatalf("post: %d %s", w.Code, w.Body.String())
	}
	out := rendered(t, f)
	if strings.Index(out, "range dynamic-bootp 10.0.0.50 10.0.0.60") < strings.Index(out, "range 10.0.0.200") || strings.Count(out, "\tpool\n") != 3 {
		t.Errorf("not after the last pool:\n%s", out)
	}
	for _, tc := range []struct {
		body  string
		code  int
		check string
	}{
		{`{"ranges":[{"low":"10.0.0.140","high":"10.0.0.170"}]}`, 422, "S-pool-overlap"},
		{`{"ranges":[{"low":"10.0.5.1","high":"10.0.5.9"}]}`, 422, "S-range-outside"},
		{`{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"failover_peer":"nope"}`, 422, "S-ref-peer"},
		{`{}`, 422, "S-pool-no-range"},
		{`{"ranges":[]}`, 422, "S-pool-no-range"},
		{`{"ranges":[{"low":"2001:db8::1","high":"2001:db8::2"}]}`, 400, ""},
		{`{"ranges":[{"low":"nonsense","high":"10.0.0.2"}]}`, 400, ""},
		{`{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"permits":["fixed-address 10.0.0.1"]}`, 422, ""},
		{`{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"statements":[{"text":"failover peer \"fp\""}]}`, 422, ""},
		{`{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"comments":["# c"]}`, 400, ""},
		{`{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"parent":"x"}`, 400, ""},
		{`{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"other":[]}`, 400, ""},
	} {
		tag = f.etagNow(t)
		w := f.do("POST", "/v1/subnets/10.0.0.0_24/pools", f.authHdr(), tc.body, "If-Match", tag)
		_, checks := problemOf(t, w.Body.Bytes())
		if w.Code != tc.code || tc.check != "" && !containsStr(checks, tc.check) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	if w := f.do("POST", "/v1/subnets/10.0.9.0_24/pools", f.authHdr(), `{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}]}`, "If-Match", f.etagNow(t)); w.Code != 404 {
		t.Errorf("unknown subnet: %d", w.Code)
	}
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// TestPoolPatch replaces lists whole, keeps the key when the first range
// stays, and returns the new key with a Location when it changes.
func TestPoolPatch(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	// Dropping fp's only pool reference leaves a peer no pool names.
	w := f.do("PATCH", pool1, f.authHdr(), `{"failover_peer":null}`, "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || len(checks) != 1 || checks[0] != "S-peer-unused" {
		t.Fatalf("last reference: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	code, m := f.write(t, "PATCH", "/v1/subnets/10.0.0.0_24/pools/10.0.0.200-10.0.0.210", tag, `{"failover_peer":"fp"}`)
	if code != 200 || m["failover_peer"] != "fp" {
		t.Fatalf("second reference: %d %v", code, m)
	}
	tag = m["etag"].(string)
	w = f.do("PATCH", pool1, f.authHdr(), `{"permits":["deny unknown-clients"],"failover_peer":null,"statements":[{"text":"default-lease-time 90"}]}`, "If-Match", tag)
	m = decodeObject(t, w)
	if p, _ := m["permits"].([]any); w.Code != 200 || len(p) != 1 || p[0] != "deny unknown-clients" || m["failover_peer"] != "" ||
		hasStatement(m, "max-lease-time 600") || w.Header().Get("Location") != "" {
		t.Fatalf("patch lists: %d %s", w.Code, w.Body.String())
	}
	if out := rendered(t, f); strings.Contains(out, "failover peer \"fp\";\n\t\tdeny") || strings.Contains(out, "max-lease-time 600") {
		t.Errorf("render:\n%s", out)
	}
	// One range change is one change (one summary).
	tag = w.Header().Get("ETag")
	w = f.do("PATCH", pool1, f.authHdr(), `{"ranges":[{"low":"10.0.0.101","high":"10.0.0.150"},{"low":"10.0.0.160","high":"10.0.0.160","dynamic_bootp":true}]}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["key"] != "10.0.0.101-10.0.0.150" || w.Header().Get("Location") != "/v1/subnets/10.0.0.0_24/pools/10.0.0.101-10.0.0.150" {
		t.Fatalf("patch ranges: %d %s", w.Code, w.Body.String())
	}
	if ch, _ := m["changes"].([]any); len(ch) > 1 {
		t.Errorf("changes %v", ch)
	}
	if w := f.do("GET", pool1, f.authHdr(), ""); w.Code != 404 {
		t.Errorf("old key: %d", w.Code)
	}
	tag = f.etagNow(t)
	for _, tc := range []struct{ body, check string }{
		{`{"ranges":[]}`, "S-pool-no-range"},
		{`{"ranges":[{"low":"10.0.0.195","high":"10.0.0.205"}]}`, "S-pool-overlap"},
		{`{"ranges":[{"low":"10.0.7.1","high":"10.0.7.2"}]}`, "S-range-outside"},
		{`{"failover_peer":"nope"}`, "S-ref-peer"},
		{`{"permits":["range 10.0.0.1 10.0.0.2"]}`, ""},
		{`{"comments":[]}`, ""},
		{`{"other":[]}`, ""},
		{`{"parent":"x"}`, ""},
		{`{"key":"x"}`, ""},
	} {
		w := f.do("PATCH", "/v1/subnets/10.0.0.0_24/pools/10.0.0.101-10.0.0.150", f.authHdr(), tc.body, "If-Match", tag)
		_, checks := problemOf(t, w.Body.Bytes())
		if w.Code < 400 || tc.check != "" && (w.Code != 422 || !containsStr(checks, tc.check)) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	// No change: 200, same ETag.
	if code, m := f.write(t, "PATCH", "/v1/subnets/10.0.0.0_24/pools/10.0.0.101-10.0.0.150", tag, `{"failover_peer":null}`); code != 200 || m["changed"] != false {
		t.Errorf("no-op: %d %v", code, m)
	}
}

func TestPoolDeleteAndSubResources(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	p2 := "/v1/subnets/10.0.0.0_24/pools/10.0.0.200-10.0.0.210"
	code, m := f.write(t, "PUT", p2+"/options/routers", tag, `{"value":"10.0.0.9"}`)
	if v, _ := optionValue(m, "routers"); code != 200 || v != "10.0.0.9" {
		t.Fatalf("put option: %d %v", code, m)
	}
	if out := rendered(t, f); strings.Count(out, "routers") != 2 {
		t.Errorf("option not in the pool:\n%s", out)
	}
	code, m = f.write(t, "POST", p2+"/statements", m["etag"].(string), `{"statement":"default-lease-time 77"}`)
	if code != 200 || !hasStatement(m, "default-lease-time 77") {
		t.Fatalf("post statement: %d %v", code, m)
	}
	cur := m["etag"].(string)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", p2 + "/statements", `{"statement":"allow unknown-clients"}`},
		{"POST", p2 + "/statements", `{"statement":"range 10.0.0.5 10.0.0.6"}`},
		{"POST", p2 + "/statements", `{"statement":"failover peer \"fp\""}`},
		{"PUT", p2 + "/options/routers", `{"value":"[REDACTED]"}`},
		{"PUT", "/v1/subnets/10.0.0.0_24/pools/10.9.9.9-10.9.9.10/options/routers", `{"value":"10.0.0.1"}`},
		{"DELETE", p2 + "/options/domain-name", ``},
	} {
		if w := f.do(tc.method, tc.path, f.authHdr(), tc.body, "If-Match", cur); w.Code < 400 {
			t.Errorf("%s %s %s: %d", tc.method, tc.path, tc.body, w.Code)
		}
		f.unchanged(t, cur)
	}
	w := f.do("DELETE", p2+"/statements", f.authHdr(), `{"statement":"default-lease-time 77"}`, "If-Match", cur)
	if w.Code != 200 || strings.Contains(rendered(t, f), "default-lease-time") {
		t.Fatalf("delete statement: %d %s", w.Code, w.Body.String())
	}
	w = f.do("DELETE", p2+"/options/routers", f.authHdr(), "", "If-Match", w.Header().Get("ETag"))
	if w.Code != 200 || strings.Count(rendered(t, f), "routers") != 1 {
		t.Fatalf("delete option: %d %s", w.Code, w.Body.String())
	}
	w = f.do("DELETE", p2, f.authHdr(), "", "If-Match", w.Header().Get("ETag"))
	if w.Code != 200 || strings.Contains(rendered(t, f), "10.0.0.200") {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("DELETE", p2, f.authHdr(), "", "If-Match", w.Header().Get("ETag")); w.Code != http.StatusNotFound {
		t.Errorf("second delete: %d", w.Code)
	}
}

func TestPoolBatch(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/subnets/10.0.1.0_24/pools","body":{"ranges":[{"low":"10.0.1.10","high":"10.0.1.20"}]}},
		{"method":"PUT","path":"/v1/subnets/10.0.0.0_24/pools/10.0.0.200-10.0.0.210/options/routers","body":{"value":"10.0.0.9"}},
		{"method":"PATCH","path":"/v1/subnets/10.0.0.0_24/pools/10.0.0.200-10.0.0.210","body":{"permits":["deny unknown-clients"]}}]`)
	out := rendered(t, f)
	if code != 200 || !strings.Contains(out, "range 10.0.1.10 10.0.1.20") || !strings.Contains(out, "deny unknown-clients") || !strings.Contains(out, "routers 10.0.0.9") {
		t.Fatalf("batch: %d %s\n%s", code, body, out)
	}
	tag = f.etagNow(t)
	code, _, body = f.batch(t, tag, `[{"method":"PATCH","path":"/v1/subnets/10.0.0.0_24/pools/10.0.0.200-10.0.0.210","body":{"permits":[]}},
		{"method":"PATCH","path":"/v1/subnets/10.0.0.0_24/pools/10.0.0.200-10.0.0.210","body":{"permits":["allow unknown-clients"]}}]`)
	if code < 400 || !strings.Contains(string(body), codeBatchTwice) {
		t.Errorf("twice: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestPoolDuplicatePermits refuses an exact repeat in the permits list,
// naming its index, on POST and PATCH; no-range POST gives no Location.
func TestPoolDuplicatePermits(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/v1/subnets/10.0.0.0_24/pools", `{"ranges":[{"low":"10.0.0.70","high":"10.0.0.71"}],"permits":["allow unknown-clients","allow unknown-clients"]}`},
		{"PATCH", pool1, `{"permits":["allow unknown-clients","deny known-clients","allow unknown-clients"]}`},
	} {
		w := f.do(tc.method, tc.path, f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != 422 || !strings.Contains(w.Body.String(), "permits[") || !strings.Contains(w.Body.String(), "duplicate") {
			t.Errorf("%s: %d %s", tc.method, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	w := f.do("POST", "/v1/subnets/10.0.0.0_24/pools", f.authHdr(), `{}`, "If-Match", tag)
	if w.Code != 422 || w.Header().Get("Location") != "" {
		t.Errorf("no range: %d %q", w.Code, w.Header().Get("Location"))
	}
}
