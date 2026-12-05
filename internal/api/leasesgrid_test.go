package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/leasewatch"
)

// fakeSock answers every connection on a new socket: it reads one line and
// writes reply (nothing when reply is "-": it then holds the connection).
func fakeSock(t *testing.T, reply string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = bufio.NewReader(c).ReadString('\n')
				if reply == "-" {
					time.Sleep(3 * time.Second)
					return
				}
				_, _ = c.Write([]byte(reply + "\n"))
			}()
		}
	}()
	return p
}

func helperSock(t *testing.T, running, ready bool, since time.Time) string {
	t.Helper()
	b, _ := json.Marshal(helperproto.Response{OK: true, Status: &helperproto.TargetStatus{Running: running, Ready: ready, StartedAt: since.UTC().Format(time.RFC3339)}})
	return fakeSock(t, string(b))
}

func TestLeasesSyncForwards(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	b, _ := json.Marshal(leasewatch.ReadNowResult{Stored: true, ReadAt: now, Leases: 7})
	f.srv.cfg.LeasesSocket = fakeSock(t, string(b))
	m := body(t, f.do("POST", "/v1/leases/sync", f.authHdr(), ""), 200)
	if m["stored"] != true || m["leases"].(float64) != 7 {
		t.Fatalf("%v", m)
	}
	if w := f.do("POST", "/v1/leases/sync", "Bearer "+f.tok, ""); w.Code != 403 {
		t.Fatalf("scoped token: %d", w.Code)
	}
}

func TestLeasesSyncCountsLowerCase(t *testing.T) {
	f := newLeaseFx(t)
	b, _ := json.Marshal(leasewatch.ReadNowResult{Stored: true, ReadAt: time.Now().UTC(), Counts: &leasewatch.PushResult{Added: 1, Kept: 2, Ended: 3, Pruned: 4}})
	f.srv.cfg.LeasesSocket = fakeSock(t, string(b))
	m := body(t, f.do("POST", "/v1/leases/sync", f.authHdr(), ""), 200)
	c, _ := m["counts"].(map[string]any)
	if c["added"] != float64(1) || c["kept"] != float64(2) || c["ended"] != float64(3) || c["pruned"] != float64(4) {
		t.Fatalf("counts: %v", m["counts"])
	}
}

func TestLeasesSyncUnavailable(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.cfg.LeasesSocket = filepath.Join(t.TempDir(), "none.sock")
	w := f.do("POST", "/v1/leases/sync", f.authHdr(), "")
	if w.Code != 503 || problemCode(t, w.Body.String()) != "leases_unavailable" || !strings.Contains(w.Body.String(), "the leases service did not answer") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	m := decodeObject(t, w)
	if v, ok := m["last_sync"]; !ok || v != nil {
		t.Fatalf("last_sync: %v", m)
	}
	now := time.Now().UTC().Truncate(time.Second)
	body(t, f.put(snapBody(t, now, false, nil)), 200)
	m = decodeObject(t, f.do("POST", "/v1/leases/sync", f.authHdr(), ""))
	if m["last_sync"] != now.Format(time.RFC3339) {
		t.Fatalf("last_sync: %v", m["last_sync"])
	}
}

func TestLeasesSyncServiceError(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	body(t, f.put(snapBody(t, now, false, nil)), 200)
	f.srv.cfg.LeasesSocket = fakeSock(t, `{"error":"busy"}`)
	w := f.do("POST", "/v1/leases/sync", f.authHdr(), "")
	if w.Code != 503 || problemCode(t, w.Body.String()) != "leases_unavailable" || !strings.Contains(w.Body.String(), "the leases service could not read: busy") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if m := decodeObject(t, w); m["last_sync"] != now.Format(time.RFC3339) {
		t.Fatalf("last_sync: %v", m["last_sync"])
	}
	// an error next to a preview is still an answer
	f.srv.cfg.LeasesSocket = fakeSock(t, `{"preview":true,"error":"dhcpd status: x"}`)
	body(t, f.do("POST", "/v1/leases/sync", f.authHdr(), ""), 200)
}

