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
	w = f.do("GET", f.at(t, "/v1/classes/{class:phones}"), f.authHdr(), "")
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
	v = decodeObject(t, f.do("GET", f.at(t, "/v1/classes/{class:byid}"), f.authHdr(), ""))
	if subs := v["subclasses"].([]any); len(subs) != 2 || subs[0].(map[string]any)["data"] != "01:0a:0b:0c:0d:0e:0f" || subs[1].(map[string]any)["data"] != `"abc"` ||
		subs[1].(map[string]any)["id"] != idOf(t, f, "subclass:\"abc\"") {
		t.Errorf("subclasses %v", v["subclasses"])
	}
	if w := f.do("GET", f.at(t, "/v1/classes/{none:class}"), f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
	// The subclasses of a class no declaration has: none, not a 404.
	if w := f.do("GET", f.at(t, "/v1/subclasses?class={none:class}"), f.authHdr(), ""); w.Code != 200 || len(decodeObject(t, w)["subclasses"].([]any)) != 0 {
		t.Errorf("unknown subclasses: %d %s", w.Code, w.Body.String())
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
	code, m := f.write(t, "PUT", f.at(t, "/v1/classes/{class:phones}/options/routers"), tag, `{"value":"10.9.0.1"}`)
	if code != 200 || m["changed"] != true {
		t.Fatalf("put: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if !strings.Contains(rendered(t, f), "option routers 10.9.0.1;") {
		t.Errorf("not rendered:\n%s", rendered(t, f))
	}
	// Replacing the match expression keeps one match statement.
	code, m = f.write(t, "POST", f.at(t, "/v1/classes/{class:phones}/statements"), tag, `{"statement":"match if option vendor-class-identifier = \"Poly\"","replace":"match if substring (option vendor-class-identifier, 0, 4) = \"Cisc\""}`)
	if code != 200 {
		t.Fatalf("replace match: %d %v", code, m)
	}
	tag = m["etag"].(string)
	out := rendered(t, f)
	if strings.Count(out, "match if") != 1 || !strings.Contains(out, "\"Poly\"") {
		t.Errorf("replace:\n%s", out)
	}
	// A second match if without replace is refused.
	if code, _ := f.write(t, "POST", f.at(t, "/v1/classes/{class:phones}/statements"), tag, `{"statement":"match if true"}`); code != 409 {
		t.Errorf("second match: %d", code)
	}
	if code, _ := f.write(t, "POST", f.at(t, "/v1/classes/{class:phones}/statements"), tag, `{"statement":"match if 1 + \"a\""}`); code != 422 {
		t.Errorf("type error: %d", code)
	}
	code, m = f.write(t, "DELETE", f.at(t, "/v1/classes/{class:phones}/statements"), tag, `{"statement":"lease limit 4"}`)
	if code != 200 || hasStatement(m, "lease limit 4") {
		t.Fatalf("delete statement: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "PATCH", f.at(t, "/v1/classes/{class:spare}"), tag, `{"statements":[{"text":"lease limit 9"}],"options":[{"name":"domain-name","op":"option","value":"\"s.example\""}]}`)
	if code != 200 || !hasStatement(m, "lease limit 9") {
		t.Fatalf("patch: %d %v", code, m)
	}
	tag = m["etag"].(string)
	for _, body := range []string{`{"name":""}`, `{"keyword":"user-class"}`, `{"subclasses":[]}`} {
		if code, _ := f.write(t, "PATCH", f.at(t, "/v1/classes/{class:spare}"), tag, body); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := f.write(t, "PATCH", f.at(t, "/v1/classes/{none:class}"), tag, `{}`); code != 404 {
		t.Errorf("unknown: %d", code)
	}
}

// TestSubclassKeys pins the subclass URL key: the data in its dhcpd text
// form (a quoted string or colon-separated hex), URL-encoded; hex finds the
// same subclass however its digits are written (Review Focus 5).
func TestSubclassKeys(t *testing.T) {
	f, tag := classFixture(t)
	for _, key := range []string{`"abc"`, `61:62:63`, `1:a:b:c:d:e:f`, `01:0A:0b:0c:0d:0e:0f`} {
		for _, k := range []string{url.PathEscape(key), strings.ReplaceAll(url.PathEscape(key), ":", "%3A")} {
			if w := f.do("GET", f.at(t, "/v1/subclasses/{subclass:byid/"+key+"}"), f.authHdr(), ""); w.Code != 200 {
				t.Errorf("GET %s: %d %s", k, w.Code, w.Body.String())
			}
		}
	}
	v := decodeObject(t, f.do("GET", f.at(t, `/v1/subclasses/{subclass:byid/"abc"}`), f.authHdr(), ""))
	if v["class"] != idOf(t, f, "class:byid") || v["class_name"] != "byid" || v["data"] != `"abc"` || v["parent"] != "global" {
		t.Errorf("view %v", v)
	}
	if o, ok := optionValue(v, "routers"); !ok || o != "10.0.0.1" {
		t.Errorf("options %v", v["options"])
	}
	for _, k := range []string{url.PathEscape(`"nope"`), "9:9", "abc"} {
		if w := f.do("GET", f.at(t, "/v1/subclasses/{none:subclass}"), f.authHdr(), ""); w.Code != 404 {
			t.Errorf("GET %s: %d", k, w.Code)
		}
	}
	// Binary data (high bytes, a zero) and an awkward string round-trip
	// through the data a view lists, escaped into a URL.
	for _, data := range []string{"ff:00:22:80", `"a b/c%"`} {
		code, m := f.write(t, "POST", "/v1/subclasses", tag, f.at(t, `{"class":"{class:byid}","data":`)+jsonString(data)+`,"options":[{"name":"domain-name","op":"option","value":"\"x.example\""}]}`)
		if code != 201 || m["data"] != data {
			t.Fatalf("post %s: %d %v", data, code, m)
		}
		tag = m["etag"].(string)
		list := decodeObject(t, f.do("GET", f.at(t, "/v1/subclasses?class={class:byid}"), f.authHdr(), ""))["subclasses"].([]any)
		var listed string
		for _, s := range list {
			if d := s.(map[string]any)["data"].(string); d == data {
				listed = d
			}
		}
		if listed == "" {
			t.Fatalf("%s not listed: %v", data, list)
		}
		path := f.at(t, "/v1/subclasses/{subclass:byid/"+listed+"}")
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
	if code, _ := f.write(t, "POST", "/v1/subclasses", tag, f.at(t, `{"class":"{class:byid}","data":"FF:0:22:80"}`)); code != 409 {
		t.Errorf("duplicate: %d", code)
	}
	if code, _ := f.write(t, "POST", "/v1/subclasses", tag, f.at(t, `{"class":"{class:byid}","data":"\"a\"; host x {"}`)); code != 400 {
		t.Errorf("injection: %d", code)
	}
	for _, body := range []string{`{"class":"{class:byid}"}`, `{"class":"{class:byid}","data":"abc"}`, `{"class":"{class:byid}","data":"1:2:3","subclasses":[]}`} {
		if code, _ := f.write(t, "POST", "/v1/subclasses", tag, f.at(t, body)); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := f.write(t, "POST", "/v1/subclasses", tag, f.at(t, `{"class":"{none:class}","data":"\"x\""}`)); code != 422 {
		t.Errorf("unknown class: %d", code)
	}
	f.unchanged(t, tag)
	// PATCH and DELETE by key; an empty body renders as the statement form.
	code, m := f.write(t, "PATCH", f.at(t, "/v1/subclasses/{subclass:byid/1:a:b:c:d:e:f}"), tag, `{"options":[{"name":"routers","op":"option","value":"10.1.1.1"}]}`)
	if code != 200 {
		t.Fatalf("patch: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if code, _ = f.write(t, "PATCH", f.at(t, "/v1/subclasses/{subclass:byid/1:a:b:c:d:e:f}"), tag, `{"data":"1:2"}`); code != 400 {
		t.Errorf("rekey: %d", code)
	}
	code, m = f.write(t, "PATCH", f.at(t, "/v1/subclasses/{subclass:byid/1:a:b:c:d:e:f}"), tag, `{"options":[]}`)
	if code != 200 || !strings.Contains(rendered(t, f), "subclass \"byid\" 01:0a:0b:0c:0d:0e:0f;\n") {
		t.Fatalf("empty: %d %v\n%s", code, m, rendered(t, f))
	}
	tag = m["etag"].(string)
	w := f.do("DELETE", f.at(t, "/v1/subclasses/{subclass:byid/01:0a:0b:0c:0d:0e:0f}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 200 || strings.Contains(rendered(t, f), "01:0a:0b") {
		t.Errorf("delete: %d", w.Code)
	}
	if code, _ = f.write(t, "DELETE", f.at(t, "/v1/subclasses/{none:subclass}"), f.etagNow(t), ""); code != 404 {
		t.Errorf("second delete: %d", code)
	}
}

func jsonString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// TestSubclassPlacement: a new subclass follows the last subclass of its
// class, else the class.
func TestSubclassPlacement(t *testing.T) {
	f, _ := classFixture(t)
	m := headModel(t, f)
	spare, byid := idOf(t, f, "class:spare"), idOf(t, f, "class:byid")
	edit, _, key, err := subclassPost([]byte(`{"class":"` + spare + `","data":"\"s\""}`))
	if err != nil || key == "" {
		t.Fatal(key, err)
	}
	if err := edit(m); err != nil {
		t.Fatal(err)
	}
	edit, _, _, err = subclassPost([]byte(`{"class":"` + byid + `","data":"\"t\""}`))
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
	w := f.do("DELETE", f.at(t, "/v1/classes/{class:byid}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `\"abc\"`) {
		t.Fatalf("subclasses: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	w = f.do("DELETE", f.at(t, "/v1/classes/{class:phones}"), f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-ref-class") {
		t.Fatalf("referenced: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if !strings.Contains(rendered(t, f), "class \"phones\"") {
		t.Error("class gone")
	}
	// The pool's permit and the class go together in a batch.
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/pools/{pool:10.0.0.0_24/10.0.0.10-10.0.0.20}"},{"method":"DELETE","path":"/v1/classes/{class:phones}"}]`))
	if code != 200 || strings.Contains(rendered(t, f), "\"phones\"") {
		t.Fatalf("batch: %d %s\n%s", code, body, rendered(t, f))
	}
	tag = f.etagNow(t)
	// Subclasses first, then the class.
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/classes/{class:byid}"},{"method":"DELETE","path":"/v1/subclasses/{none:subclass}"}]`))
	if code != 409 && code != 404 {
		t.Errorf("class first: %d %s", code, body)
	}
	f.unchanged(t, tag)
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/subclasses/{subclass:byid/1:a:b:c:d:e:f}"},{"method":"DELETE","path":"/v1/subclasses/{subclass:byid/"abc"}"},{"method":"DELETE","path":"/v1/classes/{class:byid}"}]`))
	if code != 200 || strings.Contains(rendered(t, f), "byid") {
		t.Fatalf("batch 2: %d %s\n%s", code, body, rendered(t, f))
	}
	tag = f.etagNow(t)
	if w := f.do("DELETE", f.at(t, "/v1/classes/{class:spare}"), f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Errorf("empty class: %d %s", w.Code, w.Body.String())
	}
}

// TestClassBatchCreate creates a class, a subclass of it and sets a match
// expression in one batch.
func TestClassBatchCreate(t *testing.T) {
	f, tag := classFixture(t)
	const cid = "class=01a24152-7c3e-7a10-9f2b-5d8e1c0ac1a5"
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/classes","body":{"id":"`+cid+`","name":"n","statements":[{"text":"match if option vendor-class-identifier = \"N\""}]}},
		{"method":"POST","path":"/v1/subclasses","body":{"class":"`+cid+`","data":"\"k\""}}]`)
	out := rendered(t, f)
	if code != 200 || !strings.Contains(out, "class \"n\"\n{") || !strings.Contains(out, "subclass \"n\" \"k\";") {
		t.Fatalf("batch: %d %s\n%s", code, body, out)
	}
}

// TestClassMatchForms pins dhcpd's rules (dhcpd -t, the pinned build,
// 2026-11-30): "match if" and "match" may share a class ("match if" gates
// the submatch, server/class.c check_collection), but "match" and "spawn
// with" set the same submatch ("can't override existing submatch/spawn"),
// so they cannot share a class: 409 on a statement POST (add or replace),
// 422 duplicate within one request; nothing changes.
func TestClassMatchForms(t *testing.T) {
	f, tag := classFixture(t)
	code, m := f.write(t, "POST", "/v1/classes", tag, `{"name":"x","statements":[{"text":"match if option vendor-class-identifier = \"A\""},{"text":"match option dhcp-client-identifier"}]}`)
	if code != 201 {
		t.Fatalf("match if + match: %d %v", code, m)
	}
	tag = m["etag"].(string)
	for _, wr := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/v1/classes", `{"name":"y","statements":[{"text":"match hardware"},{"text":"spawn with option dhcp-client-identifier"}]}`, 422},
		{"PATCH", "/v1/classes/{class:spare}", `{"statements":[{"text":"spawn with hardware"},{"text":"match hardware"}]}`, 422},
		{"POST", "/v1/classes/{class:byid}/statements", `{"statement":"spawn with option dhcp-client-identifier"}`, 409},
		{"POST", "/v1/classes/{class:x}/statements", `{"statement":"spawn with hardware","replace":"match if option vendor-class-identifier = \"A\""}`, 409},
	} {
		if code, m := f.write(t, wr.method, f.at(t, wr.path), tag, wr.body); code != wr.want {
			t.Errorf("%s %s %s: %d %v", wr.method, wr.path, wr.body, code, m)
		}
		f.unchanged(t, tag)
	}
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/classes/{class:spare}/statements","body":{"statement":"match hardware"}},
		{"method":"POST","path":"/v1/classes/{class:spare}/statements","body":{"statement":"spawn with hardware"}}]`))
	if code != 409 {
		t.Errorf("batch: %d %s", code, body)
	}
	f.unchanged(t, tag)
	// Replacing one submatch form by the other is allowed.
	code, m = f.write(t, "POST", f.at(t, "/v1/classes/{class:byid}/statements"), tag, `{"statement":"spawn with option dhcp-client-identifier","replace":"match pick-first-value (option dhcp-client-identifier, hardware)"}`)
	if out := rendered(t, f); code != 200 || strings.Contains(out, "pick-first-value") || !strings.Contains(out, "spawn with option dhcp-client-identifier;") {
		t.Errorf("replace across forms: %d %v", code, m)
	}
}

