package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// errText joins the messages of a problem's errors.
func errText(m map[string]any) string {
	var out []string
	es, _ := m["errors"].([]any)
	for _, e := range es {
		msg, _ := e.(map[string]any)["message"].(string)
		out = append(out, msg)
	}
	return strings.Join(out, "; ")
}

// TestOnBlock: POST an on block with events and a body, GET it, PATCH its
// events and body, DELETE it; a malformed event list is a 400.
func TestOnBlock(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit","expiry"],
		"body":[{"text":"set lt = \"x\""}]}`)
	if code != 201 {
		t.Fatalf("POST: %d %v", code, m)
	}
	id, _ := m["id"].(string)
	if b, _ := json.Marshal(m["events"]); m["kind"] != "on" || string(b) != `["commit","expiry"]` || m["parent"] != "global" {
		t.Fatalf("POST answer %v", m)
	}
	if !hasText(f.export(t), `on commit or expiry { set lt = "x"; }`) {
		t.Fatalf("export:\n%s", f.export(t))
	}
	code, m, tag = f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{"events":["release"],"body":[{"text":"set lt = \"y\""},{"text":"set mt = \"z\""}]}`)
	if b, _ := json.Marshal(m["body"]); code != 200 || string(b) != `[{"text":"set lt = \"y\""},{"text":"set mt = \"z\""}]` {
		t.Fatalf("PATCH: %d %v", code, m)
	}
	if !hasText(f.export(t), `on release { set lt = "y"; set mt = "z"; }`) {
		t.Fatalf("export:\n%s", f.export(t))
	}
	if c, cm, et := f.bwrite(t, "POST", "/v1/comments", tag, `{"anchor":"`+id+`","position":"before","text":"# on release"}`); c != 201 {
		t.Fatalf("comment: %d %v", c, cm)
	} else {
		tag = et
	}
	if cs := f.getJSON(t, "/v1/blocks/"+id)["comments"].([]any); len(cs) != 1 {
		t.Errorf("comments %v", cs)
	}
	// A nested if in the on body, listed under the on.
	code, m, tag = f.bwrite(t, "POST", "/v1/blocks/"+id+"/blocks", tag, `{"kind":"if","expr":{"call":"known"}}`)
	if code != 201 || m["parent"] != id {
		t.Fatalf("nested: %d %v", code, m)
	}
	if l := f.getJSON(t, "/v1/blocks/"+id+"/blocks")["blocks"].([]any); len(l) != 1 {
		t.Errorf("nested list %v", l)
	}
	if l := f.getJSON(t, "/v1/global/blocks")["blocks"].([]any); len(l) != 1 || l[0].(map[string]any)["kind"] != "on" {
		t.Errorf("global list %v", l)
	}
	for _, body := range []string{`{"kind":"on"}`, `{"kind":"on","events":[]}`, `{"kind":"on","events":["commit","commit"]}`,
		`{"kind":"on","events":["renew"]}`, `{"kind":"on","events":["commit"],"expr":{"call":"known"}}`,
		`{"kind":"on","events":["commit"],"name":"fn"}`, `{"kind":"if","expr":{"call":"known"},"events":["commit"]}`} {
		if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, body); code != 400 {
			t.Errorf("%s: %d %v", body, code, m)
		}
	}
	for _, body := range []string{`{"events":["expiry","expiry"]}`, `{"expr":{"call":"known"}}`, `{"name":"fn"}`} {
		if code, m, _ := f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, body); code != 400 && code != 422 {
			t.Errorf("PATCH %s: %d %v", body, code, m)
		}
	}
	f.unchanged(t, tag)
	if code, m, _ := f.bwrite(t, "DELETE", "/v1/blocks/"+id, tag, ""); code != 200 {
		t.Fatalf("DELETE: %d %v", code, m)
	}
	if strings.Contains(f.export(t), "on release") {
		t.Errorf("export after delete:\n%s", f.export(t))
	}
}

