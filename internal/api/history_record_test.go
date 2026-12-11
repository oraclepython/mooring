package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

func (d *depFixture) history(t *testing.T) []store.HistoryEntry {
	t.Helper()
	es, err := d.srv.store.ListHistory(context.Background(), store.HistoryQuery{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

// addHost adds a reservation on top of tag and returns the new ETag.
func (d *depFixture) addHost(t *testing.T, tag, name, mac, ip string) string {
	t.Helper()
	w := d.do("POST", "/v1/reservations", d.authHdr(), `{"name":"`+name+`","mac":"`+mac+`","fixed_addresses":["`+ip+`"]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if w.Code != 201 {
		t.Fatalf("post host: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

func TestDeployRecordsHistory(t *testing.T) {
	d := newDepFixture(t)
	tag := d.addHost(t, d.tag, "hist1", "02:00:00:00:00:b1", "192.168.30.41")
	w := d.deploy(tag)
	m := body(t, w, 201)
	es := d.history(t)
	var host *store.HistoryEntry
	for i := range es {
		if es[i].Name == "hist1" {
			host = &es[i]
		}
	}
	if host == nil {
		t.Fatalf("no host entry in %+v", es)
	}
	rows, err := d.srv.store.DeploymentList(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	revID := rows[0].RevisionID
	if host.Entity != d.hostIDs()["hist1"] || host.Action != "created" || host.Cause != draft.CauseDeploy || host.By != "manual" ||
		host.Actor != d.tokID || host.Via != "bearer" || host.DeploymentID != m["id"] || host.RevisionID != revID || host.Before != nil {
		t.Fatalf("entry %+v (token %s)", *host, d.tokID)
	}
	var after map[string]any
	if err := json.Unmarshal(host.After, &after); err != nil || after["name"] != "hist1" {
		t.Fatalf("after %s %v", host.After, err)
	}
}

func TestRecordOnlyRecordsHistory(t *testing.T) {
	d := newDepFixture(t)
	_, tag1 := d.deployChange(t, d.tag, "first.example")
	n := len(d.history(t))
	b, _ := d.profileOnlyDeploy(t, tag1, "x")
	if b["record_only"] != true || b["status"] != "applied" {
		t.Fatalf("deploy %v", b)
	}
	if got := len(d.history(t)); got != n { // a profile edit is no entity change
		t.Fatalf("entries %d, want %d", got, n)
	}
}

func TestFailedDeployNoHistory(t *testing.T) {
	d := newDepFixture(t)
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad"}
	body(t, d.deploy(d.tag), 422)
	if es := d.history(t); len(es) != 0 {
		t.Fatalf("entries %+v", es)
	}
}

func TestRestoreRecordsHistory(t *testing.T) {
	d := newDepFixture(t)
	tag := d.addHost(t, d.tag, "hist2", "02:00:00:00:00:b2", "192.168.30.42")
	w := d.deploy(tag)
	body(t, w, 201)
	tag = w.Header().Get("ETag")
	imp := ""
	for _, r := range d.revisions(t) {
		if r.Cause == store.CauseImport {
			imp = r.ID
		}
	}
	body(t, d.restore(imp, tag), 201)
	for _, e := range d.history(t) {
		if e.Name == "hist2" && e.Cause == draft.CauseRestore && e.Action == "deleted" {
			return
		}
	}
	t.Fatalf("no restore entry: %+v", d.history(t))
}

func TestReconcileRecordsHistory(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	d.setLive(t, d.liveNow(t)+"host recon1 { hardware ethernet 02:00:00:00:00:c1; fixed-address 192.168.30.51; }\n")
	m := body(t, d.reconcile(tag), 201)
	if m["changed"] != true {
		t.Fatalf("reconcile %v", m)
	}
	var found bool
	for _, e := range d.history(t) {
		if e.Name == "recon1" {
			found = true
			if e.Cause != draft.CauseReconcile || e.DeploymentID != "" || e.Actor != d.tokID || e.Action != "created" {
				t.Fatalf("entry %+v", e)
			}
		}
	}
	if !found {
		t.Fatalf("no entry: %+v", d.history(t))
	}
}

type recordFails struct{ store.Store }

func (recordFails) RecordHistory(context.Context, []store.HistoryEntry) error {
	return errors.New("disk on fire")
}

func TestHistoryFailureProblemLine(t *testing.T) {
	d := newDepFixture(t)
	var buf bytes.Buffer
	d.srv.pipeline.Log = slog.New(slog.NewTextHandler(&buf, nil))
	d.srv.store = recordFails{d.srv.store}
	tag := d.addHost(t, d.tag, "hist3", "02:00:00:00:00:b3", "192.168.30.43")
	m := body(t, d.deploy(tag), 201)
	if m["status"] != "applied" {
		t.Fatalf("body %v", m)
	}
	if p, _ := m["problems"].([]any); len(p) != 1 || p[0] != draft.HistoryProblem {
		t.Fatalf("problems %v", m["problems"])
	}
	if s := buf.String(); !strings.Contains(s, "level=ERROR") || !strings.Contains(s, "change history not recorded") {
		t.Fatalf("log %q", s)
	}
}

type dropHistory struct{ store.Store }

func (dropHistory) RecordHistory(context.Context, []store.HistoryEntry) error { return nil }

func TestBackfill(t *testing.T) {
	d := newDepFixture(t)
	real := d.srv.store
	d.srv.store = dropHistory{real}
	tag := d.addHost(t, d.tag, "bf1", "02:00:00:00:00:d1", "192.168.30.61")
	w := d.deploy(tag)
	body(t, w, 201)
	_, tag2 := d.deployChange(t, w.Header().Get("ETag"), "second.example")
	rows0, _ := real.DeploymentList(context.Background())
	// restore the first deployment (host present, domain unchanged)
	first := rows0[len(rows0)-1].ID
	body(t, d.restore(first, tag2), 201)
	d.srv.store = real
	if es := d.history(t); len(es) != 0 {
		t.Fatalf("history not empty: %+v", es)
	}
	ctx := context.Background()
	run, err := d.srv.HistoryBackfill(ctx)
	if err != nil || run == nil {
		t.Fatal(run != nil, err)
	}
	if err := run(ctx); err != nil {
		t.Fatal(err)
	}
	es := d.history(t)
	deps, _ := real.DeploymentList(ctx)
	fin := map[string]time.Time{}
	for _, dp := range deps {
		fin[dp.ID] = dp.Finished
	}
	causes := map[string]int{}
	for _, e := range es {
		if e.Reason != backfillReason || e.Actor != "" || e.Via != "" || e.By != "manual" || !e.Time.Equal(fin[e.DeploymentID]) {
			t.Fatalf("entry %+v", e)
		}
		causes[e.Cause]++
	}
	if causes[draft.CauseDeploy] < 2 || causes[draft.CauseRestore] < 1 {
		t.Fatalf("causes %v in %+v", causes, es)
	}
	n := len(es)
	if run, err := d.srv.HistoryBackfill(ctx); err != nil || run != nil || len(d.history(t)) != n {
		t.Fatalf("second backfill: %v %v", run != nil, err)
	}
}

func TestSecretsNeverStored(t *testing.T) {
	d := newDepFixture(t)
	w := d.do("POST", "/v1/keys", d.authHdr(), `{"name":"k2","algorithm":"hmac-sha256","secret":"`+fakeSecretA+`"}`,
		"If-Match", d.tag, "Content-Type", "application/json")
	if w.Code != 201 {
		t.Fatalf("key: %d %s", w.Code, w.Body.String())
	}
	w = d.deploy(w.Header().Get("ETag"))
	body(t, w, 201)
	w = d.do("PATCH", "/v1/keys/k2", d.authHdr(), `{"secret":"`+fakeSecretB+`"}`,
		"If-Match", w.Header().Get("ETag"), "Content-Type", "application/json")
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	body(t, d.deploy(w.Header().Get("ETag")), 201)
	keyEntries := 0
	for _, e := range d.history(t) {
		if e.Name == "k2" {
			keyEntries++
		}
	}
	if keyEntries != 2 {
		t.Fatalf("key entries %d, want 2 (created, changed); log %s", keyEntries, d.logs.String())
	}
	b, _ := json.Marshal(d.history(t))
	for _, s := range []string{fakeSecretA, fakeSecretB, fixtureSecret} {
		if strings.Contains(string(b), s) {
			t.Fatalf("secret %s stored: %s", s, b)
		}
	}
}

// TestBackfillCutoffAndReconcile: a reconcile before the decision is
// backfilled (cause reconcile, no deployment); a deployment finished after
// the decision is not.
func TestBackfillCutoffAndReconcile(t *testing.T) {
	d := newDepFixture(t)
	real := d.srv.store
	d.srv.store = dropHistory{real}
	tag := d.emptyDraft(t)
	d.setLive(t, d.liveNow(t)+"host recon2 { hardware ethernet 02:00:00:00:00:c2; fixed-address 192.168.30.52; }\n")
	w := d.reconcile(tag)
	body(t, w, 201)
	ctx := context.Background()
	run, err := d.srv.HistoryBackfill(ctx)
	if err != nil || run == nil {
		t.Fatal(run != nil, err)
	}
	w2 := d.deploy(d.addHost(t, w.Header().Get("ETag"), "late1", "02:00:00:00:00:e1", "192.168.30.71"))
	late := body(t, w2, 201)["id"]
	d.srv.store = real
	if err := run(ctx); err != nil {
		t.Fatal(err)
	}
	var rec bool
	for _, e := range d.history(t) {
		if e.DeploymentID == late || e.Name == "late1" {
			t.Fatalf("a change after the cutoff was backfilled: %+v", e)
		}
		if e.Name == "recon2" && e.Cause == draft.CauseReconcile && e.DeploymentID == "" && e.Reason == backfillReason {
			rec = true
		}
	}
	if !rec {
		t.Fatalf("no reconcile entry: %+v", d.history(t))
	}
}
