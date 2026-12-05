package api

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// refSrc has one key used by a zone and a global omapi-key, a failover peer
// used by two pools, a class with a subclass, a pool permit naming the class
// and an expression comparing a string equal to the class name.
const refSrc = "key \"TSIG\" {\n\talgorithm hmac-sha256;\n\tsecret " + fakeSecretA + ";\n}\n" +
	"omapi-key tsig;\n" +
	"zone example.com. {\n\tprimary 127.0.0.1;\n\tkey tsig;\n}\n" +
	"failover peer \"fp\" {\nprimary;\naddress 192.0.2.1;\nport 647;\npeer address 192.0.2.2;\npeer port 647;\n" +
	"max-response-delay 60;\nmax-unacked-updates 10;\nmclt 3600;\nsplit 128;\nload balance max seconds 3;\n}\n" +
	"class \"c\" {\n\tmatch if substring (option vendor-class-identifier, 0, 4) = \"Cisc\";\n}\n" +
	"subclass \"c\" \"x\";\n" +
	"class \"d\" {\n\tmatch if substring (option vendor-class-identifier, 0, 4) = \"Dell\";\n}\n" +
	"if option vendor-class-identifier = \"c\" {\n\tdefault-lease-time 99;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n" +
	"\tpool {\n\t\tfailover peer \"fp\";\n\t\tallow members of \"c\";\n\t\tdeny unknown-clients;\n\t\trange 10.0.0.100 10.0.0.150;\n\t}\n" +
	"\tpool {\n\t\tfailover peer \"fp\";\n\t\trange 10.0.0.200 10.0.0.210;\n\t}\n}\n"

func refFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, refSrc)
	f.srv.RegisterKeysZones()
	f.srv.RegisterClasses()
	f.srv.RegisterFailoverPeers()
	f.byID = true
	return f, tag
}

// refPoolID is the id of the pool with the first range starting at low.
func refPoolID(t *testing.T, f *fixture, low string) string {
	t.Helper()
	for _, x := range model.MooringIDs(headModel(t, f)) {
		if p, ok := x.Item.(*model.Pool); ok && strings.HasPrefix(model.PoolKey(p), low+"-") {
			return p.ID
		}
	}
	t.Fatalf("no pool %s", low)
	return ""
}

// effectsOf are the effects of an answer as "kind|subject|key|old|new".
func effectsOf(m map[string]any) []string {
	var out []string
	l, _ := m["effects"].([]any)
	for _, e := range l {
		x := e.(map[string]any)
		s := func(k string) string { v, _ := x[k].(string); return v }
		out = append(out, s("kind")+"|"+s("subject")+"|"+s("key")+"|"+s("old")+"|"+s("new"))
	}
	return out
}

func hasRefEffect(m map[string]any, kind, key, old, nw string) bool {
	return slices.ContainsFunc(effectsOf(m), func(e string) bool {
		p := strings.Split(e, "|")
		return p[0] == kind && p[2] == key && p[3] == old && p[4] == nw
	})
}

