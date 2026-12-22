package api

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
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
	f.srv.cfg.EnvSet, f.srv.cfg.AuditRetentionDays = map[string]bool{"MOORING_AUDIT_RETENTION_DAYS": true}, 0
	go func() { f.srv.RunAudit(ctx); close(done) }()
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

// auditProbe records the contexts and cuts the audit housekeeping uses,
// and can fail the prune.
type auditProbe struct {
	*auditRecorder
	mu       sync.Mutex
	pruneErr error
	cuts     []time.Time
	ctxOK    []bool // per Audit or AuditPrune call: live, with a deadline within auditOpTimeout
}

func (p *auditProbe) note(ctx context.Context) {
	dl, ok := ctx.Deadline()
	p.mu.Lock()
	p.ctxOK = append(p.ctxOK, ctx.Err() == nil && ok && time.Until(dl) <= 5*time.Second)
	p.mu.Unlock()
}

func (p *auditProbe) Audit(ctx context.Context, e store.AuditEntry) error {
	p.note(ctx)
	return p.auditRecorder.Audit(ctx, e)
}

func (p *auditProbe) AuditPrune(ctx context.Context, before time.Time) (int, error) {
	p.note(ctx)
	p.mu.Lock()
	p.cuts = append(p.cuts, before)
	p.mu.Unlock()
	if p.pruneErr != nil {
		return 0, p.pruneErr
	}
	return p.auditRecorder.AuditPrune(ctx, before)
}

// runAuditStopped runs RunAudit with a context already ended, so it prunes
// (when retention > 0), flushes once and returns.
func runAuditStopped(t *testing.T, f *fixture, retention int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	f.srv.cfg.EnvSet, f.srv.cfg.AuditRetentionDays = map[string]bool{"MOORING_AUDIT_RETENTION_DAYS": true}, retention
	go func() { f.srv.RunAudit(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunAudit did not return")
	}
}

// TestRunAuditBoundedContexts: the prune and the shutdown flush run on a
// context that the stop does not cancel but that ends within 5 s, so a
// stuck database cannot hold the shutdown.
func TestRunAuditBoundedContexts(t *testing.T) {
	f := newFixture(t, 0)
	p := &auditProbe{auditRecorder: f.audit}
	f.srv.store = p
	f.do("GET", "/v1/global", "", "") // one pending unauthenticated request
	runAuditStopped(t, f, 30)
	if len(p.ctxOK) != 2 || !p.ctxOK[0] || !p.ctxOK[1] {
		t.Fatalf("prune and flush contexts ok = %v, want [true true]", p.ctxOK)
	}
}

// TestRunAuditFailuresLogged: a failing prune and a failing flush are each
// logged (the flush also counted); RunAudit still returns, no panic.
func TestRunAuditFailuresLogged(t *testing.T) {
	f := newFixture(t, 0)
	p := &auditProbe{auditRecorder: f.audit, pruneErr: errors.New("database is locked")}
	f.audit.failErr = errors.New("disk full")
	f.srv.store = p
	f.do("GET", "/v1/global", "", "")
	runAuditStopped(t, f, 30)
	logs := f.logs.String()
	if !strings.Contains(logs, "audit retention failed") || !strings.Contains(logs, `"audit failed"`) {
		t.Fatalf("failures not logged: %s", logs)
	}
	if n := f.srv.auditFailures.Load(); n != 1 {
		t.Errorf("audit failures = %d, want 1", n)
	}
}

// TestRunAuditZeroKeeps: retention 0 never prunes; 30 prunes at start with
// a cut 30 days back.
func TestRunAuditZeroKeeps(t *testing.T) {
	f := newFixture(t, 0)
	p := &auditProbe{auditRecorder: f.audit}
	f.srv.store = p
	runAuditStopped(t, f, 0)
	if len(p.cuts) != 0 {
		t.Fatalf("retention 0 pruned: %v", p.cuts)
	}
	runAuditStopped(t, f, 30)
	want := time.Now().AddDate(0, 0, -30)
	if len(p.cuts) != 1 || p.cuts[0].Sub(want).Abs() > time.Minute {
		t.Fatalf("cuts %v, want one near %v", p.cuts, want)
	}
}

// TestRunAuditResetsInterval: a change of audit_prune_hours takes effect at
// once, not after the old interval.
func TestRunAuditResetsInterval(t *testing.T) {
	f := moptFx(t)
	p := &auditProbe{auditRecorder: &auditRecorder{Store: f.srv.store}}
	f.srv.store = p
	if c, b, _ := f.patchMooring(`"0"`, `{"audit_prune_hours":168}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	old := auditHour
	auditHour = 100 * time.Millisecond // old interval 16.8 s, new 100 ms
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.srv.RunAudit(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; auditHour = old })
	count := func() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.cuts) }
	time.Sleep(50 * time.Millisecond)
	if n := count(); n != 1 {
		t.Fatalf("prunes before the patch = %d, want 1 (the one at start)", n)
	}
	if c, b, _ := f.patchMooring(`"1"`, `{"audit_prune_hours":1}`); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	deadline := time.Now().Add(2 * time.Second)
	for count() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if count() < 2 {
		t.Fatal("no prune after the interval was shortened")
	}
}
