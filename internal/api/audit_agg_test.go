package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestUnauthenticatedAggregated: 1000 bad requests from 10 remotes in one
// window write no row each, are all still answered 401, and become one
// aggregate row with the count and the distinct remote count; the log has
// one line for them, not one per request.
func TestUnauthenticatedAggregated(t *testing.T) {
	f := newFixture(t, 0)
	for i := 0; i < 1000; i++ {
		req := httptest.NewRequest("GET", "/v1/global", nil)
		req.Header.Set("Authorization", "Bearer wrong")
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:%d", i%10, 1000+i)
		w := httptest.NewRecorder()
		f.srv.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatalf("request %d: status %d", i, w.Code)
		}
	}
	if n := len(f.audit.entries); n != 0 {
		t.Fatalf("%d rows before the flush, want 0", n)
	}
	f.srv.FlushAudit(context.Background())
	f.srv.FlushAudit(context.Background()) // nothing new: no second row
	if len(f.audit.entries) != 1 {
		t.Fatalf("rows %+v, want 1", f.audit.entries)
	}
	e := f.audit.entries[0]
	if e.Method != "*" || e.Path != "unauthenticated" || e.Status != 401 || e.Count != 1000 || e.Remotes != 10 || e.TokenID != "" {
		t.Errorf("aggregate row %+v", e)
	}
	if n := strings.Count(f.logs.String(), "\n"); n != 1 {
		t.Errorf("%d log lines, want 1:\n%s", n, f.logs.String())
	}
	// An authenticated request is still audited one row each.
	f.do("POST", "/v1/echo", "Bearer "+f.token, "{}")
	if len(f.audit.entries) != 2 || f.audit.entries[1].Path != "/v1/echo" {
		t.Errorf("rows %+v", f.audit.entries)
	}
}

// TestRunAuditFlushesOnShutdown: ending RunAudit's context writes the
// pending aggregate.
func TestRunAuditFlushesOnShutdown(t *testing.T) {
	f := newFixture(t, 0)
	f.do("GET", "/v1/global", "", "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.srv.RunAudit(ctx, 0); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunAudit did not return")
	}
	if len(f.audit.entries) != 1 || f.audit.entries[0].Count != 1 {
		t.Fatalf("rows %+v", f.audit.entries)
	}
}

// TestAuditRetentionConfig: MOORING_AUDIT_RETENTION_DAYS defaults to 365,
// takes 0 and rejects junk.
func TestAuditRetentionConfig(t *testing.T) {
	get := func(v string) func(string) string {
		return func(k string) string {
			if k == "MOORING_AUDIT_RETENTION_DAYS" {
				return v
			}
			return ""
		}
	}
	for v, want := range map[string]int{"": 365, "0": 0, "30": 30} {
		c, err := LoadConfig(nil, get(v))
		if err != nil || c.AuditRetentionDays != want {
			t.Errorf("%q: %d, %v", v, c.AuditRetentionDays, err)
		}
	}
	for _, v := range []string{"-1", "x"} {
		if _, err := LoadConfig(nil, get(v)); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
}
