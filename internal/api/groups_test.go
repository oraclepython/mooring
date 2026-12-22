package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// regionGroupSrc has two anonymous groups with identical bodies, a named group,
// and a shared network.
const regionGroupSrc = "subnet 10.0.0.0 netmask 255.255.255.0 {\n}\n" +
	"shared-network sn {\n\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t}\n}\n" +
	"host h1 {\n\thardware ethernet 00:00:00:00:00:05;\n\tfixed-address 10.0.0.5;\n}\n" +
	"group {\n\tdefault-lease-time 600;\n\thost a {\n\t\thardware ethernet 00:00:00:00:00:06;\n\t\tfixed-address 10.0.0.6;\n\t}\n}\n" +
	"group {\n\tdefault-lease-time 600;\n\thost b {\n\t\thardware ethernet 00:00:00:00:00:07;\n\t\tfixed-address 10.0.0.7;\n\t}\n}\n" +
	"group \"named\" {\n\tmax-lease-time 900;\n\thost c {\n\t\thardware ethernet 00:00:00:00:00:08;\n\t\tfixed-address 10.0.0.8;\n\t}\n}\n"

func groupFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, regionGroupSrc)
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	return f, tag
}

// groupList is the list of GET /v1/groups.
func groupList(t *testing.T, f *fixture) []map[string]any {
	t.Helper()
	w := f.do("GET", "/v1/groups", f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	var out []map[string]any
	for _, g := range decodeObject(t, w)["groups"].([]any) {
		out = append(out, g.(map[string]any))
	}
	return out
}

func listIDs(gs []map[string]any) []string {
	var out []string
	for _, g := range gs {
		out = append(out, g["id"].(string))
	}
	return out
}

func TestGroupListAndGet(t *testing.T) {
	f, _ := groupFixture(t)
	gs := groupList(t, f)
	if len(gs) != 3 || gs[0]["id"] == gs[1]["id"] || gs[2]["name"] != "named" {
		t.Fatalf("list %v", gs)
	}
	for _, g := range gs {
		if !model.ValidGroupID(g["id"].(string)) {
			t.Errorf("id %v", g["id"])
		}
	}
	if hs := gs[0]["hosts"].([]any); len(hs) != 1 || hs[0] != "a" || !hasStatement(gs[0], "default-lease-time 600") {
		t.Errorf("group 0: %v", gs[0])
	}
	id := gs[0]["id"].(string)
	w := f.do("GET", "/v1/groups/"+id, f.authHdr(), "")
	if v := decodeObject(t, w); w.Code != 200 || v["id"] != id || w.Header().Get("ETag") == "" {
		t.Errorf("get by id: %d %s", w.Code, w.Body.String())
	}
	w = f.do("GET", f.at(t, "/v1/groups/{group:named}"), f.authHdr(), "")
	if v := decodeObject(t, w); w.Code != 200 || v["id"] != gs[2]["id"] {
		t.Errorf("get by name: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/groups/group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0000", f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
	// The ID is rendered as the block's marker.
	if out := renderedRaw(t, f); !strings.Contains(out, "# mooring-id: "+id+"\n") {
		t.Errorf("id not rendered as a marker:\n%s", out)
	}
}

func TestGroupPostPatchDelete(t *testing.T) {
	f, tag := groupFixture(t)
	parentID := groupList(t, f)[0]["id"].(string)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"parent":"nowhere"}`, 400},
		{`{"parent":"subnet:10.0.0.0/24"}`, 400},
		{`{"parent":"` + model.NewID(model.KindHost) + `"}`, 400},
		{`{"id":"G-1"}`, 400},
		{`{"id":"` + parentID + `"}`, 409},
		{`{"hosts":[]}`, 400},
		{`{"name":"group=01a24152-7c3e-7a10-9f2b-5d8e1c0a4567"}`, 400},
		{`{"name":"named"}`, 409},
		{`{"parent":"group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0000"}`, 422},
		{`{"parent":"shared-network=01a24152-7c3e-7a10-9f2b-5d8e1c0a0001"}`, 422},
	} {
		if w := f.do("POST", "/v1/groups", f.authHdr(), tc.body, "If-Match", tag); w.Code != tc.want {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
	w := f.do("POST", "/v1/groups", f.authHdr(), `{"statements":[{"text":"default-lease-time 300"}],"parent":"`+parentID+`"}`, "If-Match", tag)
	v := decodeObject(t, w)
	id, _ := v["id"].(string)
	if w.Code != 201 || !model.ValidGroupID(id) || w.Header().Get("Location") != "/v1/groups/"+id || v["parent"] != parentID {
		t.Fatalf("post: %d %s %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	tag = w.Header().Get("ETag")
	if out := rendered(t, f); !strings.Contains(out, "\tgroup\n\t{\n\t\tdefault-lease-time 300;") || !strings.Contains(renderedRaw(t, f), "# mooring-id: "+id+"\n") {
		t.Errorf("rendered:\n%s", out)
	}
	code, m := f.write(t, "PATCH", "/v1/groups/"+id, tag, `{"options":[{"name":"domain-name","op":"option","value":"\"g.example\""}]}`)
	if code != 200 || len(m["options"].([]any)) != 1 || m["id"] != id {
		t.Fatalf("patch: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "PUT", "/v1/groups/"+id+"/options/routers", tag, `{"value":"10.0.0.1"}`)
	if code != 200 {
		t.Fatalf("option put: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "POST", "/v1/groups/"+id+"/statements", tag, `{"statement":"max-lease-time 700"}`)
	if code != 200 || !hasStatement(m, "max-lease-time 700") {
		t.Fatalf("statement post: %d %v", code, m)
	}
	tag = m["etag"].(string)
	// The parent holds the new group: 409, naming it.
	w = f.do("DELETE", "/v1/groups/"+parentID, f.authHdr(), "", "If-Match", tag)
	if w.Code != 409 || !strings.Contains(w.Body.String(), id) || !strings.Contains(w.Body.String(), "host a") {
		t.Errorf("delete non-empty: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	w = f.do("DELETE", "/v1/groups/"+id, f.authHdr(), "", "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/groups/"+id, f.authHdr(), ""); w.Code != 404 {
		t.Errorf("deleted: %d", w.Code)
	}
	// A named group in a shared network.
	code, m = f.write(t, "POST", "/v1/groups", w.Header().Get("ETag"), `{"name":"inner","parent":"`+idOf(t, f, "shared-network:sn")+`","statements":[{"text":"default-lease-time 100"}]}`)
	if code != 201 || m["name"] != "inner" || m["parent"] != idOf(t, f, "shared-network:sn") {
		t.Fatalf("named post: %d %v", code, m)
	}
}

// TestGroupIDsStable is Review Focus 1: a group's ID is unchanged across an
// unrelated edit, a deployment, a reconcile of the unchanged group and a
// re-import of the rendered file; identical anonymous groups differ.
func TestGroupIDsStable(t *testing.T) {
	d := newDepFixture(t)
	d.srv.RegisterGroups()
	code, m := d.write(t, "POST", "/v1/groups", d.tag, `{"statements":[{"text":"default-lease-time 600"}]}`)
	if code != 201 {
		t.Fatalf("post: %d %v", code, m)
	}
	code, m2 := d.write(t, "POST", "/v1/groups", m["etag"].(string), `{"statements":[{"text":"default-lease-time 600"}]}`)
	if code != 201 || m2["id"] == m["id"] {
		t.Fatalf("second: %d %v", code, m2)
	}
	ids := listIDs(groupList(t, d.fixture))
	tag := m2["etag"].(string)
	// An unrelated edit.
	code, m = d.write(t, "PUT", "/v1/global/options/domain-name", tag, `{"value":"\"other.example\""}`)
	if code != 200 || !slices.Equal(listIDs(groupList(t, d.fixture)), ids) {
		t.Fatalf("after edit: %d %v %v", code, m, groupList(t, d.fixture))
	}
	// A deployment.
	tag = m["etag"].(string)
	if dep := body(t, d.deploy(tag), 201); dep["status"] != "applied" {
		t.Fatalf("deploy: %v", dep)
	}
	if got := listIDs(groupList(t, d.fixture)); !slices.Equal(got, ids) {
		t.Fatalf("after deploy: %v, want %v", got, ids)
	}
	// A reconcile of a live file with the unchanged groups and a new one.
	// The new group goes before the existing ones: IDs follow content.
	d.setLive(t, "group {\n\tmax-lease-time 60;\n}\n"+d.liveNow(t))
	w := d.reconcile(d.etagNow(t))
	if w.Code != 201 {
		t.Fatalf("reconcile: %d %s", w.Code, w.Body.String())
	}
	got := listIDs(groupList(t, d.fixture))
	if len(got) != 3 || !slices.Equal(got[1:], ids) || slices.Contains(ids, got[0]) {
		t.Fatalf("after reconcile: %v, want %v and a new one", got, ids)
	}
}

// TestHostMoveIntoGroup is Review Focus 2: moving a host into a group keeps
// its identity, and the effects report the move.
func TestHostMoveIntoGroup(t *testing.T) {
	f, tag := groupFixture(t)
	id := groupList(t, f)[2]["id"].(string)
	code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:h1}"), tag, `{"parent":"`+id+`"}`)
	if code != 200 || m["parent"] != id {
		t.Fatalf("move: %d %v", code, m)
	}
	var moved bool
	for _, e := range m["effects"].([]any) {
		e := e.(map[string]any)
		if e["subject"] == "host h1" && e["kind"] == "moved" && e["key"] == "parent" && e["old"] == "global" && e["new"] == id {
			moved = true
		}
	}
	if !moved {
		t.Errorf("no move effect: %v", m["effects"])
	}
	w := f.do("GET", f.at(t, "/v1/reservations/{host:h1}"), f.authHdr(), "")
	if v := decodeObject(t, w); w.Code != 200 || v["parent"] != id {
		t.Errorf("get after move: %d %s", w.Code, w.Body.String())
	}
	if out := rendered(t, f); !strings.Contains(out, "\thost h1\n") {
		t.Errorf("rendered:\n%s", out)
	}
	tag = m["etag"].(string)
	// Same parent again: no change.
	if code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:h1}"), tag, `{"parent":"`+idOf(t, f, "group:named")+`"}`); code != 200 || m["changed"] != false {
		t.Errorf("same parent: %d %v", code, m)
	}
	// A host is not declared in a shared network through the API.
	if w := f.do("PATCH", f.at(t, "/v1/reservations/{host:h1}"), f.authHdr(), `{"parent":"`+idOf(t, f, "shared-network:sn")+`"}`, "If-Match", tag); w.Code != 422 {
		t.Errorf("host into shared network: %d %s", w.Code, w.Body.String())
	}
	// Back to the top level, and a new host straight into a group.
	code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:h1}"), tag, `{"parent":"global"}`)
	if code != 200 || m["parent"] != "global" {
		t.Fatalf("back: %d %v", code, m)
	}
	code, m = f.write(t, "POST", "/v1/reservations", m["etag"].(string), `{"name":"n1","mac":"00:00:00:00:00:09","fixed_addresses":["10.0.0.9"],"parent":"`+id+`"}`)
	if code != 201 || m["parent"] != id {
		t.Fatalf("post into group: %d %v", code, m)
	}
}

// TestSubnetAndSharedNetMoves: subnets take a shared network or group
// parent; a shared network moves into a group but never into itself.
func TestSubnetAndSharedNetMoves(t *testing.T) {
	f, tag := groupFixture(t)
	id := groupList(t, f)[0]["id"].(string)
	sn := idOf(t, f, "shared-network:sn")
	code, m := f.write(t, "POST", "/v1/subnets", tag, `{"network":"10.2.0.0/24","parent":"`+sn+`"}`)
	if code != 201 || m["parent"] != sn {
		t.Fatalf("subnet post: %d %v", code, m)
	}
	code, m = f.write(t, "PATCH", f.at(t, "/v1/subnets/{subnet:10.0.0.0_24}"), m["etag"].(string), `{"parent":"`+sn+`"}`)
	if code != 200 || m["parent"] != sn {
		t.Fatalf("subnet patch: %d %v", code, m)
	}
	code, m = f.write(t, "PATCH", f.at(t, "/v1/shared-networks/{shared-network:sn}"), m["etag"].(string), `{"parent":"`+id+`"}`)
	if code != 200 || m["parent"] != id {
		t.Fatalf("shared network into group: %d %v", code, m)
	}
	tag = m["etag"].(string)
	// A group inside the shared network cannot become its parent.
	code, m = f.write(t, "POST", "/v1/groups", tag, `{"name":"in-sn","parent":"`+sn+`","statements":[{"text":"default-lease-time 1"}]}`)
	if code != 201 {
		t.Fatalf("group in sn: %d %v", code, m)
	}
	tag = m["etag"].(string)
	inSN := idOf(t, f, "group:in-sn")
	w := f.do("PATCH", f.at(t, "/v1/shared-networks/{shared-network:sn}"), f.authHdr(), `{"parent":"`+inSN+`"}`, "If-Match", tag)
	if w.Code != 422 || problemCode(t, w.Body.String()) != "invalid_parent" {
		t.Errorf("cycle: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("PATCH", f.at(t, "/v1/groups/{group:in-sn}"), f.authHdr(), `{"parent":"`+inSN+`"}`, "If-Match", tag); w.Code != 422 {
		t.Errorf("group into itself: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

// TestNestedNetworkParentRefused: a subnet or shared network whose nearest
// enclosing region past its groups is a subnet or shared network is
// refused (422 invalid_parent), and so is a group holding one moved where
// it would be. dhcpd -t accepts these nestings but treats them specially;
// Mooring keeps networks out of them.
func TestNestedNetworkParentRefused(t *testing.T) {
	f, tag := groupFixture(t)
	f.byID = true
	sub, sn := idOf(t, f, "subnet:10.0.0.0_24"), idOf(t, f, "shared-network:sn")
	const sn2, sub2 = "shared-network=01a24152-7c3e-7a10-9f2b-5d8e1c0a0005", "subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0a0006"
	const inSub, inSN, deep, holder = "group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0001", "group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0002",
		"group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0003", "group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0004"
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/shared-networks","body":{"id":"`+sn2+`","name":"sn2"}},`+
		`{"method":"POST","path":"/v1/subnets","body":{"id":"`+sub2+`","network":"10.2.0.0/24","parent":"`+sn2+`"}},`+
		`{"method":"POST","path":"/v1/groups","body":{"id":"`+inSub+`","parent":"`+sub+`","statements":[{"text":"default-lease-time 1"}]}},`+
		`{"method":"POST","path":"/v1/groups","body":{"id":"`+inSN+`","parent":"`+sn+`","statements":[{"text":"default-lease-time 1"}]}},`+
		`{"method":"POST","path":"/v1/groups","body":{"id":"`+deep+`","parent":"`+inSub+`","statements":[{"text":"default-lease-time 1"}]}},`+
		`{"method":"POST","path":"/v1/groups","body":{"id":"`+holder+`","statements":[{"text":"default-lease-time 1"}]}},`+
		`{"method":"POST","path":"/v1/subnets","body":{"network":"10.4.0.0/24","parent":"`+holder+`"}}]`)
	if code != 200 {
		t.Fatalf("setup: %d %s", code, body)
	}
	tag = f.etagNow(t)
	for _, c := range []struct{ method, path, body string }{
		{"PATCH", "/v1/subnets/" + sub, `{"parent":"` + inSN + `"}`},
		{"PATCH", "/v1/subnets/" + sub2, `{"parent":"` + inSub + `"}`},
		{"PATCH", "/v1/subnets/" + sub2, `{"parent":"` + deep + `"}`},
		{"POST", "/v1/subnets", `{"network":"10.3.0.0/24","parent":"` + inSub + `"}`},
		{"PATCH", "/v1/shared-networks/" + sn2, `{"parent":"` + inSN + `"}`},
		{"PATCH", "/v1/shared-networks/" + sn2, `{"parent":"` + deep + `"}`},
		// A group holding a subnet, moved into a subnet or a group in one.
		{"PATCH", "/v1/groups/" + holder, `{"parent":"` + sub + `"}`},
		{"PATCH", "/v1/groups/" + holder, `{"parent":"` + deep + `"}`},
	} {
		w := f.do(c.method, c.path, f.authHdr(), c.body, "If-Match", tag)
		if w.Code != 422 || problemCode(t, w.Body.String()) != "invalid_parent" || !strings.Contains(w.Body.String(), "enclosed") {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}

// TestBatchSharedNetWithFirstSubnet: a batch creates a shared network and
// moves in its first subnet (L3 runs on the final state only).
func TestBatchSharedNetWithFirstSubnet(t *testing.T) {
	f, tag := groupFixture(t)
	// A lone shared network is refused by L3; with its first subnet,
	// named by the id the batch gave it, it is accepted.
	const fresh = "shared-network=01a24152-7c3e-7a10-9f2b-5d8e1c0a00aa"
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/shared-networks","body":{"id":"`+fresh+`","name":"fresh"}}]`)
	if code != 422 {
		t.Fatalf("lone shared network: %d %s", code, body)
	}
	code, _, body = f.batch(t, tag, `[{"method":"POST","path":"/v1/shared-networks","body":{"id":"`+fresh+`","name":"fresh"}},
		{"method":"POST","path":"/v1/subnets","body":{"network":"10.9.0.0/24","parent":"`+fresh+`"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if out := rendered(t, f); !strings.Contains(out, "shared-network fresh\n{\n\tsubnet 10.9.0.0 netmask 255.255.255.0\n") {
		t.Errorf("rendered:\n%s", out)
	}
	tag = f.etagNow(t)
	// Groups take part in batches too: created with a client id, named
	// by it in the next operation.
	const bg = "group=01a24152-7c3e-7a10-9f2b-5d8e1c0a00bb"
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/groups","body":{"id":"`+bg+`","name":"bg"}},
		{"method":"PATCH","path":"/v1/reservations/{host:h1}","body":{"parent":"`+bg+`"}}]`))
	if code != 200 {
		t.Fatalf("group batch: %d %s", code, body)
	}
}

// TestParentEchoIsNoOp: a GET body's parent, PATCHed back, is 200
// changed:false for each kind; a host moves into a subnet by its id.
func TestParentEchoIsNoOp(t *testing.T) {
	f, tag := groupFixture(t)
	id := groupList(t, f)[1]["id"].(string)
	for _, path := range []string{"/v1/reservations/{host:h1}", "/v1/reservations/{host:a}", "/v1/subnets/{subnet:10.1.0.0_24}", "/v1/shared-networks/{shared-network:sn}", "/v1/groups/" + id} {
		v := decodeObject(t, f.do("GET", f.at(t, path), f.authHdr(), ""))
		p, _ := v["parent"].(string)
		code, m := f.write(t, "PATCH", f.at(t, path), tag, `{"parent":"`+p+`"}`)
		if code != 200 || m["changed"] != false {
			t.Errorf("%s parent %q: %d %v", path, p, code, m)
		}
	}
	sub := idOf(t, f, "subnet:10.0.0.0_24")
	code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:h1}"), tag, `{"parent":"`+sub+`"}`)
	if code != 200 || m["parent"] != sub {
		t.Fatalf("host into subnet: %d %v", code, m)
	}
	if code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:h1}"), m["etag"].(string), `{"parent":"`+sub+`"}`); code != 200 || m["changed"] != false {
		t.Errorf("echo subnet parent: %d %v", code, m)
	}
}

