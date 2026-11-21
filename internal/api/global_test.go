package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// inheriting is a subnet, pool and host that inherit every global option
// (the fixture's other subnets and hosts override domain-name-servers).
const inheriting = "\nsubnet 192.168.50.0 netmask 255.255.255.0 { pool { range 192.168.50.100 192.168.50.200; } }\nhost inh { fixed-address 192.168.50.5; }\n"

// globalFixture is the ns10 fixture, plus inheriting, imported with the
// global routes.
func globalFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	f.srv.RegisterGlobal()
	if w := f.do("POST", "/v1/import", f.authHdr(), readFixture(t)+inheriting, "Content-Type", "text/plain"); w.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	w := f.do("GET", "/v1/global", f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("get global: %d %s", w.Code, w.Body.String())
	}
	return f, w.Header().Get("ETag")
}

// write is one If-Match write; a 200 must carry a new ETag and the full result.
func (f *fixture) write(t *testing.T, method, path, tag, body string) (int, map[string]any) {
	w := f.do(method, path, f.authHdr(), body, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code == 200 {
		if w.Header().Get("ETag") == "" || w.Header().Get("ETag") == tag {
			t.Errorf("%s %s: ETag %q", method, path, w.Header().Get("ETag"))
		}
		for _, k := range []string{"effects", "warnings", "pre_existing", "options", "statements"} {
			if _, ok := m[k]; !ok {
				t.Errorf("%s %s: no %q in %s", method, path, k, w.Body.String())
			}
		}
	}
	return w.Code, m
}

func hasStatement(m map[string]any, text string) bool {
	for _, s := range m["statements"].([]any) {
		if s.(map[string]any)["text"] == text {
			return true
		}
	}
	return false
}

func optionValue(m map[string]any, name string) (string, bool) {
	for _, o := range m["options"].([]any) {
		om := o.(map[string]any)
		if om["name"] == name {
			return om["value"].(string), true
		}
	}
	return "", false
}

func TestGlobalGet(t *testing.T) {
	f, _ := globalFixture(t)
	m := decodeObject(t, f.do("GET", "/v1/global", f.authHdr(), ""))
	if v, ok := optionValue(m, "ntp-servers"); !ok || v != "192.168.10.1" {
		t.Errorf("ntp-servers: %q %v", v, ok)
	}
	if !hasStatement(m, "default-lease-time 86400") || !hasStatement(m, "allow leasequery") {
		t.Errorf("statements: %v", m["statements"])
	}
}

func TestGlobalOptionRoundTrip(t *testing.T) {
	f, tag := globalFixture(t)
	code, m := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11, 192.168.10.12"}`)
	if code != 200 {
		t.Fatalf("put: %d %v", code, m)
	}
	if v, _ := optionValue(m, "domain-name-servers"); v != "192.168.10.11, 192.168.10.12" {
		t.Errorf("value %q", v)
	}
	if effs, _ := m["effects"].([]any); len(effs) == 0 {
		t.Error("domain-name-servers change has no effects")
	}
	// Add a new option, then delete it.
	tag = m["etag"].(string)
	code, m = f.write(t, "PUT", "/v1/global/options/nis-domain", tag, `{"value":"\"example.org\"","op":"default"}`)
	if code != 200 {
		t.Fatalf("add: %d %v", code, m)
	}
	if v, ok := optionValue(m, "nis-domain"); !ok || v != `"example.org"` {
		t.Errorf("domain-name %q %v", v, ok)
	}
	tag = m["etag"].(string)
	if code, m = f.write(t, "DELETE", "/v1/global/options/nis-domain", tag, ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if _, ok := optionValue(m, "nis-domain"); ok {
		t.Error("option still there")
	}
	if code, _ = f.write(t, "DELETE", "/v1/global/options/nis-domain", m["etag"].(string), ""); code != 404 {
		t.Errorf("delete absent: %d", code)
	}
}

func TestGlobalExpressionOption(t *testing.T) {
	f, tag := globalFixture(t)
	code, m := f.write(t, "PUT", "/v1/global/options/nis-domain", tag, `{"value":"= concat(\"a\", \"b\")"}`)
	if code != 200 {
		t.Fatalf("expression option: %d %v", code, m)
	}
	if v, _ := optionValue(m, "nis-domain"); !strings.HasPrefix(v, "= concat(") {
		t.Errorf("value %q", v)
	}
}

func TestGlobalStatementRoundTrip(t *testing.T) {
	f, tag := globalFixture(t)
	code, m := f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"default-lease-time 7200","replace":"default-lease-time 86400"}`)
	if code != 200 || !hasStatement(m, "default-lease-time 7200") || hasStatement(m, "default-lease-time 86400") {
		t.Fatalf("replace: %d %v", code, m["statements"])
	}
	tag = m["etag"].(string)
	if code, _ = f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"default-lease-time 1","replace":"default-lease-time 5"}`); code != 404 {
		t.Errorf("replace absent: %d", code)
	}
	code, m = f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"min-lease-time 300"}`)
	if code != 200 || !hasStatement(m, "min-lease-time 300") {
		t.Fatalf("add: %d %v", code, m)
	}
	tag = m["etag"].(string)
	if code, _ = f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"min-lease-time 300"}`); code != 409 {
		t.Errorf("duplicate add: %d", code)
	}
	code, m = f.write(t, "DELETE", "/v1/global/statements", tag, `{"statement":"min-lease-time 300"}`)
	if code != 200 || hasStatement(m, "min-lease-time 300") {
		t.Fatalf("delete: %d", code)
	}
	if code, _ = f.write(t, "DELETE", "/v1/global/statements", m["etag"].(string), `{"statement":"min-lease-time 300"}`); code != 404 {
		t.Errorf("delete absent: %d", code)
	}
}

