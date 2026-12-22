package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const sharedNetSrc = "subnet 10.0.0.0 netmask 255.255.255.0 {\n}\n" +
	"shared-network sn {\n\toption domain-name \"x.example\";\n\tdefault-lease-time 600;\n" +
	"\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t\toption routers 10.1.0.1;\n\t}\n" +
	"\tsubnet 10.2.0.0 netmask 255.255.255.0 {\n\t}\n}\n" +
	"shared-network other {\n\tsubnet 10.3.0.0 netmask 255.255.255.0 {\n\t}\n}\n"

func sharedNetFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, sharedNetSrc)
	f.srv.RegisterSharedNetworks()
	return f, tag
}

func TestSharedNetListAndGet(t *testing.T) {
	f, _ := sharedNetFixture(t)
	w := f.do("GET", "/v1/shared-networks", f.authHdr(), "")
	list, _ := decodeObject(t, w)["shared_networks"].([]any)
	if w.Code != 200 || len(list) != 2 || w.Header().Get("ETag") == "" {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	w = f.do("GET", f.at(t, "/v1/shared-networks/{shared-network:sn}"), f.authHdr(), "")
	v := decodeObject(t, w)
	if w.Code != 200 || v["name"] != "sn" || v["parent"] != "global" || len(v["subnets"].([]any)) != 2 || v["subnets"].([]any)[0] != "10.1.0.0_24" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	opts := v["options"].([]any)
	if len(opts) != 1 || opts[0].(map[string]any)["name"] != "domain-name" || opts[0].(map[string]any)["value"] != `"x.example"` {
		t.Errorf("options %v", opts)
	}
	if !hasStatement(v, "default-lease-time 600") {
		t.Errorf("statements %v", v["statements"])
	}
	w = f.do("GET", f.at(t, "/v1/shared-networks/{shared-network:sn}/subnets"), f.authHdr(), "")
	subs := decodeObject(t, w)["subnets"].([]any)
	if w.Code != 200 || len(subs) != 2 || subs[0].(map[string]any)["network"] != "10.1.0.0/24" {
		t.Errorf("subnets: %d %s", w.Code, w.Body.String())
	}
	// The subnets stay reachable through /v1/subnets.
	if w := f.do("GET", f.at(t, "/v1/subnets/{subnet:10.2.0.0_24}"), f.authHdr(), ""); w.Code != 200 {
		t.Errorf("subnet get: %d", w.Code)
	}
	for _, p := range []string{"/v1/shared-networks/{none:shared-network}", "/v1/shared-networks/{none:shared-network}/subnets"} {
		if w := f.do("GET", f.at(t, p), f.authHdr(), ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestSharedNetPost(t *testing.T) {
	f, tag := sharedNetFixture(t)
	// An empty shared network is refused by L3 on the final state.
	w := f.do("POST", "/v1/shared-networks", f.authHdr(), `{"name":"new"}`, "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-sharednet-empty") {
		t.Errorf("empty: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"name":"SN"}`, 409},
		{`{}`, 400},
		{`{"name":"a\"b"}`, 400},
		{`{"name":"x","subnets":[]}`, 400},
		{`{"name":"x","parent":"global"}`, 400},
		{`{"name":"x","options":[{"name":"routers","op":"option","value":"bad"}]}`, 422},
	} {
		if w := f.do("POST", "/v1/shared-networks", f.authHdr(), tc.body, "If-Match", tag); w.Code != tc.want {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}

// TestSharedNetPlacement: a new shared network follows the last top-level
// shared network, else goes at the end.
func TestSharedNetPlacement(t *testing.T) {
	m := headModel(t, func() *fixture { f, _ := sharedNetFixture(t); return f }())
	edit, _, id, err := sharedNetPost([]byte(`{"name":"new","options":[{"name":"domain-name","op":"option","value":"\"n.example\""}]}`))
	if err != nil || !strings.HasPrefix(id, "shared-network=") {
		t.Fatal(id, err)
	}
	if err := edit(m); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range m.Global.Body {
		switch n := it.(type) {
		case *model.SharedNetwork:
			got = append(got, n.Name)
		case *model.Subnet:
			got = append(got, "subnet")
		}
	}
	if strings.Join(got, ",") != "subnet,sn,other,new" || len(m.Global.Body[len(m.Global.Body)-1].(*model.SharedNetwork).Body) != 1 {
		t.Errorf("order %v", got)
	}
}

func TestSharedNetOptionsAndStatements(t *testing.T) {
	f, tag := sharedNetFixture(t)
	code, m := f.write(t, "PUT", f.at(t, "/v1/shared-networks/{shared-network:sn}/options/routers"), tag, `{"value":"10.1.0.254"}`)
	if code != 200 || m["etag"] == tag {
		t.Fatalf("put: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if !strings.Contains(rendered(t, f), "option routers 10.1.0.254;") {
		t.Errorf("not rendered:\n%s", rendered(t, f))
	}
	if code, m := f.write(t, "PUT", f.at(t, "/v1/shared-networks/{shared-network:sn}/options/routers"), tag, `{"value":"10.1.0.254"}`); code != 200 || m["changed"] != false {
		t.Errorf("no-op: %d %v", code, m["changed"])
	}
	code, m = f.write(t, "POST", f.at(t, "/v1/shared-networks/{shared-network:sn}/statements"), tag, `{"statement":"max-lease-time 7200"}`)
	if code != 200 || !hasStatement(m, "max-lease-time 7200") {
		t.Fatalf("statement: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if code, _ := f.write(t, "POST", f.at(t, "/v1/shared-networks/{shared-network:sn}/statements"), tag, `{"statement":"option routers 1.2.3.4"}`); code != 422 {
		t.Errorf("option as statement: %d", code)
	}
	// dhcpd takes range only in a subnet or pool; a shared network refuses
	// it, by POST, PATCH and batch alike, and nothing changes.
	for _, wr := range []struct{ method, path, body string }{
		{"POST", "/v1/shared-networks/{shared-network:sn}/statements", `{"statement":"range 10.1.0.10 10.1.0.20"}`},
		{"PATCH", "/v1/shared-networks/{shared-network:sn}", `{"statements":[{"text":"range 10.1.0.10 10.1.0.20"}]}`},
		{"POST", "/v1/shared-networks", `{"name":"r","statements":[{"text":"range 10.1.0.10 10.1.0.20"}]}`},
	} {
		if code, m := f.write(t, wr.method, f.at(t, wr.path), tag, wr.body); code != 422 || errCode(m) != "wrong_kind" {
			t.Errorf("range %s %s: %d %v", wr.method, wr.path, code, m)
		}
		f.unchanged(t, tag)
	}
	code, m = f.write(t, "DELETE", f.at(t, "/v1/shared-networks/{shared-network:sn}/statements"), tag, `{"statement":"max-lease-time 7200"}`)
	if code != 200 || hasStatement(m, "max-lease-time 7200") {
		t.Fatalf("delete statement: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "DELETE", f.at(t, "/v1/shared-networks/{shared-network:sn}/options/domain-name"), tag, "")
	if code != 200 || len(m["options"].([]any)) != 1 {
		t.Fatalf("delete option: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "PATCH", f.at(t, "/v1/shared-networks/{shared-network:other}"), tag, `{"options":[{"name":"domain-name","op":"option","value":"\"o.example\""}],"statements":[{"text":"default-lease-time 99"}]}`)
	if code != 200 || len(m["options"].([]any)) != 1 || !hasStatement(m, "default-lease-time 99") {
		t.Fatalf("patch: %d %v", code, m)
	}
	if code, _ := f.write(t, "PATCH", f.at(t, "/v1/shared-networks/{shared-network:other}"), m["etag"].(string), `{"name":"renamed"}`); code != 400 {
		t.Errorf("rename: %d", code)
	}
	if code, _ := f.write(t, "PATCH", f.at(t, "/v1/shared-networks/{none:shared-network}"), m["etag"].(string), `{}`); code != 404 {
		t.Errorf("unknown: %d", code)
	}
}

// TestSharedNetDelete: a shared network with subnets is a 409 naming them;
// removing its last subnet alone stays refused by L3 (S-sharednet-empty);
// the subnets and the shared network deleted in one batch succeed.
func TestSharedNetDelete(t *testing.T) {
	f, tag := sharedNetFixture(t)
	w := f.do("DELETE", f.at(t, "/v1/shared-networks/{shared-network:sn}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "10.1.0.0_24") || !strings.Contains(w.Body.String(), "10.2.0.0_24") {
		t.Fatalf("single: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	// The last subnet alone.
	w = f.do("DELETE", f.at(t, "/v1/subnets/{subnet:10.3.0.0_24}"), f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-sharednet-empty") {
		t.Errorf("last subnet: %d %s", w.Code, w.Body.String())
	}
	// The container first, in a batch: its subnets are still there.
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/shared-networks/{shared-network:other}"},{"method":"DELETE","path":"/v1/subnets/{subnet:10.3.0.0_24}"}]`))
	if code != 409 {
		t.Errorf("container first: %d %s", code, body)
	}
	f.unchanged(t, tag)
	sn := f.at(t, "/v1/shared-networks/{shared-network:sn}")
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/subnets/{subnet:10.3.0.0_24}"},{"method":"DELETE","path":"/v1/shared-networks/{shared-network:other}"},
		{"method":"DELETE","path":"/v1/subnets/{subnet:10.1.0.0_24}"},{"method":"DELETE","path":"/v1/subnets/{subnet:10.2.0.0_24}"},{"method":"DELETE","path":"/v1/shared-networks/{shared-network:sn}"}]`))
	out := rendered(t, f)
	if code != 200 || strings.Contains(out, "shared-network") || strings.Contains(out, "10.1.0.0") || !strings.Contains(out, "10.0.0.0") {
		t.Fatalf("batch: %d %s\n%s", code, body, out)
	}
	tag = f.etagNow(t)
	if w := f.do("DELETE", sn, f.authHdr(), "", "If-Match", tag); w.Code != 404 {
		t.Errorf("second delete: %d", w.Code)
	}
}

// TestSharedNetBatchOptions edits a shared network's options in a batch and
// refuses setting the same option twice.
func TestSharedNetBatchOptions(t *testing.T) {
	f, tag := sharedNetFixture(t)
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"PUT","path":"/v1/shared-networks/{shared-network:sn}/options/domain-name","body":{"value":"\"a.example\""}},
		{"method":"PUT","path":"/v1/shared-networks/{shared-network:other}/options/domain-name","body":{"value":"\"b.example\""}}]`))
	if code != 200 {
		t.Fatalf("two networks: %d %s", code, body)
	}
	tag = f.etagNow(t)
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"PUT","path":"/v1/shared-networks/{shared-network:sn}/options/domain-name","body":{"value":"\"c.example\""}},
		{"method":"PUT","path":"/v1/shared-networks/{shared-network:sn}/options/domain-name","body":{"value":"\"d.example\""}}]`))
	if code != 422 || !strings.Contains(string(body), codeBatchTwice) {
		t.Errorf("twice: %d %s", code, body)
	}
}
