package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const blocksSrc = "option site-opt code 224 = text;\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\toption routers 192.0.2.1;\n}\n" +
	"host h1 {\n\thardware ethernet 02:00:00:00:00:01;\n\tfixed-address 192.0.2.5;\n}\n" +
	"group \"g\" {\n\tdefault-lease-time 60;\n}\n"

// blockFixture imports blocksSrc with the block routes and their scopes.
func blockFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, blocksSrc)
	f.srv.RegisterGroups()
	f.srv.RegisterComments()
	f.srv.RegisterBlocks()
	return f, tag
}

// bwrite is one If-Match write answering its status, decoded body and new
// ETag (the old one when refused).
func (f *fixture) bwrite(t *testing.T, method, path, tag, body string) (int, map[string]any, string) {
	t.Helper()
	w := f.do(method, path, f.authHdr(), body, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code < 300 {
		return w.Code, m, w.Header().Get("ETag")
	}
	return w.Code, m, tag
}

// getBlock is GET path decoded.
func (f *fixture) getJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	w := f.do("GET", path, f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
	}
	return decodeObject(t, w)
}

// hasText reports whether s holds want, comparing words only (the
// renderer's layout aside).
func hasText(s, want string) bool {
	return strings.Contains(strings.Join(strings.Fields(s), " "), strings.Join(strings.Fields(want), " "))
}

// errPaths are the paths and codes of a problem's errors.
func errPaths(m map[string]any) []string {
	var out []string
	es, _ := m["errors"].([]any)
	for _, e := range es {
		x := e.(map[string]any)
		p, _ := x["path"].(string)
		c, _ := x["code"].(string)
		out = append(out, p+" "+c)
	}
	return out
}

