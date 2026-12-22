package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const defSrc = "option space corp code width 2;\noption corp.foo code 1 = text;\noption corp.num code 2 = unsigned integer 8;\n" +
	"option site-code code 224 = unsigned integer 8;\noption corp.num 7;\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\toption corp.foo \"x\";\n}\n"

func defFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, defSrc)
	f.srv.RegisterOptionDefs()
	return f, tag
}

func TestOptionDefsListAndGet(t *testing.T) {
	f, _ := defFixture(t)
	m := decodeObject(t, f.do("GET", "/v1/option-spaces", f.authHdr(), ""))
	sp, _ := m["option_spaces"].([]any)
	if len(sp) != 1 || sp[0].(map[string]any)["name"] != "corp" || sp[0].(map[string]any)["code_width"] != float64(2) {
		t.Fatalf("spaces: %v", m)
	}
	w := f.do("GET", f.at(t, "/v1/option-spaces/{option-space:corp}"), f.authHdr(), "")
	m = decodeObject(t, w)
	if w.Code != 200 || m["name"] != "corp" || m["length_width"] != float64(1) || w.Header().Get("ETag") == "" {
		t.Fatalf("space: %d %v", w.Code, m)
	}
	m = decodeObject(t, f.do("GET", "/v1/option-definitions", f.authHdr(), ""))
	if l, _ := m["option_definitions"].([]any); len(l) != 3 {
		t.Fatalf("defs: %v", m)
	}
	w = f.do("GET", f.at(t, "/v1/option-definitions/{option-definition:corp.num}"), f.authHdr(), "")
	m = decodeObject(t, w)
	if w.Code != 200 || m["key"] != "corp.num" || m["space"] != "corp" || m["name"] != "num" || m["code"] != float64(2) || m["format"] != "unsigned integer 8" {
		t.Fatalf("def: %d %v", w.Code, m)
	}
	m = decodeObject(t, f.do("GET", f.at(t, "/v1/option-definitions/{option-definition:dhcp.site-code}"), f.authHdr(), ""))
	if m["key"] != "dhcp.site-code" || m["space"] != "dhcp" {
		t.Errorf("dhcp def: %v", m)
	}
	for _, p := range []string{"/v1/option-spaces/{none:option-space}", "/v1/option-definitions/{none:option-definition}", "/v1/option-definitions/{none:option-definition}"} {
		if w := f.do("GET", f.at(t, p), f.authHdr(), ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestOptionSpacePostPatchDelete(t *testing.T) {
	f, tag := defFixture(t)
	w := f.do("POST", "/v1/option-spaces", f.authHdr(), `{"name":"acme","code_width":2,"length_width":2}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 201 || m["name"] != "acme" || w.Header().Get("Location") != "/v1/option-spaces/"+m["id"].(string) {
		t.Fatalf("post: %d %s", w.Code, w.Body.String())
	}
	out := rendered(t, f)
	if i, j := strings.Index(out, "option space corp"), strings.Index(out, "option space acme code width 2 length width 2;"); j < i || strings.Index(out, "option corp.foo") < j {
		t.Errorf("space not after the last space:\n%s", out)
	}
	tag = w.Header().Get("ETag")
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/v1/option-spaces", `{"name":"acme"}`, 409},
		{"POST", "/v1/option-spaces", `{"name":"dhcp"}`, 422},
		{"POST", "/v1/option-spaces", `{}`, 400},
		{"POST", "/v1/option-spaces", `{"name":"x y"}`, 422},
		{"POST", "/v1/option-spaces", `{"name":"x","code_width":3}`, 422},
		{"POST", "/v1/option-spaces", `{"name":"x","length_width":4}`, 422},
		{"POST", "/v1/option-spaces", `{"name":"x","hash_size":-1}`, 400},
		{"POST", "/v1/option-spaces", `{"name":"x","comments":["# c"]}`, 400},
		{"POST", "/v1/option-spaces", `{"name":"x","bogus":1}`, 400},
		{"PATCH", "/v1/option-spaces/{option-space:acme}", `{"name":"other"}`, 400},
		{"PATCH", "/v1/option-spaces/{option-space:acme}", `{"comments":[]}`, 400},
		{"PATCH", "/v1/option-spaces/{option-space:acme}", `{"code_width":3}`, 422},
		{"PATCH", "/v1/option-spaces/{none:option-space}", `{"code_width":2}`, 404},
		{"DELETE", "/v1/option-spaces/{none:option-space}", ``, 404},
		{"DELETE", "/v1/option-spaces/{option-space:corp}", ``, 409},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	if w := f.do("DELETE", f.at(t, "/v1/option-spaces/{option-space:corp}"), f.authHdr(), "", "If-Match", tag); !strings.Contains(w.Body.String(), "corp.foo") {
		t.Errorf("409 does not name the definitions: %s", w.Body.String())
	}
	w = f.do("PATCH", f.at(t, "/v1/option-spaces/{option-space:acme}"), f.authHdr(), `{"code_width":4,"hash_size":9}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["code_width"] != float64(4) || m["hash_size"] != float64(9) || m["length_width"] != float64(2) || !strings.Contains(rendered(t, f), "option space acme code width 4 length width 2 hash size 9;") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	w = f.do("DELETE", f.at(t, "/v1/option-spaces/{option-space:acme}"), f.authHdr(), "", "If-Match", w.Header().Get("ETag"))
	if w.Code != 200 || strings.Contains(rendered(t, f), "acme") {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
}

func TestOptionDefinitionPostPatchDelete(t *testing.T) {
	f, tag := defFixture(t)
	w := f.do("POST", "/v1/option-definitions", f.authHdr(), `{"space":"corp","name":"extra","code":3,"format":"array of ip-address"}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 201 || m["key"] != "corp.extra" || m["format"] != "array of ip-address" || w.Header().Get("Location") != "/v1/option-definitions/"+m["id"].(string) {
		t.Fatalf("post: %d %s", w.Code, w.Body.String())
	}
	out := rendered(t, f)
	if i := strings.Index(out, "option corp.extra code 3 = array of ip-address;"); i < strings.Index(out, "option site-code") || i > strings.Index(out, "option corp.num 7") {
		t.Errorf("definition not after the last one:\n%s", out)
	}
	tag = w.Header().Get("ETag")
	// A definition in the dhcp space, the space omitted.
	w = f.do("POST", "/v1/option-definitions", f.authHdr(), `{"name":"other-code","code":225,"format":"text"}`, "If-Match", tag)
	if m = decodeObject(t, w); w.Code != 201 || m["key"] != "dhcp.other-code" || !strings.Contains(rendered(t, f), "option other-code code 225 = text;") {
		t.Fatalf("dhcp post: %d %s", w.Code, w.Body.String())
	}
	tag = w.Header().Get("ETag")
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"foo","code":9,"format":"text"}`, 409},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"dup","code":1,"format":"text"}`, 422},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"big","code":70000,"format":"text"}`, 422},
		{"POST", "/v1/option-definitions", `{"space":"nospace","name":"a","code":1,"format":"text"}`, 422},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","code":5,"format":"bogus type"}`, 422},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","code":5,"format":"text; option x"}`, 422},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a b","code":5,"format":"text"}`, 422},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","format":"text"}`, 400},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","code":5}`, 400},
		{"POST", "/v1/option-definitions", `{"space":"corp","code":5,"format":"text"}`, 400},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","code":-5,"format":"text"}`, 400},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","code":5,"format":"text","comments":[]}`, 400},
		{"POST", "/v1/option-definitions", `{"space":"corp","name":"a","code":5,"format":"text","key":"x"}`, 400},
		{"PATCH", "/v1/option-definitions/{option-definition:corp.extra}", `{"name":"z"}`, 400},
		{"PATCH", "/v1/option-definitions/{option-definition:corp.extra}", `{"space":"dhcp"}`, 400},
		{"PATCH", "/v1/option-definitions/{option-definition:corp.extra}", `{"code":1}`, 422},
		{"PATCH", "/v1/option-definitions/{none:option-definition}", `{"code":8}`, 404},
		{"DELETE", "/v1/option-definitions/{none:option-definition}", ``, 404},
		// Still used by an option of the subnet.
		{"DELETE", "/v1/option-definitions/{option-definition:corp.foo}", ``, 409},
		// The existing value "x" is not an integer.
		{"PATCH", "/v1/option-definitions/{option-definition:corp.foo}", `{"format":"unsigned integer 8"}`, 422},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	if w := f.do("DELETE", f.at(t, "/v1/option-definitions/{option-definition:corp.foo}"), f.authHdr(), "", "If-Match", tag); !strings.Contains(w.Body.String(), "Subnet") {
		t.Errorf("409 does not name the user: %s", w.Body.String())
	}
	// A change every use still parses under, and a code change.
	w = f.do("PATCH", f.at(t, "/v1/option-definitions/{option-definition:corp.foo}"), f.authHdr(), `{"format":"string","code":5}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["code"] != float64(5) || m["format"] != "string" || !strings.Contains(rendered(t, f), "option corp.foo code 5 = string;") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	w = f.do("DELETE", f.at(t, "/v1/option-definitions/{option-definition:corp.extra}"), f.authHdr(), "", "If-Match", w.Header().Get("ETag"))
	if w.Code != 200 || strings.Contains(rendered(t, f), "corp.extra") {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("DELETE", f.at(t, "/v1/option-definitions/{none:option-definition}"), f.authHdr(), "", "If-Match", w.Header().Get("ETag")); w.Code != http.StatusNotFound {
		t.Errorf("second delete: %d", w.Code)
	}
}

// TestOptionDefsBatch: the deletes a lone request refuses succeed in one
// batch, and a space with its definitions is created in one.
func TestOptionDefsBatch(t *testing.T) {
	f, tag := defFixture(t)
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/subnets/{subnet:10.0.0.0_24}/options/corp.foo"},
		{"method":"DELETE","path":"/v1/global/options/corp.num"},
		{"method":"DELETE","path":"/v1/option-definitions/{option-definition:corp.foo}"},
		{"method":"DELETE","path":"/v1/option-definitions/{option-definition:corp.num}"},
		{"method":"DELETE","path":"/v1/option-spaces/{option-space:corp}"}]`))
	if out := rendered(t, f); code != 200 || strings.Contains(out, "corp") {
		t.Fatalf("deletes: %d %s\n%s", code, body, out)
	}
	tag = f.etagNow(t)
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/option-definitions","body":{"space":"n","name":"a","code":1,"format":"text"}},
		{"method":"POST","path":"/v1/option-spaces","body":{"name":"n"}},
		{"method":"POST","path":"/v1/option-definitions","body":{"space":"n","name":"b","code":2,"format":"text"}}]`))
	out := rendered(t, f)
	if i := strings.Index(out, "option space n code width 1 length width 1;"); code != 200 || i < 0 || i > strings.Index(out, "option n.a code 1") || i > strings.Index(out, "option n.b code 2") {
		t.Fatalf("creates: %d %s\n%s", code, body, out)
	}
	tag = f.etagNow(t)
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"PATCH","path":"/v1/option-spaces/{option-space:n}","body":{"hash_size":5}},
		{"method":"PATCH","path":"/v1/option-spaces/{option-space:n}","body":{"hash_size":6}}]`))
	if code < 400 || !strings.Contains(string(body), codeBatchTwice) {
		t.Errorf("twice: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

// TestPlaceDefinition: a definition goes before the first top-level item
// that uses it, else after the last definition or space; a space before the
// first definition in it, else after the last space.
func TestPlaceDefinition(t *testing.T) {
	use := &model.Subnet{Body: []model.SubnetItem{&model.Option{Op: "option", Space: "v", Name: "a"}}}
	other := &model.Param{Name: "x"}
	g := &model.Global{Body: []model.GlobalItem{other, &model.OptionSpace{Name: "v"}, other, use}}
	placeDefinition(g, &model.OptionDefinition{Space: "v", Name: "a", Code: 1, Format: "t"})
	if _, ok := g.Body[3].(*model.OptionDefinition); !ok || g.Body[4] != model.GlobalItem(use) {
		t.Errorf("before the first use: %v", g.Body)
	}
	placeDefinition(g, &model.OptionDefinition{Space: "v", Name: "b", Code: 2, Format: "t"})
	if d, ok := g.Body[4].(*model.OptionDefinition); !ok || d.Name != "b" {
		t.Errorf("after the last definition: %v", g.Body)
	}
	placeSpace(g, &model.OptionSpace{Name: "w"})
	if s, ok := g.Body[2].(*model.OptionSpace); !ok || s.Name != "w" {
		t.Errorf("space after the last space: %v", g.Body)
	}
	g = &model.Global{Body: []model.GlobalItem{other, &model.OptionDefinition{Space: "q", Name: "a", Code: 1, Format: "t"}}}
	placeSpace(g, &model.OptionSpace{Name: "q"})
	if _, ok := g.Body[1].(*model.OptionSpace); !ok {
		t.Errorf("space before its first definition: %v", g.Body)
	}
}

// customFixture is scopeSrc with the option definition routes.
func customFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, scopeSrc)
	f.srv.RegisterOptionDefs()
	return f, tag
}

