package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/store"
)

func TestLeasesByHost(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	end := lt(now.Add(time.Hour))
	// host003 of the fixture: hardware 02:00:00:00:00:01, fixed address 192.168.30.23.
	body(t, f.put(snapBody(t, now, false, nil,
		fl("192.168.30.200", "active", end, "", "02:00:00:00:00:01"),
		fl("192.168.30.23", "active", end, "", "aa:00:00:00:00:77"),
		fl("192.168.30.201", "active", end, "", "bb:00:00:00:00:78"))), 200)
	hosts := body(t, f.do("GET", "/v1/reservations?q=host003", f.authHdr(), ""), 200)
	id := hosts["reservations"].([]any)[0].(map[string]any)["id"].(string)
	m := f.list(t, "?host="+id)
	if got := pageField(t, m, "leases", "address"); !slices.Equal(got, []string{"192.168.30.23", "192.168.30.200"}) {
		t.Errorf("host: %v", got)
	}
	if w := f.do("GET", "/v1/leases?host=bad", f.authHdr(), ""); w.Code != 400 {
		t.Errorf("bad: %d", w.Code)
	}
	if got := pageField(t, f.list(t, "?host="), "leases", "address"); len(got) != 3 {
		t.Errorf("empty: %v", got)
	}
	if got := pageField(t, f.list(t, "?host=host=0190a000-0000-7000-8000-00000000ffff"), "leases", "address"); len(got) != 0 {
		t.Errorf("absent: %v", got)
	}
}

const usageSrc = "subnet 10.0.5.0 netmask 255.255.255.0 {\n\trange 10.0.5.50;\n\tpool {\n\t\trange 10.0.5.100 10.0.5.199;\n\t}\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 10.0.5.10; }\n" +
	"host b { hardware ethernet 02:00:00:00:00:02; fixed-address 10.0.5.11, 10.0.5.12; }\n" +
	"host c { hardware ethernet 02:00:00:00:00:03; fixed-address 10.0.6.10; }\n"

func TestSubnetUsage(t *testing.T) {
	m, _, err := model.FromFileNoSemantic(usageSrc)
	if err != nil {
		t.Fatal(err)
	}
	var sid string
	for _, it := range m.Global.Body {
		if s, ok := it.(*model.Subnet); ok {
			sid = s.ID
		}
	}
	now := time.Now()
	past, fut := now.Add(-time.Hour), now.Add(time.Hour)
	ls := []store.LeaseRow{
		{ID: "1", SubnetID: sid, Ends: &fut},
		{ID: "2", SubnetID: sid},
		{ID: "3", SubnetID: sid, Ends: &past},
		{ID: "4", SubnetID: "other"},
	}
	u := subnetUsage(m, ls, now)[sid]
	want := map[string]int{"size": 256, "pool": 101, "reserved": 3, "leased": 2}
	for k, v := range want {
		if u[k] != v {
			t.Errorf("%s = %d, want %d (%v)", k, u[k], v, u)
		}
	}
}

func TestSubnetListUsage(t *testing.T) {
	f, _ := subnetFixture(t, pagePoolSrc)
	m := mustGet(t, f, "/v1/subnets")
	for _, x := range m["subnets"].([]any) {
		u, ok := x.(map[string]any)["usage"].(map[string]any)
		if !ok || u["size"] != float64(256) {
			t.Errorf("usage %v", x)
		}
		if _, ok := u["pool"]; !ok {
			t.Errorf("no pool %v", u)
		}
	}
}

func TestForwardedLastItem(t *testing.T) {
	s := proxySrv(t)
	r := proxyReq("10.0.0.5:1234", "X-Forwarded-Proto", "http, https", "X-Forwarded-Host", "evil.example, mooring.example")
	if got := s.expectedOrigin(r); got != "https://mooring.example" {
		t.Errorf("got %q", got)
	}
}

