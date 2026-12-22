package api

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// Obviously fake base64 secrets for the key tests.
const (
	fakeSecretA = "RmFrZVNlY3JldEFBQUFBQUFB" // "FakeSecretAAAAAAA"
	fakeSecretB = "RmFrZVNlY3JldEJCQkJCQkJC" // "FakeSecretBBBBBBBB"
)

// keyFixture is the ns10 fixture (key rndc-key, four zones using it) with
// the key, zone and batch routes.
func keyFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := hostFixture(t, readFixture(t))
	f.srv.RegisterKeysZones()
	f.srv.RegisterBatch()
	return f, tag
}

// headKey is the first key named name (case-insensitive) of the head,
// with its secret and algorithm.
func headKey(t *testing.T, f *fixture, name string) (secret, alg string) {
	t.Helper()
	var out [2]string
	walkRegions(headModel(t, f), func(it any, _ string, _ reflect.Value, _ int) bool {
		if k, ok := it.(*model.Key); ok && strings.EqualFold(k.Name, name) && out[0] == "" {
			for _, ki := range k.Body {
				p := ki.(*model.Param)
				switch p.Name {
				case "secret":
					out[0] = p.Args[0].(model.Secret).Reveal()
				case "algorithm":
					out[1] = p.Args[0].Canonical()
				}
			}
		}
		return true
	})
	return out[0], out[1]
}

// secretEffects counts the secret-changed effects of a write answer whose
// subject contains sub.
func secretEffects(t *testing.T, body map[string]any, sub string) int {
	t.Helper()
	n := 0
	effs, _ := body["effects"].([]any)
	for _, e := range effs {
		e := e.(map[string]any)
		if e["kind"] == "secret-changed" && strings.Contains(e["subject"].(string), sub) {
			n++
		}
	}
	return n
}

func TestKeysAndZonesRead(t *testing.T) {
	f, _ := keyFixture(t)
	keys := decodeObject(t, f.do("GET", "/v1/keys", f.authHdr(), ""))["keys"].([]any)
	if len(keys) != 1 {
		t.Fatalf("keys %v", keys)
	}
	k := keys[0].(map[string]any)
	if k["name"] != "rndc-key" || k["algorithm"] != "hmac-sha256" || k["secret"] != model.Redacted || k["parent"] != "global" {
		t.Fatalf("key %v", k)
	}
	// dhcpd looks key names up case-insensitively.
	if w := f.do("GET", f.at(t, "/v1/keys/{key:rndc-key}"), f.authHdr(), ""); w.Code != 200 || w.Header().Get("ETag") == "" || decodeObject(t, w)["name"] != "rndc-key" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", f.at(t, "/v1/keys/{none:key}"), f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("unknown key: %d", w.Code)
	}
	zones := decodeObject(t, f.do("GET", "/v1/zones", f.authHdr(), ""))["zones"].([]any)
	if len(zones) != 4 {
		t.Fatalf("zones %v", zones)
	}
	z := zones[2].(map[string]any)
	if z["name"] != "wifi.example.net." || z["key"] != k["id"] || z["key_name"] != "rndc-key" || !slices.Equal(anyStrings(z["primary"]), []string{"192.168.10.10"}) || len(anyStrings(z["secondary"])) != 0 {
		t.Fatalf("zone %v", z)
	}
	// The trailing dot and case do not matter to dhcpd's zone lookup.
	for _, p := range []string{"/v1/zones/{zone:wifi.example.net.}", "/v1/zones/{zone:wifi.example.net.}"} {
		if w := f.do("GET", f.at(t, p), f.authHdr(), ""); w.Code != 200 || decodeObject(t, w)["name"] != "wifi.example.net." {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body.String())
		}
	}
	if w := f.do("GET", f.at(t, "/v1/zones/{none:zone}"), f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("unknown zone: %d", w.Code)
	}
}

func anyStrings(v any) []string {
	out := []string{}
	l, _ := v.([]any)
	for _, x := range l {
		out = append(out, x.(string))
	}
	return out
}

