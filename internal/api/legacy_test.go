package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func setLegacyV1Tests(t *testing.T, v bool) {
	old := legacyV1Tests
	legacyV1Tests = v
	t.Cleanup(func() { legacyV1Tests = old })
}

func TestV1Gone(t *testing.T) {
	setLegacyV1Tests(t, false)
	f := newFixture(t, 0)
	w := f.do("GET", "/v1/health", "", "")
	if w.Code != http.StatusGone {
		t.Fatalf("GET /v1/health = %d, want 410", w.Code)
	}
	var b struct {
		Errors []struct{ Code, Message string } `json:"errors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil || len(b.Errors) != 1 {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	if b.Errors[0].Code != "api_moved" || b.Errors[0].Message != "the API moved to /api/v1 (leg 17e); use /api/v1/health" {
		t.Errorf("error %+v", b.Errors[0])
	}
	if w := f.do("POST", "/v1/session", "", "{}"); w.Code != http.StatusGone {
		t.Errorf("POST /v1/session = %d, want 410", w.Code)
	}
	if w := f.do("GET", "/api/v1/health", "", ""); w.Code != http.StatusOK {
		t.Errorf("GET /api/v1/health = %d, want 200", w.Code)
	}
	if w := f.do("GET", "/v1x", "", ""); w.Code == http.StatusGone {
		t.Errorf("GET /v1x = 410, want the UI")
	}
}

func TestV1LegacyAlias(t *testing.T) {
	setLegacyV1Tests(t, false)
	f := newFixture(t, 0)
	f.srv.cfg.LegacyV1 = true
	if w := f.do("GET", "/v1/health", "", ""); w.Code != http.StatusOK {
		t.Errorf("GET /v1/health with LegacyV1 = %d, want 200", w.Code)
	}
}

func TestV1GoneNotAudited(t *testing.T) {
	setLegacyV1Tests(t, false)
	f := newFixture(t, 0)
	f.do("GET", "/v1/drift", "Bearer "+f.token, "")
	f.do("POST", "/v1/session", "", "{}")
	if len(f.audit.entries) != 0 {
		t.Errorf("audit entries: %d, want 0", len(f.audit.entries))
	}
}

func TestLoadConfigLegacyV1(t *testing.T) {
	env := map[string]string{}
	c, err := LoadConfig(nil, func(k string) string { return env[k] })
	if err != nil || c.LegacyV1 {
		t.Fatalf("unset: %v %v", c.LegacyV1, err)
	}
	env["MOORING_LEGACY_V1"] = "1"
	c, err = LoadConfig(nil, func(k string) string { return env[k] })
	if err != nil || !c.LegacyV1 {
		t.Fatalf("set: %v %v", c.LegacyV1, err)
	}
}
