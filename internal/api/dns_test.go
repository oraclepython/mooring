package api

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/store"
)

type statusDNS struct {
	fakeDNS
	st dnsrec.Status
}

func (f *statusDNS) Status() dnsrec.Status { return f.st }

func newDNSFx(t *testing.T) (*leaseFx, *statusDNS) {
	t.Helper()
	f := newLeaseFx(t)
	f.srv.RegisterDNS()
	f.srv.RegisterHistory()
	d := &statusDNS{}
	f.srv.SetDNS(d)
	return f, d
}

func (f *leaseFx) putFinding(t *testing.T, id, zone, kind string, seen time.Time, resolved *time.Time) string {
	t.Helper()
	fd, err := f.srv.store.DNSFindingUpsert(t.Context(), store.DNSFinding{ID: id, Zone: zone, Name: "h" + id[len(id)-3:] + "." + zone, Type: "A", Value: "10.0.0.1", Kind: kind, Detail: "d", FirstSeen: seen, LastSeen: seen})
	if err != nil {
		t.Fatal(err)
	}
	if resolved != nil {
		if err := f.srv.store.DNSFindingResolve(t.Context(), fd.ID, *resolved); err != nil {
			t.Fatal(err)
		}
	}
	return fd.ID
}

func TestDNSStatus(t *testing.T) {
	f, d := newDNSFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	d.st = dnsrec.Status{Zones: []dnsrec.ZoneStatus{{Name: "wired.example.", Server: "192.0.2.1", Mode: "transfer", Updates: "conditional", LastCheck: t0, LastError: "boom"}}, LastSweep: t0}
	m := body(t, f.do("GET", "/v1/dns", f.authHdr(), ""), 200)
	if m["writes"] != "off" || m["last_sweep"] != "2026-12-01T10:00:00Z" {
		t.Errorf("%v", m)
	}
	if g := m["gate"].(map[string]any); g["open"] != false || g["reason"] == "" {
		t.Errorf("gate %v", g)
	}
	z := m["zones"].([]any)[0].(map[string]any)
	if z["name"] != "wired.example." || z["mode"] != "transfer" || z["updates"] != "conditional" || z["last_error"] != "boom" || z["last_check"] != "2026-12-01T10:00:00Z" || z["server"] != "192.0.2.1" {
		t.Errorf("zone %v", z)
	}
	if q := m["queue"].(map[string]any); q["pending"] != float64(0) || q["failing"] != float64(0) || q["next_due"] != "" {
		t.Errorf("queue %v", q)
	}
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_DNS_WRITES": true}
	f.srv.cfg.DNSWrites = true
	ctx := t.Context()
	j1, _ := f.srv.store.DNSJobEnqueue(ctx, store.DNSJob{Kind: "sweep", Target: "a", NotBefore: t0.Add(time.Hour)})
	if _, err := f.srv.store.DNSJobEnqueue(ctx, store.DNSJob{Kind: "sweep", Target: "b", NotBefore: t0}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.store.DNSJobFailed(ctx, j1.ID, "x", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	m = body(t, f.do("GET", "/v1/dns", f.authHdr(), ""), 200)
	q := m["queue"].(map[string]any)
	if m["writes"] != "on" || q["pending"] != float64(2) || q["failing"] != float64(1) || q["next_due"] != "2026-12-01T10:00:00Z" {
		t.Errorf("%v", m)
	}
}

func TestDNSStatusNoRunner(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.RegisterDNS()
	m := body(t, f.do("GET", "/v1/dns", f.authHdr(), ""), 200)
	if z, ok := m["zones"].([]any); !ok || len(z) != 0 {
		t.Errorf("%v", m["zones"])
	}
}

func TestDNSFindings(t *testing.T) {
	f, _ := newDNSFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	res := t0.Add(time.Hour)
	a := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000001", "z1.", "unattributed", t0, nil)
	b := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000002", "z2.", "missing_written", t0.Add(time.Minute), nil)
	c := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000003", "z1.", "dynamic_mismatch", t0.Add(2*time.Minute), &res)
	list := func(q string) map[string]any { return body(t, f.do("GET", "/v1/dns/findings"+q, f.authHdr(), ""), 200) }
	for q, want := range map[string][]string{
		"":                       {b, a},
		"?open=false":            {c, b, a},
		"?kind=unattributed":     {a},
		"?zone=z2.":              {b},
		"?zone=z1.&open=false":   {c, a},
		"?kind=dynamic_mismatch": {},
	} {
		if got := evIDs(list(q)); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %v want %v", q, got, want)
		}
	}
	it := list("?open=false")["items"].([]any)
	for _, x := range it {
		v := x.(map[string]any)
		for _, k := range []string{"id", "zone", "name", "type", "value", "kind", "detail", "host_id", "first_seen", "last_seen", "resolved_at", "removable"} {
			if _, ok := v[k]; !ok {
				t.Errorf("view lacks %s", k)
			}
		}
		wantRem := v["id"] == a
		if v["removable"] != wantRem {
			t.Errorf("%v removable %v", v["id"], v["removable"])
		}
		if v["id"] == c && v["resolved_at"] == nil {
			t.Errorf("resolved_at nil")
		}
		if v["id"] == a && v["resolved_at"] != nil {
			t.Errorf("resolved_at set")
		}
	}
	var all []string
	q := "?open=false&limit=2"
	for range 4 {
		p := list(q)
		all = append(all, evIDs(p)...)
		if p["next"] == "" {
			break
		}
		q = "?open=false&limit=2&before=" + url.QueryEscape(p["next"].(string))
	}
	if fmt.Sprint(all) != fmt.Sprint([]string{c, b, a}) {
		t.Errorf("paged %v", all)
	}
	for q, code := range map[string]string{"?kind=bogus": "invalid_kind", "?open=maybe": "invalid_open", "?limit=0": "invalid_range", "?limit=1001": "invalid_range", "?before=***": "invalid_cursor"} {
		w := f.do("GET", "/v1/dns/findings"+q, f.authHdr(), "")
		if w.Code != 400 || problemCode(t, w.Body.String()) != code {
			t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
	m := body(t, f.do("GET", "/v1/dns/findings/"+url.PathEscape(a), f.authHdr(), ""), 200)
	if m["id"] != a || m["kind"] != "unattributed" {
		t.Errorf("%v", m)
	}
	if w := f.do("GET", "/v1/dns/findings/nope", f.authHdr(), ""); w.Code != 404 || problemCode(t, w.Body.String()) != "not_found" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestDNSRemove(t *testing.T) {
	f, d := newDNSFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	res := t0.Add(time.Hour)
	un := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000001", "z.", "unattributed", t0, nil)
	mw := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000002", "z.", "missing_written", t0, nil)
	rs := f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000003", "z.", "unattributed", t0, &res)
	sdf, err := f.srv.store.DNSFindingUpsert(t.Context(), store.DNSFinding{ID: "dns-finding=0190a000-0000-7000-8000-000000000009", Zone: "z.", Name: "_dns-sd._udp.z.", Type: "PTR", Value: "x.z.", Kind: "unattributed", Detail: "d", FirstSeen: t0, LastSeen: t0})
	if err != nil {
		t.Fatal(err)
	}
	sd := sdf.ID
	post := func(id string) (int, string) {
		w := f.do("POST", "/v1/dns/findings/"+url.PathEscape(id)+"/remove", f.authHdr(), "")
		return w.Code, w.Body.String()
	}
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_DNS_WRITES": true}
	f.srv.cfg.DNSWrites = true
	if c, b := post("nope"); c != 404 || problemCode(t, b) != "not_found" {
		t.Errorf("unknown %d %s", c, b)
	}
	if w := f.do("GET", "/v1/dns/findings/"+url.PathEscape(sd), f.authHdr(), ""); !strings.Contains(w.Body.String(), `"removable":false`) && !strings.Contains(w.Body.String(), `"removable": false`) {
		t.Errorf("removable %s", w.Body.String())
	}
	for _, id := range []string{mw, rs, sd} {
		if c, b := post(id); c != 422 || problemCode(t, b) != "remove_unsupported" {
			t.Errorf("%s %d %s", id, c, b)
		}
	}
	if len(d.list()) != 0 {
		t.Errorf("enqueued %v", d.list())
	}
	if c, b := post(un); c != 202 {
		t.Fatalf("%d %s", c, b)
	}
	got := d.list()
	if len(got) != 1 || got[0].Kind != "remove" || got[0].Target != un || got[0].Actor == "" {
		t.Errorf("%+v", got)
	}
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_DNS_WRITES": true}
	f.srv.cfg.DNSWrites = false
	if c, b := post(un); c != 409 || problemCode(t, b) != "writes_off" {
		t.Errorf("%d %s", c, b)
	}
	f.srv.cfg.EnvSet = map[string]bool{"MOORING_DNS_WRITES": true}
	f.srv.cfg.DNSWrites = true
	f.srv.SetDNS(nil)
	if c, b := post(un); c != 503 || problemCode(t, b) != "dns_unavailable" {
		t.Errorf("%d %s", c, b)
	}
}

func TestDNSSweep(t *testing.T) {
	f, d := newDNSFx(t)
	m := body(t, f.do("POST", "/v1/dns/sweep", f.authHdr(), ""), 202)
	if _, ok := m["job_id"]; !ok {
		t.Errorf("%v", m)
	}
	got := d.list()
	if len(got) != 1 || got[0].Kind != "sweep" || got[0].Target != "" {
		t.Errorf("%+v", got)
	}
	f.srv.SetDNS(nil)
	if w := f.do("POST", "/v1/dns/sweep", f.authHdr(), ""); w.Code != 503 || problemCode(t, w.Body.String()) != "dns_unavailable" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestDNSHistoryCause(t *testing.T) {
	f, _ := newDNSFx(t)
	body(t, f.do("GET", "/v1/history?cause=dns", f.authHdr(), ""), 200)
	w := f.do("GET", "/v1/history?cause=bogus", f.authHdr(), "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "cause must be deploy, restore, reconcile, dns, lifecycle or settings") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestDNSLeasesTokenRefused(t *testing.T) {
	f, _ := newDNSFx(t)
	for _, c := range [][2]string{{"GET", "/v1/dns"}, {"GET", "/v1/dns/findings"}, {"GET", "/v1/dns/findings/x"}, {"POST", "/v1/dns/findings/x/remove"}, {"POST", "/v1/dns/sweep"}} {
		w := f.do(c[0], c[1], "Bearer "+f.tok, "")
		assertScopeDenied(t, w.Code, w.Body.String())
	}
}

func TestDNSFindingsPageAndHost(t *testing.T) {
	f, _ := newDNSFx(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	h1, h2 := model.NewID(model.KindHost), model.NewID(model.KindHost)
	for i, h := range []string{h1, h1, h2} {
		_, err := f.srv.store.DNSFindingUpsert(t.Context(), store.DNSFinding{ID: fmt.Sprintf("dns-finding=0190a000-0000-7000-8000-00000000010%d", i), Zone: "z1.", Name: fmt.Sprintf("h%d.z1.", i), Type: "A", Value: "10.0.0.1", Kind: "unattributed", Detail: "d", HostID: h, FirstSeen: t0, LastSeen: t0.Add(time.Duration(i) * time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
	}
	m := body(t, f.do("GET", "/v1/dns/findings?limit=1", f.authHdr(), ""), 200)
	pg := m["page"].(map[string]any)
	if len(m["items"].([]any)) != 1 || pg["total"] != float64(3) || pg["next"] != m["next"] || m["next"] == "" {
		t.Fatalf("%v", m)
	}
	m = body(t, f.do("GET", "/v1/dns/findings?host="+h1, f.authHdr(), ""), 200)
	if len(m["items"].([]any)) != 2 || m["page"].(map[string]any)["total"] != float64(2) {
		t.Fatalf("host: %v", m)
	}
	body(t, f.do("GET", "/v1/dns/findings?host=bad", f.authHdr(), ""), 400)
}