func TestLeasesSyncTimeout(t *testing.T) {
	f := newLeaseFx(t)
	f.srv.cfg.LeasesSocket = fakeSock(t, "-")
	f.srv.cfg.LeasesWait = 200 * time.Millisecond
	w := f.do("POST", "/v1/leases/sync", f.authHdr(), "")
	if w.Code != 503 || problemCode(t, w.Body.String()) != "leases_unavailable" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestLeasesStale(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	f.srv.cfg.HelperSocket = helperSock(t, true, true, now.Add(-20*time.Minute))
	l := f.list(t, "")
	if !hasCode(l, "L-stale") {
		t.Fatalf("no L-stale: %v", findingCodes(l))
	}
	d := l["dhcpd"].(map[string]any)
	if d["running"] != true || d["ready"] != true || d["started_at"] == "" {
		t.Fatalf("dhcpd: %v", d)
	}
	for _, x := range l["findings"].([]any) {
		if fm := x.(map[string]any); fm["code"] == "L-stale" && fm["message"] != `no leases snapshot since ever; is mooring-leases running?` {
			t.Fatalf("%v", fm)
		}
	}
	body(t, f.put(snapBody(t, now.Add(-time.Minute), false, nil)), 200)
	if l = f.list(t, ""); hasCode(l, "L-stale") {
		t.Fatal("fresh sync still stale")
	}
	body(t, f.put(snapBody(t, now.Add(-8*time.Minute), false, nil)), 409) // older than the applied one
	// an old snapshot only: stale, with its time
	g := newLeaseFx(t)
	g.srv.cfg.HelperSocket = helperSock(t, true, true, now.Add(-20*time.Minute))
	old := now.Add(-13 * time.Minute)
	body(t, g.put(snapBody(t, old, false, nil)), 200)
	l = g.list(t, "")
	if !hasCode(l, "L-stale") {
		t.Fatal("old sync not stale")
	}
	if !strings.Contains(g.do("GET", "/v1/leases", g.authHdr(), "").Body.String(), "no leases snapshot since "+old.Format(time.RFC3339)+";") {
		t.Fatal("message")
	}
	// a sync 10 minutes ago is within the 12: none
	k := newLeaseFx(t)
	k.srv.cfg.HelperSocket = helperSock(t, true, true, now.Add(-20*time.Minute))
	body(t, k.put(snapBody(t, now.Add(-10*time.Minute), false, nil)), 200)
	if hasCode(k.list(t, ""), "L-stale") {
		t.Fatal("10 min old sync stale")
	}
	// running but not ready (marker unknown): still raised
	r := newLeaseFx(t)
	r.srv.cfg.HelperSocket = helperSock(t, true, false, now.Add(-20*time.Minute))
	if !hasCode(r.list(t, ""), "L-stale") {
		t.Fatal("not-ready dhcpd hides L-stale")
	}
	// dhcpd stopped or started recently: none
	for _, c := range []struct {
		run, ready bool
		since      time.Duration
	}{{false, false, 20 * time.Minute}, {true, true, 5 * time.Minute}} {
		h := newLeaseFx(t)
		h.srv.cfg.HelperSocket = helperSock(t, c.run, c.ready, now.Add(-c.since))
		if l := h.list(t, ""); hasCode(l, "L-stale") {
			t.Fatalf("%+v stale", c)
		}
	}
	// helper missing: no finding, dhcpd null
	h := newLeaseFx(t)
	h.srv.cfg.HelperSocket = filepath.Join(t.TempDir(), "none.sock")
	l = h.list(t, "")
	if hasCode(l, "L-stale") || l["dhcpd"] != nil {
		t.Fatalf("%v %v", findingCodes(l), l["dhcpd"])
	}
	_ = context.Background
}

const gridSrc = ns10Src + `host h25 { hardware ethernet 02:00:00:00:00:25; fixed-address 192.168.30.25; }
host h1 { hardware ethernet 02:00:00:00:00:01; fixed-address 192.168.30.1; }
`

func gridFx(t *testing.T) (*fixture, string, string) {
	t.Helper()
	f, tag := ns10FixtureSrc(t, gridSrc)
	f.srv.RegisterLeases()
	subs, _ := f.subnetIDs()
	id := subs["192.168.30.0_24"]
	if code, _, body := f.jsonOf(t, "PUT", "/v1/profile/subnets/"+id, r30, tag); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	tag = f.etagNow(t)
	if code, _ := f.write(t, "POST", "/v1/reservations", tag, `{"name":"d40","mac":"02:00:00:00:00:40","fixed_addresses":["192.168.30.40"]}`); code != 201 {
		t.Fatalf("host: %d", code)
	}
	now := time.Now().UTC().Truncate(time.Second)
	end := lt(now.Add(time.Hour))
	tok := scopedToken(t, f, "leases")
	w := f.do("PUT", "/v1/leases", "Bearer "+tok, snapBody(t, now, false, nil,
		fl("192.168.30.160", "active", end, "", "aa:00:00:00:00:60"),
		fl("192.168.30.25", "active", end, "", "ee:00:00:00:00:25"),
		fl("192.168.30.101", "abandoned", end, "", "")))
	body(t, w, 200)
	return f, id, tok
}

type cell struct {
	State string
	Flags []string
	Host  *struct{ ID, Name string }
	Lease *struct{ ID, Client, Hostname, Ends string }
}

func gridCells(t *testing.T, f *fixture, id, q string) (map[string]any, map[string]cell) {
	t.Helper()
	m := body(t, f.do("GET", "/v1/subnets/"+id+"/grid"+q, f.authHdr(), ""), 200)
	raw, _ := json.Marshal(m["cells"])
	var cs []struct {
		Address string
		cell
	}
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}
	if len(cs) != 256 {
		t.Fatalf("%d cells", len(cs))
	}
	out := map[string]cell{}
	for _, c := range cs {
		out[c.Address] = c.cell
	}
	return m, out
}