func TestKeyPostAndPlacement(t *testing.T) {
	f, tag := keyFixture(t)
	w := f.do("POST", "/v1/keys", f.authHdr(), `{"name":"k2","algorithm":"hmac-sha512","secret":"`+fakeSecretA+`"}`, "If-Match", tag)
	b := decodeObject(t, w)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/keys/"+b["id"].(string) {
		t.Fatalf("post: %d %s", w.Code, w.Body.String())
	}
	if b["secret"] != model.Redacted || b["algorithm"] != "hmac-sha512" || strings.Contains(w.Body.String(), fakeSecretA) {
		t.Fatalf("answer %s", w.Body.String())
	}
	// After the last top-level key.
	m := headModel(t, f)
	at := slices.IndexFunc(m.Global.Body, func(it model.GlobalItem) bool { k, ok := it.(*model.Key); return ok && k.Name == "k2" })
	if prev, ok := m.Global.Body[at-1].(*model.Key); !ok || prev.Name != "rndc-key" {
		t.Fatalf("k2 at %d after %T", at, m.Global.Body[at-1])
	}
	if s, a := headKey(t, f, "k2"); s != fakeSecretA || a != "hmac-sha512" {
		t.Fatalf("stored %q %q", s, a)
	}
	// A zone naming a key by its id goes after the key and after the last
	// zone (the key is created in the same batch, first).
	tag = f.etagNow(t)
	k3 := model.NewID(model.KindKey)
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/keys","body":{"id":"`+k3+`","name":"k3","algorithm":"hmac-sha256","secret":"`+fakeSecretB+`"}},
		{"method":"POST","path":"/v1/zones","body":{"name":"new.example.","primary":["192.168.10.10"],"key":"`+k3+`"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	m = headModel(t, f)
	zi := slices.IndexFunc(m.Global.Body, func(it model.GlobalItem) bool { z, ok := it.(*model.Zone); return ok && z.Name == "new.example." })
	ki := slices.IndexFunc(m.Global.Body, func(it model.GlobalItem) bool { k, ok := it.(*model.Key); return ok && k.Name == "k3" })
	if ki < 0 || zi < 0 || ki >= zi {
		t.Fatalf("key %d zone %d", ki, zi)
	}
	if prev, ok := m.Global.Body[zi-1].(*model.Zone); !ok || prev.Name != "wired.example.net." {
		t.Fatalf("new zone not after the last zone: %T", m.Global.Body[zi-1])
	}
}

func TestKeyRefusals(t *testing.T) {
	f, tag := keyFixture(t)
	for _, tc := range []struct {
		method, path, body string
		code               int
		at                 string
	}{
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256"}`, 400, "secret"},
		{"POST", "/v1/keys", `{"name":"k2","secret":"` + fakeSecretA + `"}`, 400, "algorithm"},
		{"POST", "/v1/keys", `{"algorithm":"hmac-sha256","secret":"` + fakeSecretA + `"}`, 400, "name"},
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":"not base64!"}`, 400, "secret"},
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":""}`, 400, "secret"},
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"rot13","secret":"` + fakeSecretA + `"}`, 400, "algorithm"},
		{"POST", "/v1/keys", `{"name":"k\"2","algorithm":"hmac-sha256","secret":"` + fakeSecretA + `"}`, 400, "name"},
		{"POST", "/v1/keys", `{"name":"RNDC-KEY","algorithm":"hmac-sha256","secret":"` + fakeSecretA + `"}`, 409, "name"},
		{"POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":"[REDACTED]"}`, 400, "secret"},
		{"PATCH", "/v1/keys/{key:rndc-key}", `{"secret":"[REDACTED]"}`, 400, "secret"},
		{"PATCH", "/v1/keys/{key:rndc-key}", `{"secret":"%%%"}`, 400, "secret"},
		{"PATCH", "/v1/keys/{key:rndc-key}", `{"name":"bad\"name"}`, 400, "name"},
		{"PATCH", "/v1/keys/{key:rndc-key}", `{"comments":["# c"]}`, 400, "comments"},
		{"PATCH", "/v1/keys/{none:key}", `{"algorithm":"hmac-sha1"}`, 404, ""},
		{"DELETE", "/v1/keys/{none:key}", ``, 404, ""},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), f.at(t, tc.body), "If-Match", tag)
		paths, _ := problemOf(t, w.Body.Bytes())
		if w.Code != tc.code || tc.at != "" && !slices.Contains(paths, tc.at) {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), fakeSecretA) {
			t.Errorf("%s %s: answer holds the secret", tc.method, tc.path)
		}
		f.unchanged(t, tag)
	}
	if w := f.do("PATCH", f.at(t, "/v1/keys/{key:rndc-key}"), f.authHdr(), `{"algorithm":"hmac-sha1"}`); w.Code != 428 {
		t.Errorf("no If-Match: %d", w.Code)
	}
}

