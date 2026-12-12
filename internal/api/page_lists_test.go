package api

import (
	"net/url"
	"slices"
	"testing"
	"time"
)

// pageGet gets path and returns the decoded answer and the status.
func pageGet(t *testing.T, f *fixture, path string) (map[string]any, int) {
	t.Helper()
	w := f.do("GET", path, f.authHdr(), "")
	return decodeObject(t, w), w.Code
}

// pageField is field of every item of the answer's array key.
func pageField(t *testing.T, m map[string]any, key, field string) []string {
	t.Helper()
	var out []string
	for _, x := range m[key].([]any) {
		out = append(out, strOf(x.(map[string]any)[field]))
	}
	return out
}

func wantPage(t *testing.T, m map[string]any, total, offset int, limit any) {
	t.Helper()
	pg, _ := m["page"].(map[string]any)
	if pg == nil || pg["total"] != float64(total) || pg["offset"] != float64(offset) || pg["limit"] != limit {
		t.Fatalf("page %v, want total %d offset %d limit %v", pg, total, offset, limit)
	}
}

// pageCommon runs the checks every list shares: no params, a window, a
// bad limit and a bad offset. order is the expected field order.
func pageCommon(t *testing.T, f *fixture, path, key, field string, order []string) {
	t.Helper()
	m, code := pageGet(t, f, path)
	if code != 200 || !slices.Equal(pageField(t, m, key, field), order) {
		t.Fatalf("%s: %d %v", path, code, pageField(t, m, key, field))
	}
	wantPage(t, m, len(order), 0, nil)
	sep := "?"
	if u, _ := url.Parse(path); u.RawQuery != "" {
		sep = "&"
	}
	m, code = pageGet(t, f, path+sep+"limit=1&offset=1")
	if code != 200 || !slices.Equal(pageField(t, m, key, field), order[1:2]) {
		t.Fatalf("window: %d %v", code, pageField(t, m, key, field))
	}
	wantPage(t, m, len(order), 1, float64(1))
	m, _ = pageGet(t, f, path+sep+"limit=5&offset=99")
	if len(m[key].([]any)) != 0 {
		t.Errorf("past the end: %v", m[key])
	}
	wantPage(t, m, len(order), 99, float64(5))
	for q, c := range map[string]string{"limit=0": "limit", "limit=501": "limit", "offset=-1": "offset"} {
		w := f.do("GET", path+sep+q, f.authHdr(), "")
		if w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_range" {
			t.Errorf("%s: %d %s", q, w.Code, w.Body.String())
		}
		_ = c
	}
}

const pageHostSrc = "subnet 10.0.10.0 netmask 255.255.255.0 {\n}\nsubnet 10.0.9.0 netmask 255.255.255.0 {\n}\n" +
	"host zeta { hardware ethernet aa:00:00:00:00:01; fixed-address 10.0.9.5; }\n" +
	"host mid { hardware ethernet aa:00:00:00:00:02; fixed-address 10.0.10.5; }\n" +
	"host nosub { hardware ethernet aa:00:00:00:00:03; fixed-address 172.16.0.5; }\n" +
	"host alpha { hardware ethernet aa:00:00:00:00:04; fixed-address 10.0.9.6; }\n"

func TestHostListPage(t *testing.T) {
	f, _ := subnetFixture(t, pageHostSrc)
	pageCommon(t, f, "/v1/reservations", "reservations", "name", []string{"alpha", "zeta", "mid", "nosub"})
	m, _ := pageGet(t, f, "/v1/reservations?q=MID")
	if got := pageField(t, m, "reservations", "name"); !slices.Equal(got, []string{"mid"}) {
		t.Errorf("q name: %v", got)
	}
	wantPage(t, m, 1, 0, nil)
	m, _ = pageGet(t, f, "/v1/reservations?q=AA:00:00:00:00:03")
	if got := pageField(t, m, "reservations", "name"); !slices.Equal(got, []string{"nosub"}) {
		t.Errorf("q mac: %v", got)
	}
	m, _ = pageGet(t, f, "/v1/reservations?q=10.0.9.6")
	if got := pageField(t, m, "reservations", "name"); !slices.Equal(got, []string{"alpha"}) {
		t.Errorf("q fixed: %v", got)
	}
	sub := pageField(t, mustGet(t, f, "/v1/reservations"), "reservations", "subnet")[0]
	m, _ = pageGet(t, f, "/v1/reservations?subnet="+sub)
	if got := pageField(t, m, "reservations", "name"); !slices.Equal(got, []string{"alpha", "zeta"}) {
		t.Errorf("subnet: %v", got)
	}
	if _, code := pageGet(t, f, "/v1/reservations?subnet=nope"); code != 400 {
		t.Errorf("bad subnet: %d", code)
	}
}

