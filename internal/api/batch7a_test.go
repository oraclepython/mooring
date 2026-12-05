package api

import (
	"strings"
	"testing"
)

// nestSrc has a subnet and two top-level hosts, which the batches below
// move into a group inside a new shared network and back out by deletion.
const nestSrc = "subnet 10.0.0.0 netmask 255.255.255.0 {\n}\n" +
	"host h1 { hardware ethernet 02:00:00:00:00:01; fixed-address 10.5.0.5; }\n" +
	"host h2 { hardware ethernet 02:00:00:00:00:02; fixed-address 10.5.0.6; }\n"

// TestBatchNestedRegions (leg 7a close-out): one batch creates a shared
// network with its first subnet (a lone shared network is 422), a group
// with a client-chosen id inside it, moves two hosts into the group, and
// adds a class with two subclasses; a second batch deletes all of it,
// contents before containers (each container delete alone is 409).
func TestBatchNestedRegions(t *testing.T) {
	f, tag := subnetFixture(t, nestSrc)
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	f.srv.RegisterClasses()
	f.byID = true
	before := rendered(t, f)
	const gid = "group=01a24152-7c3e-7a10-9f2b-5d8e1c0ac0ff"
	const nestID, subID = "shared-network=01a24152-7c3e-7a10-9f2b-5d8e1c0ac001", "subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0ac002"
	const classID, sub1, sub2 = "class=01a24152-7c3e-7a10-9f2b-5d8e1c0ac003", "subclass=01a24152-7c3e-7a10-9f2b-5d8e1c0ac004", "subclass=01a24152-7c3e-7a10-9f2b-5d8e1c0ac005"
	h1, h2 := idOf(t, f, "host:h1"), idOf(t, f, "host:h2")
	code, m, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/shared-networks","body":{"id":"`+nestID+`","name":"nest","statements":[{"text":"default-lease-time 600"}]}},
		{"method":"POST","path":"/v1/subnets","body":{"id":"`+subID+`","network":"10.5.0.0/24","parent":"`+nestID+`"}},
		{"method":"POST","path":"/v1/groups","body":{"id":"`+gid+`","parent":"`+nestID+`","statements":[{"text":"max-lease-time 900"}]}},
		{"method":"PATCH","path":"/v1/reservations/`+h1+`","body":{"parent":"`+gid+`"}},
		{"method":"PATCH","path":"/v1/reservations/`+h2+`","body":{"parent":"`+gid+`"}},
		{"method":"POST","path":"/v1/classes","body":{"id":"`+classID+`","name":"nc","statements":[{"text":"match hardware"}]}},
		{"method":"POST","path":"/v1/subclasses","body":{"id":"`+sub1+`","class":"`+classID+`","data":"1:2:3:4:5:6:7"}},
		{"method":"POST","path":"/v1/subclasses","body":{"id":"`+sub2+`","class":"`+classID+`","data":"\"b\"","options":[{"name":"routers","op":"option","value":"10.5.0.1"}]}}]`)
	if code != 200 || len(m["results"].([]any)) != 8 {
		t.Fatalf("create batch: %d %s", code, body)
	}
	tag = m["etag"].(string)
	out := rendered(t, f)
	sn := out[strings.Index(out, "shared-network nest"):]
	for _, want := range []string{"subnet 10.5.0.0", "group", "host h1", "host h2", "max-lease-time 900;"} {
		if !strings.Contains(sn, want) {
			t.Errorf("%q not inside the shared network:\n%s", want, out)
		}
	}
	if raw := renderedRaw(t, f); !strings.Contains(raw, "# mooring-id: "+gid+"\n") {
		t.Errorf("group id not rendered as a marker:\n%s", raw)
	}
	if v := decodeObject(t, f.do("GET", "/v1/reservations/"+h1, f.authHdr(), "")); v["parent"] != gid {
		t.Errorf("h1 parent %v", v["parent"])
	}
	if v := decodeObject(t, f.do("GET", "/v1/groups/"+gid, f.authHdr(), "")); v["parent"] != nestID {
		t.Errorf("group parent %v", v["parent"])
	}
	if v := decodeObject(t, f.do("GET", "/v1/subclasses?class="+classID, f.authHdr(), "")); len(v["subclasses"].([]any)) != 2 {
		t.Errorf("subclasses %v", v)
	}
	for p, want := range map[string]int{"/v1/shared-networks/" + nestID: 409, "/v1/groups/" + gid: 409, "/v1/classes/" + classID: 409,
		"/v1/subnets/" + subID: 409} { // the hosts (10.5.0.x, in the subnet, #25) are placed in it
		if w := f.do("DELETE", p, f.authHdr(), "", "If-Match", tag); w.Code != want {
			t.Errorf("lone DELETE %s: %d %s", p, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	// A batch applies in order: a container deleted before its contents is
	// 409 at that operation, and nothing changes.
	code, _, body = f.batch(t, tag, `[
		{"method":"DELETE","path":"/v1/shared-networks/`+nestID+`"},
		{"method":"DELETE","path":"/v1/groups/`+gid+`"},
		{"method":"DELETE","path":"/v1/subnets/`+subID+`"},
		{"method":"DELETE","path":"/v1/reservations/`+h1+`"},
		{"method":"DELETE","path":"/v1/reservations/`+h2+`"}]`)
	if code != 409 || !strings.Contains(string(body), `"operations[0].subnets"`) {
		t.Errorf("containers first: %d %s", code, body)
	}
	f.unchanged(t, tag)
	code, m, body = f.batch(t, tag, `[
		{"method":"DELETE","path":"/v1/reservations/`+h1+`"},
		{"method":"DELETE","path":"/v1/reservations/`+h2+`"},
		{"method":"DELETE","path":"/v1/groups/`+gid+`"},
		{"method":"DELETE","path":"/v1/subnets/`+subID+`"},
		{"method":"DELETE","path":"/v1/shared-networks/`+nestID+`"},
		{"method":"DELETE","path":"/v1/subclasses/`+sub1+`"},
		{"method":"DELETE","path":"/v1/subclasses/`+sub2+`"},
		{"method":"DELETE","path":"/v1/classes/`+classID+`"}]`)
	if code != 200 || len(m["results"].([]any)) != 8 {
		t.Fatalf("delete batch: %d %s", code, body)
	}
	out = rendered(t, f)
	for _, gone := range []string{"shared-network", "group", "host", "class", "10.5.0.0"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q still rendered:\n%s", gone, out)
		}
	}
	if !strings.Contains(before, "host h1") || !strings.Contains(out, "subnet 10.0.0.0") {
		t.Errorf("base lost:\n%s", out)
	}
}
