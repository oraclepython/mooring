package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

const testOrigin = "http://example.com"

// touchRecorder records the touch argument of every SessionCheck.
type touchRecorder struct {
	store.Store
	mu      sync.Mutex
	touches []bool
}

func (t *touchRecorder) SessionCheck(ctx context.Context, plain string, now time.Time, touch bool, idle, max time.Duration) (string, time.Time, bool, error) {
	t.mu.Lock()
	t.touches = append(t.touches, touch)
	t.mu.Unlock()
	return t.Store.SessionCheck(ctx, plain, now, touch, idle, max)
}

func sessionFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, _ := globalFixture(t)
	f.srv.RegisterSession()
	return f, ""
}

// login logs in with the fixture's token and returns the cookie request header.
func login(t *testing.T, f *fixture) (cookie string, w *httptest.ResponseRecorder) {
	t.Helper()
	w = f.do("POST", "/v1/session", "", `{"token":"`+f.token+`"}`, "Origin", testOrigin)
	if w.Code != http.StatusNoContent {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			return c.Name + "=" + c.Value, w
		}
	}
	t.Fatal("no session cookie")
	return "", w
}

func firstErrCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := decodeObject(t, w)
	errs, _ := m["errors"].([]any)
	if len(errs) == 0 {
		return ""
	}
	e, _ := errs[0].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

func TestSessionLogin(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, w := login(t, f)
	sc := w.Header().Get("Set-Cookie")
	parts := strings.Split(sc, "; ")
	if !strings.HasPrefix(parts[0], sessionCookie+"=") || len(parts[0]) <= len(sessionCookie)+1 {
		t.Fatal("cookie has no value")
	}
	got := parts[1:]
	slices.Sort(got)
	want := []string{"HttpOnly", "Path=/", "SameSite=Strict", "Secure"}
	if !slices.Equal(got, want) {
		t.Errorf("cookie attributes %v, want %v", got, want)
	}
	if w := f.do("GET", "/v1/global", "", "", "Cookie", cookie); w.Code != 200 {
		t.Errorf("cookie GET /v1/global: %d", w.Code)
	}
	// The login is audited with the token's ID, via session.
	var found bool
	for _, e := range f.audit.entries {
		if e.Path == "/v1/session" && e.Method == "POST" && e.TokenID == f.tokID && e.Via == "session" && e.Status == 204 {
			found = true
		}
	}
	if !found {
		t.Errorf("login not audited: %+v", f.audit.entries)
	}
}

func TestSessionLoginBad(t *testing.T) {
	f, _ := sessionFixture(t)
	before := len(f.audit.entries)
	w := f.do("POST", "/v1/session", "", `{"token":"not-a-token"}`, "Origin", testOrigin)
	if w.Code != 401 || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("wrong token: %d, Set-Cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	if len(f.audit.entries) != before {
		t.Errorf("per-request audit row for a failed login: %+v", f.audit.entries[before:])
	}
	f.srv.FlushAudit(context.Background())
	if n := len(f.audit.entries); n != before+1 || f.audit.entries[n-1].Count != 1 {
		t.Errorf("aggregate not +1: %+v", f.audit.entries[before:])
	}
	w = f.do("POST", "/v1/session", "", `{"token":"`+f.token+`"}`, "Origin", "http://evil.example")
	if w.Code != 403 || firstErrCode(t, w) != "csrf" || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("foreign origin: %d %s", w.Code, w.Body.String())
	}
	w = f.do("POST", "/v1/session", "", `{"token":"`+f.token+`"}`)
	if w.Code != 403 || firstErrCode(t, w) != "csrf" {
		t.Errorf("no origin: %d %s", w.Code, w.Body.String())
	}
	w = f.do("POST", "/v1/session", "", `{}`, "Origin", testOrigin)
	if w.Code != 400 || firstErrCode(t, w) != "required" {
		t.Errorf("{}: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), f.token) {
		t.Error("token echoed")
	}
}

