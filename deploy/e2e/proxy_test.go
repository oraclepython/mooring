package e2e

import (
	"bufio"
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
	t.Run("export through the proxy", func(t *testing.T) {
		r, body := do(a, "GET", "/api/v1/reservations/export?format=csv&q=host007", "", "", "")
		cd := r.Header.Get("Content-Disposition")
		if r.StatusCode != 200 || !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".csv") {
			t.Fatalf("csv export = %d, Content-Disposition %q, %s", r.StatusCode, cd, e.scrub(string(body)))
		}
		if lines := strings.Split(strings.TrimSpace(string(body)), "\n"); len(lines) != 2 {
			t.Errorf("csv export has %d lines, want a header and one data row: %s", len(lines), e.scrub(string(body)))
		}
		r, body = do(a, "GET", "/api/v1/subnets/export?format=conf", "", "", "")
		if r.StatusCode != 200 || !strings.HasPrefix(string(body), "# Mooring export of subnets, draft revision") ||
			!strings.Contains(string(body), "# mooring-id: ") {
			t.Fatalf("subnets conf export = %d %s", r.StatusCode, e.scrub(string(body)))
		}
		r, body = do(a, "GET", "/api/v1/keys/export?format=conf", "", "", "")
		if r.StatusCode != 200 || strings.Contains(string(body), e2eSecret) {
			t.Fatalf("keys conf export = %d (secret present: %v)", r.StatusCode, strings.Contains(string(body), e2eSecret))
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
	// Last: it logs host b's session out, so nothing after it may use cookies[b].
	t.Run("events stream ends on logout", func(t *testing.T) {
		req, _ := http.NewRequest("GET", proxy.URL+"/api/v1/events", nil)
		req.Host = b
		req.AddCookie(cookies[b])
		resp, err := clients[b].Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("events = %d", resp.StatusCode)
		}
		lines := make(chan string, 64)
		go func() {
			defer close(lines)
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				lines <- sc.Text()
			}
		}()
		// next waits up to 5 s for a line satisfying ok; ended reports a closed stream.
		next := func(step string, ok func(string) bool) {
			t.Helper()
			timeout := time.After(5 * time.Second)
			for {
				select {
				case l, open := <-lines:
					if !open {
						t.Fatalf("%s: stream closed first", step)
					}
					if ok(l) {
						return
					}
				case <-timeout:
					t.Fatalf("%s: timed out", step)
				}
			}
		}
		next("retry line", func(l string) bool { return strings.HasPrefix(l, "retry:") })
		r, body := do(b, "DELETE", "/api/v1/session", "https://"+b, "", "")
		if r.StatusCode != 204 {
			t.Fatalf("logout = %d %s", r.StatusCode, e.scrub(string(body)))
		}
		next("session-ended event line", func(l string) bool { return l == "event: session-ended" })
		next("session-ended data line", func(l string) bool { return l == `data: {"reason":"logout"}` })
		timeout := time.After(5 * time.Second)
		for {
			select {
			case _, open := <-lines:
				if !open {
					return
				}
			case <-timeout:
				t.Fatalf("stream end (EOF): timed out")
			}
		}
	})
}