// TestBlockLifecycle: POST an if with a tree condition and a body, GET it
// (expr and expr_text), PATCH its branches (add, reorder, remove), DELETE.
func TestBlockLifecycle(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if",
		"expr":{"op":"=","left":{"option":"host-name"},"right":{"string":"a"}},
		"body":[{"text":"default-lease-time 600"},{"text":"option site-opt \"x\""}]}`)
	if code != 201 {
		t.Fatalf("POST: %d %v", code, m)
	}
	id, _ := m["id"].(string)
	if !model.ValidBlockID(id) || m["expr_text"] != `option host-name = "a"` || m["parent"] != "global" {
		t.Fatalf("POST answer %v", m)
	}
	if !hasText(f.export(t), "if option host-name = \"a\" { default-lease-time 600; option site-opt \"x\"; }") {
		t.Fatalf("export:\n%s", f.export(t))
	}
	g := f.getJSON(t, "/v1/blocks/"+id)
	if b, _ := json.Marshal(g["expr"]); string(b) != `{"left":{"option":"host-name"},"op":"=","right":{"string":"a"}}` {
		t.Errorf("expr %s", b)
	}
	if b, _ := json.Marshal(g["body"]); string(b) != `[{"text":"default-lease-time 600"},{"text":"option site-opt \"x\""}]` {
		t.Errorf("body %s", b)
	}
	// Add two elsifs and an else (text and tree forms).
	code, m, tag = f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{
		"elsifs":[{"expr":{"text":"option host-name = \"b\""},"body":[{"text":"max-lease-time 1"}]},
			{"expr":{"call":"known"}}],
		"else":{"body":[{"text":"max-lease-time 3"}]}}`)
	if code != 200 || len(m["elsifs"].([]any)) != 2 || m["else"] == nil {
		t.Fatalf("PATCH add: %d %v", code, m)
	}
	// A comment on elsif 0 is kept through a reorder.
	if c, cm, et := f.bwrite(t, "POST", "/v1/comments", tag, `{"anchor":"`+id+`/elsif/0","position":"before","text":"# b branch"}`); c != 201 {
		t.Fatalf("comment: %d %v", c, cm)
	} else {
		tag = et
	}
	code, m, tag = f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{"elsifs":[{"elsif":1},{"elsif":0}],"else":null}`)
	if code != 200 || m["else"] != nil {
		t.Fatalf("PATCH reorder: %d %v", code, m)
	}
	el := m["elsifs"].([]any)
	if el[0].(map[string]any)["expr_text"] != "known" || el[1].(map[string]any)["expr_text"] != `option host-name = "b"` {
		t.Fatalf("reordered %v", el)
	}
	if cs := el[1].(map[string]any)["comments"].([]any); len(cs) != 1 || cs[0] != "# b branch" {
		t.Errorf("comment not carried: %v", el[1])
	}
	br := f.getJSON(t, "/v1/blocks/"+id+"/elsif/1")
	if br["branch"] != "elsif/1" || br["block"] != id {
		t.Errorf("branch view %v", br)
	}
	if w := f.do("GET", "/v1/blocks/"+id+"/else", f.authHdr(), ""); w.Code != 404 {
		t.Errorf("removed else: %d", w.Code)
	}
	if l := f.getJSON(t, "/v1/global/blocks")["blocks"].([]any); len(l) != 1 {
		t.Errorf("list %v", l)
	}
	code, m, _ = f.bwrite(t, "DELETE", "/v1/blocks/"+id, tag, "")
	if code != 200 || strings.Contains(f.export(t), "if option") {
		t.Fatalf("DELETE: %d %v", code, m)
	}
}

// TestBlockExpressionErrors: a type error anywhere in a tree is a 422
// naming the node path, never a 500; an unknown option (the shared Defs
// adapter) and an unknown function are refused; a custom option defined in
// the model is accepted. Nothing is stored.
func TestBlockExpressionErrors(t *testing.T) {
	f, tag := blockFixture(t)
	for _, tc := range []struct{ body, want string }{
		{`{"kind":"if","expr":{"op":"and","left":{"call":"known"},"right":{"string":"x"}}}`, "expr.right type-mismatch"},
		{`{"kind":"if","expr":{"op":"=","left":{"option":"no-such-option"},"right":{"string":"x"}}}`, "expr.left unknown-option"},
		{`{"kind":"if","expr":{"text":"option nope.x = \"a\""}}`, "expr.text unknown-option"},
		{`{"kind":"if","expr":{"op":"=","left":{"call":"nofunc","args":[{"string":"a"}]},"right":{"string":"x"}}}`, "expr.left unknown-function"},
		{`{"kind":"if","expr":{"not":{"not":{"op":"or","left":{"call":"known"},"right":{"number":1}}}}}`, "expr.not.not.right type-mismatch"},
		{`{"kind":"switch","expr":{"call":"known"}}`, "expr type-mismatch"},
		{`{"kind":"if","expr":{"call":"known"},"elsifs":[{"expr":{"string":"a"}}]}`, "elsifs[0].expr type-mismatch"},
	} {
		code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, tc.body)
		if code != 422 || !strings.Contains(strings.Join(errPaths(m), ","), tc.want) {
			t.Errorf("%s: %d %v, want 422 %s", tc.body, code, errPaths(m), tc.want)
		}
		f.unchanged(t, tag)
	}
	code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"op":"=","left":{"option":"site-opt"},"right":{"string":"x"}}}`)
	if code != 201 {
		t.Errorf("custom option: %d %v", code, m)
	}
	// The same through a batch: 422 with the operation's index.
	code, m, _ = f.batch(t, f.etagNow(t), `[{"method":"POST","path":"/v1/global/blocks","body":{"kind":"if","expr":{"op":"and","left":{"call":"known"},"right":{"number":1}}}}]`)
	if code != 422 || !strings.Contains(strings.Join(errPaths(m), ","), "expr.right") {
		t.Errorf("batch: %d %v", code, errPaths(m))
	}
}