func (c cell) has(fl string) bool {
	for _, x := range c.Flags {
		if x == fl {
			return true
		}
	}
	return false
}

func TestSubnetGrid(t *testing.T) {
	f, id, _ := gridFx(t)
	m, g := gridCells(t, f, id, "")
	if m["revision"] != "draft" || m["as_of"] == nil {
		t.Fatalf("%v", m)
	}
	rg := m["ranges"].(map[string]any)
	if rg["static"] != "192.168.30.2-192.168.30.19" || rg["reservation"] != "192.168.30.20-192.168.30.150" {
		t.Fatalf("%v", rg)
	}
	want := []struct {
		a, state string
		flags    []string
		no       []string
	}{
		{"192.168.30.0", "network", nil, []string{"clickable"}},
		{"192.168.30.255", "broadcast", nil, []string{"clickable"}},
		{"192.168.30.5", "unassigned", []string{"static-range", "clickable"}, nil},
		{"192.168.30.30", "unassigned", []string{"reservation-range", "clickable"}, nil},
		{"192.168.30.25", "reserved", []string{"clash", "reservation-range"}, []string{"clickable", "pending"}},
		{"192.168.30.160", "leased", nil, []string{"clickable"}},
		{"192.168.30.1", "reserved", []string{"outside-range"}, []string{"clickable"}},
		{"192.168.30.180", "pool-free", nil, []string{"clickable"}},
		{"192.168.30.101", "unassigned", []string{"abandoned", "reservation-range", "clickable"}, nil},
		{"192.168.30.40", "reserved", []string{"pending", "reservation-range"}, []string{"clash"}},
	}
	for _, w := range want {
		c := g[w.a]
		if c.State != w.state {
			t.Errorf("%s: state %s, want %s", w.a, c.State, w.state)
		}
		for _, x := range w.flags {
			if !c.has(x) {
				t.Errorf("%s: missing flag %s in %v", w.a, x, c.Flags)
			}
		}
		for _, x := range w.no {
			if c.has(x) {
				t.Errorf("%s: unexpected flag %s", w.a, x)
			}
		}
	}
	if c := g["192.168.30.160"]; c.Lease == nil || c.Lease.Client != "aa:00:00:00:00:60" || c.Lease.ID == "" {
		t.Errorf("lease: %+v", c.Lease)
	}
	if c := g["192.168.30.25"]; c.Host == nil || c.Host.Name != "h25" || c.Lease == nil {
		t.Errorf("host: %+v", c)
	}
	if g["192.168.30.180"].State == "pool-free" {
		// pool id is set on pool cells
		if m := body(t, f.do("GET", "/v1/subnets/"+id+"/grid", f.authHdr(), ""), 200); m["cells"].([]any)[180].(map[string]any)["pool_id"] == nil {
			t.Error("no pool_id")
		}
	}
	// deployed: the draft-only host is not there, nor its ranges
	m, g = gridCells(t, f, id, "?revision=deployed")
	if m["revision"] != "deployed" || g["192.168.30.40"].State != "unassigned" || g["192.168.30.40"].has("pending") {
		t.Fatalf("deployed .40: %+v", g["192.168.30.40"])
	}
	if g["192.168.30.25"].State != "reserved" || !g["192.168.30.25"].has("clash") || g["192.168.30.25"].has("pending") {
		t.Fatalf("deployed .25: %+v", g["192.168.30.25"])
	}
}