// TestEndToEndProxyAsyncDeploy deploys with Prefer: respond-async through a
// proxy that gives up on a silent upstream after 30 s (nginx proxy_read_timeout):
// the 202 comes at once, the steps and the result arrive on the SSE stream.
func TestEndToEndProxyAsyncDeploy(t *testing.T) {
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2",
		"MOORING_ALLOWED_ORIGINS=https://mooring-a.test",
		"MOORING_TRUSTED_PROXIES=172.16.0.0/12,192.168.0.0/16,10.0.0.0/8,127.0.0.1")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("import = %d %s", code, e.scrub(string(b)))
	}
	upstream, err := url.Parse(e.base)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(&httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
		},
		Transport:     &http.Transport{ResponseHeaderTimeout: 30 * time.Second, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		FlushInterval: -1,
	})
	t.Cleanup(proxy.Close)

	const host = "mooring-a.test"
	const origin = "https://" + host
	var cookie *http.Cookie
	newReq := func(method, path, ifMatch, body string, async bool) *http.Request {
		req, err := http.NewRequest(method, proxy.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if method != "GET" {
			req.Header.Set("Origin", origin)
		}
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		if async {
			req.Header.Set("Prefer", "respond-async")
		}
		return req
	}
	client := &http.Client{Timeout: 60 * time.Second}
	do := func(method, path, ifMatch, body string, async bool) (*http.Response, []byte) {
		t.Helper()
		resp, err := client.Do(newReq(method, path, ifMatch, body, async))
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}

	tok, _ := json.Marshal(map[string]string{"token": e.token})
	r, body := do("POST", "/api/v1/session", "", string(tok), false)
	if r.StatusCode != 204 {
		t.Fatalf("login = %d %s", r.StatusCode, e.scrub(string(body)))
	}
	for _, c := range r.Cookies() {
		if c.Name == "mooring_session" {
			cookie = &http.Cookie{Name: c.Name, Value: c.Value}
		}
	}
	if cookie == nil {
		t.Fatal("no mooring_session cookie")
	}

	// The SSE stream first, so no event is missed.
	resp, err := (&http.Client{}).Do(newReq("GET", "/api/v1/events", "", "", false))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("events: %v (resp %v)", err, resp)
	}
	t.Cleanup(func() { resp.Body.Close() })
	events := make(chan string, 256)
	go func() {
		defer close(events)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		defer func() { t.Logf("event stream ended: %v", sc.Err()) }()
		ev := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				events <- ev + "|" + strings.TrimPrefix(line, "data: ")
			}
		}
	}()

	// One draft change: host007 gets a free fixed address.
	r, body = do("GET", "/api/v1/reservations?name=host007", "", "", false)
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"reservations"`
	}
	if err := json.Unmarshal(body, &list); err != nil || r.StatusCode != 200 || len(list.Items) == 0 {
		t.Fatalf("reservations = %d %s", r.StatusCode, e.scrub(string(body)))
	}
	hostPath := "/api/v1/reservations/" + list.Items[0].ID
	r, body = do("GET", hostPath, "", "", false)
	if r.StatusCode != 200 {
		t.Fatalf("GET host = %d %s", r.StatusCode, e.scrub(string(body)))
	}
	if r, body = do("PATCH", hostPath, r.Header.Get("ETag"), `{"fixed_addresses":["192.168.30.102"]}`, false); r.StatusCode != 200 {
		t.Fatalf("PATCH host = %d %s", r.StatusCode, e.scrub(string(body)))
	}
	etag := e.etag("async deploy")

	began := time.Now()
	r, body = do("POST", "/api/v1/deployments", etag, "", true)
	took := time.Since(began)
	var d struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &d); err != nil || r.StatusCode != 202 || d.Status != "running" || d.ID == "" {
		t.Fatalf("deploy = %d %s, want 202 running", r.StatusCode, e.scrub(string(body)))
	}
	if took > 2*time.Second {
		t.Errorf("the 202 took %v, want under 2 s", took)
	}
	if !strings.HasSuffix(r.Header.Get("Location"), "/v1/deployments/"+d.ID) {
		t.Errorf("Location = %q", r.Header.Get("Location"))
	}

	stepOK := map[string]bool{}
	var result struct {
		ID         string `json:"id"`
		HTTPStatus int    `json:"http_status"`
		Body       struct {
			Status string `json:"status"`
		} `json:"body"`
	}
	logEvents := 0
	timeout := time.After(90 * time.Second)
wait:
	for {
		select {
		case s, ok := <-events:
			if !ok {
				t.Fatalf("event stream closed before deploy-result; steps ok: %v", stepOK)
			}
			ev, data, _ := strings.Cut(s, "|")
			switch ev {
			case "log-line":
				logEvents++
			case "deploy-step":
				var st struct {
					ID    string `json:"id"`
					Step  string `json:"step"`
					State string `json:"state"`
				}
				if json.Unmarshal([]byte(data), &st) == nil && (st.ID == "" || st.ID == d.ID) && st.State == "ok" {
					stepOK[st.Step] = true
				}
			case "deploy-result":
				if json.Unmarshal([]byte(data), &result) == nil && result.ID == d.ID {
					break wait
				}
			}
		case <-timeout:
			t.Fatalf("no deploy-result within 90 s; steps ok: %v", stepOK)
		}
	}
	if !stepOK["test"] || !stepOK["wait-ready"] {
		t.Errorf("deploy-step ok events = %v, want test and wait-ready", stepOK)
	}
	if result.HTTPStatus != 201 || result.Body.Status != "applied" {
		t.Fatalf("deploy-result = %+v, want 201 applied", result)
	}

	// The restart's dhcpd lines reach the stream as log-line events, at the
	// latest 10 s after the result.
	for lateLog := time.After(10 * time.Second); logEvents == 0; {
		select {
		case s, ok := <-events:
			if !ok {
				t.Fatal("event stream closed before a log-line event")
			}
			if strings.HasPrefix(s, "log-line|") {
				logEvents++
			}
		case <-lateLog:
			t.Fatal("no log-line event on the SSE stream although the restart logged lines")
		}
	}

	r, body = do("GET", "/api/v1/deployments/"+d.ID, "", "", false)
	var got struct {
		Steps  []any `json:"steps"`
		Result struct {
			HTTPStatus int `json:"http_status"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &got); err != nil || r.StatusCode != 200 || len(got.Steps) == 0 || got.Result.HTTPStatus != 201 {
		t.Fatalf("GET deployment = %d %s", r.StatusCode, e.scrub(string(body)))
	}

	logLines := func() int {
		r, body := do("GET", "/api/v1/log?limit=5", "", "", false)
		var l struct {
			Lines []any `json:"lines"`
			Items []any `json:"items"`
		}
		if r.StatusCode != 200 || json.Unmarshal(body, &l) != nil {
			t.Fatalf("log = %d %s", r.StatusCode, e.scrub(string(body)))
		}
		return len(l.Lines) + len(l.Items)
	}
	if logLines() == 0 {
		time.Sleep(2 * time.Second)
		if logLines() == 0 {
			t.Fatal("GET /v1/log has no line after the restart")
		}
	}

	r, body = do("GET", "/api/v1/instance", "", "", false)
	var inst map[string]any
	if err := json.Unmarshal(body, &inst); err != nil || r.StatusCode != 200 {
		t.Fatalf("instance = %d %s", r.StatusCode, e.scrub(string(body)))
	}
	if f, _ := inst["fqdn"].(string); f == "" {
		t.Errorf("instance has no fqdn: %v", inst)
	}
	if _, ok := inst["fqdn_source"]; !ok {
		t.Errorf("instance has no fqdn_source: %v", inst)
	}
}