// TestSwitchBlock: cases are constants of the switch's type, at most once
// each (compared across forms: a non-UTF-8 string and its hex), one
// default placed by default_at.
func TestSwitchBlock(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", f.at(t, "/v1/subnets/{subnet:192.0.2.0_24}/blocks"), tag, `{"kind":"switch","expr":{"option":"host-name"},
		"cases":[{"value":{"string":"a"},"body":[{"text":"set v = \"1\""},{"text":"break"}]},
			{"value":{"text":"\"b\""},"body":[{"text":"set v = \"2\""},{"text":"break"}]}],
		"default":{"body":[{"text":"set v = \"3\""}]},"default_at":1}`)
	if code != 201 {
		t.Fatalf("POST: %d %v", code, m)
	}
	id := m["id"].(string)
	if m["parent"] != idOf(t, f, "subnet:192.0.2.0_24") || m["default_at"] != float64(1) || m["expr_text"] != "option host-name" {
		t.Fatalf("answer %v", m)
	}
	out := f.export(t)
	if !hasText(out, `case "a": set v = "1"; break; default: set v = "3"; case "b":`) {
		t.Fatalf("export:\n%s", out)
	}
	if cs := f.getJSON(t, "/v1/blocks/"+id+"/cases/1"); cs["value_text"] != `"b"` {
		t.Errorf("case 1: %v", cs)
	}
	for _, tc := range []struct{ body, want string }{
		{`{"cases":[{"value":{"text":"\"\\377a\""}},{"value":{"hex":"ff:61"}}]}`, "cases[1].value duplicate_case"},
		{`{"cases":[{"value":{"number":1}}]}`, "cases[0].value"},
		{`{"cases":[{"value":{"call":"substring","args":[{"option":"host-name"},{"number":0},{"number":1}]}}]}`, "cases[0].value case_type"},
		{`{"cases":[{"case":7}]}`, "cases[0].case unknown_branch"},
		{`{"elsifs":[]}`, "elsifs invalid_value"},
		{`{"default_at":5}`, "default_at invalid_value"},
	} {
		code, m, _ := f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, tc.body)
		if code != 422 || !strings.Contains(strings.Join(errPaths(m), ","), tc.want) {
			t.Errorf("%s: %d %v, want 422 %s", tc.body, code, errPaths(m), tc.want)
		}
		f.unchanged(t, tag)
	}
	// Reorder the cases and drop the default.
	code, m, _ = f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{"cases":[{"case":1},{"case":0}],"default":null}`)
	if code != 200 || m["default"] != nil || m["default_at"] != nil {
		t.Fatalf("PATCH: %d %v", code, m)
	}
	if cs := m["cases"].([]any); cs[0].(map[string]any)["value_text"] != `"b"` {
		t.Errorf("cases %v", cs)
	}
}

