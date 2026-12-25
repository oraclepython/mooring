package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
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
	if host.Entity != idOf(t, d.fixture, "host:hist1") || host.Action != "created" || host.Cause != draft.CauseDeploy || host.By != "manual" ||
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
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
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
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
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
	w = d.do("PATCH", d.at(t, "/v1/keys/{key:k2}"), d.authHdr(), `{"secret":"`+fakeSecretB+`"}`,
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
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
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

// restoreFx is a deploy fixture with the history routes.
func newRestoreFx(t *testing.T) *depFixture {
	t.Helper()
	d := newDepFixture(t)
	d.srv.RegisterHistory()
	return d
}

func (d *depFixture) entry(t *testing.T, name, action string) store.HistoryEntry {
	t.Helper()
	for _, e := range d.history(t) {
		if e.Kind == "host" && e.Name == name && e.Action == action {
			return e
		}
	}
	t.Fatalf("no %s entry for %s in %+v", action, name, d.history(t))
	return store.HistoryEntry{}
}

func (d *depFixture) headTag(t *testing.T) string {
	t.Helper()
	w := d.do("GET", "/v1/draft", d.authHdr(), "")
	if w.Code != 200 || w.Header().Get("ETag") == "" {
		t.Fatalf("draft: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

func (d *depFixture) restoreHist(id, tag string) *httptest.ResponseRecorder {
	hdr := []string{}
	if tag != "" {
		hdr = append(hdr, "If-Match", tag)
	}
	return d.do("POST", "/v1/history/"+id+"/restore", d.authHdr(), "", hdr...)
}

// deployedHost adds web01 and deploys it; returns the new head tag.
func (d *depFixture) deployedHost(t *testing.T) string {
	t.Helper()
	tag := d.addHost(t, d.tag, "web01", "02:00:00:00:00:c1", "192.168.30.51")
	w := d.deploy(tag)
	body(t, w, 201)
	return w.Header().Get("ETag")
}

func (d *depFixture) deleteHost(t *testing.T, id, tag string) string {
	t.Helper()
	w := d.do("DELETE", "/v1/reservations/"+id, d.authHdr(), "", "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

func TestRestoreDeletedHost(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	tag = d.deleteHost(t, id, tag)
	w := d.deploy(tag)
	body(t, w, 201)
	tag = w.Header().Get("ETag")
	e := d.entry(t, "web01", "deleted")
	r := d.restoreHist(e.ID, tag)
	m := body(t, r, 201)
	if _, has := m["new_id"]; has {
		t.Fatalf("new_id in %v", m)
	}
	if _, has := m["not_restored"]; has {
		t.Fatalf("not_restored in %v", m)
	}
	if g := d.do("GET", "/v1/draft/diff", d.authHdr(), ""); g.Code != 200 || !strings.Contains(g.Body.String(), "web01") {
		t.Fatalf("diff: %d %s", g.Code, g.Body.String())
	}
	g := body(t, d.do("GET", "/v1/reservations/"+id, d.authHdr(), ""), 200)
	if g["name"] != "web01" || !strings.Contains(fmt.Sprint(g["fixed_addresses"]), "192.168.30.51") {
		t.Fatalf("host %v", g)
	}
}

func TestRestoreDeletedIDTaken(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	tag = d.deleteHost(t, id, tag)
	w := d.deploy(tag)
	body(t, w, 201)
	tag = w.Header().Get("ETag")
	p := d.do("POST", "/v1/reservations", d.authHdr(), `{"id":"`+id+`","name":"other","mac":"02:00:00:00:00:c2","fixed_addresses":["192.168.30.52"]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if p.Code != 201 {
		t.Fatalf("recreate: %d %s", p.Code, p.Body.String())
	}
	e := d.entry(t, "web01", "deleted")
	m := body(t, d.restoreHist(e.ID, p.Header().Get("ETag")), 201)
	if m["new_id"] != true || m["id"] == id {
		t.Fatalf("answer %v", m)
	}
}

func TestRestoreChangedHost(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	p := d.do("PATCH", "/v1/reservations/"+id, d.authHdr(), `{"name":"web02","fixed_addresses":["192.168.30.56"]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if p.Code != 200 {
		t.Fatalf("patch: %d %s", p.Code, p.Body.String())
	}
	w := d.deploy(p.Header().Get("ETag"))
	body(t, w, 201)
	tag = w.Header().Get("ETag")
	var e store.HistoryEntry
	for _, h := range d.history(t) {
		if h.Entity == id && h.Action == "changed" {
			e = h
		}
	}
	if e.ID == "" {
		t.Fatalf("no changed entry: %+v", d.history(t))
	}
	m := body(t, d.restoreHist(e.ID, tag), 200)
	if _, has := m["not_restored"]; has {
		t.Fatalf("not_restored in %v", m)
	}
	if m["name"] != "web01" || !strings.Contains(fmt.Sprint(m["fixed_addresses"]), "192.168.30.51") {
		t.Fatalf("answer %v", m)
	}
	dr := d.do("GET", "/v1/draft", d.authHdr(), "")
	if strings.Contains(dr.Body.String(), `"mac"`) {
		t.Fatalf("stored change carries mac: %s", dr.Body.String())
	}
	// A second restore finds nothing to change.
	r := d.restoreHist(e.ID, d.headTag(t))
	if r.Code != 422 || !strings.Contains(r.Body.String(), "restore_unsupported") {
		t.Fatalf("again: %d %s", r.Code, r.Body.String())
	}
}

func TestRestoreUnsupported(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	c := d.entry(t, "web01", "created")
	r := d.restoreHist(c.ID, tag)
	if r.Code != 422 || !strings.Contains(r.Body.String(), "restore_unsupported") {
		t.Fatalf("created: %d %s", r.Code, r.Body.String())
	}
	if err := d.srv.store.RecordHistory(t.Context(), []store.HistoryEntry{{
		ID: "h-sub", Time: time.Now(), Entity: "x", Kind: "subnet", Name: "n", Action: "deleted", Before: json.RawMessage(`{"id":"x"}`)}}); err != nil {
		t.Fatal(err)
	}
	r = d.restoreHist("h-sub", tag)
	if r.Code != 422 || !strings.Contains(r.Body.String(), "restore_unsupported") {
		t.Fatalf("subnet: %d %s", r.Code, r.Body.String())
	}
}

func TestRestoreEntityGone(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	p := d.do("PATCH", "/v1/reservations/"+id, d.authHdr(), `{"name":"web02"}`, "If-Match", tag, "Content-Type", "application/json")
	w := d.deploy(p.Header().Get("ETag"))
	body(t, w, 201)
	var e store.HistoryEntry
	for _, h := range d.history(t) {
		if h.Entity == id && h.Action == "changed" {
			e = h
		}
	}
	tag = d.deleteHost(t, id, w.Header().Get("ETag"))
	r := d.restoreHist(e.ID, tag)
	if r.Code != 409 || !strings.Contains(r.Body.String(), "entity_gone") {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
}

func TestRestoreIPConflict(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	tag = d.deleteHost(t, id, tag)
	w := d.deploy(tag)
	body(t, w, 201)
	tag = d.addHost(t, w.Header().Get("ETag"), "db02", "02:00:00:00:00:c3", "192.168.30.51")
	direct := d.do("POST", "/v1/reservations", d.authHdr(), `{"name":"web01","mac":"02:00:00:00:00:c1","fixed_addresses":["192.168.30.51"]}`,
		"If-Match", tag, "Content-Type", "application/json")
	if direct.Code < 400 {
		t.Fatalf("direct post accepted: %d", direct.Code)
	}
	e := d.entry(t, "web01", "deleted")
	r := d.restoreHist(e.ID, tag)
	if r.Code != direct.Code {
		t.Fatalf("restore %d %s, direct %d %s", r.Code, r.Body.String(), direct.Code, direct.Body.String())
	}
	if dc, rc := histProblemCode(t, direct), histProblemCode(t, r); dc != rc {
		t.Fatalf("codes %q vs %q", rc, dc)
	}
	if got := d.headTag(t); got != tag {
		t.Fatalf("draft moved: %s -> %s", tag, got)
	}
}

func histProblemCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var p struct {
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
		Findings []struct {
			Check string `json:"check"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("problem %s: %v", w.Body.String(), err)
	}
	if len(p.Errors) > 0 {
		return p.Errors[0].Code
	}
	if len(p.Findings) > 0 {
		return p.Findings[0].Check
	}
	t.Fatalf("no code in %s", w.Body.String())
	return ""
}

func TestRestorePreconditions(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	tag2 := d.deleteHost(t, id, tag)
	w := d.deploy(tag2)
	body(t, w, 201)
	e := d.entry(t, "web01", "deleted")
	if r := d.restoreHist(e.ID, ""); r.Code != 428 {
		t.Fatalf("no If-Match: %d %s", r.Code, r.Body.String())
	}
	if r := d.restoreHist(e.ID, tag); r.Code != 412 {
		t.Fatalf("stale: %d %s", r.Code, r.Body.String())
	}
}

func TestRestoreNotFound(t *testing.T) {
	d := newRestoreFx(t)
	r := d.restoreHist("nope", d.tag)
	if r.Code != 404 || !strings.Contains(r.Body.String(), "not_found") {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
}

func (d *depFixture) seedHost(t *testing.T, id, action, before string) {
	t.Helper()
	// web01 may be deleted by now: its entry then names no entity.
	var entity string
	for _, h := range findHosts(headModel(t, d.fixture)) {
		if h.host.Name == "web01" {
			entity = h.host.ID
		}
	}
	if err := d.srv.store.RecordHistory(t.Context(), []store.HistoryEntry{{
		ID: id, Time: time.Now(), Entity: entity, Kind: "host", Name: "web01", Action: action, Before: json.RawMessage(before)}}); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreMaskedRefused(t *testing.T) {
	d := newRestoreFx(t)
	d.deployedHost(t)
	tag := d.headTag(t)
	for _, act := range []string{"deleted", "changed"} {
		d.seedHost(t, "h-m-"+act, act, `{"id":"x","name":"web01","options":[{"name":"x","op":"option","value":"[REDACTED]"}]}`)
		r := d.restoreHist("h-m-"+act, tag)
		if r.Code != 422 || histProblemCode(t, r) != "restore_unsupported" {
			t.Fatalf("%s: %d %s", act, r.Code, r.Body.String())
		}
		if got := d.headTag(t); got != tag {
			t.Fatalf("%s: draft moved", act)
		}
	}
}

func TestRestoreBlockParentRefused(t *testing.T) {
	d := newRestoreFx(t)
	d.deployedHost(t)
	tag := d.headTag(t)
	d.seedHost(t, "h-b-del", "deleted", `{"id":"x","name":"web01","parent":"block:abc/else","fixed_addresses":["192.168.30.77"]}`)
	d.seedHost(t, "h-b-chg", "changed", `{"name":"web01","parent":"block:abc/else"}`)
	for _, id := range []string{"h-b-del", "h-b-chg"} {
		r := d.restoreHist(id, tag)
		if r.Code != 422 || histProblemCode(t, r) != "restore_unsupported" || !strings.Contains(r.Body.String(), "block") {
			t.Fatalf("%s: %d %s", id, r.Code, r.Body.String())
		}
	}
}

func TestRestoreChangedOptionsStatementsParent(t *testing.T) {
	d := newRestoreFx(t)
	d.srv.RegisterGroups()
	tag := d.addHost(t, d.tag, "web01", "02:00:00:00:00:c1", "192.168.30.51")
	g := d.do("POST", "/v1/groups", d.authHdr(), `{"name":"g1"}`, "If-Match", tag, "Content-Type", "application/json")
	if g.Code != 201 {
		t.Fatalf("group: %d %s", g.Code, g.Body.String())
	}
	gid := decodeObject(t, g)["id"].(string)
	id := idOf(t, d.fixture, "host:web01")
	p := d.do("PATCH", "/v1/reservations/"+id, d.authHdr(),
		`{"options":[{"name":"routers","op":"option","value":"192.168.30.1"}],"statements":[{"text":"default-lease-time 300"}]}`,
		"If-Match", g.Header().Get("ETag"), "Content-Type", "application/json")
	if p.Code != 200 {
		t.Fatalf("patch1: %d %s", p.Code, p.Body.String())
	}
	w := d.deploy(p.Header().Get("ETag"))
	body(t, w, 201)
	p = d.do("PATCH", "/v1/reservations/"+id, d.authHdr(),
		`{"options":[{"name":"routers","op":"option","value":"192.168.30.2"}],"statements":[{"text":"default-lease-time 600"}],"parent":"`+gid+`"}`,
		"If-Match", w.Header().Get("ETag"), "Content-Type", "application/json")
	if p.Code != 200 {
		t.Fatalf("patch2: %d %s", p.Code, p.Body.String())
	}
	w = d.deploy(p.Header().Get("ETag"))
	body(t, w, 201)
	var e store.HistoryEntry
	for _, h := range d.history(t) {
		if h.Entity == id && h.Action == "changed" && e.ID == "" {
			e = h
		}
	}
	m := body(t, d.restoreHist(e.ID, w.Header().Get("ETag")), 200)
	s := fmt.Sprint(m["options"], m["statements"], m["parent"])
	if !strings.Contains(s, "192.168.30.1") || !strings.Contains(s, "default-lease-time 300") || m["parent"] != "global" {
		t.Fatalf("answer %v", m)
	}
}

// TestBackfillHonoursRetention: steps older than HistoryDays are not stored,
// but the newest of them is the "previous" model of the first step inside the
// window.
func TestBackfillHonoursRetention(t *testing.T) {
	d := newDepFixture(t)
	real := d.srv.store
	d.srv.pipeline.Entries = nil // the history hook writes, and that is dropped
	d.srv.store = dropHistory{real}
	d.srv.cfg.EnvSet = map[string]bool{"MOORING_HISTORY_DAYS": true}
	d.srv.cfg.HistoryDays = 180
	w1 := d.deploy(d.addHost(t, d.tag, "old1", "02:00:00:00:00:f1", "192.168.30.81"))
	body(t, w1, 201)
	time.Sleep(20 * time.Millisecond)
	mid := time.Now()
	time.Sleep(20 * time.Millisecond)
	w2 := d.deploy(d.addHost(t, w1.Header().Get("ETag"), "new1", "02:00:00:00:00:f2", "192.168.30.82"))
	body(t, w2, 201)
	d.srv.store = real
	ctx := context.Background()
	day := 24 * time.Hour
	// everything older than the window: nothing stored
	if err := d.srv.backfillBefore(ctx, time.Now().Add(400*day)); err != nil {
		t.Fatal(err)
	}
	if es := d.history(t); len(es) != 0 {
		t.Fatalf("entries older than the retention stored: %+v", es)
	}
	// window starts between the two deployments
	if err := d.srv.backfillBefore(ctx, mid.AddDate(0, 0, 180)); err != nil {
		t.Fatal(err)
	}
	es := d.history(t)
	if len(es) == 0 {
		t.Fatal("no entries in the window")
	}
	for _, e := range es {
		if e.Name != "new1" {
			t.Fatalf("entry outside the window or computed against nothing: %+v", e)
		}
	}
}

func TestHistoryFailureRecordsGap(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
	real := d.srv.store
	d.srv.store = recordFails{real}
	tag := d.addHost(t, d.tag, "hist4", "02:00:00:00:00:b4", "192.168.30.44")
	m := body(t, d.deploy(tag), 201)
	if p, _ := m["problems"].([]any); len(p) != 1 || p[0] != draft.HistoryProblem {
		t.Fatalf("problems %v", m["problems"])
	}
	gs, err := real.HistoryGaps(context.Background(), 10)
	if err != nil || len(gs) != 1 {
		t.Fatalf("gaps %+v %v", gs, err)
	}
	if g := gs[0]; g.Kind != store.HistoryGapHookFailed || g.DeploymentID != m["id"] || !strings.Contains(g.Detail, "disk on fire") {
		t.Fatalf("gap %+v", g)
	}
}

type recordPanics struct{ store.Store }

func (recordPanics) RecordHistory(context.Context, []store.HistoryEntry) error { panic("boom") }

func TestHistoryHookPanicRecordsGap(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
	real := d.srv.store
	d.srv.store = recordPanics{real}
	tag := d.addHost(t, d.tag, "hist5", "02:00:00:00:00:b5", "192.168.30.45")
	m := body(t, d.deploy(tag), 201)
	if m["status"] != "applied" {
		t.Fatalf("body %v", m)
	}
	if p, _ := m["problems"].([]any); len(p) != 1 || p[0] != draft.HistoryProblem {
		t.Fatalf("problems %v", m["problems"])
	}
	gs, _ := real.HistoryGaps(context.Background(), 10)
	if len(gs) != 1 || !strings.Contains(gs[0].Detail, "panic in history hook: boom") {
		t.Fatalf("gaps %+v", gs)
	}
}

type revisionsFail struct{ store.Store }

func (revisionsFail) Revisions(context.Context) ([]store.Revision, error) {
	return nil, errors.New("no revisions")
}

func TestBackfillFailureRecordsGap(t *testing.T) {
	d := newDepFixture(t)
	ctx := context.Background()
	real := d.srv.store
	d.srv.store = revisionsFail{real}
	fn, err := d.srv.HistoryBackfill(ctx)
	if err != nil || fn == nil || !d.srv.historyBackfilling.Load() {
		t.Fatal(fn != nil, err, d.srv.historyBackfilling.Load())
	}
	if err := fn(ctx); err == nil {
		t.Fatal("no error")
	}
	if d.srv.historyBackfilling.Load() {
		t.Fatal("still backfilling")
	}
	gs, _ := real.HistoryGaps(ctx, 10)
	if len(gs) != 1 || gs[0].Kind != store.HistoryGapBackfillFailed || !strings.Contains(gs[0].Detail, "no revisions") {
		t.Fatalf("gaps %+v", gs)
	}
}

func TestHistoryCheckUnrecordedDeployment(t *testing.T) {
	d := newDepFixture(t)
	ctx := context.Background()
	real := d.srv.store
	tag := d.addHost(t, d.tag, "chk1", "02:00:00:00:00:e1", "192.168.30.71")
	w := d.deploy(tag)
	body(t, w, 201)
	d.srv.pipeline.Entries = nil // the history hook writes, and that is dropped
	d.srv.store = dropHistory{real}
	id, _ := d.deployChange(t, w.Header().Get("ETag"), "third.example")
	d.srv.store = real
	for range 2 {
		if err := d.srv.HistoryCheckUnrecorded(ctx); err != nil {
			t.Fatal(err)
		}
		gs, _ := real.HistoryGaps(ctx, 10)
		if len(gs) != 1 || gs[0].Kind != store.HistoryGapNotRecorded || gs[0].DeploymentID != id {
			t.Fatalf("gaps %+v want %s", gs, id)
		}
	}
}

func TestHistoryCheckUnrecordedReconcile(t *testing.T) {
	d := newDepFixture(t)
	ctx := context.Background()
	real := d.srv.store
	tag := d.addHost(t, d.tag, "chk2", "02:00:00:00:00:e2", "192.168.30.72")
	w := d.deploy(tag)
	body(t, w, 201)
	d.tag = w.Header().Get("ETag")
	d.srv.store = dropHistory{real}
	tag = d.emptyDraft(t)
	d.setLive(t, d.liveNow(t)+"host recon2 { hardware ethernet 02:00:00:00:00:c2; fixed-address 192.168.30.52; }\n")
	body(t, d.reconcile(tag), 201)
	d.srv.store = real
	rev := ""
	for _, r := range d.revisions(t) {
		if r.Cause == store.CauseReconcile {
			rev = r.ID
		}
	}
	if err := d.srv.HistoryCheckUnrecorded(ctx); err != nil {
		t.Fatal(err)
	}
	gs, _ := real.HistoryGaps(ctx, 10)
	if len(gs) != 1 || gs[0].RevisionID != rev || gs[0].DeploymentID != "" || rev == "" {
		t.Fatalf("gaps %+v want %s", gs, rev)
	}
}

func TestHistoryCheckUnrecordedEmptyHistory(t *testing.T) {
	d := newDepFixture(t)
	ctx := context.Background()
	if err := d.srv.HistoryCheckUnrecorded(ctx); err != nil {
		t.Fatal(err)
	}
	if gs, _ := d.srv.store.HistoryGaps(ctx, 10); len(gs) != 0 {
		t.Fatalf("gaps %+v", gs)
	}
}

func TestRestoreDeletedNotRestoredComments(t *testing.T) {
	d := newRestoreFx(t)
	tag := d.deployedHost(t)
	id := idOf(t, d.fixture, "host:web01")
	tag = d.deleteHost(t, id, tag)
	w := d.deploy(tag)
	body(t, w, 201)
	e := d.entry(t, "web01", "deleted")
	var b map[string]any
	if err := json.Unmarshal(e.Before, &b); err != nil {
		t.Fatal(err)
	}
	b["comments"] = []string{"old note"}
	nb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	d.seedHost(t, "h-c-del", "deleted", string(nb))
	m := body(t, d.restoreHist("h-c-del", d.headTag(t)), 201)
	if fmt.Sprint(m["not_restored"]) != "[comments]" {
		t.Fatalf("answer %v", m)
	}
}

func TestRestoreCommentsOnlyRefused(t *testing.T) {
	d := newRestoreFx(t)
	d.deployedHost(t)
	tag := d.headTag(t)
	d.seedHost(t, "h-c-only", "changed", `{"name":"web01","comments":["old note"]}`)
	r := d.restoreHist("h-c-only", tag)
	if r.Code != 422 || histProblemCode(t, r) != "restore_unsupported" || !strings.Contains(r.Body.String(), "only the comments differ") {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if got := d.headTag(t); got != tag {
		t.Fatal("draft moved")
	}
}

func TestRestoreChangedNotRestoredComments(t *testing.T) {
	d := newRestoreFx(t)
	d.deployedHost(t)
	tag := d.headTag(t)
	d.seedHost(t, "h-c-chg", "changed", `{"name":"web09","comments":["old note"]}`)
	m := body(t, d.restoreHist("h-c-chg", tag), 200)
	if fmt.Sprint(m["not_restored"]) != "[comments]" || m["name"] != "web09" {
		t.Fatalf("answer %v", m)
	}
}

func TestRestoreNoCommentsKeyNoNotice(t *testing.T) {
	d := newRestoreFx(t)
	d.deployedHost(t)
	tag := d.headTag(t)
	d.seedHost(t, "h-nc", "changed", `{"name":"web09"}`)
	m := body(t, d.restoreHist("h-nc", tag), 200)
	if _, has := m["not_restored"]; has {
		t.Fatalf("not_restored in %v", m)
	}
}

func TestRestoreEqualCommentsNoNotice(t *testing.T) {
	d := newRestoreFx(t)
	d.deployedHost(t)
	tag := d.headTag(t)
	d.seedHost(t, "h-eq", "changed", `{"name":"web09","comments":[]}`)
	m := body(t, d.restoreHist("h-eq", tag), 200)
	if _, has := m["not_restored"]; has {
		t.Fatalf("not_restored in %v", m)
	}
}

// A failed deployment changed nothing, so the backfill skips it (B-151).
func TestBackfillSkipsFailedDeployment(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
	real := d.srv.store
	d.srv.store = dropHistory{real}
	tag := d.addHost(t, d.tag, "bfok", "02:00:00:00:00:d2", "192.168.30.62")
	w := d.deploy(tag)
	applied := body(t, w, 201)["id"]
	tag = d.addHost(t, w.Header().Get("ETag"), "bfbad", "02:00:00:00:00:d3", "192.168.30.63")
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad"}
	body(t, d.deploy(tag), 422)
	d.srv.store = real
	ctx := context.Background()
	deps, err := real.DeploymentList(ctx)
	if err != nil || len(deps) != 2 {
		t.Fatalf("want one applied and one failed deployment: %+v %v", deps, err)
	}
	run, err := d.srv.HistoryBackfill(ctx)
	if err != nil || run == nil {
		t.Fatal(run != nil, err)
	}
	if err := run(ctx); err != nil {
		t.Fatal(err)
	}
	es := d.history(t)
	if len(es) == 0 {
		t.Fatal("no entries")
	}
	for _, e := range es {
		if e.DeploymentID != applied || e.Name == "bfbad" {
			t.Fatalf("entry not of the applied deployment: %+v", e)
		}
	}
}

// A backfill that fails leaves the history empty, so the next start runs it
// again (B-151).
func TestBackfillRetriesAfterFailure(t *testing.T) {
	for name, broken := range map[string]func(store.Store) store.Store{
		"read revision": func(s store.Store) store.Store { return revisionsFail{s} },
		"store entries": func(s store.Store) store.Store { return recordFails{s} },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDepFixture(t)
			d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
			ctx := context.Background()
			real := d.srv.store
			d.srv.store = dropHistory{real}
			body(t, d.deploy(d.addHost(t, d.tag, "bfre", "02:00:00:00:00:d4", "192.168.30.64")), 201)
			d.srv.store = broken(real)
			run, err := d.srv.HistoryBackfill(ctx)
			if err != nil || run == nil {
				t.Fatal(run != nil, err)
			}
			if err := run(ctx); err == nil {
				t.Fatal("no error")
			}
			d.srv.store = real
			if es := d.history(t); len(es) != 0 {
				t.Fatalf("history after the failure: %+v", es)
			}
			gs, err := real.HistoryGaps(ctx, 10)
			if err != nil || len(gs) != 1 || gs[0].Kind != store.HistoryGapBackfillFailed {
				t.Fatalf("gaps %+v %v", gs, err)
			}
			run, err = d.srv.HistoryBackfill(ctx)
			if err != nil || run == nil {
				t.Fatal("no second run:", err)
			}
			if err := run(ctx); err != nil {
				t.Fatal(err)
			}
			d.entry(t, "bfre", "created")
		})
	}
}

// historyLineFails refuses the only DeploymentUpdate of a good deployment:
// the one adding the history problem line.
type historyLineFails struct{ store.Store }

func (historyLineFails) DeploymentUpdate(context.Context, store.Deployment) error {
	return errors.New("disk full")
}

// TestDeployHistoryLineNotStored: the deployment is applied and recorded,
// only the line about its change history is not: the answer says just that.
func TestDeployHistoryLineNotStored(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
	real := d.srv.store
	d.srv.store = recordPanics{real}
	d.srv.pipeline.Store = historyLineFails{d.srv.pipeline.Store}
	w := d.deploy(d.tag)
	m := body(t, w, 500)
	msg := m["errors"].([]any)[0].(map[string]any)["message"].(string)
	want := "the deployment was applied and recorded, and dhcpd serves the new file, but a problem line about its change history " +
		"could not be stored; check the store before the next deployment"
	if problemCode(t, w.Body.String()) != "deploy_unrecorded" || m["step"] != "record" || m["deployment_status"] != "applied" ||
		msg != want || strings.Contains(w.Body.String(), "the deployment row could not be updated") {
		t.Fatalf("body %s", w.Body.String())
	}
	list, err := real.DeploymentList(t.Context())
	if err != nil || len(list) != 1 || list[0].Status != store.DeploymentApplied || len(list[0].Problems) != 0 {
		t.Fatalf("rows %+v, %v; want one applied without problems", list, err)
	}
}

// TestHistoryGapAfterCrash: a crash right after the base moved leaves an
// applied row, so the history check reports the missing entries and the
// deployment can still be restored.
func TestHistoryGapAfterCrash(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.Entries = nil // the history hook writes the entries, as when they cannot go in with the end
	ctx := t.Context()
	real := d.srv.store
	tag := d.addHost(t, d.tag, "chk3", "02:00:00:00:00:e3", "192.168.30.73")
	w := d.deploy(tag)
	body(t, w, 201)
	tag = d.addHost(t, w.Header().Get("ETag"), "chk4", "02:00:00:00:00:e4", "192.168.30.74")

	// The copy is the disk as a crash right after the save would leave it.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.fixture.dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dr, err := real.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	base, dir := dr.BaseID, filepath.Join(t.TempDir(), "crashed")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	copied := false
	real.OnDraftChange(func() {
		if dr, err := real.Draft(ctx); err != nil || dr.BaseID == base || copied {
			return
		}
		copied = true
		if _, err := db.Exec(`VACUUM INTO ?`, filepath.Join(dir, "mooring.db")); err != nil {
			t.Error(err)
		}
	})
	m := body(t, d.deploy(tag), 201)
	if !copied {
		t.Fatal("the database was not copied")
	}
	id := m["id"].(string)

	crashed, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = crashed.Close() })
	if _, err := deploy.MarkInterrupted(ctx, crashed, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	d.srv.store, d.srv.pipeline = crashed, &draft.Pipeline{Store: crashed}
	row, err := crashed.DeploymentGet(ctx, id)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("row %+v, %v; want applied", row, err)
	}
	if n, err := crashed.HistoryCount(ctx, store.HistoryQuery{DeploymentID: id}); err != nil || n != 0 {
		t.Fatalf("%d history entries, %v; want none", n, err)
	}
	for range 2 {
		if err := d.srv.HistoryCheckUnrecorded(ctx); err != nil {
			t.Fatal(err)
		}
		gs, _ := crashed.HistoryGaps(ctx, 10)
		if len(gs) != 1 || gs[0].Kind != store.HistoryGapNotRecorded || gs[0].DeploymentID != id {
			t.Fatalf("gaps %+v want %s", gs, id)
		}
	}
	dr, err = crashed.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Restorable: it is refused only for being the deployed one already.
	w = d.restore(id, draft.ETag(dr.HeadID))
	if body(t, w, 409); problemCode(t, w.Body.String()) != "already_current" {
		t.Fatalf("restore: %s", w.Body.String())
	}
}
