package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// liveFixture is a fixture whose live file holds src.
func liveFixture(t *testing.T, src string) (*fixture, string) {
	t.Helper()
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	f.srv.RegisterGlobal()
	path := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.LiveFile = path
	return f, path
}

func problemCode(t *testing.T, body string) string {
	t.Helper()
	var p struct {
		Errors []struct{ Code string } `json:"errors"`
	}
	if err := json.Unmarshal([]byte(body), &p); err != nil || len(p.Errors) == 0 {
		t.Fatalf("no problem code in %q (%v)", body, err)
	}
	return p.Errors[0].Code
}

// stripIDs blanks the entity ids of an export (random per import).
func stripIDs(s string) string {
	return regexp.MustCompile(`"id":"[a-z-]+=[0-9a-f-]{36}"`).ReplaceAllString(s, `"id":""`)
}

func TestImportLive(t *testing.T) {
	src := readFixture(t)
	f, _ := liveFixture(t, src)
	w := f.do("POST", "/v1/import/live", f.authHdr(), "")
	if w.Code != http.StatusCreated {
		t.Fatalf("import live: %d %s", w.Code, w.Body.String())
	}
	got := f.do("GET", "/v1/export", f.authHdr(), "")
	g := newFixture(t, 0)
	g.srv.RegisterRead()
	if w := g.do("POST", "/v1/import", g.authHdr(), src, "Content-Type", "text/plain"); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if want := g.do("GET", "/v1/export", g.authHdr(), ""); stripIDs(got.Body.String()) != stripIDs(want.Body.String()) {
		t.Fatal("export after import/live differs from export after import")
	}
	if w := f.do("POST", "/v1/import/live", f.authHdr(), ""); w.Code != http.StatusConflict {
		t.Fatalf("second import: %d", w.Code)
	}
	if w := f.do("POST", "/v1/import/live", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no auth: %d", w.Code)
	}
}

func TestLiveNotConfigured(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	for _, r := range [][2]string{{"POST", "/v1/import/live"}, {"GET", "/v1/live"}} {
		w := f.do(r[0], r[1], f.authHdr(), "")
		if w.Code != 404 || problemCode(t, w.Body.String()) != "no_live_file" {
			t.Errorf("%s %s: %d %s", r[0], r[1], w.Code, w.Body.String())
		}
	}
}

