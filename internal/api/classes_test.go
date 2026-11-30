package api

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const classSrc = "class \"phones\" {\n\tmatch if substring (option vendor-class-identifier, 0, 4) = \"Cisc\";\n\tlease limit 4;\n\toption domain-name \"ph.example\";\n}\n" +
	"class \"byid\" {\n\tmatch pick-first-value (option dhcp-client-identifier, hardware);\n}\n" +
	"class \"spare\" {\n\tlease limit 1;\n}\n" +
	"subclass \"byid\" 1:a:b:c:d:e:f;\n" +
	"subclass \"byid\" \"abc\" {\n\toption routers 10.0.0.1;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 10.0.0.10 10.0.0.20;\n\t\tallow members of \"phones\";\n\t}\n}\n"

func classFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, classSrc)
	f.srv.RegisterClasses()
	return f, tag
}

func TestClassListAndGet(t *testing.T) {
	f, _ := classFixture(t)
	w := f.do("GET", "/v1/classes", f.authHdr(), "")
	list, _ := decodeObject(t, w)["classes"].([]any)
	if w.Code != 200 || len(list) != 3 || w.Header().Get("ETag") == "" {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	w = f.do("GET", "/v1/classes/phones", f.authHdr(), "")
	v := decodeObject(t, w)
	if w.Code != 200 || v["name"] != "phones" || v["keyword"] != "class" || v["parent"] != "global" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	// The match expression is text, kept with its keyword.
	var match string
	for _, s := range v["statements"].([]any) {
		if s.(map[string]any)["keyword"] == "match if" {
			match = s.(map[string]any)["text"].(string)
		}
	}
	if !strings.HasPrefix(match, "match if substring") || !hasStatement(v, "lease limit 4") {
		t.Errorf("statements %v", v["statements"])
	}
	if o, ok := optionValue(v, "domain-name"); !ok || o != `"ph.example"` {
		t.Errorf("options %v", v["options"])
	}
	v = decodeObject(t, f.do("GET", "/v1/classes/byid", f.authHdr(), ""))
	if subs := v["subclasses"].([]any); len(subs) != 2 || subs[0] != "01:0a:0b:0c:0d:0e:0f" || subs[1] != `"abc"` {
		t.Errorf("subclasses %v", v["subclasses"])
	}
	if w := f.do("GET", "/v1/classes/nope", f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
	if w := f.do("GET", "/v1/classes/nope/subclasses", f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown subclasses: %d", w.Code)
	}
}

func TestClassPostAndMatchText(t *testing.T) {
	f, tag := classFixture(t)
	code, m := f.write(t, "POST", "/v1/classes", tag, `{"name":"voip","statements":[{"text":"match if option vendor-class-identifier = \"Avaya\""},{"text":"lease limit 2"}]}`)
	if code != 201 || m["name"] != "voip" || m["keyword"] != "class" {
		t.Fatalf("post: %d %v", code, m)
	}
	tag = m["etag"].(string)
	out := rendered(t, f)
	if !strings.Contains(out, "class \"voip\"\n{") || !strings.Contains(out, "match if option vendor-class-identifier = \"Avaya\";") {
		t.Errorf("not rendered:\n%s", out)
	}
	// A new class follows the last class, before the subclasses and subnet.
	if i, j := strings.Index(out, "class \"spare\""), strings.Index(out, "class \"voip\""); i < 0 || j < i || j > strings.Index(out, "subclass") {
		t.Errorf("placement:\n%s", out)
	}
	// The keyword spelling is kept.
	if code, m = f.write(t, "POST", "/v1/classes", tag, `{"name":"vc","keyword":"vendor-class"}`); code != 201 || m["keyword"] != "vendor-class" {
		t.Fatalf("vendor-class: %d %v", code, m)
	}
	tag = m["etag"].(string)
	// Refusals change nothing: a match expression with a type error is 422.
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"name":"voip"}`, 409},
		{`{}`, 400},
		{`{"name":"x","keyword":"group"}`, 400},
		{`{"name":"x","subclasses":[]}`, 400},
		{`{"name":"x","statements":[{"text":"match if 1 + \"a\""}]}`, 422},
		{`{"name":"x","statements":[{"text":"match if (option host-name"}]}`, 422},
		{`{"name":"x","statements":[{"text":"match if true"},{"text":"match if false"}]}`, 422},
		{`{"name":"x","statements":[{"text":"option routers 1.2.3.4"}]}`, 422},
		{`{"name":"x","options":[{"name":"no-such-option","op":"option","value":"1"}]}`, 422},
	} {
		if code, _ := f.write(t, "POST", "/v1/classes", tag, tc.body); code != tc.want {
			t.Errorf("%s: %d, want %d", tc.body, code, tc.want)
		}
	}
	f.unchanged(t, tag)
}

func TestClassEdits(t *testing.T) {
	f, tag := classFixture(t)
	code, m := f.write(t, "PUT", "/v1/classes/phones/options/routers", tag, `{"value":"10.9.0.1"}`)
	if code != 200 || m["changed"] != true {
		t.Fatalf("put: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if !strings.Contains(rendered(t, f), "option routers 10.9.0.1;") {
		t.Errorf("not rendered:\n%s", rendered(t, f))
	}
	// Replacing the match expression keeps one match statement.
	code, m = f.write(t, "POST", "/v1/classes/phones/statements", tag, `{"statement":"match if option vendor-class-identifier = \"Poly\"","replace":"match if substring (option vendor-class-identifier, 0, 4) = \"Cisc\""}`)
	if code != 200 {
		t.Fatalf("replace match: %d %v", code, m)
	}
	tag = m["etag"].(string)
	out := rendered(t, f)
	if strings.Count(out, "match if") != 1 || !strings.Contains(out, "\"Poly\"") {
		t.Errorf("replace:\n%s", out)
	}
	// A second match if without replace is refused.
	if code, _ := f.write(t, "POST", "/v1/classes/phones/statements", tag, `{"statement":"match if true"}`); code != 409 {
		t.Errorf("second match: %d", code)
	}
	if code, _ := f.write(t, "POST", "/v1/classes/phones/statements", tag, `{"statement":"match if 1 + \"a\""}`); code != 422 {
		t.Errorf("type error: %d", code)
	}
	code, m = f.write(t, "DELETE", "/v1/classes/phones/statements", tag, `{"statement":"lease limit 4"}`)
	if code != 200 || hasStatement(m, "lease limit 4") {
		t.Fatalf("delete statement: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "PATCH", "/v1/classes/spare", tag, `{"statements":[{"text":"lease limit 9"}],"options":[{"name":"domain-name","op":"option","value":"\"s.example\""}]}`)
	if code != 200 || !hasStatement(m, "lease limit 9") {
		t.Fatalf("patch: %d %v", code, m)
	}
	tag = m["etag"].(string)
	for _, body := range []string{`{"name":"renamed"}`, `{"keyword":"user-class"}`, `{"subclasses":[]}`} {
		if code, _ := f.write(t, "PATCH", "/v1/classes/spare", tag, body); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := f.write(t, "PATCH", "/v1/classes/nope", tag, `{}`); code != 404 {
		t.Errorf("unknown: %d", code)
	}
}

// TestSubclassKeys pins the subclass URL key: the data in its dhcpd text
// form (a quoted string or colon-separated hex), URL-encoded; hex finds the
// same subclass however its digits are written (Review Focus 5).
func TestSubclassKeys(t *testing.T) {
	f, tag := classFixture(t)
	base := "/v1/classes/byid/subclasses/"
	for _, key := range []string{`"abc"`, `61:62:63`, `1:a:b:c:d:e:f`, `01:0A:0b:0c:0d:0e:0f`} {
		for _, k := range []string{url.PathEscape(key), strings.ReplaceAll(url.PathEscape(key), ":", "%3A")} {
			if w := f.do("GET", base+k, f.authHdr(), ""); w.Code != 200 {
				t.Errorf("GET %s: %d %s", k, w.Code, w.Body.String())
			}
		}
	}
	v := decodeObject(t, f.do("GET", base+url.PathEscape(`"abc"`), f.authHdr(), ""))
	if v["class"] != "byid" || v["data"] != `"abc"` || v["parent"] != "global" {
		t.Errorf("view %v", v)
	}
	if o, ok := optionValue(v, "routers"); !ok || o != "10.0.0.1" {
		t.Errorf("options %v", v["options"])
	}
	for _, k := range []string{url.PathEscape(`"nope"`), "9:9", "abc"} {
		if w := f.do("GET", base+k, f.authHdr(), ""); w.Code != 404 {
			t.Errorf("GET %s: %d", k, w.Code)
		}
	}
	// Binary data (high bytes, a zero) and an awkward string round-trip
	// through the data a view lists, escaped into a URL.
	for _, data := range []string{"ff:00:22:80", `"a b/c%"`} {
		code, m := f.write(t, "POST", "/v1/classes/byid/subclasses", tag, `{"data":`+jsonString(data)+`,"options":[{"name":"domain-name","op":"option","value":"\"x.example\""}]}`)
		if code != 201 || m["data"] != data {
			t.Fatalf("post %s: %d %v", data, code, m)
		}
		tag = m["etag"].(string)
		list := decodeObject(t, f.do("GET", "/v1/classes/byid/subclasses", f.authHdr(), ""))["subclasses"].([]any)
		var listed string
		for _, s := range list {
			if d := s.(map[string]any)["data"].(string); d == data {
				listed = d
			}
		}
		if listed == "" {
			t.Fatalf("%s not listed: %v", data, list)
		}
		path := base + url.PathEscape(listed)
		if w := f.do("GET", path, f.authHdr(), ""); w.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		code, m = f.write(t, "PUT", path+"/options/routers", tag, `{"value":"10.5.5.5"}`)
		if code != 200 {
			t.Fatalf("PUT %s: %d %v", path, code, m)
		}
		tag = m["etag"].(string)
	}
	out := rendered(t, f)
	if !strings.Contains(out, "subclass \"byid\" ff:00:22:80\n{") || !strings.Contains(out, "subclass \"byid\" \"a b/c%\"\n{") {
		t.Errorf("not rendered:\n%s", out)
	}
	// The same data in another spelling is the same subclass: a duplicate.
	if code, _ := f.write(t, "POST", "/v1/classes/byid/subclasses", tag, `{"data":"FF:0:22:80"}`); code != 409 {
		t.Errorf("duplicate: %d", code)
	}
	if code, _ := f.write(t, "POST", "/v1/classes/byid/subclasses", tag, `{"data":"\"a\"; host x {"}`); code != 400 {
		t.Errorf("injection: %d", code)
	}
	for _, body := range []string{`{}`, `{"data":"abc"}`, `{"data":"1:2:3","subclasses":[]}`} {
		if code, _ := f.write(t, "POST", "/v1/classes/byid/subclasses", tag, body); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := f.write(t, "POST", "/v1/classes/nope/subclasses", tag, `{"data":"\"x\""}`); code != 404 {
		t.Errorf("unknown class: %d", code)
	}
	f.unchanged(t, tag)
	// PATCH and DELETE by key; an empty body renders as the statement form.
	code, m := f.write(t, "PATCH", base+"1:a:b:c:d:e:f", tag, `{"options":[{"name":"routers","op":"option","value":"10.1.1.1"}]}`)
	if code != 200 {
		t.Fatalf("patch: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if code, _ = f.write(t, "PATCH", base+"1:a:b:c:d:e:f", tag, `{"data":"1:2"}`); code != 400 {
		t.Errorf("rekey: %d", code)
	}
	code, m = f.write(t, "PATCH", base+"1:a:b:c:d:e:f", tag, `{"options":[]}`)
	if code != 200 || !strings.Contains(rendered(t, f), "subclass \"byid\" 01:0a:0b:0c:0d:0e:0f;\n") {
		t.Fatalf("empty: %d %v\n%s", code, m, rendered(t, f))
	}
	tag = m["etag"].(string)
	w := f.do("DELETE", base+"01:0a:0b:0c:0d:0e:0f", f.authHdr(), "", "If-Match", tag)
	if w.Code != 200 || strings.Contains(rendered(t, f), "01:0a:0b") {
		t.Errorf("delete: %d", w.Code)
	}
	if code, _ = f.write(t, "DELETE", base+"1:a:b:c:d:e:f", f.etagNow(t), ""); code != 404 {
		t.Errorf("second delete: %d", code)
	}
}

func jsonString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// TestSubclassPlacement: a new subclass follows the last subclass of its
// class, else the class.
func TestSubclassPlacement(t *testing.T) {
	m := headModel(t, func() *fixture { f, _ := classFixture(t); return f }())
	edit, _, key, err := subclassPost("spare", []byte(`{"data":"\"s\""}`))
	if err != nil || key == "" {
		t.Fatal(key, err)
	}
	if err := edit(m); err != nil {
		t.Fatal(err)
	}
	edit, _, _, err = subclassPost("byid", []byte(`{"data":"\"t\""}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := edit(m); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range m.Global.Body {
		switch n := it.(type) {
		case *model.Class:
			got = append(got, "class:"+string(n.Name))
		case *model.Subclass:
			got = append(got, "sub:"+string(n.Class)+":"+n.Data.Canonical())
		}
	}
	want := "class:phones,class:byid,class:spare,sub:spare:\"s\",sub:byid:01:0a:0b:0c:0d:0e:0f,sub:byid:\"abc\",sub:byid:\"t\""
	if strings.Join(got, ",") != want {
		t.Errorf("order %v", got)
	}
}

// TestClassDelete: a class with subclasses is a 409 naming them; a class a
// pool's "allow members of" names is refused (L3), never left dangling
// (Review Focus 3); the same deletes in one batch succeed.
func TestClassDelete(t *testing.T) {
	f, tag := classFixture(t)
	w := f.do("DELETE", "/v1/classes/byid", f.authHdr(), "", "If-Match", tag)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `\"abc\"`) {
		t.Fatalf("subclasses: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	w = f.do("DELETE", "/v1/classes/phones", f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-ref-class") {
		t.Fatalf("referenced: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if !strings.Contains(rendered(t, f), "class \"phones\"") {
		t.Error("class gone")
	}
	// The pool's permit and the class go together in a batch.
	code, _, body := f.batch(t, tag, `[{"method":"DELETE","path":"/v1/subnets/10.0.0.0_24/pools/10.0.0.10-10.0.0.20"},{"method":"DELETE","path":"/v1/classes/phones"}]`)
	if code != 200 || strings.Contains(rendered(t, f), "\"phones\"") {
		t.Fatalf("batch: %d %s\n%s", code, body, rendered(t, f))
	}
	tag = f.etagNow(t)
	// Subclasses first, then the class.
	code, _, body = f.batch(t, tag, `[{"method":"DELETE","path":"/v1/classes/byid"},{"method":"DELETE","path":"/v1/classes/byid/subclasses/%221%3Aa%22"}]`)
	if code != 409 && code != 404 {
		t.Errorf("class first: %d %s", code, body)
	}
	f.unchanged(t, tag)
	code, _, body = f.batch(t, tag, `[{"method":"DELETE","path":"/v1/classes/byid/subclasses/1:a:b:c:d:e:f"},{"method":"DELETE","path":"/v1/classes/byid/subclasses/%22abc%22"},{"method":"DELETE","path":"/v1/classes/byid"}]`)
	if code != 200 || strings.Contains(rendered(t, f), "byid") {
		t.Fatalf("batch 2: %d %s\n%s", code, body, rendered(t, f))
	}
	tag = f.etagNow(t)
	if w := f.do("DELETE", "/v1/classes/spare", f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Errorf("empty class: %d %s", w.Code, w.Body.String())
	}
}

// TestClassBatchCreate creates a class, a subclass of it and sets a match
// expression in one batch.
func TestClassBatchCreate(t *testing.T) {
	f, tag := classFixture(t)
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/classes","body":{"name":"n","statements":[{"text":"match if option vendor-class-identifier = \"N\""}]}},
		{"method":"POST","path":"/v1/classes/n/subclasses","body":{"data":"\"k\""}}]`)
	out := rendered(t, f)
	if code != 200 || !strings.Contains(out, "class \"n\"\n{") || !strings.Contains(out, "subclass \"n\" \"k\";") {
		t.Fatalf("batch: %d %s\n%s", code, body, out)
	}
}
