package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func scopedToken(t *testing.T, f *fixture, scope string) string {
	t.Helper()
	_, plain, err := f.srv.store.TokenCreateScoped(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func assertScopeDenied(t *testing.T, code int, body string) {
	t.Helper()
	var p struct {
		Detail string `json:"detail"`
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	if code != http.StatusForbidden || json.Unmarshal([]byte(body), &p) != nil || len(p.Errors) != 1 ||
		p.Errors[0].Code != "scope_denied" || p.Detail != "this token may only call PUT /v1/leases" {
		t.Fatalf("got %d %s", code, body)
	}
}

func TestScopedTokenDenied(t *testing.T) {
	f, _ := globalFixture(t)
	f.srv.HandleFunc("PUT /v1/leases", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	tok := scopedToken(t, f, "leases")
	for _, c := range [][2]string{{"GET", "/v1/draft"}, {"POST", "/v1/leases"}, {"PUT", "/v1/leases/x"}, {"GET", "/v1/leases"}, {"DELETE", "/v1/session"},
		{"GET", "/v1/operations"}, {"GET", "/v1/operations/x"}, {"POST", "/v1/operations/x/resolve"}, {"GET", "/v1/engine"}} {
		w := f.do(c[0], c[1], "Bearer "+tok, "")
		assertScopeDenied(t, w.Code, w.Body.String())
	}
	if w := f.do("PUT", "/v1/leases", "Bearer "+tok, "{}"); w.Code != http.StatusNoContent {
		t.Fatalf("PUT /v1/leases: %d", w.Code)
	}
	if w := f.do("GET", "/v1/draft", f.authHdr(), ""); w.Code != 200 {
		t.Fatalf("full token: %d", w.Code)
	}
}

func TestScopedTokenUnknownScope(t *testing.T) {
	f, _ := globalFixture(t)
	tok := scopedToken(t, f, "bogus")
	w := f.do("GET", "/v1/draft", "Bearer "+tok, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("%d", w.Code)
	}
}

func TestScopedTokenNoSession(t *testing.T) {
	f, _ := sessionFixture(t)
	tok := scopedToken(t, f, "leases")
	w := f.do("POST", "/v1/session", "", `{"token":"`+tok+`"}`, "Origin", testOrigin)
	assertScopeDenied(t, w.Code, w.Body.String())
	if strings.Contains(w.Header().Get("Set-Cookie"), sessionCookie) {
		t.Fatal("cookie set")
	}
}