func TestLiveUnreadable(t *testing.T) {
	f, path := liveFixture(t, "SECRET-LIVE-TEXT-9d2\n")
	check := func(what string) {
		t.Helper()
		for _, r := range [][2]string{{"POST", "/v1/import/live"}, {"GET", "/v1/live"}} {
			w := f.do(r[0], r[1], f.authHdr(), "")
			b := w.Body.String()
			if w.Code != 503 || problemCode(t, b) != "live_unreadable" || !strings.Contains(b, path) || strings.Contains(b, "SECRET-LIVE-TEXT") {
				t.Errorf("%s %s %s: %d %s", what, r[0], r[1], w.Code, b)
			}
		}
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Log("running with access to mode 0000 files; skipping that case")
	} else {
		check("mode 0000")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("missing")
}

func decodeLive(t *testing.T, f *fixture) liveView {
	t.Helper()
	w := f.do("GET", "/v1/live", f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("live: %d %s", w.Code, w.Body.String())
	}
	var v liveView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLiveStatus(t *testing.T) {
	src := readFixture(t)
	f, path := liveFixture(t, src)
	w := f.do("POST", "/v1/import/live", f.authHdr(), "")
	if w.Code != 201 {
		t.Fatalf("import: %d", w.Code)
	}
	head := strings.Trim(w.Header().Get("ETag"), `"`)
	v := decodeLive(t, f)
	if !v.Parses || !v.Base.Equal || !v.Head.Equal || len(v.Base.SemanticDiff) != 0 || v.Size != len(src) || len(v.SHA256) != 64 {
		t.Fatalf("unchanged file: %+v", v)
	}

	if w := f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"changed.example"}]}`,
		"If-Match", draft.ETag(head), "Content-Type", "application/json"); w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	v = decodeLive(t, f)
	if v.Head.Equal || len(v.Head.SemanticDiff) == 0 || !v.Base.Equal {
		t.Fatalf("after draft change: %+v", v)
	}

	edited := strings.Replace(src, "default-lease-time 86400;", "default-lease-time 43200;", 1)
	if edited == src {
		t.Fatal("fixture edit missed")
	}
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	v = decodeLive(t, f)
	if v.Base.Equal || len(v.Base.SemanticDiff) == 0 {
		t.Fatalf("after edit on disk: %+v", v)
	}
}

func TestLiveRenderedEqual(t *testing.T) {
	f, path := liveFixture(t, readFixture(t))
	if w := f.do("POST", "/v1/import/live", f.authHdr(), ""); w.Code != 201 {
		t.Fatal(w.Code)
	}
	// Put the rendered head on disk: rendered_equal must then be true.
	d, err := f.srv.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := f.srv.pipeline.Revision(t.Context(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := renderBytes(m)
	if err != nil {
		t.Fatal(err)
	}
	if *decodeLive(t, f).RenderedEqual && string(out) != readFixture(t) {
		t.Fatal("rendered_equal true for bytes that differ from the render")
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	if v := decodeLive(t, f); !*v.RenderedEqual || !v.Head.Equal {
		t.Fatalf("rendered bytes on disk: %+v", v)
	}
}

func TestLiveStatusMasksSecret(t *testing.T) {
	src := readFixture(t)
	f, path := liveFixture(t, src)
	if w := f.do("POST", "/v1/import/live", f.authHdr(), ""); w.Code != 201 {
		t.Fatal(w.Code)
	}
	const other = "T3RoZXJTZWNyZXROb3RSZWFsTm90UmVhbA=="
	if err := os.WriteFile(path, []byte(strings.Replace(src, fixtureSecret, other, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	w := f.do("GET", "/v1/live", f.authHdr(), "")
	b := w.Body.String()
	if w.Code != 200 || strings.Contains(b, fixtureSecret) || strings.Contains(b, other) {
		t.Fatalf("%d %s", w.Code, b)
	}
	var v liveView
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if v.Base.Equal || !strings.Contains(b, "secret-changed") {
		t.Fatalf("secret difference not reported: %s", b)
	}
}

func TestLiveEmptyFile(t *testing.T) {
	for _, content := range []string{"", " \n\t\n"} {
		f, path := liveFixture(t, content)
		for _, r := range [][2]string{{"POST", "/v1/import/live"}, {"GET", "/v1/live"}} {
			w := f.do(r[0], r[1], f.authHdr(), "")
			b := w.Body.String()
			if w.Code != 503 || problemCode(t, b) != "live_unreadable" || !strings.Contains(b, path+" is empty") {
				t.Errorf("%q %s %s: %d %s", content, r[0], r[1], w.Code, b)
			}
		}
		// the failed import left the store empty: a real file still imports
		if err := os.WriteFile(path, []byte(readFixture(t)), 0o600); err != nil {
			t.Fatal(err)
		}
		if w := f.do("POST", "/v1/import/live", f.authHdr(), ""); w.Code != 201 {
			t.Errorf("import after empty: %d", w.Code)
		}
	}
}

func TestLiveNotImported(t *testing.T) {
	f, _ := liveFixture(t, readFixture(t))
	w := f.do("GET", "/v1/live", f.authHdr(), "")
	b := w.Body.String()
	if w.Code != 409 || problemCode(t, b) != "not_imported" || !strings.Contains(b, "POST /v1/import/live") {
		t.Fatalf("%d %s", w.Code, b)
	}
}

func TestLiveUnparseable(t *testing.T) {
	const leak = "LEAKED-LINE-TEXT-77"
	bad := "key k { secret " + fixtureSecret + "; }\nsubnet 10.0.0.0 netmask 255.255.255.0 { " + leak + " ??? \n"
	f, _ := liveFixture(t, bad)
	w := f.do("GET", "/v1/live", f.authHdr(), "")
	b := w.Body.String()
	var v liveView
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if w.Code != 200 || v.Parses || v.ParseError == "" || v.SHA256 == "" || v.Size != len(bad) ||
		!strings.Contains(b, `"base":null`) || !strings.Contains(b, `"head":null`) || !strings.Contains(b, `"rendered_equal":null`) {
		t.Fatalf("%d %s", w.Code, b)
	}
	if strings.Contains(b, leak) || strings.Contains(b, fixtureSecret) {
		t.Fatalf("body holds file content: %s", b)
	}
	w = f.do("POST", "/v1/import/live", f.authHdr(), "")
	b = w.Body.String()
	if w.Code != 422 || problemCode(t, b) != "live_unparseable" || strings.Contains(b, leak) || strings.Contains(b, fixtureSecret) {
		t.Fatalf("import: %d %s", w.Code, b)
	}
}

// adoptFixture imports the fixture from the live file and returns the
// fixture, the live path and the head ETag.
func adoptFixture(t *testing.T) (*fixture, string, string) {
	t.Helper()
	f, path := liveFixture(t, readFixture(t))
	f.srv.noAutoSeed = true // fixtures start unseeded (the seeding has its own tests)
	w := f.do("POST", "/v1/import/live", f.authHdr(), "")
	if w.Code != 201 {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	return f, path, w.Header().Get("ETag")
}

// patchDomain makes one draft change and returns the new head ETag.
func patchDomain(t *testing.T, f *fixture, tag string) string {
	t.Helper()
	w := f.do("PATCH", "/v1/global", f.authHdr(), `{"options":[{"name":"domain-name","op":"option","value":"adopted.example"}]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

// writeExport writes the rendered draft head, plus extra, to the live
// file: what an operator installs. (GET /v1/export is the masked model
// JSON, not dhcpd.conf, so the test renders the head itself.)
func writeExport(t *testing.T, f *fixture, path, extra string) {
	t.Helper()
	d, err := f.srv.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := f.srv.pipeline.Revision(t.Context(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := renderBytes(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, extra...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func adopt(f *fixture, tag string) *httptest.ResponseRecorder {
	if tag == "" {
		return f.do("POST", "/v1/live/adopt", f.authHdr(), "")
	}
	return f.do("POST", "/v1/live/adopt", f.authHdr(), "", "If-Match", tag)
}

func draftChanges(t *testing.T, f *fixture) int {
	t.Helper()
	w := f.do("GET", "/v1/draft", f.authHdr(), "")
	var v struct {
		Changes []json.RawMessage `json:"changes"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("draft: %d %s", w.Code, w.Body.String())
	}
	return len(v.Changes)
}

func TestAdoptInstalled(t *testing.T) {
	f, path, tag := adoptFixture(t)
	tag = patchDomain(t, f, tag)
	writeExport(t, f, path, "")
	w := adopt(f, tag)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":true`) || w.Header().Get("ETag") != tag {
		t.Fatalf("adopt: %d %s (ETag %s)", w.Code, w.Body.String(), w.Header().Get("ETag"))
	}
	if n := draftChanges(t, f); n != 0 {
		t.Fatalf("draft has %d changes after adopt", n)
	}
	if v := decodeLive(t, f); !v.Base.Equal || !v.Head.Equal || !*v.RenderedEqual {
		t.Fatalf("live after adopt: %+v", v)
	}
	d, err := f.srv.store.Draft(t.Context())
	if err != nil || draft.ETag(d.BaseID) != tag || d.BaseID != d.HeadID {
		t.Fatalf("draft %+v, %v", d, err)
	}
}

func TestAdoptNothingInstalled(t *testing.T) {
	f, _, tag := adoptFixture(t)
	tag = patchDomain(t, f, tag)
	w := adopt(f, tag)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":false`) || w.Header().Get("ETag") != tag {
		t.Fatalf("adopt: %d %s", w.Code, w.Body.String())
	}
	if n := draftChanges(t, f); n != 1 {
		t.Fatalf("draft has %d changes, want 1", n)
	}
}

// TestAdoptEmptyDraft: head equals base and the live file is the base:
// 200, nothing changed.
func TestAdoptEmptyDraft(t *testing.T) {
	f, _, tag := adoptFixture(t)
	w := adopt(f, tag)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":false`) || w.Header().Get("ETag") != tag {
		t.Fatalf("adopt: %d %s", w.Code, w.Body.String())
	}
	if n := draftChanges(t, f); n != 0 {
		t.Fatalf("draft has %d changes", n)
	}
}

func TestAdoptReformatted(t *testing.T) {
	f, path, tag := adoptFixture(t)
	tag = patchDomain(t, f, tag)
	writeExport(t, f, path, "\n")
	w := adopt(f, tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "live_reformatted" {
		t.Fatalf("adopt: %d %s", w.Code, w.Body.String())
	}
	if n := draftChanges(t, f); n != 1 {
		t.Fatalf("draft has %d changes, want 1", n)
	}
	if body := w.Body.String(); !strings.Contains(body, "render") || strings.Contains(body, "/v1/export") {
		t.Fatalf("message must name render and not /v1/export: %s", body)
	}
}

func TestAdoptDrift(t *testing.T) {
	f, path, tag := adoptFixture(t)
	tag = patchDomain(t, f, tag)
	const other = "T3RoZXJTZWNyZXROb3RSZWFsTm90UmVhbA=="
	src := readFixture(t)
	drift := strings.Replace(strings.Replace(src, "default-lease-time 86400;", "default-lease-time 43200;", 1), fixtureSecret, other, 1)
	if drift == src {
		t.Fatal("fixture edit missed")
	}
	if err := os.WriteFile(path, []byte(drift), 0o600); err != nil {
		t.Fatal(err)
	}
	w := adopt(f, tag)
	b := w.Body.String()
	if w.Code != 409 || problemCode(t, b) != "live_drift" {
		t.Fatalf("adopt: %d %s", w.Code, b)
	}
	if strings.Contains(b, fixtureSecret) || strings.Contains(b, other) {
		t.Fatalf("drift body holds a secret: %s", b)
	}
	var p struct {
		Base []map[string]string `json:"base_diff"`
		Head []map[string]string `json:"head_diff"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || len(p.Base) == 0 || len(p.Head) == 0 ||
		!strings.Contains(b, "default-lease-time") || !strings.Contains(b, "secret-changed") {
		t.Fatalf("drift diff missing: %s (%v)", b, err)
	}
	if n := draftChanges(t, f); n != 1 {
		t.Fatalf("draft has %d changes, want 1", n)
	}
}

func TestAdoptPreconditions(t *testing.T) {
	f, path, tag := adoptFixture(t)
	if w := adopt(f, ""); w.Code != http.StatusPreconditionRequired {
		t.Fatalf("no If-Match: %d", w.Code)
	}
	next := patchDomain(t, f, tag)
	writeExport(t, f, path, "")
	if w := adopt(f, tag); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("POST", "/v1/live/adopt", "", "", "If-Match", next); w.Code != http.StatusUnauthorized {
		t.Fatalf("no auth: %d", w.Code)
	}
	if n := draftChanges(t, f); n != 1 {
		t.Fatalf("draft has %d changes, want 1", n)
	}
}

// TestAdoptAuditsSHA: adopt reads the file itself, so a file changed after
// GET /v1/live is what it judges, and its audit row carries the SHA-256 of
// the bytes it read, never content.
func TestAdoptAuditsSHA(t *testing.T) {
	f, path, tag := adoptFixture(t)
	tag = patchDomain(t, f, tag)
	seen := decodeLive(t, f).SHA256
	writeExport(t, f, path, "")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	want := hex.EncodeToString(sum[:])
	if want == seen {
		t.Fatal("file did not change after GET /v1/live")
	}
	if w := adopt(f, tag); w.Code != 200 {
		t.Fatalf("adopt: %d %s", w.Code, w.Body.String())
	}
	var got []store.AuditEntry
	for _, e := range f.audit.entries {
		if e.Path == "/v1/live/adopt" {
			got = append(got, e)
		} else if e.LiveSHA256 != "" {
			t.Errorf("%s %s carries a live SHA-256", e.Method, e.Path)
		}
	}
	if len(got) != 1 || got[0].LiveSHA256 != want || got[0].Status != 200 {
		t.Fatalf("adopt audit rows %+v, want one with %s", got, want)
	}
	// a repeat adopt, now a no-op (head is the base), is audited with the
	// SHA-256 of what it read too
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	sum = sha256.Sum256(append(b, '\n'))
	if w := adopt(f, tag); w.Code != 200 {
		t.Fatalf("second adopt: %d %s", w.Code, w.Body.String())
	}
	last := f.audit.entries[len(f.audit.entries)-1]
	if last.Path != "/v1/live/adopt" || last.LiveSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("second adopt audit %+v", last)
	}
}

// TestLiveUnparseableSecretLine: a syntax error on a key's secret line
// shows neither the secret nor the line in any body or log.
func TestLiveUnparseableSecretLine(t *testing.T) {
	bad := "key k { algorithm hmac-sha256; secret " + fixtureSecret + " ??? ; }\n"
	f, _ := liveFixture(t, bad)
	check := func(what, b string) {
		t.Helper()
		if strings.Contains(b, fixtureSecret) || strings.Contains(b, "???") || strings.Contains(b, "algorithm hmac-sha256") {
			t.Fatalf("%s holds file content: %s", what, b)
		}
	}
	w := f.do("GET", "/v1/live", f.authHdr(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"parses":false`) {
		t.Fatalf("live: %d %s", w.Code, w.Body.String())
	}
	check("GET /v1/live", w.Body.String())
	w = f.do("POST", "/v1/import/live", f.authHdr(), "")
	if w.Code != 422 || problemCode(t, w.Body.String()) != "live_unparseable" {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	check("POST /v1/import/live", w.Body.String())
	check("log", f.logs.String())
}

func TestAdoptUnparseable(t *testing.T) {
	f, path, tag := adoptFixture(t)
	bad := "key k { algorithm hmac-sha256; secret " + fixtureSecret + " ??? ; }\n"
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	w := adopt(f, tag)
	b := w.Body.String()
	if w.Code != 422 || problemCode(t, b) != "live_unparseable" || strings.Contains(b, fixtureSecret) || strings.Contains(b, "???") {
		t.Fatalf("adopt: %d %s", w.Code, b)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if w := adopt(f, tag); w.Code != 503 || problemCode(t, w.Body.String()) != "live_unreadable" {
		t.Fatalf("missing file: %d %s", w.Code, w.Body.String())
	}
}
