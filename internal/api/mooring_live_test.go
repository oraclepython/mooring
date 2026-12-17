package api

import (
	"slices"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// Settings take effect live (leg 17c2): each consumer reads s.Mooring() at use.

func mustPatch(t *testing.T, f *leaseFx, tag, body string) string {
	t.Helper()
	c, b, etag := f.patchMooring(tag, body)
	if c != 200 {
		t.Fatalf("patch %s: %d %s", body, c, b)
	}
	return etag
}

func TestLiveSessionIdle(t *testing.T) {
	f := moptFx(t)
	cookie := func() string {
		plain, err := f.srv.store.SessionCreate(t.Context(), f.tokID, time.Now().Add(-10*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return sessionCookie + "=" + plain
	}
	c := cookie()
	if w := f.do("GET", "/v1/settings/mooring", "", "", "Cookie", c); w.Code != 200 {
		t.Fatalf("default idle 30: %d %s", w.Code, w.Body.String())
	}
	c = cookie()
	mustPatch(t, f, `"0"`, `{"session_idle_minutes":5}`)
	if w := f.do("GET", "/v1/settings/mooring", "", "", "Cookie", c); w.Code != 401 {
		t.Fatalf("idle 5, seen 10m ago: %d %s", w.Code, w.Body.String())
	}
}

func TestLiveDeployBudget(t *testing.T) {
	f := moptFx(t, func(c *Config) {
		c.EnvSet = map[string]bool{"MOORING_RESTART_WAIT_S": true}
		c.RestartWait = 30 * time.Second
	})
	before := f.srv.DeployBudget()
	mustPatch(t, f, `"0"`, `{"restart_wait_seconds":90}`)
	// SocketHelper.WorstCase counts the restart wait twice (install and restore).
	if got := f.srv.DeployBudget() - before; got != 120*time.Second {
		t.Fatalf("budget grew by %v, want 120s (60s more restart wait, counted twice)", got)
	}
}

func TestStaleFindingThreshold(t *testing.T) {
	now := time.Now()
	st := &helperproto.TargetStatus{Running: true, StartedAt: now.Add(-6 * time.Minute).UTC().Format(time.RFC3339)}
	if got := staleFinding(st, store.LeaseSync{}, false, now, 5*time.Minute); len(got) != 1 {
		t.Errorf("6m old, threshold 5m: %v", got)
	}
	if got := staleFinding(st, store.LeaseSync{}, false, now, 12*time.Minute); len(got) != 0 {
		t.Errorf("6m old, threshold 12m: %v", got)
	}
}

func TestLiveDNSWrites(t *testing.T) {
	f, _ := newDNSFx(t)
	f.srv.RegisterMooringSettings()
	if err := f.srv.LoadMooringSettings(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m := body(t, f.do("GET", "/v1/dns", f.authHdr(), ""), 200); m["writes"] != "off" {
		t.Fatalf("%v", m)
	}
	mustPatch(t, f, `"0"`, `{"dns_writes":true}`)
	if m := body(t, f.do("GET", "/v1/dns", f.authHdr(), ""), 200); m["writes"] != "on" {
		t.Fatalf("%v", m)
	}
}

func TestLiveHistoryDays(t *testing.T) {
	f := moptFx(t)
	now := time.Now().UTC()
	f.putHistory(t, store.HistoryEntry{ID: "old", Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "created", Time: now.AddDate(0, 0, -31)})
	f.srv.pruneAll(t.Context())
	if got := evIDs(body(t, f.do("GET", "/v1/history", f.authHdr(), ""), 200)); !slices.Contains(got, "old") {
		t.Fatalf("default 180 days pruned it: %v", got)
	}
	mustPatch(t, f, `"0"`, `{"history_days":30}`)
	f.srv.pruneAll(t.Context())
	if got := evIDs(body(t, f.do("GET", "/v1/history", f.authHdr(), ""), 200)); slices.Contains(got, "old") {
		t.Fatalf("30 days kept it: %v", got)
	}
}
