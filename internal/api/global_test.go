package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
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
	if w.Code == 200 || w.Code == 201 {
		// A write equal to the head answers "changed": false with the same
		// ETag (Ruling R16); any other success carries a new one.
		if got := w.Header().Get("ETag"); got == "" || (got == tag) != (m["changed"] == false) {
			t.Errorf("%s %s: ETag %q", method, path, w.Header().Get("ETag"))
		}
		for _, k := range []string{"changed", "effects", "warnings", "pre_existing", "options", "statements"} {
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
		t.Errorf("nis-domain %q %v", v, ok)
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
	for _, o := range m["options"].([]any) {
		om := o.(map[string]any)
		if om["name"] == "nis-domain" && (om["expression"] != true || om["items"] != nil) {
			t.Errorf("expression option: %v", om)
		}
		if om["name"] == "ntp-servers" {
			if _, has := om["expression"]; has {
				t.Errorf("plain option has expression: %v", om)
			}
		}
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

func TestGlobalStatementExpr(t *testing.T) {
	const st = `ddns-hostname = concat("dyn-", binary-to-ascii(10, 8, "-", leased-address))`
	f, tag := globalFixture(t)
	code, m := f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"ddns-hostname = concat(\"dyn-\", binary-to-ascii(10, 8, \"-\", leased-address))"}`)
	if code != 200 || !hasStatement(m, st) {
		t.Fatalf("add: %d %v", code, m)
	}
	if g := decodeObject(t, f.do("GET", "/v1/global", f.authHdr(), "")); !hasStatement(g, st) {
		t.Errorf("GET: %v", g["statements"])
	}
	tag = m["etag"].(string)
	// A different expression is a different statement: delete must not match it.
	if code, _ = f.write(t, "DELETE", "/v1/global/statements", tag, `{"statement":"ddns-hostname = \"other\""}`); code != 404 {
		t.Errorf("delete other expression: %d", code)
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

// ordered is a small global body: interleaved options, parameters and two
// permits of one keyword, each with a comment naming it.
const ordered = `authoritative;
# c-lease
default-lease-time 600;
# c-ntp
option ntp-servers 192.168.10.1;
# c-pa
allow bootp;
# c-routers
option routers 192.168.10.254;
# c-pb
allow leasequery;
# c-max
max-lease-time 900;
`

// orderedFixture imports src (default ordered) with the global routes.
func orderedFixture(t *testing.T, src string) (*fixture, string) {
	t.Helper()
	if src == "" {
		src = ordered
	}
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	f.srv.RegisterGlobal()
	if w := f.do("POST", "/v1/import", f.authHdr(), src, "Content-Type", "text/plain"); w.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	return f, f.do("GET", "/v1/global", f.authHdr(), "").Header().Get("ETag")
}

// bodyKeys is the head's top-level items as "key=comment" in file order.
func bodyKeys(t *testing.T, f *fixture) []string {
	t.Helper()
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := f.srv.pipeline.Revision(context.Background(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range m.Global.Body {
		if k := itemKey(it); k != "" {
			c := ""
			for _, cm := range commentsOf(it) {
				c += cm.Text
			}
			out = append(out, k+"="+c)
		}
	}
	return out
}

func TestGlobalPatchInPlace(t *testing.T) {
	f, tag := orderedFixture(t, "")
	before := bodyKeys(t, f)
	code, _ := f.write(t, "PATCH", "/v1/global", tag, `{"options":[{"name":"ntp-servers","op":"option","value":"192.168.10.2"},{"name":"routers","op":"option","value":"192.168.10.254"}]}`)
	if code != 200 {
		t.Fatal(code)
	}
	if got := bodyKeys(t, f); strings.Join(got, "|") != strings.Join(before, "|") {
		t.Errorf("patching options moved or re-commented items:\n%v\n%v", before, got)
	}
}

func TestGlobalPatchKeepsPermitComments(t *testing.T) {
	f, tag := orderedFixture(t, "")
	body := `{"statements":[{"text":"authoritative"},{"text":"default-lease-time 600"},{"text":"allow leasequery"},{"text":"max-lease-time 900"},{"text":"allow bootp"}]}`
	if code, m := f.write(t, "PATCH", "/v1/global", tag, body); code != 200 {
		t.Fatal(code, m)
	}
	got := strings.Join(bodyKeys(t, f), "|")
	for _, want := range []string{`# c-pa`, `# c-pb`, `# c-lease`, `# c-max`} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %s in %s", want, got)
		}
	}
	for _, kv := range bodyKeys(t, f) {
		if strings.Contains(kv, "bootp") && !strings.HasSuffix(kv, "c-pa") || strings.Contains(kv, "leasequery") && !strings.HasSuffix(kv, "c-pb") {
			t.Errorf("comment on the wrong permit: %s", kv)
		}
	}
	// Option positions are untouched, and a removed statement is deleted.
	code, _ := f.write(t, "PATCH", "/v1/global", f.etagNow(t), `{"statements":[{"text":"authoritative"}]}`)
	if code != 200 || len(bodyKeys(t, f)) != 3 {
		t.Errorf("removal: %d %v", code, bodyKeys(t, f))
	}
}

func (f *fixture) etagNow(t *testing.T) string {
	t.Helper()
	return f.do("GET", "/v1/global", f.authHdr(), "").Header().Get("ETag")
}

