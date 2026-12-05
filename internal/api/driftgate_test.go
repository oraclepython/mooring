package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// gateFixture is a by-id pool fixture with a live file equal to the draft
// base's rendering, edited by edit; it returns the ids it needs.
func gateFixture(t *testing.T, edit func(string) string) (f *fixture, tag, pool, sub1 string) {
	t.Helper()
	f, tag = subnetFixture(t, poolSrc)
	f.byID = true
	subs, pools := f.subnetIDs()
	pool = pools["10.0.0.0_24/10.0.0.200-10.0.0.210"]
	sub1 = subs["10.0.1.0_24"]
	live := renderedRaw(t, f)
	if edit != nil {
		live = edit(live)
	}
	path := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(path, []byte(live), 0o600); err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.LiveFile = path
	return f, tag, pool, sub1
}

func recordDrift(t *testing.T, f *fixture, e store.DriftEvent) {
	t.Helper()
	if e.BaseRevision == "" { // a current record names the draft's base
		d, err := f.srv.store.Draft(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		e.BaseRevision = d.BaseID
	}
	if _, err := f.srv.store.DriftRecord(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

func editPoolRange(s string) string {
	return strings.Replace(s, "10.0.0.200 10.0.0.210", "10.0.0.200 10.0.0.215", 1)
}

func editSubnet1(s string) string {
	return strings.Replace(s, "subnet 10.0.1.0 netmask 255.255.255.0 {", "subnet 10.0.1.0 netmask 255.255.255.0 {\n\toption routers 10.0.1.1;", 1)
}

func gateOps(pool, sub string) string {
	return `[{"method":"PUT","path":"/v1/subnets/` + sub + `/options/routers","body":{"value":"10.0.1.254"}},
		{"method":"PATCH","path":"/v1/pools/` + pool + `","body":{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}}]`
}

func hasDriftWarning(m map[string]any) (string, bool) {
	l, _ := m["warnings"].([]any)
	for _, x := range l {
		w := x.(map[string]any)
		if w["check"] == "drift" {
			return w["message"].(string), true
		}
	}
	return "", false
}

func TestDriftGateNoRecord(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	code, m, body := f.batch(t, tag, gateOps(pool, sub))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if _, ok := hasDriftWarning(m); ok {
		t.Errorf("drift warning without a record: %s", body)
	}
}

func TestDriftGateClearRecord(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftClear})
	code, m, body := f.batch(t, tag, gateOps(pool, sub))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if _, ok := hasDriftWarning(m); ok {
		t.Errorf("drift warning on a clear record: %s", body)
	}
}

func TestDriftGateUnparseableRefusesBatchAndApply(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, nil)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftUnparseable, ParseError: "x"})
	code, _, body := f.batch(t, tag, gateOps(pool, sub))
	if code != 409 || problemCode(t, string(body)) != "live_unparseable" ||
		!strings.Contains(string(body), "dhcpd.conf does not parse (x); fix the live file before changing the draft") {
		t.Fatalf("batch: %d %s", code, body)
	}
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+gateOps(pool, sub)+`}`, "If-Match", tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "live_unparseable" {
		t.Fatalf("dry run: %d %s", w.Code, w.Body.String())
	}
	w = f.do("PATCH", "/v1/pools/"+pool, f.authHdr(), `{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}`, "If-Match", tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "live_unparseable" {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

// legacyOps is a store whose draft holds changes without stored operations.
type legacyOps struct{ store.Store }

func (legacyOps) DraftOps(context.Context) ([]store.Op, bool, error) { return nil, false, nil }

func TestDriftGateNotReplayable(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editSubnet1)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: sub, Field: "option"}}})
	f.srv.store = legacyOps{f.srv.store}
	code, _, body := f.batch(t, tag, gateOps(pool, sub))
	if code != 409 || problemCode(t, string(body)) != "draft_not_replayable" {
		t.Fatalf("batch: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

func TestDriftGateOverlapRefusesWholeBatch(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
	code, _, body := f.batch(t, tag, gateOps(pool, sub))
	paths, _ := problemOf(t, body)
	if code != 409 || problemCode(t, string(body)) != "drift_overlap" || len(paths) != 1 || paths[0] != "operations[1]" {
		t.Fatalf("batch: %d %v %s", code, paths, body)
	}
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+gateOps(pool, sub)+`}`, "If-Match", tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "drift_overlap" {
		t.Fatalf("dry run: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestDriftGateNoOverlapWarns(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editSubnet1)
	at := time.Date(2026, 12, 5, 9, 7, 0, 0, time.UTC)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, DetectedAt: at,
		Changed: []store.DriftChange{{EntityID: sub, Field: "option"}}})
	// The batch edits the pool and another subnet's option: sub is the drifted
	// one, so edit the pool only.
	code, m, body := f.batch(t, tag, `[{"method":"PATCH","path":"/v1/pools/`+pool+`","body":{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	msg, ok := hasDriftWarning(m)
	if !ok || msg != "live dhcpd.conf changed at 09:07 UTC, not by Mooring; this change does not overlap it. Reconcile before deploying." {
		t.Fatalf("warning %q %v in %s", msg, ok, body)
	}
	if f.etagNow(t) == tag {
		t.Error("batch not applied")
	}
}

func TestDriftGateSingleWriteOverlap(t *testing.T) {
	f, tag, pool, _ := gateFixture(t, editPoolRange)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
	w := f.do("PATCH", "/v1/pools/"+pool, f.authHdr(), `{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}`, "If-Match", tag)
	paths, _ := problemOf(t, w.Body.Bytes())
	if w.Code != 409 || problemCode(t, w.Body.String()) != "drift_overlap" || len(paths) != 1 || paths[0] != "" {
		t.Fatalf("patch: %d %v %s", w.Code, paths, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestOpEntity(t *testing.T) {
	for _, c := range []struct{ path, created, want string }{
		{"/v1/pools/pool=0192/options/x", "", "pool=0192"},
		{"/v1/profile/subnets/subnet=0192", "", "subnet=0192"},
		{"/v1/global/options/x", "", ""},
		{"/v1/pools", "pool=abc", "pool=abc"},
	} {
		if got := opEntity(c.path, c.created); got != c.want {
			t.Errorf("opEntity(%q, %q) = %q, want %q", c.path, c.created, got, c.want)
		}
	}
}

// TestDriftGatePoolRangeEdit: a hand edit of a pool's range, recorded with the
// changes draft.DriftChanges computes, refuses a batch that patches that pool.
func TestDriftGatePoolRangeEdit(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	live, err := os.ReadFile(f.srv.cfg.LiveFile)
	if err != nil {
		t.Fatal(err)
	}
	bm, _, err := f.srv.pipeline.Revision(context.Background(), mustDraft(t, f).BaseID)
	if err != nil {
		t.Fatal(err)
	}
	lm, _, err := model.FromFile(string(live))
	if err != nil {
		t.Fatal(err)
	}
	lm.CarryIDs(bm, nil)
	changed, err := draft.DriftChanges(bm, lm)
	if err != nil {
		t.Fatal(err)
	}
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: changed})
	ops := `[{"method":"PATCH","path":"/v1/pools/` + pool + `","body":{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}}]`
	code, _, body := f.batch(t, tag, ops)
	if code != 409 || problemCode(t, string(body)) != "drift_overlap" {
		t.Fatalf("batch: %d %s (sub %s)", code, body, sub)
	}
}

func mustDraft(t *testing.T, f *fixture) store.Draft {
	t.Helper()
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDriftGateStaleRecordIgnored(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, BaseRevision: "old",
		Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
	code, m, body := f.batch(t, tag, gateOps(pool, sub))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if _, ok := hasDriftWarning(m); ok {
		t.Errorf("drift warning on a stale record: %s", body)
	}
}

// badStoredOp is a store whose draft holds an op that no longer plans.
type badStoredOp struct{ store.Store }

func (badStoredOp) DraftOps(context.Context) ([]store.Op, bool, error) {
	return []store.Op{{Method: "PUT", Path: "/v1/nonexistent/x"}}, true, nil
}

func TestDriftGateUnplannableStoredOp(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editSubnet1)
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, BaseRevision: d.BaseID,
		Changed: []store.DriftChange{{EntityID: sub, Field: "option"}}})
	f.srv.store = badStoredOp{f.srv.store}
	code, _, body := f.batch(t, tag, gateOps(pool, sub))
	if code != 409 || problemCode(t, string(body)) != "draft_not_replayable" ||
		!strings.Contains(string(body), "a stored change of the draft can no longer be replayed (/v1/nonexistent/x); deploy or discard the draft") {
		t.Fatalf("batch: %d %s", code, body)
	}
}
