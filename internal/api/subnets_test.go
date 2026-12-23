package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// subnetFixture imports src (the ns10 fixture plus inheriting when empty)
// with the read, global, reservation, subnet and batch routes.
func subnetFixture(t *testing.T, src string) (*fixture, string) {
	t.Helper()
	f, tag := hostFixture(t, src)
	f.srv.RegisterSubnets()
	f.srv.RegisterBatch()
	return f, tag
}

// rendered is the draft head rendered.
// rendered is the head render without the mooring-id marker lines.
func rendered(t *testing.T, f *fixture) string {
	t.Helper()
	return string(render.StripMarkers([]byte(renderedRaw(t, f))))
}

// renderedRaw is the head render as the renderer writes it, markers included.
func renderedRaw(t *testing.T, f *fixture) string {
	t.Helper()
	out, err := render.Render(headModel(t, f))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestSubnetListAndGet(t *testing.T) {
	f, _ := subnetFixture(t, "")
	w := f.do("GET", "/v1/subnets", f.authHdr(), "")
	var list struct{ Subnets []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &list); w.Code != 200 || err != nil || len(list.Subnets) != 4 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	w = f.do("GET", f.at(t, "/v1/subnets/{subnet:192.168.30.0_24}"), f.authHdr(), "")
	m := decodeObject(t, w)
	if w.Code != 200 || m["network"] != "192.168.30.0/24" || m["parent"] != "global" || w.Header().Get("ETag") == "" {
		t.Fatalf("get: %d %v", w.Code, m)
	}
	if _, ok := m["netmask"]; ok {
		t.Errorf("netmask shown for a CIDR mask: %v", m)
	}
	if v, ok := optionValue(m, "routers"); !ok || v != "192.168.30.1" {
		t.Errorf("routers %q %v", v, ok)
	}
	pools, _ := m["pools"].([]any)
	if len(pools) != 1 || pools[0].(map[string]any)["key"] != "192.168.30.151-192.168.30.253" || !strings.HasPrefix(pools[0].(map[string]any)["id"].(string), "pool=") {
		t.Errorf("pools %v", m["pools"])
	}
	if p := "/v1/subnets/" + model.NewID(model.KindSubnet); f.do("GET", p, f.authHdr(), "").Code != 404 {
		t.Errorf("%s is not a 404", p)
	}
}

func TestSubnetPostPlacement(t *testing.T) {
	f, tag := subnetFixture(t, "")
	w := f.do("POST", "/v1/subnets", f.authHdr(), `{"network":"192.168.35.0/24","options":[{"name":"routers","op":"option","value":"192.168.35.1"}],"statements":[{"text":"default-lease-time 600"}]}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/subnets/"+m["id"].(string) || !strings.HasPrefix(m["id"].(string), "subnet=") || m["network"] != "192.168.35.0/24" || m["changed"] != true {
		t.Fatalf("post: %d %s %v", w.Code, w.Header().Get("Location"), m)
	}
	if v, _ := optionValue(m, "routers"); v != "192.168.35.1" || !hasStatement(m, "default-lease-time 600") {
		t.Errorf("view: %v", m)
	}
	out := rendered(t, f)
	a, b, c := strings.Index(out, "subnet 192.168.30.0 "), strings.Index(out, "subnet 192.168.35.0 "), strings.Index(out, "subnet 192.168.40.0 ")
	if a < 0 || b < a || c < b {
		t.Errorf("placement %d %d %d", a, b, c)
	}
	code, _ := f.write(t, "POST", "/v1/subnets", w.Header().Get("ETag"), `{"network":"192.168.5.0/24"}`)
	if out := rendered(t, f); code != 201 || strings.Index(out, "subnet 192.168.5.0 ") > strings.Index(out, "subnet 192.168.10.0 ") {
		t.Errorf("lowest subnet: %d, not before 192.168.10.0", code)
	}
}

// TestSubnetKey pins that a subnet answer carries its key, read-only like other.
func TestSubnetKey(t *testing.T) {
	f, tag := subnetFixture(t, "")
	w := f.do("GET", f.at(t, "/v1/subnets/{subnet:192.168.30.0_24}"), f.authHdr(), "")
	if m := decodeObject(t, w); w.Code != 200 || m["key"] != "192.168.30.0_24" {
		t.Fatalf("get: %d %v", w.Code, m["key"])
	}
	w = f.do("GET", "/v1/subnets", f.authHdr(), "")
	var list struct{ Subnets []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Subnets) == 0 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	found := false
	for _, s := range list.Subnets {
		if s["network"] == "192.168.30.0/24" {
			found = s["key"] == "192.168.30.0_24"
		}
	}
	if !found {
		t.Errorf("list has no key 192.168.30.0_24: %s", w.Body.String())
	}
	for _, tc := range []struct{ method, path, body string }{
		{"PATCH", "/v1/subnets/{subnet:192.168.30.0_24}", `{"key":"x"}`},
		{"POST", "/v1/subnets", `{"network":"192.168.60.0/24","key":"x"}`},
	} {
		key := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
		oth := f.do(tc.method, f.at(t, tc.path), f.authHdr(), strings.Replace(tc.body, `"key":"x"`, `"other":[]`, 1), "If-Match", tag)
		if key.Code != oth.Code || key.Code < 400 || !slices.Contains(problemCodes(t, key.Body.Bytes()), "read_only") || !strings.Contains(key.Body.String(), `"key"`) {
			t.Errorf("%s key: %d %s vs other %d", tc.method, key.Code, key.Body.String(), oth.Code)
		}
	}
}

func TestSubnetPostRefusals(t *testing.T) {
	f, tag := subnetFixture(t, "")
	for _, tc := range []struct {
		body  string
		code  int
		check string
	}{
		{`{"network":"192.168.30.128/25"}`, 422, "S-subnet-overlap"},
		{`{"network":"192.168.60.5/24"}`, 422, "S-subnet-mask"},
		{`{"network":"192.168.60.0/33"}`, 400, ""},
		{`{"network":"192.168.60.0"}`, 400, ""},
		{`{"network":"2001:db8::/64"}`, 400, ""},
		{`{"network":"192.168.60.0/24","netmask":"255.0.255.0"}`, 400, ""},
		{`{}`, 400, ""},
		{`{"network":"192.168.30.0/24"}`, 409, ""},
		{`{"network":"192.168.60.0/24","statements":[{"text":"fixed-address 192.168.60.1"}]}`, 422, ""},
		{`{"network":"192.168.60.0/24","comments":["# c"]}`, 400, ""},
	} {
		w := f.do("POST", "/v1/subnets", f.authHdr(), tc.body, "If-Match", tag)
		_, checks := problemOf(t, w.Body.Bytes())
		if w.Code != tc.code || tc.check != "" && !slices.Contains(checks, tc.check) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
}

func TestSubnetDeleteRefusesNonEmpty(t *testing.T) {
	f, tag := subnetFixture(t, "")
	for _, tc := range []struct{ key, want string }{
		{"192.168.30.0_24", "192.168.30.151-192.168.30.253"},
		{"192.168.50.0_24", "inh"},
	} {
		w := f.do("DELETE", f.at(t, "/v1/subnets/{subnet:"+tc.key+"}"), f.authHdr(), "", "If-Match", tag)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", tc.key, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	code, m := f.write(t, "POST", "/v1/subnets", tag, `{"network":"192.168.60.0/24"}`)
	if code != 201 {
		t.Fatal(code, m)
	}
	id, _ := m["id"].(string)
	w := f.do("DELETE", "/v1/subnets/"+id, f.authHdr(), "", "If-Match", m["etag"].(string))
	if w.Code != 200 || strings.Contains(rendered(t, f), "192.168.60.0") {
		t.Errorf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("DELETE", "/v1/subnets/"+id, f.authHdr(), "", "If-Match", w.Header().Get("ETag")); w.Code != 404 {
		t.Errorf("second delete: %d", w.Code)
	}
}

const subnetBatchSrc = "subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool { range 10.0.0.100 10.0.0.200; }\n}\n" +
	"subnet 10.0.1.0 netmask 255.255.255.0 {\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 10.0.1.5; }\n" +
	"shared-network sn {\n\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t\toption routers 10.1.0.1;\n\t}\n}\n"

// TestSubnetBatchDeleteWithHosts deletes a subnet and the host placed in it
// in one batch, which a single delete refuses.
func TestSubnetBatchDeleteWithHosts(t *testing.T) {
	f, tag := subnetFixture(t, subnetBatchSrc)
	if w := f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.0.1.0_24}"), f.authHdr(), "", "If-Match", tag); w.Code != 409 || !strings.Contains(w.Body.String(), `a`) {
		t.Fatalf("single: %d %s", w.Code, w.Body.String())
	}
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/reservations/{host:a}"},{"method":"DELETE","path":"/v1/subnets/{subnet:10.0.1.0_24}"}]`))
	if code != 200 || strings.Contains(rendered(t, f), "10.0.1.0") {
		t.Fatalf("batch: %d %s", code, body)
	}
	tag = f.etagNow(t)
	// A subnet with its pool: refused alone, accepted in one batch.
	if w := f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.0.0.0_24}"), f.authHdr(), "", "If-Match", tag); w.Code != 409 || !strings.Contains(w.Body.String(), "10.0.0.100-10.0.0.200") {
		t.Fatalf("single with pool: %d %s", w.Code, w.Body.String())
	}
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/pools/{pool:10.0.0.0_24/10.0.0.100-10.0.0.200}"},{"method":"DELETE","path":"/v1/subnets/{subnet:10.0.0.0_24}"}]`))
	if code != 200 || strings.Contains(rendered(t, f), "10.0.0.100") || strings.Contains(rendered(t, f), "subnet 10.0.0.0 ") {
		t.Fatalf("pool and subnet batch: %d %s", code, body)
	}
	f, tag = subnetFixture(t, subnetBatchSrc)
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"PUT","path":"/v1/subnets/{subnet:10.0.0.0_24}/options/routers","body":{"value":"10.0.0.1"}},
		{"method":"PUT","path":"/v1/subnets/{subnet:10.0.0.0_24}/options/routers","body":{"value":"10.0.0.2"}}]`))
	if code != 400 && code != 409 && code != 422 || !strings.Contains(string(body), codeBatchTwice) {
		t.Errorf("twice: %d %s", code, body)
	}
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/subnets/{subnet:10.0.1.0_24}"},{"method":"PUT","path":"/v1/subnets/{subnet:10.0.1.0_24}/options/routers","body":{"value":"10.0.1.1"}}]`))
	if code != 422 {
		t.Errorf("after delete: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestSubnetOptionsAndStatements edits a top-level subnet and one inside a
// shared network in place through the scope-generic sub-resources.
func TestSubnetOptionsAndStatements(t *testing.T) {
	f, tag := subnetFixture(t, subnetBatchSrc)
	code, m := f.write(t, "PUT", f.at(t, "/v1/subnets/{subnet:10.1.0.0_24}/options/dhcp.routers"), tag, `{"value":"10.1.0.2"}`)
	if v, _ := optionValue(m, "routers"); code != 200 || v != "10.1.0.2" || m["parent"] != idOf(t, f, "shared-network:sn") {
		t.Fatalf("put nested: %d %v", code, m)
	}
	if out := rendered(t, f); !strings.Contains(out, "shared-network sn") || strings.Count(out, "routers") != 1 ||
		strings.Index(out, "routers 10.1.0.2") < strings.Index(out, "subnet 10.1.0.0") {
		t.Errorf("not in place:\n%s", out)
	}
	code, m = f.write(t, "POST", f.at(t, "/v1/subnets/{subnet:10.0.0.0_24}/statements"), m["etag"].(string), `{"statement":"default-lease-time 600"}`)
	if code != 200 || !hasStatement(m, "default-lease-time 600") {
		t.Fatalf("post statement: %d %v", code, m)
	}
	code, m = f.write(t, "POST", f.at(t, "/v1/subnets/{subnet:10.0.0.0_24}/statements"), m["etag"].(string), `{"statement":"default-lease-time 900","replace":"default-lease-time 600"}`)
	if code != 200 || !hasStatement(m, "default-lease-time 900") {
		t.Fatalf("replace statement: %d %v", code, m)
	}
	cur := m["etag"].(string)
	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string // "" for a problem without errors
	}{
		{"POST", "/v1/subnets/{subnet:10.0.0.0_24}/statements", `{"statement":"default-lease-time 100"}`, 409, "exists"},
		{"POST", "/v1/subnets/{subnet:10.0.0.0_24}/statements", `{"statement":"range 10.0.0.5 10.0.0.6"}`, 422, "wrong_kind"},
		{"PUT", "/v1/subnets/{subnet:10.0.0.0_24}/options/routers", `{"value":"[REDACTED]"}`, 400, "masked_secret"},
		{"PUT", "/v1/subnets/{none:subnet}/options/routers", `{"value":"10.9.0.1"}`, 404, ""},
		{"DELETE", "/v1/subnets/{subnet:10.0.0.0_24}/options/routers", ``, 404, ""},
		{"PATCH", "/v1/subnets/{subnet:10.0.0.0_24}", `{"network":"10.0.2.0/24"}`, 400, "read_only"},
		{"PATCH", "/v1/subnets/{subnet:10.0.0.0_24}", `{"pools":[]}`, 400, "read_only"},
		{"PATCH", "/v1/subnets/{subnet:10.0.0.0_24}", `{"other":[]}`, 400, "read_only"},
		{"PATCH", "/v1/subnets/{subnet:10.0.0.0_24}", `{"comments":[]}`, 400, "read_only"},
	} {
		if w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", cur); w.Code != tc.status || strings.Join(problemCodes(t, w.Body.Bytes()), ",") != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, cur)
	}
	w := f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.0.0.0_24}/statements"), f.authHdr(), `{"statement":"default-lease-time 900"}`, "If-Match", cur)
	if w.Code != 200 || strings.Contains(rendered(t, f), "default-lease-time") {
		t.Fatalf("delete statement: %d %s", w.Code, w.Body.String())
	}
	code, m = f.write(t, "PATCH", f.at(t, "/v1/subnets/{subnet:10.1.0.0_24}"), w.Header().Get("ETag"), `{"options":[{"name":"routers","op":"option","value":"10.1.0.3"},{"name":"domain-name","op":"option","value":"\"x.example\""}]}`)
	if v, _ := optionValue(m, "domain-name"); code != 200 || v != `"x.example"` {
		t.Fatalf("patch: %d %v", code, m)
	}
	w = f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.1.0.0_24}/options/routers"), f.authHdr(), "", "If-Match", m["etag"].(string))
	if w.Code != 200 || strings.Contains(rendered(t, f), "routers") {
		t.Errorf("delete option: %d %s", w.Code, w.Body.String())
	}
}