// customDefs defines local.foo (code 200, text) as two batch operations.
const customDefs = `{"method":"POST","path":"/v1/option-spaces","body":{"name":"local"}},
	{"method":"POST","path":"/v1/option-definitions","body":{"space":"local","name":"foo","code":200,"format":"text"}}`

// customSets set local.foo at global, subnet and host level, and through a
// whole-list PATCH of the host.
const customSets = `{"method":"PUT","path":"/v1/global/options/local.foo","body":{"value":"\"g\""}},
	{"method":"PUT","path":"/v1/subnets/{subnet:192.0.2.0_24}/options/local.foo","body":{"value":"\"s\""}},
	{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"options":[{"op":"option","name":"local.foo","value":"\"h\""}]}}`

// TestCustomOptionWritable pins D4: an option defined through the API is
// set through the options routes, after the definition or later in the
// same batch; an option nothing defines is still a 422.
func TestCustomOptionWritable(t *testing.T) {
	want := []string{"option local.foo \"g\";", "\toption local.foo \"s\";", "option local.foo \"h\";"}
	check := func(t *testing.T, f *fixture) {
		t.Helper()
		out := rendered(t, f)
		for _, s := range want {
			if !strings.Contains(out, s) {
				t.Errorf("missing %q:\n%s", s, out)
			}
		}
	}
	t.Run("separate", func(t *testing.T) {
		f, tag := customFixture(t)
		if code, _, body := f.batch(t, tag, f.at(t, "["+customDefs+"]")); code != 200 {
			t.Fatalf("define: %d %s", code, body)
		}
		tag = f.etagNow(t)
		for _, tc := range []struct{ method, path, body string }{
			{"PUT", "/v1/global/options/local.foo", `{"value":"\"g\""}`},
			{"PUT", "/v1/subnets/{subnet:192.0.2.0_24}/options/local.foo", `{"value":"\"s\""}`},
			{"PUT", "/v1/reservations/{host:a}/options/local.foo", `{"value":"\"h\""}`},
		} {
			w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
			if w.Code != 200 {
				t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
			}
			tag = w.Header().Get("ETag")
		}
		check(t, f)
		// The definition is now in use: DELETE names the users.
		w := f.do("DELETE", f.at(t, "/v1/option-definitions/{option-definition:local.foo}"), f.authHdr(), "", "If-Match", tag)
		if w.Code != 409 || !strings.Contains(w.Body.String(), "Global") {
			t.Errorf("delete in use: %d %s", w.Code, w.Body.String())
		}
	})
	t.Run("one batch", func(t *testing.T) {
		f, tag := customFixture(t)
		if code, _, body := f.batch(t, tag, f.at(t, "["+customDefs+","+customSets+"]")); code != 200 {
			t.Fatalf("batch: %d %s", code, body)
		}
		check(t, f)
	})
	t.Run("global patch list", func(t *testing.T) {
		f, tag := customFixture(t)
		code, _, body := f.batch(t, tag, f.at(t, "["+customDefs+`,{"method":"PATCH","path":"/v1/global","body":{"options":[{"op":"option","name":"local.foo","value":"\"g\""}]}}]`))
		if code != 200 || !strings.Contains(rendered(t, f), "option local.foo \"g\";") {
			t.Fatalf("patch: %d %s", code, body)
		}
	})
	t.Run("set before definition", func(t *testing.T) {
		f, tag := customFixture(t)
		code, _, body := f.batch(t, tag, f.at(t, "["+customSets+","+customDefs+"]"))
		if code != 422 || !strings.Contains(string(body), `"operations[0]`) {
			t.Errorf("got %d %s", code, body)
		}
		f.unchanged(t, tag)
	})
	t.Run("unknown", func(t *testing.T) {
		f, tag := customFixture(t)
		for _, tc := range []struct{ method, path, body string }{
			{"PUT", "/v1/global/options/local.foo", `{"value":"\"g\""}`},
			{"PUT", "/v1/subnets/{subnet:192.0.2.0_24}/options/local.foo", `{"value":"\"s\""}`},
			{"PUT", "/v1/reservations/{host:a}/options/local.foo", `{"value":"\"h\""}`},
			{"PATCH", "/v1/reservations/{host:a}", `{"options":[{"op":"option","name":"local.foo","value":"\"h\""}]}`},
			{"PUT", "/v1/global/options/no-such-option", `{"value":"1"}`},
		} {
			if w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag); w.Code != 422 {
				t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
			}
			f.unchanged(t, tag)
		}
	})
	t.Run("wrong value for definition", func(t *testing.T) {
		f, tag := customFixture(t)
		code, _, body := f.batch(t, tag, f.at(t, "["+customDefs+`,{"method":"PUT","path":"/v1/global/options/local.foo","body":{"value":"1 2"}}]`))
		if code != 422 {
			t.Errorf("got %d %s", code, body)
		}
		f.unchanged(t, tag)
	})
}

