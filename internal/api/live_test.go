package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/draft"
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
	if want := g.do("GET", "/v1/export", g.authHdr(), ""); got.Body.String() != want.Body.String() {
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
	if !v.Base.Equal || !v.Head.Equal || len(v.Base.SemanticDiff) != 0 || v.Size != len(src) || len(v.SHA256) != 64 {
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
	if decodeLive(t, f).RenderedEqual && string(out) != readFixture(t) {
		t.Fatal("rendered_equal true for bytes that differ from the render")
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	if v := decodeLive(t, f); !v.RenderedEqual || !v.Head.Equal {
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