// TestNestedBlocks: a block nested in a branch is labelled by that branch,
// stays in its block (a write that drops it is a 422), moves between the
// block's branches by reference, and goes with its block on DELETE.
func TestNestedBlocks(t *testing.T) {
	f, tag := blockFixture(t)
	_, m, tag := f.bwrite(t, "POST", f.at(t, "/v1/groups/{group:g}/blocks"), tag, `{"kind":"if","expr":{"call":"known"},"else":{"body":[]}}`)
	outer := m["id"].(string)
	if m["parent"] != headModel(t, f).Global.Body[len(headModel(t, f).Global.Body)-1].(*model.Group).ID {
		t.Errorf("parent %v", m["parent"])
	}
	code, m, tag := f.bwrite(t, "POST", "/v1/blocks/"+outer+"/blocks", tag, `{"kind":"if","branch":"else","expr":{"call":"static"},"body":[{"text":"max-lease-time 5"}]}`)
	if code != 201 || m["parent"] != outer+"/else" {
		t.Fatalf("nested POST: %d %v", code, m)
	}
	inner := m["id"].(string)
	if code, m, _ := f.bwrite(t, "POST", "/v1/blocks/"+outer+"/blocks", tag, `{"kind":"if","branch":"elsif/0","expr":{"call":"static"}}`); code != 422 {
		t.Errorf("no such branch: %d %v", code, m)
	}
	if l := f.getJSON(t, "/v1/blocks/"+outer+"/blocks")["blocks"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != inner {
		t.Errorf("nested list %v", l)
	}
	code, m, _ = f.bwrite(t, "PATCH", "/v1/blocks/"+outer, tag, `{"else":null}`)
	if code != 422 || !strings.Contains(strings.Join(errPaths(m), ","), "drops_block") {
		t.Errorf("drop: %d %v", code, errPaths(m))
	}
	f.unchanged(t, tag)
	code, m, tag = f.bwrite(t, "PATCH", "/v1/blocks/"+outer, tag, `{"body":[{"block":"`+inner+`","kind":"if"}],"else":null}`)
	if code != 200 {
		t.Fatalf("move: %d %v", code, m)
	}
	if p := f.getJSON(t, "/v1/blocks/"+inner)["parent"]; p != outer {
		t.Errorf("moved parent %v", p)
	}
	if code, m, _ := f.bwrite(t, "PATCH", "/v1/blocks/"+outer, tag, `{"body":[{"block":"if=01a24152-7c3e-7a10-9f2b-5d8e1c0a0000"}]}`); code != 422 {
		t.Errorf("unknown nested: %d %v", code, m)
	}
	code, _, _ = f.bwrite(t, "DELETE", "/v1/blocks/"+outer, tag, "")
	if code != 200 || f.do("GET", "/v1/blocks/"+inner, f.authHdr(), "").Code != 404 {
		t.Errorf("DELETE: %d", code)
	}
}

// TestNestedBlockAfterLabel: a block goes into a switch branch without a
// statement, so it comes right after the branch's label, and keeps its id,
// also through later writes and when labels run together (issue #214).
func TestNestedBlockAfterLabel(t *testing.T) {
	for _, tc := range []struct{ branch, kind, want string }{
		{"cases/0", "if", `case "a": if known`},
		{"cases/1", "if", `case "a": case "b": if known`},
		{"default", "if", `default: if known`},
		{"cases/0", "switch", `case "a": switch (known)`},
		{"default", "switch", `default: switch (known)`},
	} {
		t.Run(tc.branch+" "+tc.kind, func(t *testing.T) {
			f, tag := blockFixture(t)
			code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"switch","expr":{"option":"host-name"},
				"cases":[{"value":{"string":"a"}},{"value":{"string":"b"}}],"default":{"body":[]}}`)
			if code != 201 {
				t.Fatalf("POST switch: %d %v", code, m)
			}
			outer := m["id"].(string)
			expr := `{"call":"known"}`
			if tc.kind == "switch" {
				expr = `{"option":"host-name"}`
				tc.want = strings.Replace(tc.want, "known", "option host-name", 1)
			}
			code, m, tag = f.bwrite(t, "POST", "/v1/blocks/"+outer+"/blocks", tag, `{"kind":"`+tc.kind+`","branch":"`+tc.branch+`","expr":`+expr+`}`)
			if code != 201 || m["parent"] != outer+"/"+tc.branch {
				t.Fatalf("nested POST: %d %v", code, m)
			}
			inner := m["id"].(string)
			if out := f.export(t); !hasText(out, tc.want) {
				t.Errorf("export:\n%s", out)
			}
			if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"call":"known"}}`); code != 201 {
				t.Errorf("next write: %d %v", code, m)
			}
			if p := f.getJSON(t, "/v1/blocks/"+inner)["parent"]; p != outer+"/"+tc.branch {
				t.Errorf("parent after the next write: %v", p)
			}
		})
	}
}