// unchanged fails t if the draft head is not tag any more.
func (f *fixture) unchanged(t *testing.T, tag string) {
	t.Helper()
	if now := f.etagNow(t); now != tag {
		t.Errorf("refused write moved the head: %s -> %s", tag, now)
	}
}

func TestGlobalPatchDuplicatesRefused(t *testing.T) {
	f, tag := orderedFixture(t, "")
	for _, body := range []string{
		`{"options":[{"name":"ntp-servers","op":"option","value":"192.168.10.2"},{"name":"ntp-servers","op":"supersede","value":"192.168.10.3"}]}`,
		`{"statements":[{"text":"default-lease-time 1"},{"text":"default-lease-time 2"}]}`,
	} {
		w := f.do("PATCH", "/v1/global", f.authHdr(), body, "If-Match", tag)
		if w.Code != 422 || !strings.Contains(w.Body.String(), "[1]") {
			t.Errorf("%d %s", w.Code, w.Body.String())
		}
	}
	f.unchanged(t, tag)
}

func TestGlobalPostParamExistsAndPlacement(t *testing.T) {
	f, tag := orderedFixture(t, "")
	w := f.do("POST", "/v1/global/statements", f.authHdr(), `{"statement":"default-lease-time 7200"}`, "If-Match", tag)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "replace") {
		t.Errorf("existing param: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _ := f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"min-lease-time 300"}`); code != 200 {
		t.Fatal(code)
	}
	keys := bodyKeys(t, f)
	if !strings.HasPrefix(keys[len(keys)-1], "p:min-lease-time=") || !strings.HasPrefix(keys[len(keys)-2], "p:max-lease-time=") {
		t.Errorf("not placed after the last statement: %v", keys)
	}
}

func TestGlobalAmbiguousOption(t *testing.T) {
	// Import refuses repeated identities, so build the model directly.
	m := &model.Model{Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{
		&model.Option{Op: model.OpOption, Space: "dhcp", Name: "routers"},
		&model.Option{Op: model.OpSupersede, Space: "dhcp", Name: "routers"},
	}}}
	put, _, err := editGlobalOptionPut("routers", []byte(`{"value":"192.168.10.9"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	del, _, _ := editGlobalOptionDelete("dhcp.routers")
	for _, e := range []func(*model.Model) error{put, del} {
		var ref *draft.Refusal
		if err := e(m); !errors.As(err, &ref) || ref.Status != 409 || !strings.Contains(ref.Errors[0].Message, "ambiguous") {
			t.Errorf("got %v", err)
		}
	}
}

func TestGlobalOpChangeAndDhcpPrefix(t *testing.T) {
	f, tag := orderedFixture(t, "")
	code, _ := f.write(t, "PUT", "/v1/global/options/dhcp.routers", tag, `{"value":"192.168.10.253","op":"supersede"}`)
	if code != 200 {
		t.Fatal(code)
	}
	if b := f.do("GET", "/v1/draft", f.authHdr(), "").Body.String(); !strings.Contains(b, "op changed from option to supersede") {
		t.Errorf("summary: %s", b)
	}
}

func TestGlobalRefusalsLeaveDraftAndMaskSecrets(t *testing.T) {
	f, tag := globalFixture(t)
	for _, c := range [][3]string{
		{"DELETE", "/v1/global/options/nosuch-option", ""},
		{"POST", "/v1/global/statements", `{"statement":"option routers 1.2.3.4"}`},
		{"DELETE", "/v1/global/statements", `{"statement":"min-lease-time 9"}`},
	} {
		if w := f.do(c[0], c[1], f.authHdr(), c[2], "If-Match", tag); w.Code < 400 {
			t.Errorf("%v: %d", c, w.Code)
		}
	}
	f.unchanged(t, tag)
	if b := f.do("GET", "/v1/global", f.authHdr(), "").Body.String(); strings.Contains(b, fixtureSecret) {
		t.Error("GET /v1/global shows the secret")
	}
}

func TestGlobalPostPermit(t *testing.T) {
	f, tag := globalFixture(t)
	code, m := f.write(t, "POST", "/v1/global/statements", tag, `{"statement":"allow duplicates"}`)
	if code != 200 || !hasStatement(m, "allow duplicates") {
		t.Fatalf("permit: %d %v", code, m)
	}
}

// TestNoChangeWrite is Ruling R16: PATCH /v1/global {} stores nothing and
// answers 200 with the same ETag and "changed": false.
func TestNoChangeWrite(t *testing.T) {
	f, tag := globalFixture(t)
	ctx := context.Background()
	revs, _ := f.srv.store.Revisions(ctx)
	w := f.do("PATCH", "/v1/global", f.authHdr(), `{}`, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code != 200 || w.Header().Get("ETag") != tag || m["etag"] != tag || m["changed"] != false {
		t.Fatalf("no-op: %d ETag %s changed %v", w.Code, w.Header().Get("ETag"), m["changed"])
	}
	d, _ := f.srv.store.Draft(ctx)
	if now, _ := f.srv.store.Revisions(ctx); len(now) != len(revs) || len(d.Changes) != 0 {
		t.Fatalf("no-op stored: %d revisions (was %d), %d changes", len(now), len(revs), len(d.Changes))
	}
	if _, m := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11, 192.168.10.12"}`); m["changed"] != true {
		t.Errorf("real write: changed %v", m["changed"])
	}
}