// usesSrc uses each corp definition in one place the region walk alone
// misses: an elsif and an else branch, an if and an elsif condition, a
// class expression and a config-option inside an on block.
const usesSrc = "option space corp;\n" +
	"option corp.inelsif code 1 = text;\noption corp.inelse code 2 = text;\noption corp.ifcond code 3 = text;\n" +
	"option corp.elsifcond code 4 = text;\noption corp.classexpr code 5 = text;\noption corp.cfgopt code 6 = text;\n" +
	"option corp.unused code 7 = text;\n" +
	"class \"c\" {\n\tmatch if option corp.classexpr = \"q\";\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n" +
	"\tif option corp.ifcond = \"a\" {\n\t\toption domain-name \"a\";\n" +
	"\t} elsif option corp.elsifcond = \"b\" {\n\t\toption corp.inelsif \"y\";\n" +
	"\t} else {\n\t\toption corp.inelse \"z\";\n\t}\n" +
	"\ton commit {\n\t\tset v = config-option corp.cfgopt;\n\t}\n" +
	"}\n"

// TestDefinitionUsesEverywhere pins D4: a definition used in a branch or an
// expression is not deleted; the 409 names the region of the use.
func TestDefinitionUsesEverywhere(t *testing.T) {
	f, tag := subnetFixture(t, usesSrc)
	f.srv.RegisterOptionDefs()
	for key, region := range map[string]string{
		"corp.inelsif":   "Elsif#0",
		"corp.inelse":    "Else",
		"corp.ifcond":    "Subnet",
		"corp.elsifcond": "Elsif#0",
		"corp.classexpr": "Class(c class)#0 (1)",
		"corp.cfgopt":    "On",
	} {
		w := f.do("DELETE", f.at(t, "/v1/option-definitions/{option-definition:"+key+"}"), f.authHdr(), "", "If-Match", tag)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), region) {
			t.Errorf("%s: %d %s", key, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	if w := f.do("DELETE", f.at(t, "/v1/option-definitions/{option-definition:corp.unused}"), f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Errorf("unused: %d %s", w.Code, w.Body.String())
	}
}

// TestPlaceDefinitionBeforeExpressionUse: a new definition goes before the
// first top-level item that names it in an expression or a branch.
func TestPlaceDefinitionBeforeExpressionUse(t *testing.T) {
	for _, src := range []string{
		"if option corp.late = \"a\" { }\n",
		"if exists host-name { } elsif exists host-name { } else { option corp.late \"x\"; }\n",
	} {
		m, _, err := model.FromFileNoSemantic("option space corp;\noption corp.late code 9 = text;\n" + src)
		if err != nil {
			t.Fatal(err)
		}
		g := m.Global
		d := g.Body[1].(*model.OptionDefinition)
		g.Body = slices.Delete(g.Body, 1, 2)
		g.Body = append(g.Body, &model.OptionSpace{Name: "other"})
		placeDefinition(g, d)
		if g.Body[1] != model.GlobalItem(d) {
			t.Errorf("%q: placed at %v", src, slices.Index(g.Body, model.GlobalItem(d)))
		}
	}
}

// A global custom option goes after the last top-level option and after its
// definition: in a file whose options precede its definitions, it must not
// land above the definition (that would not re-import).
func TestGlobalCustomOptionAfterDefinition(t *testing.T) {
	src := "option domain-name \"example.net\";\noption space corp code width 2;\noption corp.foo code 1 = text;\n" +
		"option site-code code 224 = unsigned integer 8;\nsubnet 10.0.0.0 netmask 255.255.255.0 {\n}\n"
	f, tag := subnetFixture(t, src)
	for _, tc := range []struct{ name, value, want string }{
		{"corp.foo", `"x"`, "option corp.foo \"x\";"},
		{"site-code", "7", "option site-code 7;"},
	} {
		w := f.do("PUT", "/v1/global/options/"+tc.name, f.authHdr(), `{"value":`+strconv.Quote(tc.value)+`}`, "If-Match", tag)
		if w.Code != 200 {
			t.Fatalf("put %s: %d %s", tc.name, w.Code, w.Body.String())
		}
		tag = w.Header().Get("ETag")
		out := rendered(t, f)
		if !strings.Contains(out, tc.want) {
			t.Fatalf("missing %q:\n%s", tc.want, out)
		}
	}
	// PATCH /v1/global with a new custom option in its list places it the same way.
	g, _ := subnetFixture(t, src)
	w := g.do("PATCH", "/v1/global", g.authHdr(), `{"options":[{"op":"option","name":"domain-name","value":"\"example.net\""},{"op":"option","name":"corp.foo","value":"\"y\""}]}`,
		"If-Match", g.etagNow(t))
	if w.Code != 200 || !strings.Contains(rendered(t, g), "option corp.foo \"y\";") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	m := headModel(t, f)
	idx := func(f func(model.GlobalItem) bool) int { return slices.IndexFunc(m.Global.Body, f) }
	def := idx(func(it model.GlobalItem) bool { d, ok := it.(*model.OptionDefinition); return ok && d.Name == "foo" })
	opt := idx(func(it model.GlobalItem) bool { o, ok := it.(*model.Option); return ok && o.Name == "foo" })
	if def < 0 || opt < def {
		t.Fatalf("option at %d, definition at %d", opt, def)
	}
}

// TestCustomOptionOnPool pins B-006: a custom option is settable, listed and
// deletable on a pool, also inside the batch that defines it.
func TestCustomOptionOnPool(t *testing.T) {
	const rng = "192.0.2.50-192.0.2.60"
	const pool = "/v1/pools/{pool:192.0.2.0_24/" + rng + "}"
	addPool := `{"method":"POST","path":"/v1/pools","body":{"subnet":"{subnet:192.0.2.0_24}","ranges":[{"low":"192.0.2.50","high":"192.0.2.60"}]}}`
	setOpt := `{"method":"PUT","path":"` + pool + `/options/local.foo","body":{"value":"\"p\""}}`
	const want = "option local.foo \"p\";"
	t.Run("separate", func(t *testing.T) {
		f, tag := customFixture(t)
		if code, _, body := f.batch(t, tag, f.at(t, "["+customDefs+","+addPool+"]")); code != 200 {
			t.Fatalf("define: %d %s", code, body)
		}
		tag = f.etagNow(t)
		w := f.do("PUT", f.at(t, pool+"/options/local.foo"), f.authHdr(), `{"value":"\"p\""}`, "If-Match", tag)
		if w.Code != 200 {
			t.Fatalf("put: %d %s", w.Code, w.Body.String())
		}
		tag = w.Header().Get("ETag")
		out := rendered(t, f)
		i := strings.Index(out, "range 192.0.2.50 192.0.2.60")
		if j := strings.Index(out, want); i < 0 || j < i {
			t.Errorf("option not inside the pool:\n%s", out)
		}
		if g := f.do("GET", f.at(t, pool), f.authHdr(), ""); g.Code != 200 || !strings.Contains(g.Body.String(), `"space":"local","name":"foo","op":"option","value":"\"p\""`) {
			t.Errorf("get: %d %s", g.Code, g.Body.String())
		}
		if d := f.do("DELETE", f.at(t, pool+"/options/local.foo"), f.authHdr(), "", "If-Match", tag); d.Code != 200 {
			t.Errorf("delete: %d %s", d.Code, d.Body.String())
		}
	})
	t.Run("one batch", func(t *testing.T) {
		f, tag := customFixture(t)
		// A pool added and set in one batch is set_twice; add it first.
		if code, _, body := f.batch(t, tag, f.at(t, "["+addPool+"]")); code != 200 {
			t.Fatalf("pool: %d %s", code, body)
		}
		if code, _, body := f.batch(t, f.etagNow(t), f.at(t, "["+customDefs+","+setOpt+"]")); code != 200 {
			t.Fatalf("batch: %d %s", code, body)
		}
		if !strings.Contains(rendered(t, f), want) {
			t.Errorf("missing %q", want)
		}
	})
}

// TestCustomOptionInExpressions pins B-002: statements and blocks that name
// a custom option are accepted in the batch that defines it. POST
// /v1/global/statements with "set v = option local.foo" is NOT covered: it
// answers 422 invalid_statement (B-002 confirmed, left unfixed in this task).
func TestCustomOptionInExpressions(t *testing.T) {
	ifBlock := `{"kind":"if","expr":{"op":"=","left":{"option":"local.foo"},"right":{"string":"a"}},"body":[{"text":"default-lease-time 600"}]}`
	for _, tc := range []struct{ name, op, want string }{
		{"global if", `{"method":"POST","path":"/v1/global/blocks","body":` + ifBlock + `}`, `if option local.foo = "a"`},
		{"subnet if", `{"method":"POST","path":"/v1/subnets/{subnet:192.0.2.0_24}/blocks","body":` + ifBlock + `}`, `if option local.foo = "a"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := customFixture(t)
			f.srv.RegisterGroups()
			f.srv.RegisterComments()
			f.srv.RegisterBlocks()
			code, _, body := f.batch(t, tag, f.at(t, "["+customDefs+","+tc.op+"]"))
			if code != 200 {
				t.Fatalf("batch: %d %s", code, body)
			}
			if out := rendered(t, f); !strings.Contains(out, tc.want) {
				t.Errorf("missing %q:\n%s", tc.want, out)
			}
		})
	}
}

func TestDefListBySpace(t *testing.T) {
	f, _ := subnetFixture(t, defSrc+"option space other code width 1;\noption other.bar code 1 = text;\n")
	f.srv.RegisterOptionDefs()
	m := decodeObject(t, f.do("GET", "/v1/option-spaces", f.authHdr(), ""))
	ids := map[string]string{}
	for _, x := range m["option_spaces"].([]any) {
		sp := x.(map[string]any)
		ids[sp["name"].(string)] = sp["id"].(string)
	}
	keys := func(w *httptest.ResponseRecorder) ([]string, any) {
		m := decodeObject(t, w)
		var ks []string
		for _, x := range m["option_definitions"].([]any) {
			ks = append(ks, x.(map[string]any)["key"].(string))
		}
		return ks, m["page"].(map[string]any)["total"]
	}
	if w := f.do("GET", "/v1/option-definitions?space="+ids["corp"], f.authHdr(), ""); w.Code != 200 {
		t.Fatalf("corp: %d", w.Code)
	} else if ks, _ := keys(w); !slices.Equal(ks, []string{"corp.foo", "corp.num"}) {
		t.Errorf("corp keys: %v", ks)
	}
	w := f.do("GET", "/v1/option-definitions?space="+ids["other"], f.authHdr(), "")
	if ks, _ := keys(w); !slices.Equal(ks, []string{"other.bar"}) {
		t.Errorf("other keys: %v", ks)
	}
	w = f.do("GET", "/v1/option-definitions?space=option-space=01a24152-7c3e-7a10-9f2b-5d8e1c0ac1a5", f.authHdr(), "")
	if ks, total := keys(w); w.Code != 200 || len(ks) != 0 || total != float64(0) {
		t.Errorf("unknown: %d %v %v", w.Code, ks, total)
	}
	for _, q := range []string{"bogus", "host=01a24152-7c3e-7a10-9f2b-5d8e1c0ac1a5"} {
		if w := f.do("GET", "/v1/option-definitions?space="+q, f.authHdr(), ""); w.Code != 400 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
}
