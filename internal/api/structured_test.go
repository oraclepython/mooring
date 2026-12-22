package api

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/oraclepython/mooring/internal/validate"
)

func strp(s string) *string { return &s }

func TestStatementNameValue(t *testing.T) {
	for _, c := range []struct{ kw, line, name, value string }{
		{"default-lease-time", "default-lease-time 600", "default-lease-time", "600"},
		{"allow", "allow unknown-clients", "allow unknown-clients", ""},
		{"deny", "deny booting", "deny booting", ""},
		{"ddns-hostname", `ddns-hostname = concat("a", "b")`, "ddns-hostname", `= concat("a", "b")`},
		{"frobnicate", "frobnicate 1", "frobnicate", "1"},
		{"", "", "", ""},
	} {
		st := newStatement(c.kw, c.line)
		if st.Keyword != c.kw || st.Text != c.line || st.Name != c.name || st.Value == nil || *st.Value != c.value {
			t.Errorf("%q: %+v", c.line, st)
		}
	}
}

func TestStatementSource(t *testing.T) {
	for _, c := range []struct {
		text, name string
		value      *string
		want       string
		bad        bool
	}{
		{"", "default-lease-time", strp("600"), "default-lease-time 600", false},
		{"", "allow unknown-clients", nil, "allow unknown-clients", false},
		{"default-lease-time 600", "", nil, "default-lease-time 600", false},
		{"default-lease-time   600", "default-lease-time", strp(" 600 "), "default-lease-time   600", false},
		{"default-lease-time 600", "default-lease-time", strp("700"), "", true},
		{"", "default-lease-time", strp("600;"), "default-lease-time 600", false},
		{"", "", strp("600"), "", true},
	} {
		got, err := statementSource("statement", c.text, c.name, c.value)
		var ve validate.Errors
		if c.bad {
			if !errors.As(err, &ve) || len(ve) != 1 || ve[0].Code != "invalid_value" {
				t.Errorf("%+v: %v", c, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}

func stmtFor(m map[string]any, text string) map[string]any {
	for _, s := range m["statements"].([]any) {
		if sm := s.(map[string]any); sm["text"] == text {
			return sm
		}
	}
	return nil
}

func TestHostStatementNameValue(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, _ := f.write(t, "POST", f.at(t, "/v1/reservations/{host:host001}/statements"), tag, `{"name":"default-lease-time","value":"600"}`)
	if code != 200 {
		t.Fatal(code)
	}
	m := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:host001}"), f.authHdr(), ""))
	s := stmtFor(m, "default-lease-time 600")
	if s == nil || s["name"] != "default-lease-time" || s["value"] != "600" {
		t.Fatalf("%v", m["statements"])
	}
	tag = f.etagNow(t)
	w := f.do("POST", f.at(t, "/v1/reservations/{host:host001}/statements"), f.authHdr(), `{"statement":"default-lease-time 600","name":"default-lease-time","value":"700"}`, "If-Match", tag)
	if w.Code != 400 || !contains(w.Body.String(), "invalid_value") {
		t.Errorf("disagree: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _ := f.write(t, "DELETE", f.at(t, "/v1/reservations/{host:host001}/statements"), tag, `{"name":"default-lease-time","value":"600"}`); code != 200 {
		t.Error("delete", code)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestSubnetPatchStatementsNameValue(t *testing.T) {
	f, tag := subnetFixture(t, "")
	p := f.at(t, "/v1/subnets/{subnet:192.168.30.0_24}")
	code, m := f.write(t, "PATCH", p, tag, `{"statements":[{"name":"max-lease-time","value":"7200"}]}`)
	if code != 200 || !hasStatement(m, "max-lease-time 7200") {
		t.Fatal(code, m)
	}
	g := decodeObject(t, f.do("GET", p, f.authHdr(), ""))
	b, _ := json.Marshal(map[string]any{"statements": g["statements"]})
	if code, m := f.write(t, "PATCH", p, f.etagNow(t), string(b)); code != 200 {
		t.Fatal("round trip", code, m)
	}
}

func TestGlobalPermitNameValue(t *testing.T) {
	f, tag := globalFixture(t)
	code, m := f.write(t, "POST", "/v1/global/statements", tag, `{"name":"allow duplicates","value":""}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	s := stmtFor(m, "allow duplicates")
	if s == nil || s["name"] != "allow duplicates" || s["value"] != "" {
		t.Fatalf("%v", m["statements"])
	}
}

func TestBatchStatementNameValue(t *testing.T) {
	f, tag := batchFixture(t)
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/global/statements","body":{"name":"default-lease-time","value":"600"}}]`)
	if code != 200 {
		t.Fatal(code, string(body))
	}
}

func TestOptionItems(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "PUT", f.at(t, "/v1/reservations/{host:host001}/options/domain-name-servers"), tag, `{"items":["10.0.0.1","10.0.0.2"]}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if v, _ := optionValue(m, "domain-name-servers"); v != "10.0.0.1, 10.0.0.2" {
		t.Errorf("value %q", v)
	}
	items := func(m map[string]any, name string) (any, bool) {
		for _, o := range m["options"].([]any) {
			if om := o.(map[string]any); om["name"] == name {
				it, has := om["items"]
				return it, has
			}
		}
		return nil, false
	}
	if it, _ := items(m, "domain-name-servers"); len(it.([]any)) != 2 || it.([]any)[1] != "10.0.0.2" {
		t.Errorf("items %v", it)
	}
	code, m = f.write(t, "PUT", f.at(t, "/v1/reservations/{host:host001}/options/routers"), f.etagNow(t), `{"value":"192.168.30.1"}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if it, _ := items(m, "routers"); len(it.([]any)) != 1 || it.([]any)[0] != "192.168.30.1" {
		t.Errorf("routers items %v", it)
	}
	code, m = f.write(t, "PUT", f.at(t, "/v1/reservations/{host:host001}/options/host-name"), f.etagNow(t), `{"value":"\"h1\""}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if _, has := items(m, "host-name"); has {
		t.Error("host-name has items")
	}
	tag = f.etagNow(t)
	for _, body := range []string{`{"value":"10.0.0.1","items":["10.0.0.2"]}`, `{"items":["10.0.0.1",""]}`} {
		w := f.do("PUT", f.at(t, "/v1/reservations/{host:host001}/options/domain-name-servers"), f.authHdr(), body, "If-Match", tag)
		if w.Code != 400 || !contains(w.Body.String(), "invalid_value") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	g := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:host001}"), f.authHdr(), ""))
	b, _ := json.Marshal(map[string]any{"options": g["options"], "statements": g["statements"]})
	if code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host001}"), tag, string(b)); code != 200 {
		t.Fatal("round trip", code, m)
	}
}
