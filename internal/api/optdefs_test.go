package api

import (
	"net/http"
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
	w := f.do("GET", "/v1/option-spaces/corp", f.authHdr(), "")
	m = decodeObject(t, w)
	if w.Code != 200 || m["name"] != "corp" || m["length_width"] != float64(1) || w.Header().Get("ETag") == "" {
		t.Fatalf("space: %d %v", w.Code, m)
	}
	m = decodeObject(t, f.do("GET", "/v1/option-definitions", f.authHdr(), ""))
	if l, _ := m["option_definitions"].([]any); len(l) != 3 {
		t.Fatalf("defs: %v", m)
	}
	w = f.do("GET", "/v1/option-definitions/corp.num", f.authHdr(), "")
	m = decodeObject(t, w)
	if w.Code != 200 || m["key"] != "corp.num" || m["space"] != "corp" || m["name"] != "num" || m["code"] != float64(2) || m["format"] != "unsigned integer 8" {
		t.Fatalf("def: %d %v", w.Code, m)
	}
	m = decodeObject(t, f.do("GET", "/v1/option-definitions/dhcp.site-code", f.authHdr(), ""))
	if m["key"] != "dhcp.site-code" || m["space"] != "dhcp" {
		t.Errorf("dhcp def: %v", m)
	}
	for _, p := range []string{"/v1/option-spaces/nope", "/v1/option-definitions/corp.nope", "/v1/option-definitions/nodot"} {
		if w := f.do("GET", p, f.authHdr(), ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

func TestOptionSpacePostPatchDelete(t *testing.T) {
	f, tag := defFixture(t)
	w := f.do("POST", "/v1/option-spaces", f.authHdr(), `{"name":"acme","code_width":2,"length_width":2}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 201 || m["name"] != "acme" || w.Header().Get("Location") != "/v1/option-spaces/acme" {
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
		{"PATCH", "/v1/option-spaces/acme", `{"name":"other"}`, 400},
		{"PATCH", "/v1/option-spaces/acme", `{"comments":[]}`, 400},
		{"PATCH", "/v1/option-spaces/acme", `{"code_width":3}`, 422},
		{"PATCH", "/v1/option-spaces/nope", `{"code_width":2}`, 404},
		{"DELETE", "/v1/option-spaces/nope", ``, 404},
		{"DELETE", "/v1/option-spaces/corp", ``, 409},
	} {
		w := f.do(tc.method, tc.path, f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	if w := f.do("DELETE", "/v1/option-spaces/corp", f.authHdr(), "", "If-Match", tag); !strings.Contains(w.Body.String(), "corp.foo") {
		t.Errorf("409 does not name the definitions: %s", w.Body.String())
	}
	w = f.do("PATCH", "/v1/option-spaces/acme", f.authHdr(), `{"code_width":4,"hash_size":9}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["code_width"] != float64(4) || m["hash_size"] != float64(9) || m["length_width"] != float64(2) || !strings.Contains(rendered(t, f), "option space acme code width 4 length width 2 hash size 9;") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	w = f.do("DELETE", "/v1/option-spaces/acme", f.authHdr(), "", "If-Match", w.Header().Get("ETag"))
	if w.Code != 200 || strings.Contains(rendered(t, f), "acme") {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
}

func TestOptionDefinitionPostPatchDelete(t *testing.T) {
	f, tag := defFixture(t)
	w := f.do("POST", "/v1/option-definitions", f.authHdr(), `{"space":"corp","name":"extra","code":3,"format":"array of ip-address"}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 201 || m["key"] != "corp.extra" || m["format"] != "array of ip-address" || w.Header().Get("Location") != "/v1/option-definitions/corp.extra" {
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
		{"PATCH", "/v1/option-definitions/corp.extra", `{"name":"z"}`, 400},
		{"PATCH", "/v1/option-definitions/corp.extra", `{"space":"dhcp"}`, 400},
		{"PATCH", "/v1/option-definitions/corp.extra", `{"code":1}`, 422},
		{"PATCH", "/v1/option-definitions/corp.nope", `{"code":8}`, 404},
		{"DELETE", "/v1/option-definitions/corp.nope", ``, 404},
		// Still used by an option of the subnet.
		{"DELETE", "/v1/option-definitions/corp.foo", ``, 409},
		// The existing value "x" is not an integer.
		{"PATCH", "/v1/option-definitions/corp.foo", `{"format":"unsigned integer 8"}`, 422},
	} {
		w := f.do(tc.method, tc.path, f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	if w := f.do("DELETE", "/v1/option-definitions/corp.foo", f.authHdr(), "", "If-Match", tag); !strings.Contains(w.Body.String(), "Subnet") {
		t.Errorf("409 does not name the user: %s", w.Body.String())
	}
	// A change every use still parses under, and a code change.
	w = f.do("PATCH", "/v1/option-definitions/corp.foo", f.authHdr(), `{"format":"string","code":5}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["code"] != float64(5) || m["format"] != "string" || !strings.Contains(rendered(t, f), "option corp.foo code 5 = string;") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	w = f.do("DELETE", "/v1/option-definitions/corp.extra", f.authHdr(), "", "If-Match", w.Header().Get("ETag"))
	if w.Code != 200 || strings.Contains(rendered(t, f), "corp.extra") {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("DELETE", "/v1/option-definitions/corp.extra", f.authHdr(), "", "If-Match", w.Header().Get("ETag")); w.Code != http.StatusNotFound {
		t.Errorf("second delete: %d", w.Code)
	}
}

// TestOptionDefsBatch: the deletes a lone request refuses succeed in one
// batch, and a space with its definitions is created in one.
func TestOptionDefsBatch(t *testing.T) {
	f, tag := defFixture(t)
	code, _, body := f.batch(t, tag, `[{"method":"DELETE","path":"/v1/subnets/10.0.0.0_24/options/corp.foo"},
		{"method":"DELETE","path":"/v1/global/options/corp.num"},
		{"method":"DELETE","path":"/v1/option-definitions/corp.foo"},
		{"method":"DELETE","path":"/v1/option-definitions/corp.num"},
		{"method":"DELETE","path":"/v1/option-spaces/corp"}]`)
	if out := rendered(t, f); code != 200 || strings.Contains(out, "corp") {
		t.Fatalf("deletes: %d %s\n%s", code, body, out)
	}
	tag = f.etagNow(t)
	code, _, body = f.batch(t, tag, `[{"method":"POST","path":"/v1/option-definitions","body":{"space":"n","name":"a","code":1,"format":"text"}},
		{"method":"POST","path":"/v1/option-spaces","body":{"name":"n"}},
		{"method":"POST","path":"/v1/option-definitions","body":{"space":"n","name":"b","code":2,"format":"text"}}]`)
	out := rendered(t, f)
	if i := strings.Index(out, "option space n code width 1 length width 1;"); code != 200 || i < 0 || i > strings.Index(out, "option n.a code 1") || i > strings.Index(out, "option n.b code 2") {
		t.Fatalf("creates: %d %s\n%s", code, body, out)
	}
	tag = f.etagNow(t)
	code, _, body = f.batch(t, tag, `[{"method":"PATCH","path":"/v1/option-spaces/n","body":{"hash_size":5}},
		{"method":"PATCH","path":"/v1/option-spaces/n","body":{"hash_size":6}}]`)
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