// TestOnBlockEventSubset (Review Focus 4): an on body holds only what the
// catalogue allows for its events: an expiry has no packet, and return
// outside a define is refused; the same statements pass where allowed.
func TestOnBlockEventSubset(t *testing.T) {
	f, tag := blockFixture(t)
	for _, tc := range []struct{ body, want string }{
		{`{"kind":"on","events":["expiry"],"body":[{"text":"set v = option host-name"}]}`, "body[0].text"},
		{`{"kind":"on","events":["commit"],"body":[{"text":"return \"x\""}]}`, "body[0].text"},
		{`{"kind":"on","events":["commit"],"body":[{"text":"range 192.0.2.10 192.0.2.20"}]}`, "body[0].text"},
	} {
		code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, tc.body)
		if code != 422 || !strings.Contains(strings.Join(errPaths(m), ","), tc.want) {
			t.Errorf("%s: %d %v, want 422 %s", tc.body, code, errPaths(m), tc.want)
		}
	}
	f.unchanged(t, tag)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = option host-name"}]}`)
	if code != 201 {
		t.Fatalf("commit: %d %v", code, m)
	}
	id := m["id"].(string)
	// An if nested in an expiry: its condition and body are checked there.
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["expiry"]}`)
	if code != 201 {
		t.Fatalf("expiry: %d %v", code, m)
	}
	exp := m["id"].(string)
	for _, body := range []string{`{"kind":"if","expr":{"call":"known"}}`,
		`{"kind":"if","expr":{"call":"exists","args":[{"option":"host-name"}]},"body":[{"text":"set v = option host-name"}]}`} {
		if code, m, _ := f.bwrite(t, "POST", "/v1/blocks/"+exp+"/blocks", tag, body); code != 422 {
			t.Errorf("nested in expiry %s: %d %v", body, code, m)
		}
	}
	// Changing commit to expiry would leave its packet statement meaningless.
	if code, m, _ := f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{"events":["expiry"]}`); code != 422 {
		t.Errorf("events to expiry: %d %v", code, m)
	}
	f.unchanged(t, tag)
}

// TestDefineBlock (Review Focus 5): a define is created, called from a
// condition and from a statement; deleting, renaming or re-arity-ing it is
// refused with 409 naming the callers; a batch that deletes the callers
// and the define together succeeds.
func TestDefineBlock(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px","py"],
		"body":[{"text":"return concat(px, py)"}]}`)
	if code != 201 {
		t.Fatalf("POST: %d %v", code, m)
	}
	def := m["id"].(string)
	if b, _ := json.Marshal(m["params"]); m["kind"] != "define" || m["name"] != "fn" || string(b) != `["px","py"]` {
		t.Fatalf("POST answer %v", m)
	}
	if !hasText(f.export(t), `define fn(px, py) { return concat(px, py); }`) {
		t.Fatalf("export:\n%s", f.export(t))
	}
	// Callers: a condition (tree), and a statement inside a reservation's if.
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if",
		"expr":{"op":"=","left":{"call":"fn","args":[{"string":"a"},{"string":"b"}]},"right":{"string":"ab"}}}`)
	if code != 201 {
		t.Fatalf("caller 1: %d %v", code, m)
	}
	c1 := m["id"].(string)
	code, m, tag = f.bwrite(t, "POST", f.at(t, "/v1/reservations/{host:h1}/blocks"), tag, `{"kind":"if","expr":{"call":"known"},
		"body":[{"text":"set v = fn(\"a\", \"b\")"}]}`)
	if code != 201 {
		t.Fatalf("caller 2: %d %v", code, m)
	}
	c2 := m["id"].(string)
	// A wrong arity at a call is a 422.
	if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"op":"=","left":{"call":"fn","args":[{"string":"a"}]},"right":{"string":"a"}}}`); code != 422 {
		t.Errorf("arity: %d %v", code, m)
	}
	for _, tc := range []struct{ method, body string }{
		{"DELETE", ""}, {"PATCH", `{"name":"gn"}`}, {"PATCH", `{"params":["px"]}`},
	} {
		code, m, _ := f.bwrite(t, tc.method, "/v1/blocks/"+def, tag, tc.body)
		if msg := errText(m); code != 409 || !strings.Contains(msg, c1) || !strings.Contains(msg, c2) {
			t.Errorf("%s %s: %d %v", tc.method, tc.body, code, m)
		}
	}
	// A second define of the same name is a 409.
	if code, m, _ := f.bwrite(t, "POST", f.at(t, "/v1/groups/{group:g}/blocks"), tag, `{"kind":"define","name":"FN","params":["pz"]}`); code != 409 {
		t.Errorf("redefine: %d %v", code, m)
	}
	for _, body := range []string{`{"kind":"define"}`, `{"kind":"define","name":"1"}`, `{"kind":"define","name":"a b"}`, `{"kind":"define","name":"ab"}`,
		`{"kind":"define","name":"hn","params":["qa"]}`, `{"kind":"define","name":"substring"}`,
		`{"kind":"define","name":"hn","params":["pz","pz"]}`, `{"kind":"define","name":"hn","params":["b c"]}`,
		`{"kind":"define","name":"hn","events":["commit"]}`, `{"kind":"define","name":"hn","expr":{"call":"known"}}`} {
		if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, body); code != 400 {
			t.Errorf("%s: %d %v", body, code, m)
		}
	}
	f.unchanged(t, tag)
	// Renaming params keeps the arity: allowed with callers.
	code, m, tag = f.bwrite(t, "PATCH", "/v1/blocks/"+def, tag, `{"params":["rx","ry"],"body":[{"text":"return concat(ry, rx)"}]}`)
	if code != 200 {
		t.Fatalf("PATCH params: %d %v", code, m)
	}
	code, m, _ = f.batch(t, tag, `[{"method":"DELETE","path":"/v1/blocks/`+c1+`"},{"method":"DELETE","path":"/v1/blocks/`+c2+`"},
		{"method":"DELETE","path":"/v1/blocks/`+def+`"}]`)
	if code != 200 {
		t.Fatalf("batch delete: %d %v", code, m)
	}
	if strings.Contains(f.export(t), "define") {
		t.Errorf("export after batch:\n%s", f.export(t))
	}
}

// TestDefineRecursiveDelete: a define that calls only itself is deleted.
func TestDefineRecursiveDelete(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return fn(px)"}]}`)
	if code != 201 {
		t.Fatalf("POST: %d %v", code, m)
	}
	if code, m, _ := f.bwrite(t, "DELETE", "/v1/blocks/"+m["id"].(string), tag, ""); code != 200 {
		t.Errorf("DELETE: %d %v", code, m)
	}
}

