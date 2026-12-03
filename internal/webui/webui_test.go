package webui

import (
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
		"Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestWebUIIndex(t *testing.T) {
	w := get(Handler(), "/")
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
	w := get(Handler(), "/reservations/foo")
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
		"index.html":     {Data: []byte("<p>idx</p>")},
		"assets/app.js":  {Data: []byte("console.log(1)")},
		"assets/x/y.css": {Data: []byte("a{}")},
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