// ghostPoolView is the view of the pool in a subnet of a model parsed
// without the semantic checks (a dangling reference stays as written).
func ghostPoolView(t *testing.T, pool string) map[string]any {
	t.Helper()
	m, _, err := model.FromFileNoSemantic("class \"c\" {\n}\nsubnet 10.0.0.0 netmask 255.255.255.0 {\n" + pool + "}\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range model.MooringIDs(m) {
		if p, ok := x.Item.(*model.Pool); ok {
			mm, defs, _, err := maskedSubnets(m)
			if err != nil {
				t.Fatal(err)
			}
			pa, err := findPoolByID(mm, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			v, err := poolView(mm, defs, pa)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatal("no pool")
	return nil
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPoolPermitsByID(t *testing.T) {
	f, tag := refFixture(t)
	c, d := idOf(t, f, "class:c"), idOf(t, f, "class:d")
	pid := refPoolID(t, f, "10.0.0.200")
	// The pool answer: class permit by id and name, other permit by text.
	m := decodeObject(t, f.do("GET", "/v1/pools/"+refPoolID(t, f, "10.0.0.100"), f.authHdr(), ""))
	want := `[{"class_name":"c","members_of":"` + c + `","permit":"allow"},{"permit":"deny","text":"unknown-clients"}]`
	if got := toJSON(t, m["permits"]); got != want {
		t.Errorf("permits %s, want %s", got, want)
	}
	// PATCH with a class permit and another permit.
	body := `{"permits":[{"permit":"allow","members_of":"` + d + `"},{"permit":"deny","text":"unknown-clients"},{"permit":"allow","text":"dynamic bootp clients"}]}`
	w := f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), body, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	want = `[{"class_name":"d","members_of":"` + d + `","permit":"allow"},{"permit":"deny","text":"unknown-clients"},{"permit":"allow","text":"dynamic bootp clients"}]`
	if got := toJSON(t, m["permits"]); got != want {
		t.Errorf("answer permits %s, want %s", got, want)
	}
	for _, s := range []string{"allow members of \"d\";", "deny unknown-clients;", "allow dynamic bootp clients;"} {
		if !strings.Contains(rendered(t, f), s) {
			t.Errorf("rendered text lacks %q", s)
		}
	}
	// class_name is display-only: ignored on write, whatever it holds.
	tag = f.etagNow(t)
	w = f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), `{"permits":[{"permit":"allow","members_of":"`+d+`","class_name":"d"}]}`, "If-Match", tag)
	if w.Code != 200 {
		t.Errorf("class_name equal: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	cases := []struct {
		body string
		code int
		prob string
		path string
	}{
		{`{"permits":[{"permit":"fixed-address","text":"x"}]}`, 400, "invalid_value", "permits[0].permit"},
		{`{"permits":[{"members_of":"` + d + `"}]}`, 400, "invalid_value", "permits[0].permit"},
		{`{"permits":[{"permit":"allow","members_of":"` + d + `","text":"unknown-clients"}]}`, 400, "invalid_value", "permits[0]"},
		{`{"permits":[{"permit":"allow"}]}`, 400, "invalid_value", "permits[0]"},
		{`{"permits":[{"permit":"allow","members_of":"phones"}]}`, 400, "invalid_id", "permits[0].members_of"},
		{`{"permits":[{"permit":"allow","members_of":"` + pid + `"}]}`, 400, "wrong_kind", "permits[0].members_of"},
		{`{"permits":[{"permit":"allow","members_of":"` + model.NewID(model.KindClass) + `"}]}`, 422, "unknown_class", "permits[0].members_of"},
		{`{"permits":[{"permit":"allow","text":"members of \"d\""}]}`, 400, "invalid_value", "permits[0].text"},
		{`{"permits":[{"permit":"allow","text":"nonsense words"}]}`, 422, "invalid_statement", "permits[0].text"},
	}
	for _, c := range cases {
		w := f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), c.body, "If-Match", tag)
		codes := problemCodes(t, w.Body.Bytes())
		if w.Code != c.code || (c.prob != "" && !slices.Contains(codes, c.prob)) || !strings.Contains(w.Body.String(), c.path) {
			t.Errorf("%s: %d %s, want %d %s at %s", c.body, w.Code, w.Body.String(), c.code, c.prob, c.path)
		}
	}
	f.unchanged(t, tag)
	// POST: a class permit by id.
	sid := idOf(t, f, "subnet:10.0.0.0_24")
	w = f.do("POST", "/v1/pools", f.authHdr(), `{"subnet":"`+sid+`","ranges":[{"low":"10.0.0.50","high":"10.0.0.60"}],"permits":[{"permit":"deny","members_of":"`+c+`"}]}`, "If-Match", tag)
	if m := decodeObject(t, w); w.Code != 201 || toJSON(t, m["permits"]) != `[{"class_name":"c","members_of":"`+c+`","permit":"deny"}]` || !strings.Contains(rendered(t, f), "deny members of \"c\";") {
		t.Errorf("post: %d %s", w.Code, w.Body.String())
	}
	// A permit naming a class no one declares: members_of null, class_name the name.
	v := ghostPoolView(t, "pool {\n\t\tallow members of \"ghost\";\n\t\trange 10.0.0.50 10.0.0.60;\n\t}\n")
	if toJSON(t, v["permits"]) != `[{"class_name":"ghost","members_of":null,"permit":"allow"}]` {
		t.Errorf("ghost permit: %s", toJSON(t, v["permits"]))
	}
}

