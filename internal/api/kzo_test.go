package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// kzoSrc has the four families these tests address by id: a key declared as
// TSIG (a zone names it as tsig), a second key, two zones, an option space
// with a definition and a host.
const kzoSrc = "key \"TSIG\" {\n\talgorithm hmac-sha256;\n\tsecret " + fakeSecretA + ";\n}\n" +
	"key \"other\" {\n\talgorithm hmac-sha256;\n\tsecret " + fakeSecretB + ";\n}\n" +
	"zone example.com. {\n\tprimary 127.0.0.1;\n\tkey \"tsig\";\n}\n" +
	"zone plain.org. {\n\tprimary 127.0.0.2;\n}\n" +
	"option space corp code width 2;\noption corp.foo code 1 = text;\n" +
	"host h1 {\n\thardware ethernet 00:00:00:00:00:05;\n\tfixed-address 10.0.0.5;\n}\n"

func kzoFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := hostFixture(t, kzoSrc)
	f.srv.RegisterKeysZones()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterBatch()
	f.byID = true
	return f, tag
}

func TestKeyByID(t *testing.T) {
	f, tag := kzoFixture(t)
	checkFamilyByID(t, f, tag, "/v1/keys", idOf(t, f, "key:TSIG"), "TSIG", model.KindKey, false)
}

func TestZoneByID(t *testing.T) {
	f, tag := kzoFixture(t)
	checkFamilyByID(t, f, tag, "/v1/zones", idOf(t, f, "zone:example.com."), "example.com.", model.KindZone, false)
}

func TestOptionSpaceByID(t *testing.T) {
	f, tag := kzoFixture(t)
	checkFamilyByID(t, f, tag, "/v1/option-spaces", idOf(t, f, "option-space:corp"), "corp", model.KindOptionSpace, false)
}

func TestOptionDefByID(t *testing.T) {
	f, tag := kzoFixture(t)
	checkFamilyByID(t, f, tag, "/v1/option-definitions", idOf(t, f, "option-def:corp.foo"), "corp.foo", model.KindOptionDef, false)
}

func TestKeyCreateWithID(t *testing.T) {
	f, tag := kzoFixture(t)
	createWithID(t, f, tag, "/v1/keys", model.KindKey,
		`"name":"k1","algorithm":"hmac-sha256","secret":"`+fakeSecretA+`"`, `"name":"k2","algorithm":"hmac-sha256","secret":"`+fakeSecretA+`"`)
}

func TestZoneCreateWithID(t *testing.T) {
	f, tag := kzoFixture(t)
	createWithID(t, f, tag, "/v1/zones", model.KindZone, `"name":"z1.example.","primary":["127.0.0.9"]`, `"name":"z2.example.","primary":["127.0.0.9"]`)
}

func TestOptionSpaceCreateWithID(t *testing.T) {
	f, tag := kzoFixture(t)
	createWithID(t, f, tag, "/v1/option-spaces", model.KindOptionSpace, `"name":"sp1"`, `"name":"sp2"`)
}

func TestOptionDefCreateWithID(t *testing.T) {
	f, tag := kzoFixture(t)
	createWithID(t, f, tag, "/v1/option-definitions", model.KindOptionDef,
		`"space":"corp","name":"d1","code":9,"format":"text"`, `"space":"corp","name":"d2","code":10,"format":"text"`)
}

