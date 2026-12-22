package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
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
	if code, _ := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:a}"), tag, `{"fixed_addresses":["192.0.2.6"]}`); code != 422 {
		t.Fatalf("single PATCH: %d, want 422 (C4)", code)
	}
	code, m, body := f.batch(t, tag, f.at(t, `[
		{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"fixed_addresses":["192.0.2.6"]}},
		{"method":"PATCH","path":"/v1/reservations/{host:b}","body":{"fixed_addresses":["192.0.2.5"]}},
		{"method":"PUT","path":"/v1/reservations/{host:a}/options/domain-name","body":{"value":"\"a.example\""}},
		{"method":"PUT","path":"/v1/reservations/{host:b}/options/domain-name","body":{"value":"\"b.example\""}}]`))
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
		{"last fails", `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"mac":"02:00:00:00:00:09"}},
			{"method":"DELETE","path":"/v1/reservations/host=01a2421f-0000-7000-8000-000000000000"}]`, 404, []string{"operations[1]"}},
		{"deleted", `[{"method":"DELETE","path":"/v1/reservations/{host:a}"},
			{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"set twice", `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"set twice after rename", `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"name":"z","mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"undo", `[{"method":"DELETE","path":"/v1/global/options/domain-name"},
			{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"statement undo", `[{"method":"POST","path":"/v1/global/statements","body":{"statement":"default-lease-time 600"}},
			{"method":"DELETE","path":"/v1/global/statements","body":{"statement":"default-lease-time 600"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"list covers item", `[{"method":"PATCH","path":"/v1/global","body":{"options":[]}},
			{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"path not allowed", `[{"method":"DELETE","path":"/v1/draft"}]`, 422, []string{"operations[0].path"}},
		{"method not allowed", `[{"method":"GET","path":"/v1/global"}]`, 422, []string{"operations[0].method"}},
		{"L1 with index", `[{"method":"PATCH","path":"/v1/global","body":{}},
			{"method":"PATCH","path":"/v1/reservations/{host:b}","body":{"mac":"zz"}},
			{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"fixed_addresses":["1.2.3.400"]}}]`, 400, []string{"operations[1].mac", "operations[2].fixed_addresses[0]"}},
		{"empty", `[]`, 400, []string{"operations"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := batchFixture(t)
			code, _, body := f.batch(t, tag, f.at(t, tc.ops))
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
	code, m, body := f.batch(t, tag, f.at(t, `[
		{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"fixed_addresses":["192.0.2.6"],"mac":"02:00:00:00:00:02"}},
		{"method":"PATCH","path":"/v1/reservations/{host:b}","body":{"fixed_addresses":["192.0.2.5"],"mac":"02:00:00:00:00:01"}}]`))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	want := []string{"host a fixed-address", "host a hardware", "host b fixed-address", "host b hardware"}
	if got := effectKeys(m); !slices.Equal(got, want) {
		t.Errorf("effects %v, want %v", got, want)
	}
	f, tag = batchFixture(t)
	code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:a}"), tag, `{"client_id":"01:aa:bb"}`)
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
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"mac":"zz"}},
		{"method":"POST","path":"/v1/global/statements","body":{"statement":"no-such-statement 1"}}]`))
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
	sn, h := "/v1/subnets/{subnet:192.0.2.0_24}", "/v1/reservations/{host:a}"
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
			code, _, body := f.batch(t, tag, f.at(t, tc.ops))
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

// errorAt returns the code and message of the first error of body at path.
func errorAt(t *testing.T, body []byte, path string) (code, msg string) {
	t.Helper()
	var p struct {
		Errors []struct{ Path, Code, Message string }
	}
	_ = json.Unmarshal(body, &p)
	for _, e := range p.Errors {
		if e.Path == path {
			return e.Code, e.Message
		}
	}
	return "", ""
}

// TestBatchCreatedLater: a step that uses an id a later step creates is
// refused on its own step, as a path id or as a body id.
func TestBatchCreatedLater(t *testing.T) {
	f, tag := subnetFixture(t, batchSrc)
	f.srv.RegisterGroups()
	f.byID = true
	h, g := model.NewID(model.KindHost), model.NewID(model.KindGroup)
	for _, tc := range []struct{ name, id, step0, step1 string }{
		{"path", h, `{"method":"PUT","path":"/v1/reservations/` + h + `/options/domain-name","body":{"value":"\"n.example\""}}`,
			`{"method":"POST","path":"/v1/reservations","body":{"id":"` + h + `","name":"n","mac":"02:00:00:00:00:07"}}`},
		{"body", g, `{"method":"POST","path":"/v1/reservations","body":{"name":"n","mac":"02:00:00:00:00:07","parent":"` + g + `"}}`,
			`{"method":"POST","path":"/v1/groups","body":{"id":"` + g + `","name":"g"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, body := f.batch(t, tag, `[`+tc.step0+`,`+tc.step1+`]`)
			c, msg := errorAt(t, body, "operations[0]")
			if code != 422 || c != "created_later" || !strings.Contains(msg, tc.id) || !strings.Contains(msg, "step 1") {
				t.Errorf("got %d %s %q: %s", code, c, msg, body)
			}
			f.unchanged(t, tag)
		})
	}
}

