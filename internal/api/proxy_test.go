package api

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func proxyReq(peer string, hdr ...string) *http.Request {
	r := httptest.NewRequest("GET", "http://10.0.0.2:18443/v1/x", nil)
	r.RemoteAddr = peer
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	return r
}

func proxySrv(t *testing.T) *Server {
	f := newFixture(t, 0)
	f.srv.cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	return f.srv
}

func TestExpectedOriginProxy(t *testing.T) {
	s := proxySrv(t)
	if got := s.expectedOrigin(proxyReq("192.0.2.1:5", "X-Forwarded-Host", "evil", "X-Forwarded-Proto", "https")); got != "http://10.0.0.2:18443" {
		t.Errorf("untrusted: %q", got)
	}
	r := proxyReq("10.0.0.5:1234", "X-Forwarded-Proto", "https", "X-Forwarded-Host", "mooring.example.org")
	if got := s.expectedOrigin(r); got != "https://mooring.example.org" {
		t.Errorf("trusted: %q", got)
	}
}

func TestClientAddr(t *testing.T) {
	s := proxySrv(t)
	for _, c := range []struct {
		peer, xff, want string
	}{
		{"10.0.0.5:1234", "203.0.113.7, 10.0.0.9", "203.0.113.7"},
		{"192.0.2.1:5", "203.0.113.7", "192.0.2.1"},
		{"10.0.0.5:1234", "garbage", "10.0.0.5"},
		{"10.0.0.5:1234", "10.0.0.8, 10.0.0.9", "10.0.0.8"},
	} {
		if got := s.clientAddr(proxyReq(c.peer, "X-Forwarded-For", c.xff)); got != c.want {
			t.Errorf("%s %q: %q want %q", c.peer, c.xff, got, c.want)
		}
	}
}

func TestLoginThroughProxy(t *testing.T) {
	f, _ := sessionFixture(t)
	f.srv.cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	r := httptest.NewRequest("POST", "http://10.0.0.2:18443/v1/session", strings.NewReader(`{"token":"`+f.token+`"}`))
	r.RemoteAddr = "10.0.0.5:1234"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "mooring.example.org")
	r.Header.Set("Origin", "https://mooring.example.org")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestLoadConfigProxyOrigins(t *testing.T) {
	env := func(k, v string) func(string) string {
		return func(n string) string {
			if n == k {
				return v
			}
			return ""
		}
	}
	c, err := LoadConfig(nil, env("MOORING_ALLOWED_ORIGINS", " https://a.example.org , http://b:8080,"))
	if err != nil || len(c.AllowedOrigins) != 2 || c.AllowedOrigins[0] != "https://a.example.org" || c.AllowedOrigins[1] != "http://b:8080" {
		t.Fatalf("origins: %+v %v", c.AllowedOrigins, err)
	}
	for _, v := range []string{"https://x/path", "ftp://x", "x", "https://x/"} {
		if _, err := LoadConfig(nil, env("MOORING_ALLOWED_ORIGINS", v)); err == nil || !strings.Contains(err.Error(), "MOORING_ALLOWED_ORIGINS") {
			t.Errorf("%q: %v", v, err)
		}
	}
	c, err = LoadConfig(nil, env("MOORING_TRUSTED_PROXIES", "10.0.0.0/8, 192.0.2.4"))
	if err != nil || len(c.TrustedProxies) != 2 || c.TrustedProxies[1] != netip.MustParsePrefix("192.0.2.4/32") {
		t.Fatalf("proxies: %+v %v", c.TrustedProxies, err)
	}
	if _, err := LoadConfig(nil, env("MOORING_TRUSTED_PROXIES", "nope")); err == nil || !strings.Contains(err.Error(), "MOORING_TRUSTED_PROXIES") {
		t.Errorf("nope: %v", err)
	}
}

// A forged X-Forwarded-Host from an untrusted peer must not let a foreign
// Origin pass the CSRF check on a cookie write (end to end through ServeHTTP).
func TestForgedForwardedHostRefused(t *testing.T) {
	f, _ := sessionFixture(t)
	f.srv.cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	cookie, _ := login(t, f)
	tag := f.do("GET", "/v1/global", f.authHdr(), "").Header().Get("ETag")
	w := f.do("PATCH", "/v1/global", "", `{"statements":[{"text":"authoritative"}]}`,
		"Cookie", cookie, "If-Match", tag, "Origin", "https://evil.example",
		"X-Forwarded-Host", "evil.example", "X-Forwarded-Proto", "https")
	if w.Code != 403 || firstErrCode(t, w) != "csrf" {
		t.Errorf("forged forwarded host: %d %s", w.Code, w.Body.String())
	}
}

// An encoded slash in the /api prefix must not leave RawPath disagreeing with
// Path: the request is routed on the same path auth and audit saw.
func TestAPIRootEncodedRawPath(t *testing.T) {
	f, _ := globalFixture(t)
	r := httptest.NewRequest("GET", "/api%2Fv1/global", nil)
	r.Header.Set("Authorization", "Bearer "+f.token)
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, r)
	want := f.do("GET", "/v1/global", "Bearer "+f.token, "")
	if w.Code != want.Code {
		t.Errorf("/api%%2Fv1/global = %d, /v1/global = %d", w.Code, want.Code)
	}
}