// TestBatchGroupWithClientID: a batch creates a group with a client id and
// moves a host into it by that id.
func TestBatchGroupWithClientID(t *testing.T) {
	f, tag := groupFixture(t)
	const gid = "group=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe"
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/groups","body":{"id":"`+gid+`"}},
		{"method":"PATCH","path":"/v1/reservations/{host:h1}","body":{"parent":"`+gid+`"}}]`))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	w := f.do("GET", f.at(t, "/v1/reservations/{host:h1}"), f.authHdr(), "")
	if v := decodeObject(t, w); v["parent"] != gid {
		t.Errorf("host: %s", w.Body.String())
	}
}

const memberGroupSrc = "group \"outer\" {\n" +
	"\thost h1 {\n\t\thardware ethernet 00:00:00:00:00:05;\n\t\tfixed-address 10.0.0.5;\n\t}\n" +
	"\tsubnet 10.0.0.0 netmask 255.255.255.0 {\n\t}\n" +
	"\tshared-network sn {\n\t\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t\t}\n\t}\n" +
	"\tgroup \"inner\" {\n\t\tdefault-lease-time 600;\n\t}\n}\n" +
	"group \"empty\" {\n}\n"

// TestGroupMembers: members lists the direct members in body order with
// kind, id and name; it is read-only.
func TestGroupMembers(t *testing.T) {
	f, _ := subnetFixture(t, memberGroupSrc)
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	w := f.do("GET", f.at(t, "/v1/groups/{group:outer}"), f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	ms, _ := decodeObject(t, w)["members"].([]any)
	want := []map[string]string{
		{"kind": "host", "id": idOf(t, f, "host:h1"), "name": "h1"},
		{"kind": "subnet", "id": idOf(t, f, "subnet:10.0.0.0_24"), "name": "10.0.0.0_24"},
		{"kind": "shared-network", "id": idOf(t, f, "shared-network:sn"), "name": "sn"},
		{"kind": "group", "id": idOf(t, f, "group:inner"), "name": "inner"},
	}
	if len(ms) != len(want) {
		t.Fatalf("members %v", ms)
	}
	for i, m := range ms {
		g := m.(map[string]any)
		if g["kind"] != want[i]["kind"] || g["id"] != want[i]["id"] || g["name"] != want[i]["name"] || g["id"] == "" {
			t.Errorf("member %d: %v, want %v", i, g, want[i])
		}
	}
	w = f.do("GET", f.at(t, "/v1/groups/{group:empty}"), f.authHdr(), "")
	if e, ok := decodeObject(t, w)["members"].([]any); !ok || len(e) != 0 {
		t.Errorf("empty group members: %s", w.Body.String())
	}
	tag := w.Header().Get("ETag")
	w = f.do("PATCH", f.at(t, "/v1/groups/{group:empty}"), f.authHdr(), `{"members":[]}`, "If-Match", tag)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "read_only") {
		t.Errorf("patch members: %d %s", w.Code, w.Body.String())
	}
}