func TestKeyPatchKeepsSecret(t *testing.T) {
	f, tag := keyFixture(t)
	w := f.do("PATCH", f.at(t, "/v1/keys/{key:rndc-key}"), f.authHdr(), `{"algorithm":"hmac-sha512"}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	b := decodeObject(t, w)
	if b["changed"] != true || secretEffects(t, b, "") != 0 || b["algorithm"] != "hmac-sha512" {
		t.Fatalf("answer %v", b)
	}
	if s, a := headKey(t, f, "rndc-key"); s != fixtureSecret || a != "hmac-sha512" {
		t.Fatalf("stored alg %q, secret kept %v", a, s == fixtureSecret)
	}
}

func TestKeyRotationSecretChanged(t *testing.T) {
	f, tag := keyFixture(t)
	w := f.do("PATCH", f.at(t, "/v1/keys/{key:rndc-key}"), f.authHdr(), `{"secret":"`+fakeSecretA+`"}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	b := decodeObject(t, w)
	if b["changed"] != true || secretEffects(t, b, "Global/Key(rndc-key)#0/secret") != 1 {
		t.Fatalf("answer %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), fakeSecretA) || strings.Contains(w.Body.String(), fixtureSecret) {
		t.Fatal("answer holds a secret")
	}
	if s, _ := headKey(t, f, "rndc-key"); s != fakeSecretA {
		t.Fatal("secret not stored")
	}
	// The same secret again changes nothing.
	tag = f.etagNow(t)
	w = f.do("PATCH", f.at(t, "/v1/keys/{key:rndc-key}"), f.authHdr(), `{"secret":"`+fakeSecretA+`"}`, "If-Match", tag)
	if b := decodeObject(t, w); w.Code != 200 || b["changed"] != false || w.Header().Get("ETag") != tag {
		t.Fatalf("same secret: %d %s", w.Code, w.Body.String())
	}
}

// TestGroupKeySecretChanged: a key declared inside a group (features.conf
// with its key moved into the first group) is found by name, and its
// rotation shows secret-changed in the write answer and the diff.
func TestGroupKeySecretChanged(t *testing.T) {
	src := readFile(t, "../../testdata/conf/features.conf")
	key := "key \"demo-key\" {\n\talgorithm hmac-sha256;\n\tsecret Zm9vYmFy+/Zm9vYmFy+/Zm9vYmFy+/Zm9vYmFy+/AAAA==;\n}\n"
	if !strings.Contains(src, key) || !strings.Contains(src, "group {\n") {
		t.Fatal("features.conf changed")
	}
	src = strings.Replace(src, key, "", 1)
	src = strings.Replace(src, "group {\n", "group {\n"+key, 1)
	f, tag := hostFixture(t, src)
	f.srv.RegisterKeysZones()
	k := decodeObject(t, f.do("GET", f.at(t, "/v1/keys/{key:demo-key}"), f.authHdr(), ""))
	if !strings.HasPrefix(k["parent"].(string), "group=") {
		t.Fatalf("key %v", k)
	}
	w := f.do("PATCH", f.at(t, "/v1/keys/{key:demo-key}"), f.authHdr(), `{"secret":"`+fakeSecretB+`"}`, "If-Match", tag)
	if b := decodeObject(t, w); w.Code != 200 || b["changed"] != true || secretEffects(t, b, "Global/Group#0/Key(demo-key)#0/secret") != 1 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	if d := f.do("GET", "/v1/draft/diff", f.authHdr(), "").Body.String(); !strings.Contains(d, "Group#0/Key(demo-key)#0/secret") || strings.Contains(d, fakeSecretB) {
		t.Fatalf("diff %s", d)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestKeyDeleteInUse(t *testing.T) {
	f, tag := keyFixture(t)
	w := f.do("DELETE", f.at(t, "/v1/keys/{key:rndc-key}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "wifi.example.net.") {
		t.Fatalf("delete in use: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	// A key and the zone using it, deleted together in one batch.
	k2 := model.NewID(model.KindKey)
	if code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/keys","body":{"id":"`+k2+`","name":"k2","algorithm":"hmac-sha256","secret":"`+fakeSecretA+`"}},
		{"method":"POST","path":"/v1/zones","body":{"name":"new.example.","primary":["192.168.10.10"],"key":"`+k2+`"}}]`); code != 200 {
		t.Fatalf("setup: %d %s", code, body)
	}
	tag = f.etagNow(t)
	if w := f.do("DELETE", f.at(t, "/v1/keys/{key:k2}"), f.authHdr(), "", "If-Match", tag); w.Code != 409 || !strings.Contains(w.Body.String(), "new.example.") {
		t.Fatalf("delete k2 in use: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/zones/{zone:new.example.}"},{"method":"DELETE","path":"/v1/keys/{key:k2}"}]`)); code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if w := f.do("GET", f.at(t, "/v1/keys/{none:key}"), f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("key still there: %d", w.Code)
	}
}

func TestZoneWrites(t *testing.T) {
	f, tag := keyFixture(t)
	w := f.do("POST", "/v1/zones", f.authHdr(), f.at(t, `{"name":"new.example.","primary":["192.168.10.10","ns.example.net"],"key":"{key:rndc-key}"}`), "If-Match", tag)
	b0 := decodeObject(t, w)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/zones/"+b0["id"].(string) {
		t.Fatalf("post: %d %s", w.Code, w.Body.String())
	}
	if b := b0; !slices.Equal(anyStrings(b["primary"]), []string{"192.168.10.10", "ns.example.net"}) {
		t.Fatalf("answer %v", b)
	}
	tag = f.etagNow(t)
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/v1/zones", `{"name":"x.example.","primary":["192.168.10.10"],"key":"{none:key}"}`, 422},
		{"POST", "/v1/zones", `{"name":"NEW.example","primary":["192.168.10.10"]}`, 409},
		{"POST", "/v1/zones", `{"name":"bad name"}`, 400},
		{"POST", "/v1/zones", `{"primary":["192.168.10.10"]}`, 400},
		{"POST", "/v1/zones", `{"name":"y.example.","primary":["192.168.10.10;"]}`, 400},
		{"PATCH", "/v1/zones/{zone:new.example.}", `{"key":"{none:key}"}`, 422},
		{"PATCH", "/v1/zones/{zone:new.example.}", `{"name":"z.example."}`, 400},
		{"PATCH", "/v1/zones/{none:zone}", `{"primary":[]}`, 404},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), f.at(t, tc.body), "If-Match", tag)
		if w.Code != tc.code {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	w = f.do("PATCH", f.at(t, "/v1/zones/{zone:new.example}"), f.authHdr(), `{"primary":["192.168.10.11"],"secondary":["192.168.10.12"],"key":null}`, "If-Match", tag)
	b := decodeObject(t, w)
	if w.Code != 200 || !slices.Equal(anyStrings(b["primary"]), []string{"192.168.10.11"}) || !slices.Equal(anyStrings(b["secondary"]), []string{"192.168.10.12"}) || b["key"] != nil {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	if w := f.do("DELETE", f.at(t, "/v1/zones/{zone:new.example.}"), f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", f.at(t, "/v1/zones/{none:zone}"), f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("zone still there: %d", w.Code)
	}
}

// An omapi-key statement uses its key like a zone does (D7): deleting the
// key alone is a 409 naming the statement; deleting both in one batch
// works; a key posted after the statement goes before it.
func TestKeyDeleteOmapiKeyInUse(t *testing.T) {
	f, tag := keyFixture(t)
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/global/statements","body":{"statement":"omapi-key k5"}},
		{"method":"POST","path":"/v1/keys","body":{"name":"k5","algorithm":"hmac-sha256","secret":"`+fakeSecretA+`"}}]`)
	if code != 200 {
		t.Fatalf("setup: %d %s", code, body)
	}
	m := headModel(t, f)
	ki := slices.IndexFunc(m.Global.Body, func(it model.GlobalItem) bool { k, ok := it.(*model.Key); return ok && k.Name == "k5" })
	oi := slices.IndexFunc(m.Global.Body, func(it model.GlobalItem) bool { p, ok := it.(*model.Param); return ok && p.Name == "omapi-key" })
	if ki < 0 || oi < 0 || ki > oi {
		t.Fatalf("key k5 at %d, omapi-key at %d: the key must come first", ki, oi)
	}
	tag = f.etagNow(t)
	w := f.do("DELETE", f.at(t, "/v1/keys/{key:k5}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "in_use") || !strings.Contains(w.Body.String(), "omapi-key") {
		t.Fatalf("delete in use: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/global/statements","body":{"statement":"omapi-key k5"}},
		{"method":"DELETE","path":"/v1/keys/{key:k5}"}]`)); code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if w := f.do("GET", f.at(t, "/v1/keys/{none:key}"), f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("key still there: %d", w.Code)
	}
}