func TestPoolFailoverPeerByID(t *testing.T) {
	f, tag := refFixture(t)
	fp := idOf(t, f, "failover-peer:fp")
	pid := refPoolID(t, f, "10.0.0.200")
	m := decodeObject(t, f.do("GET", "/v1/pools/"+pid, f.authHdr(), ""))
	if m["failover_peer"] != fp || m["failover_peer_name"] != "fp" {
		t.Errorf("get: %v %v", m["failover_peer"], m["failover_peer_name"])
	}
	w := f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), `{"failover_peer":""}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["failover_peer"] != "" || m["failover_peer_name"] != "" {
		t.Fatalf("remove: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	w = f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), `{"failover_peer":"`+fp+`"}`, "If-Match", tag)
	m = decodeObject(t, w)
	if w.Code != 200 || m["failover_peer"] != fp || m["failover_peer_name"] != "fp" {
		t.Fatalf("set: %d %s", w.Code, w.Body.String())
	}
	if n := strings.Count(rendered(t, f), "failover peer \"fp\";"); n != 2 {
		t.Errorf("rendered %d failover peer lines", n)
	}
	tag = f.etagNow(t)
	for _, c := range []struct {
		body string
		code int
		prob string
	}{
		{`{"failover_peer":"fp"}`, 400, "invalid_id"},
		{`{"failover_peer":"` + pid + `"}`, 400, "wrong_kind"},
		{`{"failover_peer":"` + model.NewID(model.KindFailoverPeer) + `"}`, 422, "unknown_failover_peer"},
	} {
		w := f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), c.body, "If-Match", tag)
		if w.Code != c.code || !slices.Contains(problemCodes(t, w.Body.Bytes()), c.prob) {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
	w = f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), `{"failover_peer":null}`, "If-Match", tag)
	if m := decodeObject(t, w); w.Code != 200 || m["failover_peer"] != "" {
		t.Errorf("null: %d %s", w.Code, w.Body.String())
	}
	// A pool naming a peer no one declares: id null, name shown.
	v := ghostPoolView(t, "pool {\n\t\tfailover peer \"ghost\";\n\t\trange 10.0.0.50 10.0.0.60;\n\t}\n")
	if v["failover_peer"] != nil || v["failover_peer_name"] != "ghost" {
		t.Errorf("ghost peer: %v %v", v["failover_peer"], v["failover_peer_name"])
	}
}

func TestRenameKeyRewritesRefs(t *testing.T) {
	f, tag := refFixture(t)
	kid := idOf(t, f, "key:TSIG")
	zid := idOf(t, f, "zone:example.com.")
	w := f.do("PATCH", "/v1/keys/"+kid, f.authHdr(), `{"name":"Renamed"}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 200 || m["name"] != "Renamed" || m["id"] != kid {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), fakeSecretA) {
		t.Error("the secret is in the answer")
	}
	for _, k := range []string{"key", "omapi-key"} {
		found := false
		for _, e := range effectsOf(m) {
			if strings.HasPrefix(e, "reference|") && strings.Contains(e, "|"+k+"|TSIG|Renamed") {
				found = true
			}
		}
		if !found {
			t.Errorf("no reference effect for %s in %v", k, effectsOf(m))
		}
	}
	r := rendered(t, f)
	if !strings.Contains(r, "key Renamed;") || !strings.Contains(r, "omapi-key Renamed;") || strings.Contains(r, "key tsig;") {
		t.Errorf("references not rewritten:\n%s", r)
	}
	z := decodeObject(t, f.do("GET", "/v1/zones/"+zid, f.authHdr(), ""))
	if z["key"] != kid || z["key_name"] != "Renamed" {
		t.Errorf("zone: %v", z)
	}
	if s, _ := headKey(t, f, "Renamed"); s != fakeSecretA {
		t.Error("the secret changed")
	}
	if s := lastSummaries(t, f); s[len(s)-1] != "rename key TSIG to Renamed" {
		t.Errorf("summary %q", s)
	}
	// Another key with the new name, in another case: 409 exists.
	tag = f.etagNow(t)
	w = f.do("POST", "/v1/keys", f.authHdr(), `{"name":"second","algorithm":"hmac-sha256","secret":"`+fakeSecretB+`"}`, "If-Match", tag)
	sid := decodeObject(t, w)["id"].(string)
	tag = f.etagNow(t)
	w = f.do("PATCH", "/v1/keys/"+sid, f.authHdr(), `{"name":"RENAMED"}`, "If-Match", tag)
	if w.Code != 409 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "exists") {
		t.Errorf("exists: %d %s", w.Code, w.Body.String())
	}
	w = f.do("PATCH", "/v1/keys/"+sid, f.authHdr(), `{"name":"bad\"name"}`, "If-Match", tag)
	if w.Code != 400 {
		t.Errorf("invalid name: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestRenameClassRewritesRefs(t *testing.T) {
	f, tag := refFixture(t)
	cid := idOf(t, f, "class:c")
	w := f.do("PATCH", "/v1/classes/"+cid, f.authHdr(), `{"name":"cc"}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 200 || m["name"] != "cc" || m["id"] != cid {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	r := rendered(t, f)
	if !strings.Contains(r, "subclass \"cc\" \"x\";") || !strings.Contains(r, "allow members of \"cc\";") || !strings.Contains(r, "if option vendor-class-identifier = \"c\"") {
		t.Errorf("rewritten text:\n%s", r)
	}
	for _, k := range []string{"class", "permit"} {
		if !hasRefEffect(m, "reference", k, "c", "cc") {
			t.Errorf("no reference effect for %s in %v", k, effectsOf(m))
		}
	}
	if s := lastSummaries(t, f); s[len(s)-1] != "rename class c to cc" {
		t.Errorf("summary %q", s)
	}
	tag = f.etagNow(t)
	w = f.do("PATCH", "/v1/classes/"+cid, f.authHdr(), `{"name":"d"}`, "If-Match", tag)
	if w.Code != 409 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "exists") {
		t.Errorf("exists: %d %s", w.Code, w.Body.String())
	}
	// A rename to the same name changes nothing.
	w = f.do("PATCH", "/v1/classes/"+cid, f.authHdr(), `{"name":"cc"}`, "If-Match", tag)
	if m := decodeObject(t, w); w.Code != 200 || m["changed"] != false {
		t.Errorf("same name: %d %s", w.Code, w.Body.String())
	}
}

func TestRenamePeerRewritesRefs(t *testing.T) {
	f, tag := refFixture(t)
	fp := idOf(t, f, "failover-peer:fp")
	w := f.do("PATCH", "/v1/failover-peers/"+fp, f.authHdr(), `{"name":"fp2"}`, "If-Match", tag)
	m := decodeObject(t, w)
	if w.Code != 200 || m["name"] != "fp2" || m["id"] != fp {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	if n := strings.Count(rendered(t, f), "failover peer \"fp2\";"); n != 2 {
		t.Errorf("%d pools follow:\n%s", n, rendered(t, f))
	}
	n := 0
	for _, e := range effectsOf(m) {
		if strings.HasPrefix(e, "reference|") && strings.HasSuffix(e, "|failover peer|fp|fp2") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d reference effects: %v", n, effectsOf(m))
	}
	if s := lastSummaries(t, f); s[len(s)-1] != "rename failover peer fp to fp2" {
		t.Errorf("summary %q", s)
	}
}

func TestBatchRenameThenUse(t *testing.T) {
	f, tag := refFixture(t)
	cid := idOf(t, f, "class:c")
	sid := idOf(t, f, "subnet:10.0.0.0_24")
	code, _, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/classes/`+cid+`","body":{"name":"renamed"}},
		{"method":"POST","path":"/v1/pools","body":{"subnet":"`+sid+`","ranges":[{"low":"10.0.0.50","high":"10.0.0.60"}],"permits":[{"permit":"allow","members_of":"`+cid+`"}]}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if n := strings.Count(rendered(t, f), "allow members of \"renamed\";"); n != 2 {
		t.Errorf("%d permits name the new name:\n%s", n, rendered(t, f))
	}
}

// TestDraftViewEffectsMatchWrite: GET /v1/draft lists the effects the write
// answered, in the same order, reference effects included.
func TestDraftViewEffectsMatchWrite(t *testing.T) {
	for _, c := range []struct{ name, path, body, kind string }{
		{"key", "/v1/keys/", `{"name":"Renamed"}`, "key:TSIG"},
		{"class", "/v1/classes/", `{"name":"cc"}`, "class:c"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, tag := refFixture(t)
			w := f.do("PATCH", c.path+idOf(t, f, c.kind), f.authHdr(), c.body, "If-Match", tag)
			if w.Code != 200 {
				t.Fatalf("rename: %d %s", w.Code, w.Body.String())
			}
			wrote := decodeObject(t, w)["effects"]
			w = f.do("GET", "/v1/draft", f.authHdr(), "")
			if w.Code != 200 {
				t.Fatalf("draft: %d %s", w.Code, w.Body.String())
			}
			view := decodeObject(t, w)
			if !reflect.DeepEqual(wrote, view["effects"]) {
				t.Errorf("write effects %v\ndraft effects %v", effectsOf(map[string]any{"effects": wrote}), effectsOf(view))
			}
			if !hasRefEffect(view, "reference", map[string]string{"key": "key", "class": "class"}[c.name], map[string]string{"key": "TSIG", "class": "c"}[c.name], map[string]string{"key": "Renamed", "class": "cc"}[c.name]) {
				t.Errorf("no reference effect in the draft view: %v", effectsOf(view))
			}
		})
	}
}

// TestPoolPermitClassNameDisplayOnly: class_name of a permit is ignored on
// write (#28); the class id alone is the reference, also after a rename in
// the same batch.
func TestPoolPermitClassNameDisplayOnly(t *testing.T) {
	f, tag := refFixture(t)
	c, d := idOf(t, f, "class:c"), idOf(t, f, "class:d")
	pid := refPoolID(t, f, "10.0.0.200")
	code, _, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/classes/`+d+`","body":{"name":"B"}},
		{"method":"PATCH","path":"/v1/pools/`+pid+`","body":{"permits":[{"permit":"allow","members_of":"`+d+`","class_name":"A"}]}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if !strings.Contains(rendered(t, f), "allow members of \"B\";") {
		t.Errorf("permit does not name B:\n%s", rendered(t, f))
	}
	tag = f.etagNow(t)
	w := f.do("PATCH", "/v1/pools/"+pid, f.authHdr(), `{"permits":[{"permit":"allow","members_of":"`+c+`","class_name":"whatever"}]}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("single: %d %s", w.Code, w.Body.String())
	}
	if got := toJSON(t, decodeObject(t, w)["permits"]); got != `[{"class_name":"c","members_of":"`+c+`","permit":"allow"}]` {
		t.Errorf("permits %s", got)
	}
}