// TestBlockBodyInContext: body statements are parsed in the block's
// scope, so a statement the scope forbids is refused; a masked secret is
// refused; a reservation takes blocks.
func TestBlockBodyInContext(t *testing.T) {
	f, tag := blockFixture(t)
	for _, tc := range []struct{ path, body, want string }{
		{"/v1/reservations/{host:h1}/blocks", `{"kind":"if","expr":{"call":"known"},"body":[{"text":"range 192.0.2.10 192.0.2.20"}]}`, "body[0].text"},
		{"/v1/global/blocks", `{"kind":"if","expr":{"call":"known"},"body":[{"text":"default-lease-time 1; deny booting"}]}`, "body[0].text"},
		{"/v1/global/blocks", `{"kind":"if","expr":{"call":"known"},"body":[{"text":"case 1:"}]}`, "body[0].text"},
	} {
		code, m, _ := f.bwrite(t, "POST", f.at(t, tc.path), tag, tc.body)
		if code != 422 || !strings.Contains(strings.Join(errPaths(m), ","), tc.want) {
			t.Errorf("%s %s: %d %v", tc.path, tc.body, code, errPaths(m))
		}
	}
	for _, body := range []string{`{"kind":"if"}`, `{"kind":"loop","expr":{"call":"known"}}`, `{"kind":"if","expr":{"call":"known"},"body":[{}]}`,
		`{"kind":"if","expr":{"call":"known"},"comments":["# x"]}`, `{"kind":"if","expr":{"call":"known"},"cases":[]}`} {
		if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, body); code != 400 {
			t.Errorf("%s: %d %v", body, code, m)
		}
	}
	f.unchanged(t, tag)
	code, m, _ := f.bwrite(t, "POST", f.at(t, "/v1/reservations/{host:h1}/blocks"), tag, `{"kind":"if","expr":{"call":"known"},"body":[{"text":"option host-name \"x\""}]}`)
	if code != 201 || m["parent"] != "reservation:h1" {
		t.Errorf("host block: %d %v", code, m)
	}
	if !hasText(f.export(t), "fixed-address 192.0.2.5; if known { option host-name \"x\"; } }") {
		t.Errorf("export:\n%s", f.export(t))
	}
}