// TestClassMatchCustomOption: a match expression naming a custom option is
// replaced and deleted like any other; once the match is gone, the
// definition can be deleted.
func TestClassMatchCustomOption(t *testing.T) {
	f, tag := classFixture(t)
	f.srv.RegisterOptionDefs()
	w := f.do("POST", "/v1/option-definitions", f.authHdr(), `{"name":"site-tag","code":224,"format":"text"}`, "If-Match", tag)
	if w.Code != 201 {
		t.Fatalf("definition: %d %s", w.Code, w.Body.String())
	}
	tag = w.Header().Get("ETag")
	code, m := f.write(t, "POST", f.at(t, "/v1/classes/{class:spare}/statements"), tag, `{"statement":"match if option site-tag = \"a\""}`)
	if code != 200 {
		t.Fatalf("add match: %d %v", code, m)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "POST", f.at(t, "/v1/classes/{class:spare}/statements"), tag, `{"statement":"match if option site-tag = \"b\"","replace":"match if option site-tag = \"a\""}`)
	if out := rendered(t, f); code != 200 || !strings.Contains(out, `match if option site-tag = "b";`) || strings.Contains(out, `"a";`) {
		t.Fatalf("replace: %d %v\n%s", code, m, out)
	}
	tag = m["etag"].(string)
	code, m = f.write(t, "DELETE", f.at(t, "/v1/classes/{class:spare}/statements"), tag, `{"statement":"match if option site-tag = \"b\""}`)
	if code != 200 || strings.Contains(rendered(t, f), "site-tag =") {
		t.Fatalf("delete: %d %v", code, m)
	}
	tag = m["etag"].(string)
	// A class body (POST) takes one too; an undefined option stays a 422.
	code, m = f.write(t, "POST", "/v1/classes", tag, `{"name":"tagged","statements":[{"text":"match if option site-tag = \"c\""}]}`)
	if code != 201 || !strings.Contains(rendered(t, f), `match if option site-tag = "c";`) {
		t.Fatalf("class POST: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if code, m := f.write(t, "POST", f.at(t, "/v1/classes/{class:spare}/statements"), tag, `{"statement":"match if option no-such-tag = \"a\""}`); code != 422 || errCode(m) != "invalid_statement" {
		t.Errorf("undefined option: %d %v", code, m)
	}
	f.unchanged(t, tag)
	w = f.do("DELETE", f.at(t, "/v1/classes/{class:tagged}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("class delete: %d %s", w.Code, w.Body.String())
	}
	tag = w.Header().Get("ETag")
	if w := f.do("DELETE", f.at(t, "/v1/option-definitions/{option-definition:dhcp.site-tag}"), f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Errorf("definition delete after the match went: %d %s", w.Code, w.Body.String())
	}
}

// warnChecks returns the check IDs of a write response's warnings.
func warnChecks(m map[string]any) []string {
	var out []string
	ws, _ := m["warnings"].([]any)
	for _, w := range ws {
		if v, ok := w.(map[string]any); ok {
			out = append(out, v["check"].(string))
		}
	}
	return out
}

// A class with both match and spawn with sets its submatch twice: dhcpd -t
// refuses it. The API's submatch slot already refuses the pair (422
// duplicate) before L3 (S-class-submatch, which import applies); the head
// is unchanged.
func TestClassSubmatchRefused(t *testing.T) {
	f, tag := classFixture(t)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/v1/classes", `{"name":"both","statements":[{"text":"match hardware"},{"text":"spawn with hardware"}]}`},
		{"PATCH", "/v1/classes/{class:spare}", `{"statements":[{"text":"match hardware"},{"text":"spawn with hardware"}]}`},
		{"POST", "/v1/classes/{class:byid}/statements", `{"statement":"spawn with hardware"}`},
	} {
		if w := f.do(c.method, f.at(t, c.path), f.authHdr(), c.body, "If-Match", tag); w.Code != 422 && w.Code != 409 {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}

// A subclass of a class without match or spawn with never matches; dhcpd
// accepts it, so each write that makes one warns S-subclass-dead: a
// subclass POST to such a class, a DELETE of the class's match, and a
// statements PATCH dropping it.
func TestSubclassDeadWarns(t *testing.T) {
	dead := []string{"S-subclass-dead"}
	f, tag := classFixture(t)
	code, m := f.write(t, "POST", "/v1/subclasses", tag, f.at(t, `{"class":"{class:phones}","data":"\"x\""}`))
	if code != 201 || !slices.Equal(warnChecks(m), dead) {
		t.Errorf("subclass post: %d %v", code, m)
	}
	f, tag = classFixture(t)
	code, m = f.write(t, "DELETE", f.at(t, "/v1/classes/{class:byid}/statements"), tag, `{"statement":"match pick-first-value (option dhcp-client-identifier, hardware)"}`)
	if code != 200 || !slices.Equal(warnChecks(m), []string{"S-subclass-dead", "S-subclass-dead"}) {
		t.Errorf("match delete: %d %v", code, m)
	}
	f, tag = classFixture(t)
	code, m = f.write(t, "PATCH", f.at(t, "/v1/classes/{class:byid}"), tag, `{"statements":[{"text":"lease limit 2"}]}`)
	if code != 200 || !slices.Equal(warnChecks(m), []string{"S-subclass-dead", "S-subclass-dead"}) {
		t.Errorf("statements patch: %d %v", code, m)
	}
	// A subclass of a class with a submatch warns nothing.
	f, tag = classFixture(t)
	if code, m = f.write(t, "POST", "/v1/subclasses", tag, f.at(t, `{"class":"{class:byid}","data":"\"y\""}`)); code != 201 || len(warnChecks(m)) != 0 {
		t.Errorf("live subclass: %d %v", code, m)
	}
}
