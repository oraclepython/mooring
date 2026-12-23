package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/leases"
	"github.com/oraclepython/mooring/internal/store"
)

type leaseFx struct {
	*depFixture
	tok string
}

func newLeaseFx(t *testing.T) *leaseFx {
	t.Helper()
	d := newDepFixture(t)
	d.srv.RegisterLeases()
	return &leaseFx{depFixture: d, tok: scopedToken(t, d.fixture, "leases")}
}

func lt(t time.Time) *time.Time { return &t }

func snapBody(t *testing.T, readAt time.Time, truncated bool, notes []string, ls ...leases.Lease) string {
	t.Helper()
	if notes == nil {
		notes = []string{}
	}
	b, err := json.Marshal(map[string]any{
		"source":               map[string]any{"inode": 1, "size": 2, "mtime": readAt, "read_at": readAt, "dhcpd_started_at": nil},
		"authoring_byte_order": "little-endian", "server_duid": "00:01:00:01:aa", "truncated": truncated, "leases": ls,
		"findings": []leases.Finding{{Code: "L-unknown", Line: 3, Message: "x"}}, "notes": notes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *leaseFx) put(body string) *httptest.ResponseRecorder {
	return f.do("PUT", "/v1/leases", "Bearer "+f.tok, body)
}

func (f *leaseFx) list(t *testing.T, q string) map[string]any {
	t.Helper()
	return body(t, f.do("GET", "/v1/leases"+q, f.authHdr(), ""), 200)
}

func findingCodes(m map[string]any) []string {
	var out []string
	for _, x := range m["findings"].([]any) {
		out = append(out, x.(map[string]any)["code"].(string))
	}
	return out
}

func hasCode(m map[string]any, c string) bool {
	for _, x := range findingCodes(m) {
		if x == c {
			return true
		}
	}
	return false
}

func TestLeasesPutGetRoundTrip(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	w := f.put(snapBody(t, now, false, []string{"watch-rearmed"},
		fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01")))
	m := body(t, w, 200)
	c := m["counts"].(map[string]any)
	if c["added"].(float64) != 1 || c["kept"].(float64) != 0 || c["ended"].(float64) != 0 {
		t.Fatalf("%v", c)
	}
	l := f.list(t, "")
	ls := l["leases"].([]any)
	if len(ls) != 1 || l["as_of"] == nil || l["sync"] == nil || l["sync"].(map[string]any)["server_duid"] != "00:01:00:01:aa" {
		t.Fatalf("%v", l)
	}
	v := ls[0].(map[string]any)
	id := v["id"].(string)
	if !model.IsLeaseID(id) || v["address"] != "192.168.30.100" || v["client_key"] != "hw:ethernet:aa:00:00:00:00:01" ||
		v["hardware"] != "ethernet aa:00:00:00:00:01" || v["subnet_id"] == "" {
		t.Fatalf("%v", v)
	}
	if !hasCode(l, "L-unknown") || !hasCode(l, "L-watch") {
		t.Fatalf("%v", findingCodes(l))
	}
	g := body(t, f.do("GET", "/v1/leases/"+id, f.authHdr(), ""), 200)
	if g["history"] != false || g["id"] != id {
		t.Fatalf("%v", g)
	}
	// the same snapshot again keeps the id
	m = body(t, f.put(snapBody(t, now.Add(time.Minute), false, nil, fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01"))), 200)
	if m["counts"].(map[string]any)["kept"].(float64) != 1 || f.list(t, "")["leases"].([]any)[0].(map[string]any)["id"] != id {
		t.Fatal("not kept")
	}
	// it ends, then is history
	body(t, f.put(snapBody(t, now.Add(2*time.Minute), false, nil)), 200)
	g = body(t, f.do("GET", "/v1/leases/"+id, f.authHdr(), ""), 200)
	if g["history"] != true || g["end_state"] != "gone" || g["ended_at"] == nil {
		t.Fatalf("%v", g)
	}
	h := body(t, f.do("GET", "/v1/leases/history", f.authHdr(), ""), 200)
	if len(h["leases"].([]any)) != 1 {
		t.Fatalf("%v", h)
	}
	h = body(t, f.do("GET", "/v1/leases/history?since="+now.Add(time.Hour).Format(time.RFC3339), f.authHdr(), ""), 200)
	if len(h["leases"].([]any)) != 0 {
		t.Fatalf("%v", h)
	}
	if w := f.do("GET", "/v1/leases/history?since=yesterday", f.authHdr(), ""); w.Code != 400 {
		t.Fatalf("%d", w.Code)
	}
}

func TestLeaseGetIDs(t *testing.T) {
	f := newLeaseFx(t)
	if w := f.do("GET", "/v1/leases/"+model.NewID(model.KindHost), f.authHdr(), ""); w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_id" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/leases/"+model.NewLeaseID(), f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
}

func TestLeasesStaleSnapshot(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	body(t, f.put(snapBody(t, now, false, nil)), 200)
	w := f.put(snapBody(t, now.Add(-time.Minute), false, nil))
	if w.Code != 409 || problemCode(t, w.Body.String()) != "stale_snapshot" || !strings.Contains(w.Body.String(), "a newer snapshot (read at "+now.Format(time.RFC3339)+") is already applied") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestLeasesTruncated(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	a := fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01")
	body(t, f.put(snapBody(t, now, false, nil, a)), 200)
	m := body(t, f.put(snapBody(t, now.Add(time.Minute), true, nil)), 200)
	if m["counts"].(map[string]any)["ended"].(float64) != 0 {
		t.Fatalf("%v", m)
	}
	l := f.list(t, "")
	if len(l["leases"].([]any)) != 1 || !hasCode(l, "L-truncated") {
		t.Fatalf("%v %v", l["leases"], findingCodes(l))
	}
}

func TestLeasesFindingsAbandonedClashUnplaced(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	end := lt(now.Add(time.Hour))
	ab := fl("192.168.30.101", "abandoned", end, "", "")
	clash := fl("192.168.30.23", "active", end, "", "ee:00:00:00:00:09") // host003 is 02:00:00:00:00:01
	same := fl("192.168.30.21", "active", end, "63:6c:69:65:6e:74:2d:30:30:31", "")
	stray := fl("10.77.0.5", "active", end, "", "aa:00:00:00:00:05")
	body(t, f.put(snapBody(t, now, false, []string{"edited-while-stopped"}, ab, clash, same, stray)), 200)
	l := f.list(t, "")
	if len(l["leases"].([]any)) != 3 {
		t.Fatalf("%v", l["leases"])
	}
	n := map[string]int{}
	for _, c := range findingCodes(l) {
		n[c]++
	}
	if n["L-abandoned"] != 1 || n["L-clash"] != 1 || n["L-unplaced"] != 1 || n["L-edited-while-stopped"] != 1 {
		t.Fatalf("%v", n)
	}
	for _, x := range l["findings"].([]any) {
		fm := x.(map[string]any)
		if fm["code"] == "L-clash" && (fm["host_id"] == nil || fm["lease_id"] == nil || fm["address"] != "192.168.30.23") {
			t.Fatalf("%v", fm)
		}
	}
}

func TestLeasesSubnetFilter(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	end := lt(now.Add(time.Hour))
	body(t, f.put(snapBody(t, now, false, nil, fl("192.168.30.100", "active", end, "", "aa:00:00:00:00:01"),
		fl("192.168.40.100", "active", end, "", "aa:00:00:00:00:02"))), 200)
	all := f.list(t, "")["leases"].([]any)
	sub := all[0].(map[string]any)["subnet_id"].(string)
	got := f.list(t, "?subnet="+sub)["leases"].([]any)
	if len(all) != 2 || len(got) != 1 || got[0].(map[string]any)["subnet_id"] != sub {
		t.Fatalf("%v", got)
	}
	if w := f.do("GET", "/v1/leases?subnet=nope", f.authHdr(), ""); w.Code != 400 {
		t.Fatalf("%d", w.Code)
	}
	if w := f.do("GET", "/v1/leases?subnet="+model.NewID(model.KindHost), f.authHdr(), ""); w.Code != 400 {
		t.Fatalf("%d", w.Code)
	}
}

func TestLeasesDeployRemovesSubnet(t *testing.T) {
	f := newLeaseFx(t)
	w := f.do("POST", "/v1/subnets", f.authHdr(), `{"network":"10.99.0.0/24"}`, "If-Match", f.tag, "Content-Type", "application/json")
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	sn := decodeObject(t, w)["id"].(string)
	w = f.deploy(w.Header().Get("ETag"))
	body(t, w, 201)
	now := time.Now().UTC().Truncate(time.Second)
	body(t, f.put(snapBody(t, now, false, nil, fl("10.99.0.7", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:07"))), 200)
	v := f.list(t, "")["leases"].([]any)[0].(map[string]any)
	if v["subnet_id"] != sn {
		t.Fatalf("%v", v)
	}
	w = f.do("DELETE", "/v1/subnets/"+sn, f.authHdr(), "", "If-Match", etagOf(t, f))
	if w.Code != 200 && w.Code != 204 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	body(t, f.deploy(w.Header().Get("ETag")), 201)
	l := f.list(t, "")
	if l["leases"].([]any)[0].(map[string]any)["subnet_id"] != "" || !hasCode(l, "L-unplaced") {
		t.Fatalf("%v", l)
	}
}

func etagOf(t *testing.T, f *leaseFx) string {
	t.Helper()
	return f.do("GET", "/v1/draft", f.authHdr(), "").Header().Get("ETag")
}

func TestLeasesScope(t *testing.T) {
	f := newLeaseFx(t)
	w := f.do("GET", "/v1/leases", "Bearer "+f.tok, "")
	assertScopeDenied(t, w.Code, w.Body.String())
	now := time.Now().UTC().Truncate(time.Second)
	if w := f.put(snapBody(t, now, false, nil)); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	if w := f.put(`{"source":{"inode":1}}`); w.Code != 400 {
		t.Fatalf("no read_at: %d", w.Code)
	}
	if w := f.put(`{"bogus":1}`); w.Code != 400 {
		t.Fatalf("unknown field: %d", w.Code)
	}
}

func TestLeaseIDNotAnEntityID(t *testing.T) {
	if _, ok := model.ParseID(model.NewLeaseID()); ok {
		t.Fatal("ParseID accepts a lease id")
	}
	if !model.IsLeaseID(model.NewLeaseID()) || model.IsLeaseID(model.NewID(model.KindHost)) || model.IsLeaseID("lease=X") {
		t.Fatal("IsLeaseID")
	}
	f := newLeaseFx(t)
	if w := f.do("POST", "/v1/ids", f.authHdr(), `{"kind":"lease"}`); w.Code != 400 {
		t.Fatalf("%d", w.Code)
	}
}

func TestLeaseHistoryDaysConfig(t *testing.T) {
	get := func(v string) func(string) string {
		return func(k string) string {
			if k == "MOORING_LEASE_HISTORY_DAYS" {
				return v
			}
			return ""
		}
	}
	if c, err := LoadConfig(nil, get("")); err != nil || c.LeaseHistoryDays != 90 {
		t.Fatalf("%v %d", err, c.LeaseHistoryDays)
	}
	if c, err := LoadConfig(nil, get("0")); err != nil || c.LeaseHistoryDays != 0 {
		t.Fatalf("%v", err)
	}
	if c, err := LoadConfig(nil, get("30")); err != nil || c.LeaseHistoryDays != 30 {
		t.Fatalf("%v", err)
	}
	for _, v := range []string{"-1", "x"} {
		if _, err := LoadConfig(nil, get(v)); err == nil || !strings.Contains(err.Error(), "MOORING_LEASE_HISTORY_DAYS must be a whole number of days (0 keeps everything)") {
			t.Fatalf("%q: %v", v, err)
		}
	}
}

func TestLeaseHistoryPruneAtStart(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 1
	now := time.Now().UTC().Truncate(time.Second)
	a := fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01")
	old := now.Add(-72 * time.Hour)
	body(t, f.put(snapBody(t, old, false, nil, a)), 200)
	body(t, f.put(snapBody(t, old.Add(time.Minute), false, nil)), 200) // ends it, "now" is real time
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 0
	if h := body(t, f.do("GET", "/v1/leases/history", f.authHdr(), ""), 200); len(h["leases"].([]any)) != 1 {
		t.Fatalf("%v", h)
	}
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_LEASE_HISTORY_DAYS": true}
	f.srv.cfg.LeaseHistoryDays = 1
	f.srv.PruneLeaseHistory(t.Context()) // ended_at is now: kept
	if h := body(t, f.do("GET", "/v1/leases/history", f.authHdr(), ""), 200); len(h["leases"].([]any)) != 1 {
		t.Fatalf("%v", h)
	}
}

func TestLeasesSnapshotBodyLimit(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	// 5 MiB: past the 4 MiB default every other route has, accepted here
	big := snapBody(t, now, false, nil) + strings.Repeat(" ", 5<<20)
	if w := f.put(big); w.Code != 200 {
		t.Fatalf("5 MiB snapshot: %d %.200s", w.Code, w.Body)
	}
	if w := f.put(strings.Repeat(" ", 33<<20)); w.Code != 413 {
		t.Fatalf("33 MiB snapshot: %d", w.Code)
	}
	// the other routes keep MaxBody
	if w := f.do("POST", "/v1/leases/sync", f.authHdr(), strings.Repeat(" ", 5<<20)); w.Code != 413 {
		t.Fatalf("5 MiB elsewhere: %d", w.Code)
	}
}

func TestDriftSafetyPollConfig(t *testing.T) {
	get := func(on, secs string) func(string) string {
		return func(k string) string {
			switch k {
			case "MOORING_DRIFT_SAFETY_POLL":
				return on
			case "MOORING_DRIFT_SAFETY_POLL_S":
				return secs
			}
			return ""
		}
	}
	for _, tc := range []struct {
		on, secs string
		want     time.Duration
	}{{"", "", 60 * time.Second}, {"on", "", 60 * time.Second}, {"off", "", 0}, {"", "90", 90 * time.Second}, {"off", "90", 0},
		{"", "60", 60 * time.Second}, {"", "120", 120 * time.Second}} {
		if c, err := LoadConfig(nil, get(tc.on, tc.secs)); err != nil || c.DriftSafetyPoll != tc.want {
			t.Fatalf("%+v: %v %v", tc, err, c.DriftSafetyPoll)
		}
		if tc.on == "off" && tc.secs == "90" {
			if c, _ := LoadConfig(nil, get(tc.on, tc.secs)); c.DriftSafetyPollSeconds != 90 {
				t.Fatalf("off keeps the seconds: %d", c.DriftSafetyPollSeconds)
			}
		}
	}
	for _, secs := range []string{"59", "121", "abc"} {
		if _, err := LoadConfig(nil, get("", secs)); err == nil || !strings.Contains(err.Error(), "MOORING_DRIFT_SAFETY_POLL_S must be a whole number of seconds from 60 to 120, got") {
			t.Fatalf("%q: %v", secs, err)
		}
	}
	if _, err := LoadConfig(nil, get("off", "5")); err == nil {
		t.Fatal("off still validates _S")
	}
	if _, err := LoadConfig(nil, get("maybe", "")); err == nil || !strings.Contains(err.Error(), `MOORING_DRIFT_SAFETY_POLL must be on or off, got "maybe"`) {
		t.Fatal(err)
	}
}

// An adopt moves the base like a deploy: the lease subnets follow it.
func TestLeasesSubnetsAfterAdopt(t *testing.T) {
	f := newLeaseFx(t)
	w := f.do("POST", "/v1/subnets", f.authHdr(), `{"network":"10.99.0.0/24"}`, "If-Match", f.tag, "Content-Type", "application/json")
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	sn, tag := decodeObject(t, w)["id"].(string), w.Header().Get("ETag")
	now := time.Now().UTC().Truncate(time.Second)
	body(t, f.put(snapBody(t, now, false, nil, fl("10.99.0.7", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:07"))), 200)
	if v := f.list(t, "")["leases"].([]any)[0].(map[string]any); v["subnet_id"] != "" {
		t.Fatalf("before adopt: %v", v)
	}
	writeExport(t, f.fixture, f.path, "")
	body(t, adopt(f.fixture, tag), 200)
	if v := f.list(t, "")["leases"].([]any)[0].(map[string]any); v["subnet_id"] != sn {
		t.Fatalf("after adopt: %v", v)
	}
}

// Leases stored before anything was imported get their subnet at the import.
func TestLeasesSubnetsAfterImport(t *testing.T) {
	g := newFixture(t, 0)
	g.srv.RegisterRead()
	g.srv.RegisterLeases()
	f := &leaseFx{depFixture: &depFixture{fixture: g}, tok: scopedToken(t, g, "leases")}
	now := time.Now().UTC().Truncate(time.Second)
	body(t, f.put(snapBody(t, now, false, nil, fl("10.99.0.7", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:07"))), 200)
	body(t, g.do("POST", "/v1/import", g.authHdr(), "subnet 10.99.0.0 netmask 255.255.255.0 {\n}\n", "Content-Type", "text/plain"), 201)
	v := f.list(t, "")["leases"].([]any)[0].(map[string]any)
	if id, _ := v["subnet_id"].(string); !strings.HasPrefix(id, "subnet=") {
		t.Fatalf("after import: %v", v)
	}
}

// The prune runs after the counts are stored: the stored counts carry no
// pruned, the PUT's own answer does.
func TestLeasesStoredCountsHaveNoPruned(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	old := now.AddDate(0, 0, -400)
	ended := store.LeaseRow{ID: "lease=00000000-0000-4000-8000-000000000001", Address: "192.168.30.100", ClientKey: "addr:192.168.30.100",
		FirstSeen: old, LastSeen: old, EndedAt: &old, EndState: "expired"}
	if _, err := f.srv.store.LeasesApply(t.Context(), store.LeaseSync{At: old, ReadAt: old, MTime: old}, nil, []store.LeaseRow{ended}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	put := body(t, f.put(snapBody(t, now, false, nil)), 200)
	if c := put["counts"].(map[string]any); c["pruned"] != float64(1) {
		t.Fatalf("answer counts: %v", c)
	}
	for name, m := range map[string]map[string]any{"PUT": put, "GET": f.list(t, "")} {
		c := m["sync"].(map[string]any)["counts"].(map[string]any)
		if _, ok := c["pruned"]; ok || c["added"] != float64(0) {
			t.Fatalf("%s sync counts: %v", name, c)
		}
	}
}