func TestAPILocationRewritten(t *testing.T) {
	f, h1, _ := watchFx(t)
	w := f.do("POST", "/api/v1/watches", f.authHdr(), `{"type":"decline","target_kind":"host","target":"`+h1+`"}`)
	if w.Code != 201 || !hasPrefix(w.Header().Get("Location"), "/api/v1/watches/") {
		t.Errorf("api: %d %q", w.Code, w.Header().Get("Location"))
	}
	w = f.do("POST", "/v1/watches", f.authHdr(), `{"type":"dhcpack","target_kind":"host","target":"`+h1+`"}`)
	if w.Code != 201 || !hasPrefix(w.Header().Get("Location"), "/v1/watches/") {
		t.Errorf("v1: %d %q", w.Code, w.Header().Get("Location"))
	}
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func TestEmptySubnetFilter(t *testing.T) {
	f, _ := subnetFixture(t, pageHostSrc)
	all := mustGet(t, f, "/v1/reservations")
	m := mustGet(t, f, "/v1/reservations?subnet=")
	if len(m["reservations"].([]any)) != len(all["reservations"].([]any)) || len(all["reservations"].([]any)) == 0 {
		t.Errorf("reservations: %d vs %d", len(m["reservations"].([]any)), len(all["reservations"].([]any)))
	}
	f, _ = subnetFixture(t, pagePoolSrc)
	all = mustGet(t, f, "/v1/pools")
	m = mustGet(t, f, "/v1/pools?subnet=")
	if len(m["pools"].([]any)) != len(all["pools"].([]any)) || len(all["pools"].([]any)) == 0 {
		t.Errorf("pools: %d vs %d", len(m["pools"].([]any)), len(all["pools"].([]any)))
	}
}

func TestPoolQCIDR(t *testing.T) {
	f, _ := subnetFixture(t, pagePoolSrc)
	m := mustGet(t, f, "/v1/pools?q=10.0.10.0/24")
	if got := pageField(t, m, "pools", "key"); !slices.Equal(got, []string{"10.0.10.100-10.0.10.150"}) {
		t.Errorf("%v", got)
	}
}

func TestSubnetUsageOverlap(t *testing.T) {
	src := "subnet 10.0.5.0 netmask 255.255.255.0 {\n\trange 10.0.5.10 10.0.5.20;\n\trange 10.0.5.15 10.0.5.25;\n\trange 10.0.5.30;\n\trange 10.0.5.90 10.0.5.80;\n\tpool {\n\t\trange 10.0.5.20 10.0.5.22;\n\t}\n}\n"
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	var sid string
	for _, it := range m.Global.Body {
		if s, ok := it.(*model.Subnet); ok {
			sid = s.ID
		}
	}
	if got := subnetUsage(m, nil, time.Now())[sid]["pool"]; got != 17 {
		t.Errorf("pool = %d, want 17", got)
	}
}

func TestDistinctSpans(t *testing.T) {
	const top = 0xffffffff
	tests := []struct {
		name string
		in   []span
		want int
	}{
		{"empty", nil, 0},
		{"last address", []span{{top, top}}, 1},
		{"whole space", []span{{0, top}}, 1 << 32},
		{"adjacent", []span{{1, 5}, {6, 10}}, 10},
		{"gap", []span{{1, 5}, {7, 10}}, 9},
		{"nested", []span{{1, 10}, {3, 4}}, 10},
		{"unsorted", []span{{20, 22}, {1, 2}, {2, 3}}, 6},
	}
	for _, tc := range tests {
		if got := distinct(tc.in); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestPingTimeoutInfiniteStillImports: the grammar keeps reading infinite
// for ping-timeout although the catalogue no longer offers it.
func TestPingTimeoutInfiniteStillImports(t *testing.T) {
	m, _, err := model.FromFileNoSemantic("ping-timeout infinite;\n")
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.Render(m)
	if err != nil || !strings.Contains(string(out), "ping-timeout infinite;") {
		t.Errorf("render: %q, %v", out, err)
	}
}
