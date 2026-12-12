package e2e

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// TestEndToEndProxy runs Mooring behind an in-test reverse proxy that answers
// on two public hostnames (Host rewritten to the upstream, X-Forwarded-*
// added): login on both, an Origin-checked write, the csrf refusal, the page
// object, SSE streaming and the UI shell. It never touches ns10.
func TestEndToEndProxy(t *testing.T) {
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2",
		"MOORING_ALLOWED_ORIGINS=https://mooring-a.test,https://mooring-b.test",
		"MOORING_TRUSTED_PROXIES=172.16.0.0/12,192.168.0.0/16,10.0.0.0/8,127.0.0.1")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("import = %d %s", code, e.scrub(string(b)))
	}

	upstream, err := url.Parse(e.base)
	if err != nil {
		t.Fatal(err)
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
		},
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		FlushInterval: -1,
	}
	proxy := httptest.NewServer(rp)
	t.Cleanup(proxy.Close)

	// The session cookie is Secure, so a jar would not send it to the plain-http
	// proxy listener: keep it per hostname and attach it by hand.
	cookies := map[string]*http.Cookie{}
	clients := map[string]*http.Client{}
	for _, h := range []string{"mooring-a.test", "mooring-b.test"} {
		clients[h] = &http.Client{Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	// do sends a request through the proxy as the given public hostname.
	do := func(host, method, path, origin, ifMatch, body string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, proxy.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if c := cookies[host]; c != nil {
			req.AddCookie(c)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		resp, err := clients[host].Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	const a, b = "mooring-a.test", "mooring-b.test"

	t.Run("health", func(t *testing.T) {
		if r, body := do(a, "GET", "/api/v1/health", "", "", ""); r.StatusCode != 200 {
			t.Fatalf("health = %d %s", r.StatusCode, e.scrub(string(body)))
		}
	})
	t.Run("login on both hostnames", func(t *testing.T) {
		for _, h := range []string{a, b} {
			tok, _ := json.Marshal(map[string]string{"token": e.token})
			r, body := do(h, "POST", "/api/v1/session", "https://"+h, "", string(tok))
			if r.StatusCode != 204 {
				t.Fatalf("%s login = %d %s", h, r.StatusCode, e.scrub(string(body)))
			}
			for _, c := range r.Cookies() {
				if c.Name == "mooring_session" {
					cookies[h] = &http.Cookie{Name: c.Name, Value: c.Value}
				}
			}
			if cookies[h] == nil {
				t.Fatalf("%s: no mooring_session cookie", h)
			}
		}
	})
	t.Run("write with matching origin, refuse a foreign one", func(t *testing.T) {
		r, body := do(a, "GET", "/api/v1/global", "", "", "")
		if r.StatusCode != 200 {
			t.Fatalf("global = %d %s", r.StatusCode, e.scrub(string(body)))
		}
		etag := r.Header.Get("ETag")
		var g map[string]any
		if err := json.Unmarshal(body, &g); err != nil {
			t.Fatal(err)
		}
		opts, _ := g["options"].([]any)
		opts = append(opts, map[string]any{"name": "domain-name", "op": "option", "value": `"proxy.test"`})
		patch, _ := json.Marshal(map[string]any{"options": opts})
		if r, body := do(a, "PATCH", "/api/v1/global", "https://"+a, etag, string(patch)); r.StatusCode != 200 {
			t.Fatalf("patch = %d %s", r.StatusCode, e.scrub(string(body)))
		}
		r, body = do(a, "PATCH", "/api/v1/global", "https://evil.test", etag, string(patch))
		var p struct {
			Errors []struct {
				Code string `json:"code"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(body, &p)
		if r.StatusCode != 403 || len(p.Errors) == 0 || p.Errors[0].Code != "csrf" {
			t.Fatalf("evil origin = %d %s", r.StatusCode, e.scrub(string(body)))
		}
	})
	t.Run("page object", func(t *testing.T) {
		r, body := do(b, "GET", "/api/v1/reservations?limit=1", "", "", "")
		var v struct {
			Page struct {
				Limit int `json:"limit"`
			} `json:"page"`
		}
		_ = json.Unmarshal(body, &v)
		if r.StatusCode != 200 || v.Page.Limit != 1 {
			t.Fatalf("reservations = %d %s", r.StatusCode, e.scrub(string(bytes.TrimSpace(body))))
		}
	})
	t.Run("events stream", func(t *testing.T) {
		req, _ := http.NewRequest("GET", proxy.URL+"/api/v1/events", nil)
		req.Host = a
		req.AddCookie(cookies[a])
		resp, err := clients[a].Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("events = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	})
	t.Run("not found and UI", func(t *testing.T) {
		if r, _ := do(a, "GET", "/api/v1/nope", "", "", ""); r.StatusCode != 404 {
			t.Fatalf("nope = %d", r.StatusCode)
		}
		r, body := do(a, "GET", "/", "", "", "")
		if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Type"), "text/html") || !bytes.Contains(bytes.ToLower(body), []byte("<html")) {
			t.Fatalf("/ = %d %q", r.StatusCode, r.Header.Get("Content-Type"))
		}
	})
}