func TestSubnetGridNoProfile(t *testing.T) {
	f := newLeaseFx(t)
	subs, _ := f.subnetIDs()
	id := subs["192.168.30.0_24"]
	m := body(t, f.do("GET", "/v1/subnets/"+id+"/grid", f.authHdr(), ""), 200)
	if m["ranges"].(map[string]any)["static"] != nil {
		t.Fatalf("%v", m["ranges"])
	}
	n, c := 0, 0
	for _, x := range m["cells"].([]any) {
		cm := x.(map[string]any)
		fs, _ := cm["flags"].([]any)
		for _, fx := range fs {
			if s := fx.(string); strings.HasSuffix(s, "-range") {
				t.Fatalf("range flag %s", s)
			}
			if fx == "clickable" {
				c++
				if cm["state"] != "unassigned" {
					t.Fatalf("clickable %v", cm)
				}
			}
		}
		if cm["state"] == "unassigned" {
			n++
		}
	}
	if n == 0 || n != c {
		t.Fatalf("unassigned %d clickable %d", n, c)
	}
}

func TestSubnetGridErrors(t *testing.T) {
	f, _, _ := gridFx(t)
	if w := f.do("GET", "/v1/subnets/"+model.NewID(model.KindHost)+"/grid", f.authHdr(), ""); w.Code != 400 || problemCode(t, w.Body.String()) != "wrong_kind" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := f.do("GET", "/v1/subnets/"+model.NewID(model.KindSubnet)+"/grid", f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
	g, _ := ns10FixtureSrc(t, "subnet 10.1.0.0 netmask 255.255.0.0 { }\n")
	g.srv.RegisterLeases()
	subs, _ := g.subnetIDs()
	w := g.do("GET", "/v1/subnets/"+subs["10.1.0.0_16"]+"/grid", g.authHdr(), "")
	if w.Code != 422 || problemCode(t, w.Body.String()) != "grid_too_large" || !strings.Contains(w.Body.String(), "grids are drawn for /22 and smaller subnets") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestSubnetGridNS10NoRanges(t *testing.T) {
	f, id, _ := gridFx(t)
	_, g := gridCells(t, f, id, "?revision=deployed")
	for a, c := range g {
		for _, x := range c.Flags {
			if strings.HasSuffix(x, "-range") {
				t.Fatalf("%s: flag %s", a, x)
			}
		}
	}
	if c := g["192.168.30.5"]; c.State != "unassigned" || !c.has("clickable") {
		t.Fatalf(".5: %+v", c)
	}
	if c := g["192.168.30.1"]; c.State != "reserved" || c.has("outside-range") {
		t.Fatalf(".1: %+v", c)
	}
	if c := g["192.168.30.180"]; c.has("clickable") {
		t.Fatalf("pool cell clickable")
	}
}