// TestSubnetNonContiguousMask shows a mask CIDR cannot express as netmask
// and addresses the subnet by it.
func TestSubnetNonContiguousMask(t *testing.T) {
	f, tag := subnetFixture(t, "subnet 10.0.0.0 netmask 255.0.255.0 {\n}\n")
	w := f.do("GET", f.at(t, "/v1/subnets/{subnet:10.0.0.0_255.0.255.0}"), f.authHdr(), "")
	m := decodeObject(t, w)
	if w.Code != 200 || m["network"] != "10.0.0.0" || m["netmask"] != "255.0.255.0" {
		t.Fatalf("get: %d %v", w.Code, m)
	}
	if code, m := f.write(t, "PUT", f.at(t, "/v1/subnets/{subnet:10.0.0.0_255.0.255.0}/options/routers"), tag, `{"value":"10.0.0.1"}`); code != 200 {
		t.Errorf("put: %d %v", code, m)
	}
}

// TestSubnetNs10RoundTrip sends every ns10 subnet's options and statements
// back unchanged: no change, same ETag.
func TestSubnetNs10RoundTrip(t *testing.T) {
	f, tag := subnetFixture(t, readFixture(t))
	w := f.do("GET", "/v1/subnets", f.authHdr(), "")
	var list struct{ Subnets []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Subnets) != 3 {
		t.Fatalf("list: %s", w.Body.String())
	}
	for _, s := range list.Subnets {
		key := strings.Replace(s["network"].(string), "/", "_", 1)
		body, _ := json.Marshal(map[string]any{"options": s["options"], "statements": s["statements"]})
		code, m := f.write(t, "PATCH", f.at(t, "/v1/subnets/{subnet:"+key+"}"), tag, string(body))
		if code != 200 || m["changed"] != false || m["etag"] != tag {
			t.Errorf("%s: %d %v", key, code, m)
		}
	}
}

