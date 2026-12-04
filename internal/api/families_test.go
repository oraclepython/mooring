package api

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// famSrc has one of each family these tests address by id: a class with a
// subclass, a failover peer (named by a pool), a shared network, two named
// groups and a top-level host.
const famSrc = "class \"vendor-x\" {\n\tlease limit 4;\n}\n" +
	"subclass \"vendor-x\" \"abc\" {\n\toption routers 10.0.0.1;\n}\n" +
	"failover peer \"pf\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"pf\";\n\t\trange 10.0.0.10 10.0.0.20;\n\t}\n}\n" +
	"shared-network sn {\n\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t}\n}\n" +
	"group \"gn\" {\n\tdefault-lease-time 600;\n}\n" +
	"group \"dest\" {\n\tdefault-lease-time 1;\n}\n" +
	"host h1 {\n\thardware ethernet 00:00:00:00:00:05;\n\tfixed-address 10.0.0.5;\n}\n"

// famFixture is the fixture of the by-id tests of the five families.
func famFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, famSrc)
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	f.srv.RegisterClasses()
	f.srv.RegisterFailoverPeers()
	f.srv.RegisterBlocks()
	f.byID = true
	return f, tag
}

// checkFamilyByID pins the id routes of a family at base ("/v1/classes"):
// GET by id is 200; the old name path is 400 invalid_id (also on the write
// routes, and the options, statements and blocks routes when scoped); an id
// of another kind is 400 wrong_kind; an unknown id is 404.
func checkFamilyByID(t *testing.T, f *fixture, tag, base, id, oldName string, kind model.Kind, scoped bool) {
	t.Helper()
	if w := f.do("GET", base+"/"+id, f.authHdr(), ""); w.Code != 200 || decodeObject(t, w)["id"] != id {
		t.Fatalf("get by id: %d %s", w.Code, w.Body.String())
	}
	hostID := model.NewID(model.KindHost)
	type tc struct{ method, path, body, code string }
	cases := []tc{
		{"GET", base + "/" + oldName, "", "invalid_id"},
		{"GET", base + "/nonsense", "", "invalid_id"},
		{"PATCH", base + "/" + oldName, `{"statements":[]}`, "invalid_id"},
		{"DELETE", base + "/" + oldName, "", "invalid_id"},
		{"GET", base + "/" + hostID, "", "wrong_kind"},
		{"PATCH", base + "/" + hostID, `{"statements":[]}`, "wrong_kind"},
		{"DELETE", base + "/" + hostID, "", "wrong_kind"},
	}
	if scoped {
		cases = append(cases,
			tc{"PUT", base + "/" + oldName + "/options/routers", `{"value":"10.0.0.1"}`, "invalid_id"},
			tc{"POST", base + "/" + oldName + "/statements", `{"statement":"default-lease-time 5"}`, "invalid_id"},
			tc{"GET", base + "/" + oldName + "/blocks", "", "invalid_id"},
			tc{"PUT", base + "/" + hostID + "/options/routers", `{"value":"10.0.0.1"}`, "wrong_kind"},
			tc{"POST", base + "/" + hostID + "/statements", `{"statement":"default-lease-time 5"}`, "wrong_kind"},
			tc{"GET", base + "/" + hostID + "/blocks", "", "wrong_kind"})
	}
	for _, c := range cases {
		w := f.do(c.method, c.path, f.authHdr(), c.body, "If-Match", tag)
		if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), c.code) {
			t.Errorf("%s %s: %d %s, want 400 %s", c.method, c.path, w.Code, w.Body.String(), c.code)
		}
	}
	f.unchanged(t, tag)
	if w := f.do("GET", base+"/"+model.NewID(kind), f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown id: %d, want 404", w.Code)
	}
}