// TestDeleteBlockHoldingCalledDefine: deleting a block that holds a define
// called outside it is refused (409 naming the caller), as deleting the
// define itself is.
func TestDeleteBlockHoldingCalledDefine(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"call":"known"}}`)
	if code != 201 {
		t.Fatalf("if: %d %v", code, m)
	}
	outer := m["id"].(string)
	if code, m, tag = f.bwrite(t, "POST", "/v1/blocks/"+outer+"/blocks", tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`); code != 201 {
		t.Fatalf("define: %d %v", code, m)
	}
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = fn(\"a\")"}]}`)
	if code != 201 {
		t.Fatalf("caller: %d %v", code, m)
	}
	caller := m["id"].(string)
	if code, m, _ := f.bwrite(t, "DELETE", "/v1/blocks/"+outer, tag, ""); code != 409 || !strings.Contains(errText(m), caller) {
		t.Errorf("DELETE outer: %d %v", code, m)
	}
	f.unchanged(t, tag)
}

// TestRegionDeleteHoldingCalledDefine: deleting a region that holds a
// define called outside it is a 409 `called` naming the caller; one called
// only inside the region goes with it.
func TestRegionDeleteHoldingCalledDefine(t *testing.T) {
	for _, r := range []struct{ scope, del string }{
		{"/v1/groups/{group:g}", "/v1/groups/{group:g}"},
		{"/v1/reservations/{host:h1}", "/v1/reservations/{host:h1}"},
	} {
		f, tag := blockFixture(t)
		code, m, tag := f.bwrite(t, "POST", f.at(t, r.scope+"/blocks"), tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`)
		if code != 201 {
			t.Fatalf("%s define: %d %v", r.scope, code, m)
		}
		code, m, tag = f.bwrite(t, "POST", f.at(t, r.scope+"/blocks"), tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = fn(\"a\")"}]}`)
		if code != 201 {
			t.Fatalf("%s inner caller: %d %v", r.scope, code, m)
		}
		if code, m, _ := f.bwrite(t, "DELETE", f.at(t, r.del), tag, ""); code != 200 {
			t.Errorf("DELETE %s, called inside only: %d %v", r.del, code, m)
		}
	}
	for _, r := range []struct{ scope, del string }{
		{"/v1/groups/{group:g}", "/v1/groups/{group:g}"},
		{"/v1/reservations/{host:h1}", "/v1/reservations/{host:h1}"},
	} {
		f, tag := blockFixture(t)
		code, m, tag := f.bwrite(t, "POST", f.at(t, r.scope+"/blocks"), tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`)
		if code != 201 {
			t.Fatalf("%s define: %d %v", r.scope, code, m)
		}
		code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = fn(\"a\")"}]}`)
		if code != 201 {
			t.Fatalf("%s outer caller: %d %v", r.scope, code, m)
		}
		caller := m["id"].(string)
		code, m, _ = f.bwrite(t, "DELETE", f.at(t, r.del), tag, "")
		if codes := strings.Join(errPaths(m), ","); code != 409 || !strings.Contains(codes, "called") || !strings.Contains(errText(m), caller) {
			t.Errorf("DELETE %s: %d %v", r.del, code, m)
		}
		f.unchanged(t, tag)
	}
}

// TestChangedHeaderRechecksNestedBlocks: a statement nested in an if inside
// an on or define is re-checked when the header changes (a define's new
// arity, for a recursive call), at path body, naming
// the nested block.
func TestChangedHeaderRechecksNestedBlocks(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"]}`)
	if code != 201 {
		t.Fatalf("on: %d %v", code, m)
	}
	on := m["id"].(string)
	code, m, tag = f.bwrite(t, "POST", "/v1/blocks/"+on+"/blocks", tag, `{"kind":"if","expr":{"call":"known"},"body":[{"text":"set v = option host-name"}]}`)
	if code != 201 {
		t.Fatalf("nested if: %d %v", code, m)
	}
	nested := m["id"].(string)
	code, m, _ = f.bwrite(t, "PATCH", "/v1/blocks/"+on, tag, `{"events":["expiry"]}`)
	if p := strings.Join(errPaths(m), ","); code != 422 || strings.Contains(p, "reimport") || !strings.Contains(p, "body") || !strings.Contains(errText(m), "nested block "+nested) {
		t.Errorf("events: %d %v", code, m)
	}
	f.unchanged(t, tag)

	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px"]}`)
	if code != 201 {
		t.Fatalf("define: %d %v", code, m)
	}
	def := m["id"].(string)
	code, m, tag = f.bwrite(t, "POST", "/v1/blocks/"+def+"/blocks", tag, `{"kind":"if","expr":{"call":"known"},"body":[{"text":"set v = fn(\"a\")"}]}`)
	if code != 201 {
		t.Fatalf("nested if in define: %d %v", code, m)
	}
	nested = m["id"].(string)
	code, m, _ = f.bwrite(t, "PATCH", "/v1/blocks/"+def, tag, `{"params":["px","py"]}`)
	if p := strings.Join(errPaths(m), ","); code != 422 || strings.Contains(p, "reimport") || !strings.Contains(errText(m), "nested block "+nested) {
		t.Errorf("params: %d %v", code, m)
	}
	f.unchanged(t, tag)
}