// TestSubnetDeleteLastOfSharedNetwork: deleting a shared network's only
// subnet would leave a declaration dhcpd refuses; L3 refuses it
// (S-sharednet-empty) and the draft is unchanged.
func TestSubnetDeleteLastOfSharedNetwork(t *testing.T) {
	f, tag := subnetFixture(t, subnetBatchSrc)
	w := f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.1.0.0_24}"), f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-sharednet-empty") {
		t.Errorf("delete: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	w = f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.0.1.0_24}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 409 {
		t.Fatalf("setup: %d", w.Code)
	}
	code, m := f.write(t, "POST", "/v1/subnets", tag, `{"network":"10.0.9.0/24"}`)
	if code != 201 {
		t.Fatal(code, m)
	}
	id, _ := m["id"].(string)
	w = f.do("DELETE", "/v1/subnets/"+id, f.authHdr(), "", "If-Match", m["etag"].(string))
	if got := decodeObject(t, w)["id"]; w.Code != 200 || got != id {
		t.Errorf("delete answer id %v (%d), want %s", got, w.Code, id)
	}
}

// TestSubnetByID pins the id paths: a subnet key (or anything that is not an
// entity id) is a 400 invalid_id, an id of another kind a 400 wrong_kind, an
// unknown subnet id a 404; the same through the nested routes and a batch.
func TestSubnetByID(t *testing.T) {
	f, tag := subnetFixture(t, scopeSrc)
	f.srv.RegisterGroups()
	f.srv.RegisterComments()
	f.srv.RegisterBlocks()
	id := firstSubnetID(t, f)
	if w := f.do("GET", "/v1/subnets/"+id, f.authHdr(), ""); w.Code != 200 || decodeObject(t, w)["id"] != id {
		t.Fatalf("get by id: %d %s", w.Code, w.Body.String())
	}
	hostID := model.NewID(model.KindHost)
	for _, tc := range []struct{ method, path, body, code string }{
		{"GET", "/v1/subnets/192.0.2.0_24", "", "invalid_id"},
		{"GET", "/v1/subnets/nonsense", "", "invalid_id"},
		{"PATCH", "/v1/subnets/192.0.2.0", `{"options":[]}`, "invalid_id"},
		{"DELETE", "/v1/subnets/192.0.2.0_24", "", "invalid_id"},
		{"PUT", "/v1/subnets/192.0.2.0_24/options/routers", `{"value":"10.0.0.1"}`, "invalid_id"},
		{"GET", "/v1/subnets/192.0.2.0_24/blocks", "", "invalid_id"},
		{"GET", "/v1/subnets/" + hostID, "", "wrong_kind"},
		{"PATCH", "/v1/subnets/" + hostID, `{"options":[]}`, "wrong_kind"},
		{"POST", "/v1/subnets/" + hostID + "/statements", `{"statement":"default-lease-time 5"}`, "wrong_kind"},
		{"GET", "/v1/subnets/" + hostID + "/blocks", "", "wrong_kind"},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), tc.code) {
			t.Errorf("%s %s: %d %s, want 400 %s", tc.method, tc.path, w.Code, w.Body.String(), tc.code)
		}
	}
	f.unchanged(t, tag)
	if w := f.do("GET", "/v1/subnets/"+model.NewID(model.KindSubnet), f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown subnet id: %d, want 404", w.Code)
	}
	code, _, body := f.batch(t, tag, `[{"method":"PATCH","path":"/v1/subnets/192.0.2.0_24","body":{"options":[]}}]`)
	if code != 400 || !strings.Contains(string(body), "invalid_id") {
		t.Errorf("batch: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestSubnetCreateWithID pins POST /v1/subnets with an id: 201 and a
// Location by that id; the same id again 409 id_taken; no id gets a new one.
func TestSubnetCreateWithID(t *testing.T) {
	f, tag := subnetFixture(t, "")
	id := model.NewID(model.KindSubnet)
	w := f.do("POST", "/v1/subnets", f.authHdr(), `{"id":"`+id+`","network":"192.168.35.0/24"}`, "If-Match", tag)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/subnets/"+id || decodeObject(t, w)["id"] != id {
		t.Fatalf("create: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	tag = w.Header().Get("ETag")
	for _, tc := range []struct {
		body string
		code int
		prob string
	}{
		{`{"id":"` + id + `","network":"192.168.36.0/24"}`, 409, "id_taken"},
		{`{"id":"host=` + strings.TrimPrefix(id, "subnet=") + `","network":"192.168.36.0/24"}`, 400, "wrong_kind"},
		{`{"id":"x","network":"192.168.36.0/24"}`, 400, "invalid_id"},
	} {
		w := f.do("POST", "/v1/subnets", f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != tc.code || !slices.Contains(problemCodes(t, w.Body.Bytes()), tc.prob) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	w = f.do("POST", "/v1/subnets", f.authHdr(), `{"network":"192.168.36.0/24"}`, "If-Match", tag)
	if got, _ := decodeObject(t, w)["id"].(string); w.Code != 201 || !strings.HasPrefix(got, "subnet=") || got == id {
		t.Errorf("no id: %d %s", w.Code, w.Body.String())
	}
}

// TestSubnetPatchSummary pins that the change list names a subnet by its key.
func TestSubnetPatchSummary(t *testing.T) {
	f, tag := subnetFixture(t, "")
	id := firstSubnetID(t, f)
	if w := f.do("PATCH", "/v1/subnets/"+id, f.authHdr(), `{"statements":[{"text":"default-lease-time 600"}]}`, "If-Match", tag); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	d, err := f.srv.store.Draft(context.Background())
	if err != nil || len(d.Changes) != 1 || !strings.HasPrefix(d.Changes[0].Summary, "edit subnet ") || strings.Contains(d.Changes[0].Summary, "=") {
		t.Errorf("changes %+v, %v", d.Changes, err)
	}
	// The id is the first subnet's: 192.168.10.0_24 or the like, a key.
	if n, _ := model.NameByID(headModel(t, f), id); d.Changes[0].Summary != "edit subnet "+n {
		t.Errorf("summary %q, want edit subnet %s", d.Changes[0].Summary, n)
	}
}