func TestSessionCSRF(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, _ := login(t, f)
	g := f.do("GET", "/v1/global", f.authHdr(), "")
	tag := g.Header().Get("ETag")
	body := `{"statements":[{"text":"authoritative"}]}`
	for name, hdr := range map[string][]string{
		"none":    {"Cookie", cookie, "If-Match", tag},
		"foreign": {"Cookie", cookie, "If-Match", tag, "Origin", "http://evil.example"},
	} {
		w := f.do("PATCH", "/v1/global", "", body, hdr...)
		if w.Code != 403 || firstErrCode(t, w) != "csrf" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if w := f.do("PATCH", "/v1/global", "", body, "Cookie", cookie, "If-Match", tag, "Origin", testOrigin); w.Code != 200 {
		t.Errorf("matching origin: %d %s", w.Code, w.Body.String())
	}
	// A cookie GET needs no Origin; bearer writes need none either.
	if w := f.do("GET", "/v1/global", "", "", "Cookie", cookie); w.Code != 200 {
		t.Errorf("cookie GET: %d", w.Code)
	}
	tag = f.do("GET", "/v1/global", f.authHdr(), "").Header().Get("ETag")
	if w := f.do("PATCH", "/v1/global", f.authHdr(), body, "If-Match", tag); w.Code != 200 {
		t.Errorf("bearer without Origin: %d %s", w.Code, w.Body.String())
	}
}

func TestSessionGet(t *testing.T) {
	f, _ := sessionFixture(t)
	rec := &touchRecorder{Store: f.srv.store}
	f.srv.store = rec
	cookie, _ := login(t, f)
	w := f.do("GET", "/v1/session", "", "", "Cookie", cookie)
	m := decodeObject(t, w)
	if w.Code != 200 || m["authenticated"] != true || m["via"] != "session" {
		t.Fatalf("session GET: %d %v", w.Code, m)
	}
	exp, _ := m["expires_at"].(string)
	if _, err := time.Parse(time.RFC3339, exp); err != nil {
		t.Errorf("expires_at %v", m["expires_at"])
	}
	if len(rec.touches) != 1 || rec.touches[0] {
		t.Errorf("GET /v1/session touched: %v", rec.touches)
	}
	f.do("GET", "/v1/global", "", "", "Cookie", cookie)
	if len(rec.touches) != 2 || !rec.touches[1] {
		t.Errorf("other requests must touch: %v", rec.touches)
	}
	w = f.do("GET", "/v1/session", f.authHdr(), "")
	m = decodeObject(t, w)
	if w.Code != 200 || m["via"] != "bearer" || m["authenticated"] != true {
		t.Fatalf("bearer GET: %d %v", w.Code, m)
	}
	if v, present := m["expires_at"]; !present || v != nil {
		t.Errorf("bearer expires_at %v, want null", v)
	}
	if w := f.do("GET", "/v1/session", "", ""); w.Code != 401 {
		t.Errorf("unauthenticated: %d", w.Code)
	}
}

func TestSessionLogout(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, _ := login(t, f)
	w := f.do("DELETE", "/v1/session", "", "", "Cookie", cookie, "Origin", testOrigin)
	if w.Code != 204 {
		t.Fatalf("logout: %d", w.Code)
	}
	if sc := w.Header().Get("Set-Cookie"); sc != sessionCookie+"=; Path=/; Max-Age=0; Secure; HttpOnly; SameSite=Strict" {
		t.Errorf("clearing cookie %q", sc)
	}
	if w := f.do("GET", "/v1/global", "", "", "Cookie", cookie); w.Code != 401 {
		t.Errorf("old cookie: %d", w.Code)
	}
	// By bearer, with no cookie: still 204 and a clearing cookie.
	w = f.do("DELETE", "/v1/session", f.authHdr(), "")
	if w.Code != 204 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("bearer logout: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	// A cookie logout is a write: CSRF applies.
	cookie, _ = login(t, f)
	if w := f.do("DELETE", "/v1/session", "", "", "Cookie", cookie); w.Code != 403 {
		t.Errorf("logout without Origin: %d", w.Code)
	}
}

func TestSessionLogoutBearerKeepsCookieSession(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, _ := login(t, f)
	w := f.do("DELETE", "/v1/session", f.authHdr(), "", "Cookie", cookie, "Origin", testOrigin)
	if w.Code != 204 || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("bearer logout: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	if w := f.do("GET", "/v1/global", "", "", "Cookie", cookie); w.Code != 200 {
		t.Errorf("cookie session after bearer logout: %d", w.Code)
	}
}

func TestSessionBearerWins(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, _ := login(t, f)
	w := f.do("GET", "/v1/global", "Bearer wrong", "", "Cookie", cookie)
	if w.Code != 401 {
		t.Errorf("wrong bearer with valid cookie: %d", w.Code)
	}
}

func TestSessionTokenRotated(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, _ := login(t, f)
	if err := f.srv.store.TokenDelete(context.Background(), f.tokID); err != nil {
		t.Fatal(err)
	}
	if w := f.do("GET", "/v1/global", "", "", "Cookie", cookie); w.Code != 401 {
		t.Errorf("cookie after token deleted: %d", w.Code)
	}
}

func TestAuditViaRows(t *testing.T) {
	f, _ := sessionFixture(t)
	cookie, _ := login(t, f)
	f.audit.entries = nil
	f.do("GET", "/v1/global", f.authHdr(), "")
	f.do("GET", "/v1/global", "", "", "Cookie", cookie)
	var vias []string
	for _, e := range f.audit.entries {
		vias = append(vias, e.Via)
	}
	if !slices.Equal(vias, []string{"bearer", "session"}) {
		t.Errorf("vias %v", vias)
	}
}

func TestSessionAllowedOrigins(t *testing.T) {
	f, _ := sessionFixture(t)
	f.srv.cfg.AllowedOrigins = []string{"https://mooring.example.org"}
	body := `{"token":"` + f.token + `"}`
	w := f.do("POST", "/v1/session", "", body, "Origin", "https://mooring.example.org")
	if w.Code != http.StatusNoContent {
		t.Fatalf("allowed origin: %d %s", w.Code, w.Body.String())
	}
	var cookie string
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c.Name + "=" + c.Value
		}
	}
	w = f.do("POST", "/v1/session", "", body, "Origin", "https://other.example.org")
	if w.Code != 403 || firstErrCode(t, w) != "csrf" {
		t.Errorf("other origin: %d %s", w.Code, w.Body.String())
	}
	w = f.do("PATCH", "/v1/global", "", `{}`, "Cookie", cookie, "Origin", "https://mooring.example.org")
	if w.Code == 403 {
		t.Errorf("cookie PATCH with allowed origin: 403 %s", w.Body.String())
	}
}
