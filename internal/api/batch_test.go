package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// batchSrc is a small configuration with two hosts and a global option.
const batchSrc = "option domain-name \"example.org\";\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 192.0.2.5; }\n" +
	"host b { hardware ethernet 02:00:00:00:00:02; fixed-address 192.0.2.6; }\n"

// batchFixture imports batchSrc with the global, reservation and batch routes.
func batchFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := hostFixture(t, batchSrc)
	f.srv.RegisterBatch()
	return f, tag
}

// batch posts ops (a JSON array) as a batch and decodes the answer.
func (f *fixture) batch(t *testing.T, tag, ops string) (int, map[string]any, []byte) {
	t.Helper()
	w := f.do("POST", "/v1/draft/batch", f.authHdr(), `{"operations":`+ops+`}`, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m, w.Body.Bytes()
}

func TestBatchSwapsFixedAddresses(t *testing.T) {
	f, tag := batchFixture(t)
	if code, _ := f.write(t, "PATCH", "/v1/reservations/a", tag, `{"fixed_addresses":["192.0.2.6"]}`); code != 422 {
		t.Fatalf("single PATCH: %d, want 422 (C4)", code)
	}
	code, m, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/reservations/a","body":{"fixed_addresses":["192.0.2.6"]}},
		{"method":"PATCH","path":"/v1/reservations/b","body":{"fixed_addresses":["192.0.2.5"]}},
		{"method":"PUT","path":"/v1/reservations/a/options/domain-name","body":{"value":"\"a.example\""}},
		{"method":"PUT","path":"/v1/reservations/b/options/domain-name","body":{"value":"\"b.example\""}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if m["etag"] == tag || m["etag"] == nil {
		t.Errorf("etag %v", m["etag"])
	}
	for _, k := range []string{"warnings", "pre_existing"} {
		if _, ok := m[k]; !ok {
			t.Errorf("no %q", k)
		}
	}
	res, _ := m["results"].([]any)
	if len(res) != 4 || res[1].(map[string]any)["index"] != 1.0 || res[1].(map[string]any)["status"] != 200.0 {
		t.Errorf("results %v", m["results"])
	}
	var subjects []string
	for _, e := range m["effects"].([]any) {
		subjects = append(subjects, e.(map[string]any)["subject"].(string))
	}
	if !slices.Contains(subjects, "host a") || !slices.Contains(subjects, "host b") {
		t.Errorf("effects for the whole batch: %v", subjects)
	}
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changes) != 1 || d.Changes[0].Summary != "edit reservation a; edit reservation b; set option domain-name of reservation a; set option domain-name of reservation b" {
		t.Errorf("changes %+v", d.Changes)
	}
}

func TestBatchRenameSwapsNames(t *testing.T) {
	f, tag := batchFixture(t)
	ids := f.hostIDs()
	code, _, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/reservations/`+ids["a"]+`","body":{"name":"t"}},
		{"method":"PATCH","path":"/v1/reservations/`+ids["b"]+`","body":{"name":"a"}},
		{"method":"PATCH","path":"/v1/reservations/`+ids["a"]+`","body":{"name":"b"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	d, _ := f.srv.store.Draft(context.Background())
	if r := d.Changes[0].Renames; len(r) != 2 || r["a"] != "b" || r["b"] != "a" {
		t.Errorf("renames %v", r)
	}
}

func TestBatchRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		code      int
		paths     []string
	}{
		{"last fails", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}},
			{"method":"DELETE","path":"/v1/reservations/host=01a2421f-0000-7000-8000-000000000000"}]`, 404, []string{"operations[1]"}},
		{"deleted", `[{"method":"DELETE","path":"/v1/reservations/a"},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"set twice", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"set twice after rename", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"name":"z","mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"undo", `[{"method":"DELETE","path":"/v1/global/options/domain-name"},
			{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"statement undo", `[{"method":"POST","path":"/v1/global/statements","body":{"statement":"default-lease-time 600"}},
			{"method":"DELETE","path":"/v1/global/statements","body":{"statement":"default-lease-time 600"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"list covers item", `[{"method":"PATCH","path":"/v1/global","body":{"options":[]}},
			{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"path not allowed", `[{"method":"DELETE","path":"/v1/draft"}]`, 422, []string{"operations[0].path"}},
		{"method not allowed", `[{"method":"GET","path":"/v1/global"}]`, 422, []string{"operations[0].method"}},
		{"L1 with index", `[{"method":"PATCH","path":"/v1/global","body":{}},
			{"method":"PATCH","path":"/v1/reservations/b","body":{"mac":"zz"}},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"fixed_addresses":["1.2.3.400"]}}]`, 400, []string{"operations[1].mac", "operations[2].fixed_addresses[0]"}},
		{"empty", `[]`, 400, []string{"operations"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := batchFixture(t)
			code, _, body := f.batch(t, tag, tc.ops)
			paths, _ := problemOf(t, body)
			if code != tc.code || !slices.Equal(paths, tc.paths) {
				t.Errorf("got %d %v, want %d %v: %s", code, paths, tc.code, tc.paths, body)
			}
			f.unchanged(t, tag)
		})
	}
}

func TestBatchPreconditions(t *testing.T) {
	f, _ := batchFixture(t)
	w := f.do("POST", "/v1/draft/batch", f.authHdr(), `{"operations":[{"method":"DELETE","path":"/v1/global/options/domain-name"}]}`)
	if w.Code != http.StatusPreconditionRequired {
		t.Errorf("no If-Match: %d", w.Code)
	}
}

// effectKeys lists a write result's effects as "subject key".
func effectKeys(m map[string]any) []string {
	var out []string
	for _, e := range m["effects"].([]any) {
		e := e.(map[string]any)
		out = append(out, e["subject"].(string)+" "+e["key"].(string))
	}
	return out
}

func TestBatchIdentityEffects(t *testing.T) {
	f, tag := batchFixture(t)
	code, m, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/reservations/a","body":{"fixed_addresses":["192.0.2.6"],"mac":"02:00:00:00:00:02"}},
		{"method":"PATCH","path":"/v1/reservations/b","body":{"fixed_addresses":["192.0.2.5"],"mac":"02:00:00:00:00:01"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	want := []string{"host a fixed-address", "host a hardware", "host b fixed-address", "host b hardware"}
	if got := effectKeys(m); !slices.Equal(got, want) {
		t.Errorf("effects %v, want %v", got, want)
	}
	f, tag = batchFixture(t)
	code, m = f.write(t, "PATCH", "/v1/reservations/a", tag, `{"client_id":"01:aa:bb"}`)
	if got := effectKeys(m); code != 200 || !slices.Equal(got, []string{"host a client-id"}) {
		t.Errorf("client_id PATCH: %d %v", code, got)
	}
}

func TestBatchLimitAndCodes(t *testing.T) {
	f, tag := batchFixture(t)
	op := `{"method":"DELETE","path":"/v1/global/options/domain-name"}`
	code, _, body := f.batch(t, tag, "["+strings.Repeat(op+",", 1000)+op+"]")
	if paths, _ := problemOf(t, body); code != 400 || !slices.Equal(paths, []string{"operations"}) {
		t.Errorf("1001 operations: %d %s", code, body)
	}
	f.unchanged(t, tag)
	_, _, body = f.batch(t, tag, `[{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}},
		{"method":"DELETE","path":"/v1/global/options/domain-name"}]`)
	if !strings.Contains(string(body), `"code":"set_twice"`) {
		t.Errorf("PUT then DELETE: %s", body)
	}
	code, _, body = f.batch(t, tag, `[{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"zz"}},
		{"method":"POST","path":"/v1/global/statements","body":{"statement":"no-such-statement 1"}}]`)
	if code != 422 {
		t.Errorf("L1 and L2 mixed: %d %s", code, body)
	}
}

func TestBatchRenamesDropped(t *testing.T) {
	f, tag := batchFixture(t)
	a, n := f.hostIDs()["a"], model.NewID(model.KindHost)
	code, _, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/reservations/`+a+`","body":{"name":"z"}},
		{"method":"DELETE","path":"/v1/reservations/`+a+`"},
		{"method":"POST","path":"/v1/reservations","body":{"id":"`+n+`","name":"n","mac":"02:00:00:00:00:07"}},
		{"method":"PATCH","path":"/v1/reservations/`+n+`","body":{"name":"m"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	d, _ := f.srv.store.Draft(context.Background())
	if r := d.Changes[0].Renames; len(r) != 0 {
		t.Errorf("renames %v, want none", r)
	}
}

// scopeSrc has a subnet and a host, each with two options and a statement.
const scopeSrc = "subnet 192.0.2.0 netmask 255.255.255.0 {\n\toption domain-name \"a.example\";\n\toption domain-search \"a.example\";\n\tdefault-lease-time 600;\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 192.0.2.5; option domain-name \"a.example\"; option domain-search \"a.example\"; default-lease-time 600; }\n"

// TestBatchDeletedTargetsOnlyAncestors pins D5: "targets deleted" fires only
// when the deleted item is the target or one of its ancestors, not a
// sibling in the same subnet or host.
func TestBatchDeletedTargetsOnlyAncestors(t *testing.T) {
	sn, h := "/v1/subnets/192.0.2.0_24", "/v1/reservations/a"
	for _, tc := range []struct {
		name, ops string
		code      int
		paths     []string
	}{
		{"subnet two option deletes", `[{"method":"DELETE","path":"` + sn + `/options/domain-name"},
			{"method":"DELETE","path":"` + sn + `/options/domain-search"}]`, 200, nil},
		{"subnet option delete then statement delete", `[{"method":"DELETE","path":"` + sn + `/options/domain-name"},
			{"method":"DELETE","path":"` + sn + `/statements","body":{"statement":"default-lease-time 600"}}]`, 200, nil},
		{"subnet option delete then set another", `[{"method":"DELETE","path":"` + sn + `/options/domain-name"},
			{"method":"PUT","path":"` + sn + `/options/domain-search","body":{"value":"\"b.example\""}}]`, 200, nil},
		{"subnet deleted then option", `[{"method":"DELETE","path":"` + sn + `"},
			{"method":"PUT","path":"` + sn + `/options/domain-name","body":{"value":"\"b.example\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"host two option deletes", `[{"method":"DELETE","path":"` + h + `/options/domain-name"},
			{"method":"DELETE","path":"` + h + `/options/domain-search"}]`, 200, nil},
		{"host option delete then statement delete", `[{"method":"DELETE","path":"` + h + `/options/domain-name"},
			{"method":"DELETE","path":"` + h + `/statements","body":{"statement":"default-lease-time 600"}}]`, 200, nil},
		{"host option delete then patch", `[{"method":"DELETE","path":"` + h + `/options/domain-name"},
			{"method":"PATCH","path":"` + h + `","body":{"mac":"02:00:00:00:00:09"}}]`, 200, nil},
		{"host deleted then option", `[{"method":"DELETE","path":"` + h + `"},
			{"method":"PUT","path":"` + h + `/options/domain-name","body":{"value":"\"b.example\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"option deleted then same option", `[{"method":"DELETE","path":"` + h + `/options/domain-name"},
			{"method":"DELETE","path":"` + h + `/options/domain-name"}]`, 422, []string{"operations[1]", "operations[0]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := subnetFixture(t, scopeSrc)
			code, _, body := f.batch(t, tag, tc.ops)
			paths, _ := problemOf(t, body)
			if code != tc.code || !slices.Equal(paths, tc.paths) {
				t.Errorf("got %d %v, want %d %v: %s", code, paths, tc.code, tc.paths, body)
			}
		})
	}
}

func TestBatchCreateThenEditByID(t *testing.T) {
	f, tag := batchFixture(t)
	id := model.NewID(model.KindHost)
	code, _, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/reservations","body":{"id":"`+id+`","name":"n","mac":"02:00:00:00:00:07"}},
		{"method":"PUT","path":"/v1/reservations/`+id+`/options/domain-name","body":{"value":"\"n.example\""}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
}

func TestBatchHostByIDConflicts(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		code      int
		want      string
	}{
		{"set twice", `[{"method":"PATCH","path":"/v1/reservations/%[1]s","body":{"mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/%[1]s","body":{"mac":"02:00:00:00:00:09"}}]`, 422, "set_twice"},
		{"delete then patch", `[{"method":"DELETE","path":"/v1/reservations/%[1]s"},
			{"method":"PATCH","path":"/v1/reservations/%[1]s","body":{"mac":"02:00:00:00:00:09"}}]`, 422, "targets_deleted"},
		{"rename and back", `[{"method":"PATCH","path":"/v1/reservations/%[1]s","body":{"name":"z"}},
			{"method":"PATCH","path":"/v1/reservations/%[1]s","body":{"name":"a"}}]`, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := batchFixture(t)
			code, _, body := f.batch(t, tag, fmt.Sprintf(tc.ops, f.hostIDs()["a"]))
			if code != tc.code || (tc.want != "" && !slices.Contains(problemCodes(t, body), tc.want)) {
				t.Errorf("got %d, want %d %s: %s", code, tc.code, tc.want, body)
			}
		})
	}
}

func TestBatchWrongKindPath(t *testing.T) {
	f, tag := batchFixture(t)
	f.srv.RegisterSubnets()
	sub := firstSubnetID(t, f)
	code, _, body := f.batch(t, tag, `[{"method":"PATCH","path":"/v1/reservations/`+sub+`","body":{"mac":"02:00:00:00:00:09"}}]`)
	paths, _ := problemOf(t, body)
	if code != 400 || !slices.Equal(paths, []string{"operations[0]"}) || !slices.Contains(problemCodes(t, body), "wrong_kind") {
		t.Errorf("got %d %v: %s", code, paths, body)
	}
}

// TestBatchSubnetThenPool creates a subnet and a pool in it with ids, then
// edits both new entities (an option on the pool, a statement on the subnet)
// in the same batch.
func TestBatchSubnetThenPool(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	f.byID = true
	sid, pid := model.NewID(model.KindSubnet), model.NewID(model.KindPool)
	code, m, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/subnets","body":{"id":"`+sid+`","network":"192.168.35.0/24"}},
		{"method":"POST","path":"/v1/pools","body":{"id":"`+pid+`","subnet":"`+sid+`","ranges":[{"low":"192.168.35.10","high":"192.168.35.20"}]}},
		{"method":"PUT","path":"/v1/pools/`+pid+`/options/routers","body":{"value":"192.168.35.1"}},
		{"method":"POST","path":"/v1/subnets/`+sid+`/statements","body":{"statement":"default-lease-time 600"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	res, _ := m["results"].([]any)
	if len(res) != 4 || res[1].(map[string]any)["summary"] != "add pool 192.168.35.10-192.168.35.20 to subnet 192.168.35.0_24" {
		t.Errorf("results %v", m["results"])
	}
	v := decodeObject(t, f.do("GET", "/v1/pools/"+pid, f.authHdr(), ""))
	if v["subnet"] != sid || v["subnet_label"] != "192.168.35.0_24" {
		t.Errorf("pool %v", v)
	}
	if v, ok := optionValue(v, "routers"); !ok || v != "192.168.35.1" {
		t.Errorf("routers %q %v", v, ok)
	}
	if sv := decodeObject(t, f.do("GET", "/v1/subnets/"+sid, f.authHdr(), "")); !hasStatement(sv, "default-lease-time 600") {
		t.Errorf("subnet %v", sv)
	}
}

// TestBatchCreateThenDeleteUndo: deleting what the batch created is an undo.
func TestBatchCreateThenDeleteUndo(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	f.byID = true
	sn := f.subnetIDsOnly()["10.0.1.0_24"]
	pid := model.NewID(model.KindPool)
	code, _, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/pools","body":{"id":"`+pid+`","subnet":"`+sn+`","ranges":[{"low":"10.0.1.10","high":"10.0.1.20"}]}},
		{"method":"DELETE","path":"/v1/pools/`+pid+`"}]`)
	if code != 422 || !strings.Contains(string(body), codeBatchUndo) {
		t.Errorf("create then delete: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestBatchPoolTwice: two PATCHes of one pool's ranges are set_twice, however
// the first range changes.
func TestBatchPoolTwice(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	f.byID = true
	_, pools := f.subnetIDs()
	id := pools["10.0.0.0_24/10.0.0.200-10.0.0.210"]
	code, _, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/pools/`+id+`","body":{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}},
		{"method":"PATCH","path":"/v1/pools/`+id+`","body":{"ranges":[{"low":"10.0.0.202","high":"10.0.0.210"}]}}]`)
	if code != 422 || !strings.Contains(string(body), codeBatchTwice) {
		t.Errorf("twice: %d %s", code, body)
	}
	f.unchanged(t, tag)
}