// TestDefineCallerNamesBranch: a call in an elsif condition is named with
// its branch.
func TestDefineCallerNamesBranch(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`)
	if code != 201 {
		t.Fatalf("define: %d %v", code, m)
	}
	def := m["id"].(string)
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"call":"known"},
		"elsifs":[{"expr":{"op":"=","left":{"call":"fn","args":[{"string":"a"}]},"right":{"string":"a"}}}]}`)
	if code != 201 {
		t.Fatalf("if: %d %v", code, m)
	}
	id := m["id"].(string)
	code, m, _ = f.bwrite(t, "DELETE", "/v1/blocks/"+def, tag, "")
	if code != 409 || !strings.Contains(errText(m), id+"/elsif/0") {
		t.Errorf("DELETE define: %d %v", code, m)
	}
}

// TestDefineNameCase: dhcpd function names are case-insensitive.
func TestDefineNameCase(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`)
	if code != 201 {
		t.Fatalf("define: %d %v", code, m)
	}
	def := m["id"].(string)
	if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"FN","params":["pz"]}`); code != 409 || !strings.Contains(strings.Join(errPaths(m), ","), "exists") {
		t.Errorf("create FN: %d %v", code, m)
	}
	// An upper-case call resolves to fn, its arity checked.
	if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = FN(\"a\", \"b\")"}]}`); code != 422 {
		t.Errorf("FN arity: %d %v", code, m)
	}
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = FN(\"a\")"}]}`)
	if code != 201 {
		t.Fatalf("FN call: %d %v", code, m)
	}
	caller := m["id"].(string)
	for _, tc := range []struct{ method, body string }{{"DELETE", ""}, {"PATCH", `{"name":"gn"}`}, {"PATCH", `{"name":"GN"}`}} {
		code, m, _ := f.bwrite(t, tc.method, "/v1/blocks/"+def, tag, tc.body)
		if code != 409 || !strings.Contains(errText(m), caller) {
			t.Errorf("%s %s: %d %v", tc.method, tc.body, code, m)
		}
	}
	f.unchanged(t, tag)
}

