package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/draft"
)

func TestPanicRecovered(t *testing.T) {
	f := newFixture(t, 0)
	w := f.do("GET", "/v1/panic", "Bearer "+f.token, "")
	if w.Code != 500 || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("panic: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if len(f.audit.entries) != 1 || f.audit.entries[0].Status != 500 {
		t.Errorf("audit %+v", f.audit.entries)
	}
	out := f.logs.String()
	if strings.Contains(out, "PANIC-VALUE") || strings.Contains(out, "goroutine") {
		t.Errorf("log carries the panic: %s", out)
	}
	if n := strings.Count(out, `"level":"ERROR"`); n != 1 {
		t.Errorf("error lines %d: %s", n, out)
	}
}

func TestLongPathTruncated(t *testing.T) {
	f := newFixture(t, 0)
	long := "/v1/" + strings.Repeat("a", 1000)
	f.do("GET", long, "Bearer "+f.token, "")
	f.do("GET", long, "", "")
	for _, e := range f.audit.entries {
		if len(e.Path) > maxPath || !strings.HasSuffix(e.Path, pathMarker) {
			t.Errorf("audit path %d bytes: %q", len(e.Path), e.Path)
		}
	}
	if len(f.audit.entries) != 1 { // the 401 is aggregated, not a row
		t.Errorf("audit %+v", f.audit.entries)
	}
	if strings.Contains(f.logs.String(), strings.Repeat("a", maxPath)) {
		t.Error("log carries the full path")
	}
}

func TestNotFoundAndMethodNotAllowed(t *testing.T) {
	f := newFixture(t, 0)
	auth := "Bearer " + f.token
	w := f.do("GET", "/v1/nope", auth, "")
	if w.Code != 404 || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("404: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	w = f.do("DELETE", "/v1/echo", auth, "")
	if w.Code != 405 || w.Header().Get("Content-Type") != "application/problem+json" || w.Header().Get("Allow") == "" {
		t.Errorf("405: %d %q allow %q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Allow"))
	}
}

func TestFailInternalAndBadRefusal(t *testing.T) {
	f := newFixture(t, 0)
	r := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	f.srv.fail(w, r, fmt.Errorf("db broke: %s", marker))
	if w.Code != 500 || strings.Contains(f.logs.String(), marker) {
		t.Errorf("internal: %d, logs %s", w.Code, f.logs)
	}
	w = httptest.NewRecorder()
	f.srv.fail(w, r, &draft.Refusal{Status: 200})
	if w.Code != 500 {
		t.Errorf("refusal status 200 gave %d", w.Code)
	}
}

func TestAuditFailureCounted(t *testing.T) {
	f := newFixture(t, 0)
	f.audit.failErr = errors.New("disk full " + marker)
	w := f.do("POST", "/v1/echo", "Bearer "+f.token, "{}")
	if w.Code != 200 {
		t.Errorf("request failed with audit: %d", w.Code)
	}
	if f.srv.AuditFailures() != 1 {
		t.Errorf("audit failures %d", f.srv.AuditFailures())
	}
	out := f.logs.String()
	if !strings.Contains(out, "audit failed") || strings.Contains(out, marker) {
		t.Errorf("audit failure log: %s", out)
	}
}

func TestErrorLogDropsMessages(t *testing.T) {
	var b strings.Builder
	l := ErrorLog(slog.New(slog.NewJSONHandler(&b, nil)))
	l.Printf("http: panic serving 1.2.3.4: %s\ngoroutine 1", marker)
	if out := b.String(); strings.Contains(out, marker) || !strings.Contains(out, `"level":"WARN"`) {
		t.Errorf("error log %q", out)
	}
}