func TestZoneKeyByID(t *testing.T) {
	f, tag := kzoFixture(t)
	other, tsig := idOf(t, f, "key:other"), idOf(t, f, "key:TSIG")
	post := func(key, name string) (int, map[string]any, []string) {
		w := f.do("POST", "/v1/zones", f.authHdr(), `{"name":"`+name+`","primary":["127.0.0.9"],"key":`+key+`}`, "If-Match", tag)
		return w.Code, decodeObject(t, w), problemCodes(t, w.Body.Bytes())
	}
	code, m, _ := post(`"`+other+`"`, "z1.example.")
	if code != 201 || m["key"] != other || m["key_name"] != "other" {
		t.Fatalf("post: %d %v", code, m)
	}
	if !strings.Contains(rendered(t, f), "zone z1.example.\n{\n\tprimary 127.0.0.9;\n\tkey other;") {
		t.Errorf("zone text: %s", rendered(t, f))
	}
	tag = f.etagNow(t)
	for _, c := range []struct {
		key  string
		code int
		prob string
	}{
		{`"tsig"`, 400, "invalid_id"},
		{`"` + idOf(t, f, "host:h1") + `"`, 400, "wrong_kind"},
		{`"` + model.NewID(model.KindKey) + `"`, 422, "unknown_key"},
		{`5`, 400, "invalid_body"},
	} {
		code, _, probs := post(c.key, "z2.example.")
		if code != c.code || !slices.Contains(probs, c.prob) {
			t.Errorf("key %s: %d %v, want %d %s", c.key, code, probs, c.code, c.prob)
		}
	}
	f.unchanged(t, tag)
	// A zone naming a key by another case: key is the declared key's id.
	w := f.do("GET", "/v1/zones/"+idOf(t, f, "zone:example.com."), f.authHdr(), "")
	if m := decodeObject(t, w); m["key"] != tsig || m["key_name"] != "tsig" {
		t.Errorf("case folding: %v", m)
	}
	// PATCH key null clears it; a key id sets it.
	zid := idOf(t, f, "zone:example.com.")
	w = f.do("PATCH", "/v1/zones/"+zid, f.authHdr(), `{"key":null}`, "If-Match", tag)
	if m := decodeObject(t, w); w.Code != 200 || m["key"] != nil || m["key_name"] != nil {
		t.Errorf("clear: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	w = f.do("PATCH", "/v1/zones/"+zid, f.authHdr(), `{"key":"`+other+`"}`, "If-Match", tag)
	if m := decodeObject(t, w); w.Code != 200 || m["key"] != other || m["key_name"] != "other" {
		t.Errorf("set: %d %s", w.Code, w.Body.String())
	}
	w = f.do("PATCH", "/v1/zones/"+zid, f.authHdr(), `{"key":"tsig"}`, "If-Match", f.etagNow(t))
	if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "invalid_id") {
		t.Errorf("patch name: %d %s", w.Code, w.Body.String())
	}
}

// TestZoneKeyNameOnly: a zone naming a key no key declares answers key null
// and key_name the name.
func TestZoneKeyNameOnly(t *testing.T) {
	it, err := parseDecl(zoneText("z.example.", []string{"127.0.0.1"}, nil, "ghost"), "zone")
	if err != nil {
		t.Fatal(err)
	}
	v := zoneView(declAt{it: it}, &model.Model{Global: &model.Global{}})
	if v["key"] != nil || v["key_name"] != "ghost" {
		t.Errorf("view: %v", v)
	}
}

func TestBatchCreateKeyThenZone(t *testing.T) {
	f, tag := kzoFixture(t)
	k := model.NewID(model.KindKey)
	z := model.NewID(model.KindZone)
	code, _, body := f.batch(t, tag, `[
		{"method":"POST","path":"/v1/keys","body":{"id":"`+k+`","name":"newkey","algorithm":"hmac-sha256","secret":"`+fakeSecretA+`"}},
		{"method":"POST","path":"/v1/zones","body":{"id":"`+z+`","name":"new.example.","primary":["127.0.0.9"],"key":"`+k+`"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if w := f.do("GET", "/v1/zones/"+z, f.authHdr(), ""); decodeObject(t, w)["key"] != k {
		t.Errorf("zone: %s", w.Body.String())
	}
}

func TestDefSpaceID(t *testing.T) {
	f, _ := kzoFixture(t)
	sp := idOf(t, f, "option-space:corp")
	w := f.do("GET", "/v1/option-definitions/"+idOf(t, f, "option-def:corp.foo"), f.authHdr(), "")
	if m := decodeObject(t, w); m["space_id"] != sp || m["space"] != "corp" || m["name"] != "foo" {
		t.Errorf("def: %v", m)
	}
	// A definition of a built-in space has no space id.
	w = f.do("POST", "/v1/option-definitions", f.authHdr(), `{"name":"site","code":224,"format":"text"}`, "If-Match", f.etagNow(t))
	if m := decodeObject(t, w); w.Code != 201 || m["space"] != "dhcp" || m["space_id"] != nil {
		t.Errorf("dhcp def: %d %s", w.Code, w.Body.String())
	}
}
