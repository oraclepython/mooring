package api

import (
	"strings"
	"testing"
)

func TestServerWebUIPublic(t *testing.T) {
	f := newFixture(t, 0)
	w := f.do("GET", "/", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "not built") {
		t.Fatalf("GET /: %d %q", w.Code, w.Body.String())
	}
	if n := len(f.audit.entries); n != 0 {
		t.Errorf("audit entries: %d, want 0", n)
	}
	w = f.do("POST", "/", "", "")
	if w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" ||
		w.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("POST /: %d allow %q type %q", w.Code, w.Header().Get("Allow"), w.Header().Get("Content-Type"))
	}
}

func TestServerV1NotUI(t *testing.T) {
	f := newFixture(t, 0)
	for _, p := range []string{"/v1", "/v1/", "/v1/unknown"} {
		if w := f.do("GET", p, "", ""); w.Code != 401 {
			t.Errorf("%s unauthenticated: %d, want 401", p, w.Code)
		}
		w := f.do("GET", p, "Bearer "+f.token, "")
		if w.Code != 404 || w.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s authenticated: %d %q, want problem 404", p, w.Code, w.Header().Get("Content-Type"))
		}
	}
}
