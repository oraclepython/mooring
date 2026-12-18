package api

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

func newHistoryFx(t *testing.T) *leaseFx {
	t.Helper()
	f := newLeaseFx(t)
	f.srv.RegisterHistory()
	return f
}

func (f *leaseFx) putHistory(t *testing.T, es ...store.HistoryEntry) {
	t.Helper()
	if err := f.srv.store.RecordHistory(t.Context(), es); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryDaysEnv(t *testing.T) {
	get := func(v string) func(string) string {
		return func(k string) string {
			if k == "MOORING_HISTORY_DAYS" {
				return v
			}
			return ""
		}
	}
	for v, want := range map[string]int{"": 180, "30": 30, "3650": 3650, "200": 200} {
		if c, err := LoadConfig(nil, get(v)); err != nil || c.HistoryDays != want {
			t.Errorf("%q: %v %d", v, err, c.HistoryDays)
		}
	}
	for _, v := range []string{"29", "3651", "x", "0"} {
		if _, err := LoadConfig(nil, get(v)); err == nil || !strings.Contains(err.Error(), "MOORING_HISTORY_DAYS must be a whole number of days from 30 to 3650") {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestHistoryList(t *testing.T) {
	f := newHistoryFx(t)
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	f.putHistory(t,
		store.HistoryEntry{ID: "h0", DeploymentID: "d1", Cause: "deploy", By: "manual", Actor: "dan", Entity: "host=0190a000-0000-7000-8000-000000000001", Kind: "host", Name: "alpha", MAC: "aa:bb:cc:dd:ee:01", IPs: []string{"192.168.30.10"}, Action: "created", Time: t0,
			After: []byte(`{"name":"alpha"}`), Changes: []store.HistoryChange{{Path: "name", Kind: "added", After: "alpha"}}},
		store.HistoryEntry{ID: "h1", DeploymentID: "d1", Cause: "deploy", By: "manual", Entity: "subnet", Kind: "subnet", Name: "192.168.30.0/24", Action: "changed", Time: t0.Add(time.Minute)},
		store.HistoryEntry{ID: "h2", DeploymentID: "d2", Cause: "reconcile", By: "automatic", Entity: "host=0190a000-0000-7000-8000-000000000001", Kind: "host", Name: "beta", MAC: "aa:bb:cc:dd:ee:02", IPs: []string{"192.168.30.11"}, Action: "deleted", Time: t0.Add(2 * time.Minute),
			Before: []byte(`{"name":"beta"}`)},
	)
	list := func(q string) map[string]any { return body(t, f.do("GET", "/v1/history"+q, f.authHdr(), ""), 200) }
	if got := evIDs(list("")); fmt.Sprint(got) != "[h2 h1 h0]" {
		t.Errorf("all: %v", got)
	}
	for q, want := range map[string]string{
		"?q=alpha":             "[h0]",
		"?q=192.168.30.11":     "[h2]",
		"?q=aa:bb:cc:dd:ee:01": "[h0]",
		"?entity=host=0190a000-0000-7000-8000-000000000001": "[h2 h0]",
		"?by=automatic":    "[h2]",
		"?by=manual":       "[h1 h0]",
		"?cause=reconcile": "[h2]",
		"?cause=deploy":    "[h1 h0]",
		"?deployment=d1":   "[h1 h0]",
		"?since=" + url.QueryEscape(t0.Add(time.Minute).Format(time.RFC3339)): "[h2 h1]",
		"?until=" + url.QueryEscape(t0.Add(time.Minute).Format(time.RFC3339)): "[h0]",
	} {
		if got := evIDs(list(q)); fmt.Sprint(got) != want {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
	items := list("")["items"].([]any)
	for _, x := range items {
		it := x.(map[string]any)
		for _, k := range []string{"id", "time", "deployment_id", "revision_id", "cause", "by", "actor", "via", "entity", "kind", "name", "ips", "mac", "action", "changes", "before", "after", "reason"} {
			if _, ok := it[k]; !ok {
				t.Errorf("view lacks %s: %v", k, it)
			}
		}
		if it["ips"] == nil || it["changes"] == nil {
			t.Errorf("null ips/changes: %v", it)
		}
	}
	h0 := items[2].(map[string]any)
	if h0["before"] != nil || h0["after"].(map[string]any)["name"] != "alpha" {
		t.Errorf("h0: %v", h0)
	}
	if c := h0["changes"].([]any)[0].(map[string]any); c["path"] != "name" || c["kind"] != "added" || c["after"] != "alpha" {
		t.Errorf("changes: %v", c)
	}
	if h2 := items[0].(map[string]any); h2["after"] != nil || h2["before"] == nil {
		t.Errorf("h2: %v", h2)
	}
}

func TestHistoryListCodes(t *testing.T) {
	f := newHistoryFx(t)
	bad := base64.RawURLEncoding.EncodeToString([]byte("nonsense"))
	for q, code := range map[string]string{
		"?by=x": "invalid_by", "?cause=x": "invalid_cause", "?since=x": "invalid_since", "?until=x": "invalid_until",
		"?limit=0": "invalid_range", "?limit=501": "invalid_range", "?limit=x": "invalid_range",
		"?before=" + bad: "invalid_cursor", "?before=garbage": "invalid_cursor",
	} {
		w := f.do("GET", "/v1/history"+q, f.authHdr(), "")
		if w.Code != 400 || problemCode(t, w.Body.String()) != code {
			t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
}

func TestHistoryPaging(t *testing.T) {
	f := newHistoryFx(t)
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for i := range 5 {
		f.putHistory(t, store.HistoryEntry{ID: fmt.Sprintf("p%d", i), Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "changed", Time: t0})
	}
	var all []string
	q := "?limit=2"
	for range 10 {
		p := body(t, f.do("GET", "/v1/history"+q, f.authHdr(), ""), 200)
		all = append(all, evIDs(p)...)
		if p["next"] == "" {
			break
		}
		q = "?limit=2&before=" + url.QueryEscape(p["next"].(string))
	}
	if len(all) != 5 {
		t.Fatalf("paged: %v", all)
	}
	seen := map[string]bool{}
	for _, id := range all {
		if seen[id] {
			t.Errorf("duplicate %s in %v", id, all)
		}
		seen[id] = true
	}
	if p := body(t, f.do("GET", "/v1/history?limit=10", f.authHdr(), ""), 200); p["next"] != "" {
		t.Errorf("next on a short page: %v", p["next"])
	}
}

func TestHistoryGet(t *testing.T) {
	f := newHistoryFx(t)
	f.putHistory(t, store.HistoryEntry{ID: "g1", Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "created", Time: time.Now().UTC()})
	m := body(t, f.do("GET", "/v1/history/g1", f.authHdr(), ""), 200)
	if m["id"] != "g1" || m["name"] != "n" {
		t.Errorf("%v", m)
	}
	w := f.do("GET", "/v1/history/nope", f.authHdr(), "")
	if w.Code != 404 || problemCode(t, w.Body.String()) != "not_found" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestHistoryLeasesTokenRefused(t *testing.T) {
	f := newHistoryFx(t)
	for _, p := range []string{"/v1/history", "/v1/history/x"} {
		w := f.do("GET", p, "Bearer "+f.tok, "")
		assertScopeDenied(t, w.Code, w.Body.String())
	}
}

func TestHistoryPruned(t *testing.T) {
	f := newHistoryFx(t)
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_HISTORY_DAYS": true}
	f.srv.cfg.HistoryDays = 30
	now := time.Now().UTC()
	f.putHistory(t,
		store.HistoryEntry{ID: "old", Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "created", Time: now.AddDate(0, 0, -31)},
		store.HistoryEntry{ID: "new", Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "created", Time: now.AddDate(0, 0, -29)},
	)
	f.srv.pruneAll(t.Context())
	if got := evIDs(body(t, f.do("GET", "/v1/history", f.authHdr(), ""), 200)); fmt.Sprint(got) != "[new]" {
		t.Errorf("%v", got)
	}
}

func TestHistoryPage(t *testing.T) {
	f := newHistoryFx(t)
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for i := range 3 {
		f.putHistory(t, store.HistoryEntry{ID: fmt.Sprintf("q%d", i), Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "changed", Time: t0.Add(time.Duration(i) * time.Minute)})
	}
	m := body(t, f.do("GET", "/v1/history?limit=1", f.authHdr(), ""), 200)
	pg := m["page"].(map[string]any)
	if len(m["items"].([]any)) != 1 || pg["total"] != float64(3) || pg["next"] != m["next"] || m["next"] == "" {
		t.Fatalf("%v", m)
	}
}

func TestHistoryListGapsAndBackfilling(t *testing.T) {
	f := newHistoryFx(t)
	get := func() map[string]any { return body(t, f.do("GET", "/v1/history", f.authHdr(), ""), 200) }
	m := get()
	if g, ok := m["gaps"].([]any); !ok || len(g) != 0 || m["backfilling"] != false {
		t.Fatalf("answer %v", m)
	}
	if _, err := f.srv.store.HistoryGapAdd(t.Context(), store.HistoryGap{Kind: "hook-failed", DeploymentID: "d1", Detail: "x"}); err != nil {
		t.Fatal(err)
	}
	g := get()["gaps"].([]any)[0].(map[string]any)
	if len(g) != 6 || g["kind"] != "hook-failed" {
		t.Fatalf("gap %v", g)
	}
	f.srv.historyBackfilling.Store(true)
	if get()["backfilling"] != true {
		t.Fatal("not backfilling")
	}
}