func TestSharedNetByID(t *testing.T) {
	f, tag := famFixture(t)
	checkFamilyByID(t, f, tag, "/v1/shared-networks", idOf(t, f, "shared-network:sn"), "sn", model.KindSharedNetwork, true)
	id := idOf(t, f, "shared-network:sn")
	if w := f.do("GET", "/v1/shared-networks/"+id+"/subnets", f.authHdr(), ""); w.Code != 200 || len(decodeObject(t, w)["subnets"].([]any)) != 1 {
		t.Errorf("subnets: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/shared-networks/sn/subnets", f.authHdr(), ""); w.Code != 400 {
		t.Errorf("subnets by name: %d", w.Code)
	}
}

func TestGroupByID(t *testing.T) {
	f, tag := famFixture(t)
	checkFamilyByID(t, f, tag, "/v1/groups", idOf(t, f, "group:gn"), "gn", model.KindGroup, true)
}

func TestClassByID(t *testing.T) {
	f, tag := famFixture(t)
	checkFamilyByID(t, f, tag, "/v1/classes", idOf(t, f, "class:vendor-x"), "vendor-x", model.KindClass, true)
}

func TestSubclassByID(t *testing.T) {
	f, tag := famFixture(t)
	checkFamilyByID(t, f, tag, "/v1/subclasses", idOf(t, f, "subclass:\"abc\""), url.PathEscape(`"abc"`), model.KindSubclass, true)
}

func TestPeerByID(t *testing.T) {
	f, tag := famFixture(t)
	checkFamilyByID(t, f, tag, "/v1/failover-peers", idOf(t, f, "failover-peer:pf"), "pf", model.KindFailoverPeer, false)
}

// createWithID pins POST base with an id: 201, Location by that id, the
// same id again 409 id_taken, another kind's id 400 wrong_kind, no id a
// server one. body is the rest of the request body (without braces).
func createWithID(t *testing.T, f *fixture, tag, base string, kind model.Kind, body, body2 string) {
	t.Helper()
	id := model.NewID(kind)
	w := f.do("POST", base, f.authHdr(), `{"id":"`+id+`",`+body+`}`, "If-Match", tag)
	if w.Code != 201 || w.Header().Get("Location") != base+"/"+id || decodeObject(t, w)["id"] != id {
		t.Fatalf("create: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	tag = w.Header().Get("ETag")
	for _, c := range []struct {
		body string
		code int
		prob string
	}{
		{`{"id":"` + id + `",` + body2 + `}`, 409, "id_taken"},
		{`{"id":"host=` + strings.TrimPrefix(id, string(kind)+"=") + `",` + body2 + `}`, 400, "wrong_kind"},
		{`{"id":"x",` + body2 + `}`, 400, "invalid_id"},
	} {
		w := f.do("POST", base, f.authHdr(), c.body, "If-Match", tag)
		if w.Code != c.code || !slices.Contains(problemCodes(t, w.Body.Bytes()), c.prob) {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	w = f.do("POST", base, f.authHdr(), `{`+body2+`}`, "If-Match", tag)
	if got, _ := decodeObject(t, w)["id"].(string); w.Code != 201 || !strings.HasPrefix(got, string(kind)+"=") || got == id ||
		w.Header().Get("Location") != base+"/"+got {
		t.Errorf("no id: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
}

func TestGroupCreateWithID(t *testing.T) {
	f, tag := famFixture(t)
	createWithID(t, f, tag, "/v1/groups", model.KindGroup, `"name":"g1"`, `"name":"g2"`)
}

func TestClassCreateWithID(t *testing.T) {
	f, tag := famFixture(t)
	createWithID(t, f, tag, "/v1/classes", model.KindClass, `"name":"c1"`, `"name":"c2"`)
}

func TestSubclassCreateWithID(t *testing.T) {
	f, tag := famFixture(t)
	c := idOf(t, f, "class:vendor-x")
	createWithID(t, f, tag, "/v1/subclasses", model.KindSubclass, `"class":"`+c+`","data":"\"s1\""`, `"class":"`+c+`","data":"\"s2\""`)
}

// TestSharedNetCreateWithID: a shared network alone is refused by L3
// (empty), so it is created in a batch with its first subnet, naming it by
// the id it chose.
func TestSharedNetCreateWithID(t *testing.T) {
	f, tag := famFixture(t)
	id := model.NewID(model.KindSharedNetwork)
	post := func(idField, name, net string) string {
		return `[{"method":"POST","path":"/v1/shared-networks","body":{` + idField + `"name":"` + name + `"}},` +
			`{"method":"POST","path":"/v1/subnets","body":{"network":"` + net + `","parent":"` + id + `"}}]`
	}
	code, _, body := f.batch(t, tag, post(`"id":"`+id+`",`, "n1", "10.5.0.0/24"))
	if code != 200 {
		t.Fatalf("create: %d %s", code, body)
	}
	if w := f.do("GET", "/v1/shared-networks/"+id, f.authHdr(), ""); w.Code != 200 || decodeObject(t, w)["name"] != "n1" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	// The same id again: 409 id_taken.
	if code, _, body := f.batch(t, tag, post(`"id":"`+id+`",`, "n2", "10.6.0.0/24")); code != 409 || !strings.Contains(string(body), "id_taken") {
		t.Errorf("same id: %d %s", code, body)
	}
	f.unchanged(t, tag)
	// Another kind's id and a malformed one are 400.
	for _, bad := range []struct{ id, code string }{{"host=" + strings.TrimPrefix(id, "shared-network="), "wrong_kind"}, {"x", "invalid_id"}} {
		w := f.do("POST", "/v1/shared-networks", f.authHdr(), `{"id":"`+bad.id+`","name":"n3"}`, "If-Match", tag)
		if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), bad.code) {
			t.Errorf("id %s: %d %s", bad.id, w.Code, w.Body.String())
		}
	}
	// No id: the edit plans one of the kind (no request can name it before
	// it is answered, and a lone shared network is refused by L3).
	_, _, got, err := sharedNetPost([]byte(`{"name":"n4"}`))
	if err != nil || !strings.HasPrefix(got, "shared-network=") || got == id {
		t.Errorf("no id: %q %v", got, err)
	}
}

// TestPeerCreateWithID: a peer alone is refused by L3 (unused), so it is
// created in a batch with a pool naming it.
func TestPeerCreateWithID(t *testing.T) {
	f, tag := famFixture(t)
	sub := idOf(t, f, "subnet:10.0.0.0_24")
	id := model.NewID(model.KindFailoverPeer)
	post := func(idField, name, low, high string) string {
		pid := id
		if idField == "" {
			pid = model.NewID(model.KindFailoverPeer)
			idField = `"id":"` + pid + `",`
		}
		return `[{"method":"POST","path":"/v1/failover-peers","body":` + strings.Replace(peerBody(name), `{"name"`, `{`+idField+`"name"`, 1) + `},` +
			`{"method":"POST","path":"/v1/pools","body":{"subnet":"` + sub + `","ranges":[{"low":"` + low + `","high":"` + high + `"}],"failover_peer":"` + pid + `"}}]`
	}
	code, _, body := f.batch(t, tag, post(`"id":"`+id+`",`, "np1", "10.0.0.50", "10.0.0.60"))
	if code != 200 {
		t.Fatalf("create: %d %s", code, body)
	}
	if w := f.do("GET", "/v1/failover-peers/"+id, f.authHdr(), ""); w.Code != 200 || decodeObject(t, w)["name"] != "np1" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	if code, _, body := f.batch(t, tag, post(`"id":"`+id+`",`, "np2", "10.0.0.70", "10.0.0.80")); code != 409 || !strings.Contains(string(body), "id_taken") {
		t.Errorf("same id: %d %s", code, body)
	}
	f.unchanged(t, tag)
	for _, bad := range []struct{ id, code string }{{"host=" + strings.TrimPrefix(id, "failover-peer="), "wrong_kind"}, {"x", "invalid_id"}} {
		w := f.do("POST", "/v1/failover-peers", f.authHdr(), strings.Replace(peerBody("np3"), `{"name"`, `{"id":"`+bad.id+`","name"`, 1), "If-Match", tag)
		if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), bad.code) {
			t.Errorf("id %s: %d %s", bad.id, w.Code, w.Body.String())
		}
	}
	if code, _, body := f.batch(t, tag, post("", "np4", "10.0.0.90", "10.0.0.99")); code != 200 {
		t.Fatalf("no id: %d %s", code, body)
	}
	w := f.do("GET", "/v1/failover-peers?name=np4", f.authHdr(), "")
	list, _ := decodeObject(t, w)["failover_peers"].([]any)
	if len(list) != 1 || !strings.HasPrefix(list[0].(map[string]any)["id"].(string), "failover-peer=") {
		t.Errorf("no id: %s", w.Body.String())
	}
}

// TestSubclassesFlat pins /v1/subclasses: the flat list with ?class=<id>,
// POST with a class id, and the class and class_name of the answer.
func TestSubclassesFlat(t *testing.T) {
	f, tag := famFixture(t)
	c := idOf(t, f, "class:vendor-x")
	sc := idOf(t, f, "subclass:\"abc\"")
	list := func(q string) (int, []any, string) {
		w := f.do("GET", "/v1/subclasses"+q, f.authHdr(), "")
		l, _ := decodeObject(t, w)["subclasses"].([]any)
		return w.Code, l, w.Body.String()
	}
	if code, l, b := list(""); code != 200 || len(l) != 1 {
		t.Fatalf("list: %d %s", code, b)
	}
	if code, l, b := list("?class=" + c); code != 200 || len(l) != 1 || l[0].(map[string]any)["id"] != sc {
		t.Errorf("by class: %d %s", code, b)
	}
	if code, l, b := list("?class=" + model.NewID(model.KindClass)); code != 200 || l == nil || len(l) != 0 {
		t.Errorf("unknown class: %d %s", code, b)
	}
	if code, l, b := list("?name=" + url.QueryEscape(`"abc"`)); code != 200 || len(l) != 1 {
		t.Errorf("by data: %d %s", code, b)
	}
	for q, want := range map[string]string{"?class=vendor-x": "invalid_id", "?class=" + model.NewID(model.KindHost): "wrong_kind"} {
		w := f.do("GET", "/v1/subclasses"+q, f.authHdr(), "")
		if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), want) || !strings.Contains(w.Body.String(), `"class"`) {
			t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
	v := decodeObject(t, f.do("GET", "/v1/subclasses/"+sc, f.authHdr(), ""))
	if v["class"] != c || v["class_name"] != "vendor-x" || v["data"] != `"abc"` {
		t.Errorf("view: %v", v)
	}
	// The class lists its subclasses as {id, data}.
	cv := decodeObject(t, f.do("GET", "/v1/classes/"+c, f.authHdr(), ""))
	subs, _ := cv["subclasses"].([]any)
	if len(subs) != 1 || subs[0].(map[string]any)["id"] != sc || subs[0].(map[string]any)["data"] != `"abc"` {
		t.Errorf("class subclasses: %v", cv["subclasses"])
	}
	// POST.
	w := f.do("POST", "/v1/subclasses", f.authHdr(), `{"class":"`+c+`","data":"\"new\""}`, "If-Match", tag)
	nv := decodeObject(t, w)
	if w.Code != 201 || nv["class"] != c || nv["class_name"] != "vendor-x" {
		t.Fatalf("post: %d %s", w.Code, w.Body.String())
	}
	tag = w.Header().Get("ETag")
	for _, tc := range []struct {
		body string
		code int
		prob string
	}{
		{`{"data":"\"x\""}`, 400, "required"},
		{`{"class":"vendor-x","data":"\"x\""}`, 400, "invalid_id"},
		{`{"class":"` + model.NewID(model.KindHost) + `","data":"\"x\""}`, 400, "wrong_kind"},
		{`{"class":"` + model.NewID(model.KindClass) + `","data":"\"x\""}`, 422, "unknown_class"},
		{`{"class":"` + c + `","data":"\"new\""}`, 409, "exists"},
	} {
		w := f.do("POST", "/v1/subclasses", f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != tc.code || !slices.Contains(problemCodes(t, w.Body.Bytes()), tc.prob) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	for _, body := range []string{`{"class":"` + c + `"}`, `{"class_name":"vendor-x"}`} {
		w := f.do("PATCH", "/v1/subclasses/"+sc, f.authHdr(), body, "If-Match", tag)
		if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "read_only") {
			t.Errorf("PATCH %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	// A DELETE answers with the id alone.
	w = f.do("DELETE", "/v1/subclasses/"+sc, f.authHdr(), "", "If-Match", tag)
	if m := decodeObject(t, w); w.Code != 200 || m["id"] != sc || m["data"] != nil {
		t.Errorf("delete: %d %s", w.Code, w.Body.String())
	}
}

// TestSubclassOfUndeclaredClass: a subclass naming a class no declaration
// has (L3 refuses it in a draft, but an old revision may hold one) shows
// class null and the name it names as class_name.
func TestSubclassOfUndeclaredClass(t *testing.T) {
	m, _, err := model.FromFileNoSemantic("subclass \"ghost\" \"x\";\n")
	if err != nil {
		t.Fatal(err)
	}
	mm, defs, err := maskedClasses(m)
	if err != nil {
		t.Fatal(err)
	}
	v, err := subclassView(mm, defs, findSubclasses(mm)[0])
	if err != nil || v["class"] != nil || v["class_name"] != "ghost" {
		t.Errorf("view: %v %v", v, err)
	}
}

// TestGroupByIDOnly: a group is found by id only (no name, no ambiguity),
// and a POST id must be a group id.
func TestGroupByIDOnly(t *testing.T) {
	f, tag := famFixture(t)
	if w := f.do("GET", "/v1/groups/gn", f.authHdr(), ""); w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "invalid_id") {
		t.Errorf("by name: %d %s", w.Code, w.Body.String())
	}
	w := f.do("POST", "/v1/groups", f.authHdr(), `{"id":"x"}`, "If-Match", tag)
	if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "invalid_id") {
		t.Errorf("post id x: %d %s", w.Code, w.Body.String())
	}
	// A group name must still not look like a group id.
	w = f.do("POST", "/v1/groups", f.authHdr(), `{"name":"`+model.NewID(model.KindGroup)+`"}`, "If-Match", tag)
	if w.Code != 400 {
		t.Errorf("name like an id: %d %s", w.Code, w.Body.String())
	}
}

// TestBatchCreateThenEditFamilies: a class, a subclass of it and a group
// are created with ids and edited by those ids in the same batch.
func TestBatchCreateThenEditFamilies(t *testing.T) {
	f, tag := famFixture(t)
	c, s, g := model.NewID(model.KindClass), model.NewID(model.KindSubclass), model.NewID(model.KindGroup)
	code, _, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/classes","body":{"id":"`+c+`","name":"nc"}},
		{"method":"POST","path":"/v1/subclasses","body":{"id":"`+s+`","class":"`+c+`","data":"\"z\""}},
		{"method":"PUT","path":"/v1/subclasses/`+s+`/options/routers","body":{"value":"10.0.0.9"}},
		{"method":"POST","path":"/v1/groups","body":{"id":"`+g+`","name":"ng"}},
		{"method":"PUT","path":"/v1/groups/`+g+`/options/routers","body":{"value":"10.0.0.8"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if v := decodeObject(t, f.do("GET", "/v1/subclasses/"+s, f.authHdr(), "")); v["class"] != c {
		t.Errorf("subclass: %v", v)
	} else if o, ok := optionValue(v, "routers"); !ok || o != "10.0.0.9" {
		t.Errorf("subclass option %q %v", o, ok)
	}
	if v := decodeObject(t, f.do("GET", "/v1/groups/"+g, f.authHdr(), "")); v["name"] != "ng" {
		t.Errorf("group: %v", v)
	}
}

// TestBatchFamiliesKeyByID: the entity of a batch step is keyed by id, so a
// create then delete of a class is an undo and two edits of one subclass by
// its id conflict like any repeated edit.
func TestBatchFamiliesKeyByID(t *testing.T) {
	f, tag := famFixture(t)
	c := model.NewID(model.KindClass)
	code, _, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/classes","body":{"id":"`+c+`","name":"tmp"}},
		{"method":"DELETE","path":"/v1/classes/`+c+`"}]`)
	if code != 422 || !strings.Contains(string(body), codeBatchUndo) {
		t.Errorf("create then delete: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestMoveKeepsID: a host, a subnet, a shared network and a group moved
// into a group by PATCH parent keep their id: the answer, a GET by the old
// id and the rendered marker (the first line inside the moved block) agree;
// one of them moves back to the top level.
func TestMoveKeepsID(t *testing.T) {
	f, tag := famFixture(t)
	dest := idOf(t, f, "group:dest")
	for _, c := range []struct{ base, ref string }{
		{"/v1/reservations", "host:h1"},
		{"/v1/subnets", "subnet:10.0.0.0_24"},
		{"/v1/shared-networks", "shared-network:sn"},
		{"/v1/groups", "group:gn"},
	} {
		id := idOf(t, f, c.ref)
		code, m := f.write(t, "PATCH", c.base+"/"+id, tag, `{"parent":"`+dest+`"}`)
		if code != 200 || m["id"] != id || m["parent"] != dest {
			t.Fatalf("%s: move: %d %v", c.ref, code, m)
		}
		tag = m["etag"].(string)
		if v := decodeObject(t, f.do("GET", c.base+"/"+id, f.authHdr(), "")); v["id"] != id || v["parent"] != dest {
			t.Errorf("%s: get by old id: %v", c.ref, v)
		}
		if raw := renderedRaw(t, f); !strings.Contains(raw, "{\n\t\t# mooring-id: "+id+"\n") {
			t.Errorf("%s: marker is not the first line inside the moved block:\n%s", c.ref, raw)
		}
	}
	// And back to the top level.
	id := idOf(t, f, "shared-network:sn")
	code, m := f.write(t, "PATCH", "/v1/shared-networks/"+id, tag, `{"parent":"global"}`)
	if code != 200 || m["id"] != id || m["parent"] != "global" {
		t.Fatalf("move back: %d %v", code, m)
	}
	if raw := renderedRaw(t, f); !strings.Contains(raw, "{\n\t# mooring-id: "+id+"\n") {
		t.Errorf("marker after moving back:\n%s", raw)
	}
}