// TestBlockBatch: a batch creates a block with a client ID and a block
// nested in it; an edit after a delete of the block is refused.
func TestBlockBatch(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, _ := f.batch(t, tag, `[{"method":"POST","path":"/v1/global/blocks","body":{"id":"if=01a24152-7c3e-7a10-9f2b-5d8e1c0abeef","kind":"if","expr":{"call":"known"}}},
		{"method":"POST","path":"/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0abeef/blocks","body":{"id":"switch=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe","kind":"switch","expr":{"option":"host-name"},"cases":[{"value":{"string":"a"}}],"default":{"body":[{"text":"break"}]},"default_at":0}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %v", code, m)
	}
	if g := f.getJSON(t, "/v1/blocks/switch=01a24152-7c3e-7a10-9f2b-5d8e1c0acafe"); g["parent"] != "if=01a24152-7c3e-7a10-9f2b-5d8e1c0abeef" || g["default_at"] != float64(0) {
		t.Errorf("nested %v", g)
	}
	code, m, _ = f.batch(t, f.etagNow(t), `[{"method":"DELETE","path":"/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0abeef"},{"method":"PATCH","path":"/v1/blocks/`+url.PathEscape("if=01a24152-7c3e-7a10-9f2b-5d8e1c0abeef")+`","body":{"expr":{"call":"static"}}}]`)
	if code < 400 {
		t.Errorf("edit after delete: %d %v", code, m)
	}
}

// TestSwitchFixRound1 (leg 7b fix round 1): a hex case value in a data
// switch is the string of those bytes (dhcpd cannot parse "case 01:02:"),
// so a non-UTF-8 case GET shows as hex round-trips through PATCH; a
// switch body is 400 no_meaning; a PATCH changing the expr type re-checks
// every kept case at its path; a repeated branch reference is a 400; a
// failed expr gives no case_type errors.
func TestSwitchFixRound1(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"switch","expr":{"option":"host-name"},
		"cases":[{"value":{"hex":"ff:61"},"body":[{"text":"break"}]},{"value":{"string":"b"},"body":[{"text":"break"}]}]}`)
	if code != 201 {
		t.Fatalf("hex case: %d %v", code, m)
	}
	id := m["id"].(string)
	if !hasText(f.export(t), `case "\377a":`) {
		t.Fatalf("export:\n%s", f.export(t))
	}
	c0 := m["cases"].([]any)[0].(map[string]any)
	v, _ := json.Marshal(c0["value"])
	code, m, tag = f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{"cases":[{"case":0,"value":`+string(v)+`},{"case":1}]}`)
	if code != 200 || m["changed"] != false {
		t.Fatalf("GET -> PATCH round trip: %d changed=%v %v", code, m["changed"], errPaths(m))
	}
	for _, tc := range []struct {
		body   string
		status int
		want   string
	}{
		{`{"body":[{"text":"break"}]}`, 400, "body no_meaning"},
		{`{"expr":{"text":"extract-int (option host-name, 8)"}}`, 422, "cases[0].value case_type,cases[1].value case_type"},
		{`{"cases":[{"case":0},{"case":0}]}`, 400, "cases[1].case"},
		{`{"expr":{"option":"no-such"},"cases":[{"case":0},{"case":1}]}`, 422, "expr unknown-option"},
	} {
		code, m, _ := f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, tc.body)
		if got := strings.Join(errPaths(m), ","); code != tc.status || !strings.Contains(got, tc.want) || strings.Contains(tc.body, "no-such") && strings.Contains(got, "case_type") {
			t.Errorf("%s: %d %v, want %d %s", tc.body, code, got, tc.status, tc.want)
		}
		f.unchanged(t, tag)
	}
	if _, ok := f.getJSON(t, "/v1/blocks/"+id)["body"]; ok {
		t.Error("switch view shows body")
	}
	if code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"switch","expr":{"option":"host-name"},"body":[]}`); code != 400 {
		t.Errorf("POST body: %d %v", code, m)
	}
	_, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"call":"known"},"elsifs":[{"expr":{"call":"static"}}]}`)
	if code, m, _ := f.bwrite(t, "PATCH", "/v1/blocks/"+m["id"].(string), tag, `{"elsifs":[{"elsif":0},{"elsif":0}]}`); code != 400 || !strings.Contains(strings.Join(errPaths(m), ","), "elsifs[1].elsif") {
		t.Errorf("repeated elsif: %d %v", code, errPaths(m))
	}
}

// TestBlockPostIDKindMismatch: a client block id of another kind than the
// block's is refused with 400 on "id", and the draft is unchanged.
func TestBlockPostIDKindMismatch(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, _ := f.bwrite(t, "POST", "/v1/global/blocks", tag,
		`{"kind":"on","id":"switch=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77","events":["commit"]}`)
	if code != 400 {
		t.Fatalf("code %d %v", code, m)
	}
	es, _ := m["errors"].([]any)
	if len(es) == 0 || es[0].(map[string]any)["path"] != "id" {
		t.Errorf("errors %v", m["errors"])
	}
	if got := f.etagNow(t); got != tag {
		t.Errorf("draft changed: %s -> %s", tag, got)
	}
}

// famBlocksSrc has one entity of every family that holds blocks.
const famBlocksSrc = "shared-network sn {\n\tsubnet 198.51.100.0 netmask 255.255.255.0 {\n\t}\n}\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 192.0.2.10 192.0.2.20;\n\t}\n}\n" +
	"host h1 {\n\thardware ethernet 02:00:00:00:00:01;\n\tfixed-address 192.0.2.5;\n}\n" +
	"group \"g\" {\n\tdefault-lease-time 60;\n}\n" +
	"class \"c\" {\n\tmatch if substring (option vendor-class-identifier, 0, 4) = \"Cisc\";\n}\n" +
	"subclass \"c\" \"x\";\n"

// TestBlocksUnderEveryFamily: GET …/blocks answers for the id of every
// family that holds blocks.
func TestBlocksUnderEveryFamily(t *testing.T) {
	f, _ := subnetFixture(t, famBlocksSrc)
	f.srv.RegisterBlocks()
	paths := map[string]string{}
	for _, x := range model.MooringIDs(headModel(t, f)) {
		switch n := x.Item.(type) {
		case *model.Subnet:
			paths["subnet"] = "/v1/subnets/" + n.ID
		case *model.Pool:
			paths["pool"] = "/v1/pools/" + n.ID
		case *model.SharedNetwork:
			paths["shared-network"] = "/v1/shared-networks/" + n.ID
		case *model.Host:
			paths["host"] = "/v1/reservations/" + n.ID
		case *model.Group:
			paths["group"] = "/v1/groups/" + n.ID
		case *model.Class:
			paths["class"] = "/v1/classes/" + n.ID
		case *model.Subclass:
			paths["subclass"] = "/v1/subclasses/" + n.ID
		}
	}
	paths["global"] = "/v1/global"
	if len(paths) != 8 {
		t.Fatalf("fixture lacks a family: %v", paths)
	}
	for fam, p := range paths {
		if w := f.do("GET", p+"/blocks", f.authHdr(), ""); w.Code != 200 {
			t.Errorf("%s: GET %s/blocks: %d %s", fam, p, w.Code, w.Body.String())
		}
	}
}

// TestDefineCallerLabelsNoBlockPrefix: the callers a define's 409 names are
// block ids (and branches of them), without a "block:" prefix.
func TestDefineCallerLabelsNoBlockPrefix(t *testing.T) {
	f, tag := blockFixture(t)
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"define","name":"fn","params":["px"],"body":[{"text":"return px"}]}`)
	if code != 201 {
		t.Fatalf("define: %d %v", code, m)
	}
	def := m["id"].(string)
	code, m, tag = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"call":"known"},
		"elsifs":[{"expr":{"op":"=","left":{"call":"fn","args":[{"string":"a"}]},"right":{"string":"a"}}}]}`)
	if code != 201 {
		t.Fatalf("caller: %d %v", code, m)
	}
	ifID := m["id"].(string)
	code, m, _ = f.bwrite(t, "DELETE", "/v1/blocks/"+def, tag, "")
	msg := errText(m)
	if code != 409 || !strings.Contains(msg, ifID+"/elsif/0") || strings.Contains(msg, "block:") {
		t.Errorf("DELETE define: %d %q", code, msg)
	}
}

// TestNestedCreateBranchText (#211): a nested create that names the text of
// its branch lands in that branch or is refused when the branch at the
// position has another text.
func TestNestedCreateBranchText(t *testing.T) {
	for _, tc := range []struct{ name, block, list, swap, key, textKey string }{
		{"elsif", `{"kind":"if","expr":{"call":"known"},"else":{"body":[]},"elsifs":[
			{"expr":{"op":"=","left":{"option":"host-name"},"right":{"string":"a \"q\" \\ b"}}},{"expr":{"call":"static"}}]}`,
			"elsifs", `{"elsifs":[{"elsif":1},{"elsif":0}]}`, "elsif", "expr_text"},
		// The cases have a statement: a block in an empty one is a 500.
		{"case", `{"kind":"switch","expr":{"option":"host-name"},"cases":[{"value":{"string":"x \"y\" \\ z"},"body":[{"text":"break"}]},{"value":{"string":"b"},"body":[{"text":"break"}]}],"default":{"body":[]}}`,
			"cases", `{"cases":[{"case":1},{"case":0}]}`, "cases", "value_text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := blockFixture(t)
			code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, tc.block)
			if code != 201 {
				t.Fatalf("POST: %d %v", code, m)
			}
			id := m["id"].(string)
			path := "/v1/blocks/" + id + "/blocks"
			text := func(i int) string {
				return f.getJSON(t, "/v1/blocks/"+id)[tc.list].([]any)[i].(map[string]any)[tc.textKey].(string)
			}
			first, second := text(0), text(1)
			body := func(branch, branchText string) string {
				b := map[string]any{"kind": "if", "branch": branch, "expr": map[string]any{"call": "known"}}
				if branchText != "-" {
					b["branch_text"] = branchText
				}
				raw, _ := json.Marshal(b)
				return string(raw)
			}

			code, m, _ = f.bwrite(t, "POST", path, tag, body(tc.key+"/0", second))
			if got := strings.Join(errPaths(m), ","); code != 409 || got != "branch_text branch_changed" {
				t.Errorf("other text: %d %v", code, m)
			}
			f.unchanged(t, tag)
			if code, m, _ = f.bwrite(t, "POST", path, tag, body(tc.key+"/2", first)); code != 422 || strings.Join(errPaths(m), ",") != "branch unknown_branch" {
				t.Errorf("no such index: %d %v", code, m)
			}
			for _, branch := range []string{"", "else", "default", "-"} {
				b := body(branch, first)
				if branch == "-" {
					b = strings.Replace(b, `"branch":"-",`, "", 1)
				}
				code, m, _ = f.bwrite(t, "POST", path, tag, b)
				if code != 400 || strings.Join(errPaths(m), ",") != "branch_text invalid_value" {
					t.Errorf("branch %q: %d %v", branch, code, m)
				}
			}
			top := `{"kind":"if","expr":{"call":"known"},"branch_text":"known"}`
			if code, m, _ = f.bwrite(t, "POST", "/v1/global/blocks", tag, top); code != 400 || strings.Join(errPaths(m), ",") != "branch_text read_only" {
				t.Errorf("top-level: %d %v", code, m)
			}
			if code, m, _ = f.bwrite(t, "PATCH", "/v1/blocks/"+id, tag, `{"branch_text":"known"}`); code != 400 || strings.Join(errPaths(m), ",") != "branch_text read_only" {
				t.Errorf("PATCH: %d %v", code, m)
			}
			f.unchanged(t, tag)

			step := `{"method":"POST","path":"` + path + `","body":` + body(tc.key+"/0", first) + `}`
			swapped := `[{"method":"PATCH","path":"/v1/blocks/` + id + `","body":` + tc.swap + `},` + step + `]`
			code, m, _ = f.batch(t, tag, swapped)
			if got := strings.Join(errPaths(m), ","); code != 409 || !strings.Contains(got, "branch_changed") {
				t.Errorf("batch swapped: %d %v", code, m)
			}
			w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+swapped+`}`, "If-Match", tag)
			if w.Code != 409 || !strings.Contains(w.Body.String(), "branch_changed") {
				t.Errorf("dry swapped: %d %s", w.Code, w.Body.String())
			}
			w = f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":[`+step+`]}`, "If-Match", tag)
			if w.Code != 200 {
				t.Errorf("dry unswapped: %d %s", w.Code, w.Body.String())
			}
			f.unchanged(t, tag)
			if code, m, _ = f.batch(t, tag, `[`+step+`]`); code != 200 {
				t.Errorf("batch unswapped: %d %v", code, m)
			}
			tag = f.etagNow(t)

			// The text just read, and no text at all, both land in the branch.
			for _, tx := range []string{second, "-"} {
				code, m, tag = f.bwrite(t, "POST", path, tag, body(tc.key+"/1", tx))
				if code != 201 || m["parent"] != id+"/"+tc.key+"/1" {
					t.Errorf("text %q: %d %v", tx, code, m)
				}
			}
		})
	}
}
