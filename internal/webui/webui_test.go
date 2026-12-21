package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func checkHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	want := map[string]string{
		"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-hashes' 'sha256-S8qMpvofolR8Mpjy4kQvEm7m1q8clzU4dfDH0AmvZjo='; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

// placeholderHandler serves the embedded placeholder as if dist were unbuilt,
// whatever a local scripts/webui.sh run left in dist/.
func placeholderHandler(t *testing.T) http.Handler {
	t.Helper()
	b, err := embedded.ReadFile("placeholder.html")
	if err != nil {
		t.Fatal(err)
	}
	return handler(fstest.MapFS{"placeholder.html": {Data: b}})
}

func TestWebUIIndex(t *testing.T) {
	w := get(placeholderHandler(t), "/")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", w.Code, w.Header().Get("Content-Type"))
	}
	checkHeaders(t, w)
	if !strings.Contains(w.Body.String(), "not built") {
		t.Errorf("body %q", w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("Cache-Control %q", w.Header().Get("Cache-Control"))
	}
}

func TestWebUIFallback(t *testing.T) {
	w := get(placeholderHandler(t), "/reservations/foo")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "not built") {
		t.Fatalf("status %d body %q", w.Code, w.Body.String())
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("type %q", w.Header().Get("Content-Type"))
	}
	checkHeaders(t, w)
}

func TestWebUIAsset(t *testing.T) {
	fsys := fstest.MapFS{
		"placeholder.html":    {Data: []byte("<p>ph</p>")},
		"dist/index.html":     {Data: []byte("<p>idx</p>")},
		"dist/assets/app.js":  {Data: []byte("console.log(1)")},
		"dist/assets/x/y.css": {Data: []byte("a{}")},
	}
	h := handler(fsys)
	w := get(h, "/assets/app.js")
	ct := w.Header().Get("Content-Type")
	if w.Code != 200 || !(strings.HasPrefix(ct, "application/javascript") || strings.HasPrefix(ct, "text/javascript")) {
		t.Fatalf("status %d type %q", w.Code, ct)
	}
	if w.Body.String() != "console.log(1)" {
		t.Errorf("body %q", w.Body.String())
	}
	checkHeaders(t, w)
	// A directory is never listed; it falls back to index.html.
	if w := get(h, "/assets/"); !strings.Contains(w.Body.String(), "idx") {
		t.Errorf("dir body %q", w.Body.String())
	}
}

func TestWebUIPlaceholderWhenNoDist(t *testing.T) {
	fsys := fstest.MapFS{
		"placeholder.html": {Data: []byte("<p>ph</p>")},
		"dist/.gitkeep":    {},
	}
	h := handler(fsys)
	for _, p := range []string{"/", "/x/y"} {
		w := get(h, p)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "ph") {
			t.Errorf("%s: status %d body %q", p, w.Code, w.Body.String())
		}
		checkHeaders(t, w)
	}
}

func TestWebUIInlineScriptHash(t *testing.T) {
	sum := sha256.Sum256([]byte("boot()"))
	want := "script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';"
	fsys := fstest.MapFS{
		"dist/index.html": {Data: []byte(`<html><script src="/a.js"></script><script>boot()</script></html>`)},
	}
	w := get(handler(fsys), "/")
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
		t.Errorf("csp %q lacks %q", csp, want)
	}
	fsys = fstest.MapFS{"dist/index.html": {Data: []byte(`<script src="/a.js"></script>`)}}
	w = get(handler(fsys), "/")
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self';") {
		t.Errorf("csp %q", csp)
	}
}

func TestWebUIInlineScriptHashNonASCII(t *testing.T) {
	// strings.ToLower changes the length of "İ", so an index taken from a lowered copy is wrong.
	body := "İİİİ()"
	sum := sha256.Sum256([]byte(body))
	want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	fsys := fstest.MapFS{"dist/index.html": {Data: []byte("<script>" + body + "</SCRIPT><p>after</p>")}}
	w := get(handler(fsys), "/")
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
		t.Errorf("csp %q lacks %q", csp, want)
	}
}

var assetFS = fstest.MapFS{
	"placeholder.html":         {Data: []byte("<p>ph</p>")},
	"dist/index.html":          {Data: []byte("<p>idx</p>")},
	"dist/_app/immutable/a.js": {Data: []byte("console.log(1)")},
	"dist/_app/version.json":   {Data: []byte("{}")},
}

func TestWebUIMissingAsset(t *testing.T) {
	h := handler(assetFS)
	for _, p := range []string{"/_app/immutable/none.js", "/_app/none.json", "/_app/", "/favicon.ico", "/robots.txt"} {
		w := get(h, p)
		if w.Code != 404 || strings.Contains(w.Body.String(), "idx") {
			t.Errorf("%s: status %d body %q", p, w.Code, w.Body.String())
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control %q", p, cc)
		}
		checkHeaders(t, w)
	}
	for _, p := range []string{"/subnets/192.0.2.0_24", "/network/reservations/host=x/general", "/assets/", "/overview"} {
		w := get(h, p)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "idx") {
			t.Errorf("%s: status %d body %q", p, w.Code, w.Body.String())
		}
		checkHeaders(t, w)
	}
}

func TestWebUICacheHeaders(t *testing.T) {
	h := handler(assetFS)
	for p, want := range map[string]string{
		"/_app/immutable/a.js": "public, max-age=31536000, immutable",
		"/_app/version.json":   "no-cache",
		"/":                    "no-cache",
	} {
		if got := get(h, p).Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", p, got, want)
		}
	}
}

func TestAnnouncerHash(t *testing.T) {
	sum := sha256.Sum256([]byte(announcerStyle))
	got := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	if got != "sha256-S8qMpvofolR8Mpjy4kQvEm7m1q8clzU4dfDH0AmvZjo=" {
		t.Errorf("announcer hash %s", got)
	}
}