// TestBatchCreatedLaterOnlyReferences: an id inside a text-like value or
// comment text is no use; an id in a comment anchor is.
func TestBatchCreatedLaterOnlyReferences(t *testing.T) {
	h, g := model.NewID(model.KindHost), model.NewID(model.KindGroup)
	create := `{"method":"POST","path":"/v1/reservations","body":{"id":"` + h + `","name":"n","mac":"02:00:00:00:00:07"}}`
	grp := `{"method":"POST","path":"/v1/groups","body":{"id":"` + g + `","name":"g"}}`
	for _, tc := range []struct {
		name, step0, step1 string
		later              bool
	}{
		{"option value", `{"method":"POST","path":"/v1/groups","body":{"name":"x","options":[{"name":"host-name","op":"option","value":"\"` + g + `\""}]}}`, grp, false},
		{"anchor", `{"method":"POST","path":"/v1/comments","body":{"anchor":"option:` + h + `/routers","position":"before","text":"# x"}}`, create, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := subnetFixture(t, batchSrc)
			f.srv.RegisterGroups()
			f.byID = true
			code, _, body := f.batch(t, tag, `[`+tc.step0+`,`+tc.step1+`]`)
			c, _ := errorAt(t, body, "operations[0]")
			if (c == "created_later") != tc.later || tc.later && code != 422 {
				t.Errorf("got %d %s: %s", code, c, body)
			}
		})
	}
}