func mustGet(t *testing.T, f *fixture, path string) map[string]any {
	t.Helper()
	m, code := pageGet(t, f, path)
	if code != 200 {
		t.Fatalf("%s: %d", path, code)
	}
	return m
}

func TestSubnetListPage(t *testing.T) {
	f, _ := subnetFixture(t, pageHostSrc)
	pageCommon(t, f, "/v1/subnets", "subnets", "network", []string{"10.0.9.0/24", "10.0.10.0/24"})
	m := mustGet(t, f, "/v1/subnets?q=10.0.10")
	if got := pageField(t, m, "subnets", "network"); !slices.Equal(got, []string{"10.0.10.0/24"}) {
		t.Errorf("q: %v", got)
	}
}

const pagePoolSrc = "subnet 10.0.10.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 10.0.10.100 10.0.10.150;\n\t}\n}\n" +
	"subnet 10.0.9.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 10.0.9.200 10.0.9.210;\n\t}\n\tpool {\n\t\trange 10.0.9.100 10.0.9.110;\n\t}\n}\n"

func TestPoolListPage(t *testing.T) {
	f, _ := subnetFixture(t, pagePoolSrc)
	pageCommon(t, f, "/v1/pools", "pools", "key", []string{"10.0.9.100-10.0.9.110", "10.0.9.200-10.0.9.210", "10.0.10.100-10.0.10.150"})
	for q, want := range map[string]string{"10.0.10.150": "10.0.10.100-10.0.10.150", "0.9.200": "10.0.9.200-10.0.9.210", "10.0.10.0_24": "10.0.10.100-10.0.10.150"} {
		m := mustGet(t, f, "/v1/pools?q="+q)
		if got := pageField(t, m, "pools", "key"); !slices.Equal(got, []string{want}) {
			t.Errorf("q %s: %v", q, got)
		}
	}
}

func TestSharedNetListPage(t *testing.T) {
	f, _ := sharedNetFixture(t)
	pageCommon(t, f, "/v1/shared-networks", "shared_networks", "name", []string{"other", "sn"})
	m := mustGet(t, f, "/v1/shared-networks?q=OTH")
	if got := pageField(t, m, "shared_networks", "name"); !slices.Equal(got, []string{"other"}) {
		t.Errorf("q: %v", got)
	}
}

func TestLeasesListPage(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	// Read two hours ago, so a lease that ended an hour ago was live then.
	f.put(snapBody(t, now.Add(-2*time.Hour), false, nil,
		fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01"),
		fl("192.168.30.20", "active", lt(now.Add(-time.Hour)), "", "aa:00:00:00:00:02"),
		fl("192.168.30.9", "active", nil, "", "bb:00:00:00:00:03")))
	get := func(q string) (map[string]any, int) {
		w := f.do("GET", "/v1/leases"+q, f.authHdr(), "")
		return decodeObject(t, w), w.Code
	}
	m, code := get("")
	order := []string{"192.168.30.9", "192.168.30.20", "192.168.30.100"}
	if code != 200 || !slices.Equal(pageField(t, m, "leases", "address"), order) || m["findings"] == nil || m["sync"] == nil {
		t.Fatalf("%d %v", code, pageField(t, m, "leases", "address"))
	}
	wantPage(t, m, 3, 0, nil)
	m, _ = get("?limit=1&offset=1")
	if got := pageField(t, m, "leases", "address"); !slices.Equal(got, order[1:2]) {
		t.Errorf("window %v", got)
	}
	wantPage(t, m, 3, 1, float64(1))
	for _, q := range []string{"?limit=0", "?offset=-1"} {
		if w := f.do("GET", "/v1/leases"+q, f.authHdr(), ""); w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_range" {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	m, _ = get("?q=BB:00")
	if got := pageField(t, m, "leases", "address"); !slices.Equal(got, order[:1]) {
		t.Errorf("q hardware %v", got)
	}
	m, _ = get("?state=active")
	if got := pageField(t, m, "leases", "address"); !slices.Equal(got, []string{"192.168.30.9", "192.168.30.100"}) {
		t.Errorf("active %v", got)
	}
	m, _ = get("?state=expired")
	if got := pageField(t, m, "leases", "address"); !slices.Equal(got, []string{"192.168.30.20"}) {
		t.Errorf("expired %v", got)
	}
	wantPage(t, m, 1, 0, nil)
	if w := f.do("GET", "/v1/leases?state=x", f.authHdr(), ""); w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_value" {
		t.Errorf("state x: %d", w.Code)
	}
}