// TestPoolSubclassDeleteHoldingCalledDefine: a pool or subclass holding a
// define called from outside is not deleted (409 `called`, naming the
// caller), as for the other regions.
func TestPoolSubclassDeleteHoldingCalledDefine(t *testing.T) {
	const src = "subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 10.0.0.100 10.0.0.150;\n\t}\n}\n" +
		"class \"byid\" {\n\tmatch pick-first-value (option dhcp-client-identifier, hardware);\n}\n" +
		"subclass \"byid\" \"abc\" {\n\toption routers 10.0.0.1;\n}\n"
	for _, r := range []string{
		"/v1/pools/{pool:10.0.0.0_24/10.0.0.100-10.0.0.150}",
		`/v1/subclasses/{subclass:byid/"abc"}`,
	} {
		f, tag := subnetFixture(t, src)
		f.srv.RegisterGroups()
		f.srv.RegisterComments()
		f.srv.RegisterClasses()
		f.srv.RegisterBlocks()
		code, m, tag := f.bwrite(t, "POST", f.at(t, r+"/blocks"), tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`)
		if code != 201 {
			t.Fatalf("%s define: %d %v", r, code, m)
		}
		code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"on","events":["commit"],"body":[{"text":"set v = fn(\"a\")"}]}`)
		if code != 201 {
			t.Fatalf("%s caller: %d %v", r, code, m)
		}
		caller := m["id"].(string)
		code, m, _ = f.bwrite(t, "DELETE", f.at(t, r), tag, "")
		if codes := strings.Join(errPaths(m), ","); code != 409 || !strings.Contains(codes, "called") || !strings.Contains(errText(m), caller) {
			t.Errorf("DELETE %s: %d %v", r, code, m)
		}
		f.unchanged(t, tag)
	}
}

// TestDefineParamsCaseFolded: dhcpd compares names case-insensitively, so
// "px" and "PX" are one parameter named twice.
func TestDefineParamsCaseFolded(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px","PX"]}`)
	if p := strings.Join(errPaths(m), ","); code != 400 || !strings.Contains(p, "params[1]") {
		t.Errorf("params px,PX: %d %v", code, m)
	}
}

// TestDefineUnboundRead (B-066): a write that leaves a define reading a name
// no parameter and no set binds is a 422 unbound_read, changing nothing.
func TestDefineUnboundRead(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px"],
		"body":[{"text":"return px"}]}`)
	if code != 201 {
		t.Fatalf("POST define: %d %v", code, m)
	}
	def := m["id"].(string)
	// 1. Removing the parameter the body reads.
	code, m, _ = f.bwrite(t, "PATCH", "/v1/blocks/"+def, tag, `{"params":["py"]}`)
	if code != 422 || strings.Join(errPaths(m), ";") != "params unbound_read" || !strings.Contains(errText(m), "function fn would read px") {
		t.Fatalf("PATCH params: %d %v", code, m)
	}
	f.unchanged(t, tag)
	// 2. A nested if whose statement reads qq.
	code, m, tag = f.bwrite(t, "POST", "/v1/blocks/"+def+"/blocks", tag, `{"kind":"if","expr":{"call":"known"}}`)
	if code != 201 {
		t.Fatalf("POST nested if: %d %v", code, m)
	}
	inner := m["id"].(string)
	stmt := `{"kind":"if","expr":{"call":"known"},"body":[{"text":"set v = qq"}]}`
	code, m, _ = f.bwrite(t, "POST", "/v1/blocks/"+inner+"/blocks", tag, stmt)
	if code != 422 || strings.Join(errPaths(m), ";") != "body unbound_read" {
		t.Fatalf("POST reading qq: %d %v", code, m)
	}
	f.unchanged(t, tag)
	// 3. With set qq at global the same write is accepted.
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"call":"known"},"body":[{"text":"set qq = \"a\""}]}`)
	if code != 201 {
		t.Fatalf("POST set qq: %d %v", code, m)
	}
	if code, m, _ = f.bwrite(t, "POST", "/v1/blocks/"+inner+"/blocks", tag, stmt); code != 201 {
		t.Fatalf("POST reading qq with set: %d %v", code, m)
	}
}

// TestDefineUnboundReadCase: dhcpd compares names without case.
func TestDefineUnboundReadCase(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["PX"],
		"body":[{"text":"return px"}]}`)
	if code != 201 {
		t.Fatalf("POST define: %d %v", code, m)
	}
}