// TestStepIDsReferenceFieldsOnly: of a step body only the reference fields
// (at any depth) and the ids of a comment anchor are uses; the same id in
// a text-like field is not.
func TestStepIDsReferenceFieldsOnly(t *testing.T) {
	a, b, c := model.NewID(model.KindGroup), model.NewID(model.KindSubnet), model.NewID(model.KindHost)
	for _, tc := range []struct {
		name, path, body string
		want             []string
	}{
		{"text-like", "/v1/groups", `{"name":"` + a + `","text":"` + a + `","value":"` + a + `","statements":[{"text":"` + a + `"}],"other":"` + a + `","data":"` + a + `"}`, nil},
		{"references", "/v1/groups", `{"parent":"` + a + `","permits":[{"members_of":"` + b + `"}],"text":"` + c + `"}`, []string{a, b}},
		{"anchor", "/v1/comments", `{"anchor":"option:` + c + `/routers","text":"` + a + `"}`, []string{c}},
		{"anchor else", "/v1/comments", `{"anchor":"` + c + `/else"}`, []string{c}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := idsOfStep(batchOp{Method: "POST", Path: tc.path, Body: json.RawMessage(tc.body)}, plannedOp{}).used
			if !slices.Equal(got, tc.want) {
				t.Errorf("used = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestBatchCreateTwice: a second create of one id is id_taken on the second.
func TestBatchCreateTwice(t *testing.T) {
	f, tag := subnetFixture(t, batchSrc)
	f.byID = true
	h := model.NewID(model.KindHost)
	code, _, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/reservations","body":{"id":"`+h+`","name":"n","mac":"02:00:00:00:00:07"}},
		{"method":"POST","path":"/v1/reservations","body":{"id":"`+h+`","name":"m","mac":"02:00:00:00:00:08"}}]`)
	c, msg := errorAt(t, body, "operations[1]")
	if code != 409 && code != 422 || c != "id_taken" || msg != "this id is created at step 0" {
		t.Errorf("got %d %s %q: %s", code, c, msg, body)
	}
	f.unchanged(t, tag)
}

// TestBatchIDTakenInBase: an id the draft's base holds is taken even when
// the draft deleted its entity, in a single write and in a batch.
func TestBatchIDTakenInBase(t *testing.T) {
	f, tag := subnetFixture(t, batchSrc)
	f.byID = true
	a := f.hostIDs()["a"]
	w := f.do("DELETE", "/v1/reservations/"+a, f.authHdr(), "", "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	tag = w.Header().Get("ETag")
	one := `{"id":"` + a + `","name":"z","mac":"02:00:00:00:00:0a"}`
	w = f.do("POST", "/v1/reservations", f.authHdr(), one, "If-Match", tag, "Content-Type", "application/json")
	if c, _ := errorAt(t, w.Body.Bytes(), "id"); w.Code != 409 || c != "id_taken" {
		t.Errorf("single: %d %s", w.Code, w.Body.String())
	}
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/reservations","body":`+one+`}]`)
	if c, _ := errorAt(t, body, "operations[0]"); code != 409 || c != "id_taken" {
		t.Errorf("batch: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestBatchEntities: the applied and the dry-run answers list every id the
// steps create or use, with kind, name, steps, creating and deleting step.
func TestBatchEntities(t *testing.T) {
	f, tag := subnetFixture(t, batchSrc)
	f.byID = true
	sid, pid := model.NewID(model.KindSubnet), model.NewID(model.KindPool)
	e := f.hostIDs()["a"]
	ops := `{"operations":[
		{"method":"POST","path":"/v1/subnets","body":{"id":"` + sid + `","network":"192.168.35.0/24"}},
		{"method":"POST","path":"/v1/pools","body":{"id":"` + pid + `","subnet":"` + sid + `","ranges":[{"low":"192.168.35.10","high":"192.168.35.20"}]}},
		{"method":"PUT","path":"/v1/pools/` + pid + `/options/routers","body":{"value":"192.168.35.1"}},
		{"method":"DELETE","path":"/v1/reservations/` + e + `"}]}`
	check := func(m map[string]any) {
		t.Helper()
		es, _ := m["entities"].([]any)
		if len(es) != 3 {
			t.Fatalf("entities %v", m["entities"])
		}
		for i, want := range []struct {
			id, kind, name string
			steps          []any
			key            string
			at             float64
		}{
			{sid, "subnet", "192.168.35.0_24", []any{0.0, 1.0}, "created_at", 0},
			{pid, "pool", "", []any{1.0, 2.0}, "created_at", 1},
			{e, "host", "a", []any{3.0}, "deleted_at", 3},
		} {
			got := es[i].(map[string]any)
			if got["id"] != want.id || got["kind"] != want.kind || !slices.Equal(got["steps"].([]any), want.steps) || got[want.key] != want.at {
				t.Errorf("entity %d: %v, want %+v", i, got, want)
			}
			if want.name != "" && got["name"] != want.name {
				t.Errorf("entity %d name %v", i, got["name"])
			}
			if want.name == "" && (got["name"] == nil || got["name"] == "") {
				t.Errorf("entity %d has no name: %v", i, got)
			}
		}
		if es[0].(map[string]any)["deleted_at"] != nil || es[2].(map[string]any)["created_at"] != nil {
			t.Errorf("created_at/deleted_at must be omitted when absent: %v", es)
		}
	}
	var first any
	for range 2 {
		w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), ops, "If-Match", tag)
		if w.Code != 200 {
			t.Fatalf("dry run: %d %s", w.Code, w.Body.String())
		}
		m := decodeObject(t, w)
		check(m)
		if first != nil && !reflect.DeepEqual(first, m["entities"]) {
			t.Errorf("dry run twice differs: %v vs %v", first, m["entities"])
		}
		first = m["entities"]
	}
	f.unchanged(t, tag)
	w := f.do("POST", "/v1/draft/batch", f.authHdr(), ops, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("batch: %d %s", w.Code, w.Body.String())
	}
	check(decodeObject(t, w))
}
