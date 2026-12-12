package api

import (
	"net/http"
	"testing"
)

func TestAPIRootHealthPublic(t *testing.T) {
	f := newFixture(t, 0)
	if w := f.do("GET", "/api/v1/health", "", ""); w.Code != 200 {
		t.Fatalf("/api/v1/health: %d %s", w.Code, w.Body.String())
	}
}

func TestAPIRootSameAsV1(t *testing.T) {
	f, _ := globalFixture(t)
	a := f.do("GET", "/v1/global", f.authHdr(), "")
	b := f.do("GET", "/api/v1/global", f.authHdr(), "")
	if b.Code != 200 || a.Body.String() != b.Body.String() {
		t.Fatalf("api: %d, same body %v", b.Code, a.Body.String() == b.Body.String())
	}
	last := f.audit.entries[len(f.audit.entries)-1]
	if last.Path != "/v1/global" {
		t.Errorf("audit path %q", last.Path)
	}
}

func TestAPIRootUnauth(t *testing.T) {
	f, _ := globalFixture(t)
	if w := f.do("GET", "/api/v1/global", "", ""); w.Code != 401 {
		t.Fatalf("got %d", w.Code)
	}
}

func TestAPIRootUnknown(t *testing.T) {
	f, _ := globalFixture(t)
	before := len(f.audit.entries)
	for _, p := range []string{"/api", "/api/", "/api/v2/x", "/api/foo"} {
		w := f.do("GET", p, "", "")
		if w.Code != 404 || w.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: %d %q", p, w.Code, w.Header().Get("Content-Type"))
		}
	}
	if len(f.audit.entries) != before {
		t.Errorf("audited: %+v", f.audit.entries[before:])
	}
}

func TestAPIRootLeasesScope(t *testing.T) {
	f, _ := globalFixture(t)
	f.srv.HandleFunc("PUT /v1/leases", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	tok := scopedToken(t, f, "leases")
	if w := f.do("PUT", "/api/v1/leases", "Bearer "+tok, "{}"); w.Code != http.StatusNoContent {
		t.Fatalf("PUT /api/v1/leases: %d", w.Code)
	}
	w := f.do("GET", "/api/v1/draft", "Bearer "+tok, "")
	assertScopeDenied(t, w.Code, w.Body.String())
}