// A zone naming no primary or secondary is refused (D8): dhcpd -t accepts
// it, but such a zone can never be updated.
func TestZoneNeedsServer(t *testing.T) {
	f, tag := keyFixture(t)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/v1/zones", `{"name":"x.example.","key":"{key:rndc-key}"}`},
		{"POST", "/v1/zones", `{"name":"x.example.","primary":[],"secondary":[]}`},
		{"PATCH", "/v1/zones/{zone:wifi.example.net.}", `{"primary":[],"secondary":[]}`},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), f.at(t, tc.body), "If-Match", tag)
		if w.Code != 422 || !strings.Contains(w.Body.String(), codeZoneNoServer) {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	// Moving the zone from primary to secondary in one PATCH is fine.
	if w := f.do("PATCH", f.at(t, "/v1/zones/{zone:wifi.example.net.}"), f.authHdr(), `{"primary":[],"secondary":["192.168.10.12"]}`, "If-Match", tag); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
}

// D9: a key imported with an algorithm dhcpd cannot sign with shows in the
// import's semantic findings as a warning. It never refuses a write: an
// unrelated write and a new key both succeed, and the finding stays in the
// write's warnings (never in pre_existing, which holds errors) until the
// key's algorithm is corrected.
func TestKeyUnknownAlgorithmReportedNotBlocking(t *testing.T) {
	const src = "max-lease-time 900;\nkey odd {\n\talgorithm hmac-foo;\n\tsecret " + fakeSecretA + ";\n}\n"
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	f.srv.RegisterGlobal()
	f.srv.RegisterKeysZones()
	w := f.do("POST", "/v1/import", f.authHdr(), src, "Content-Type", "text/plain")
	if w.Code != 201 {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), fakeSecretA) {
		t.Fatal("import answer holds the secret")
	}
	hasFinding := func(b map[string]any, field string) bool {
		fs, _ := b[field].([]any)
		for _, x := range fs {
			x := x.(map[string]any)
			if x["check"] == "S-key-algorithm" && x["severity"] == "warning" &&
				strings.Contains(x["message"].(string), `"odd"`) && strings.Contains(x["message"].(string), `"hmac-foo"`) {
				return true
			}
		}
		return false
	}
	if !hasFinding(decodeObject(t, w), "semantic") {
		t.Fatalf("import does not report the algorithm: %s", w.Body.String())
	}
	tag := f.do("GET", "/v1/global", f.authHdr(), "").Header().Get("ETag")
	code, b := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11"}`)
	if code != 200 || !hasFinding(b, "warnings") || hasFinding(b, "pre_existing") {
		t.Fatalf("unrelated write: %d %v", code, b)
	}
	w = f.do("POST", "/v1/keys", f.authHdr(), `{"name":"k2","algorithm":"hmac-sha256","secret":"`+fakeSecretB+`"}`, "If-Match", b["etag"].(string))
	b = decodeObject(t, w)
	if code = w.Code; code != 201 || !hasFinding(b, "warnings") {
		t.Fatalf("new key: %d %v", code, b)
	}
	w = f.do("PATCH", f.at(t, "/v1/keys/{key:odd}"), f.authHdr(), `{"algorithm":"hmac-sha256"}`, "If-Match", b["etag"].(string))
	b = decodeObject(t, w)
	if code = w.Code; code != 200 || hasFinding(b, "warnings") {
		t.Fatalf("correcting the key: %d %v", code, b)
	}
}