func TestGlobalPatch(t *testing.T) {
	f, tag := globalFixture(t)
	body := `{"options":[{"name":"ntp-servers","op":"option","value":"192.168.10.2"}],"statements":[{"text":"authoritative"},{"text":"default-lease-time 600"}]}`
	code, m := f.write(t, "PATCH", "/v1/global", tag, body)
	if code != 200 {
		t.Fatalf("patch: %d %v", code, m)
	}
	if opts := m["options"].([]any); len(opts) != 1 {
		t.Errorf("options not replaced as a list: %v", opts)
	}
	if st := m["statements"].([]any); len(st) != 2 || !hasStatement(m, "default-lease-time 600") {
		t.Errorf("statements: %v", st)
	}
}

func TestGlobalStatementKindRefused(t *testing.T) {
	f, tag := globalFixture(t)
	for _, tc := range []struct{ stmt, want string }{
		{"option ntp-servers 192.168.10.3", "PUT /v1/global/options"},
		{"option fooo code 200 = text", "option definitions"},
		{"authoritative extra", ""},
	} {
		w := f.do("POST", "/v1/global/statements", f.authHdr(), `{"statement":"`+tc.stmt+`"}`, "If-Match", tag)
		if w.Code != 422 || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%q: %d %s", tc.stmt, w.Code, w.Body.String())
		}
	}
	// Not allowed at the top level: the message names where it is allowed.
	w := f.do("POST", "/v1/global/statements", f.authHdr(), `{"statement":"fixed-address 192.168.1.1"}`, "If-Match", tag)
	if w.Code != 422 || !strings.Contains(w.Body.String(), "allowed in") {
		t.Errorf("fixed-address: %d %s", w.Code, w.Body.String())
	}
}

func TestGlobalStaleETagAndDeployedView(t *testing.T) {
	f, tag := globalFixture(t)
	code, _ := f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"min-lease-time 300"}`)
	if code != 200 {
		t.Fatal(code)
	}
	// The old tag is now stale: 412, and the draft is unchanged.
	if code, _ = f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"min-lease-time 400"}`); code != http.StatusPreconditionFailed {
		t.Errorf("stale: %d", code)
	}
	if code, _ = f.write(t, "POST", "/v1/global/statements", "", `{"statement":"min-lease-time 400"}`); code != http.StatusPreconditionRequired {
		t.Errorf("no If-Match: %d", code)
	}
	head := decodeObject(t, f.do("GET", "/v1/global", f.authHdr(), ""))
	if !hasStatement(head, "min-lease-time 300") || hasStatement(head, "min-lease-time 400") {
		t.Errorf("draft: %v", head["statements"])
	}
	dep := decodeObject(t, f.do("GET", "/v1/global?view=deployed", f.authHdr(), ""))
	if hasStatement(dep, "min-lease-time 300") {
		t.Error("?view=deployed shows the draft's write")
	}
}
