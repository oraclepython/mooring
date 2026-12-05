package api

import (
	"encoding/json"
	"net/netip"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/leases"
	"github.com/oraclepython/mooring/internal/store"
)

var (
	tNow  = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	tPast = tNow.Add(-time.Hour)
	tNext = tNow.Add(time.Hour)
)

func fl(addr, state string, ends *time.Time, uid, hw string) leases.Lease {
	sts := []leases.Statement{{Kind: "state", Keyword: "binding state", Value: state}}
	if ends == nil {
		sts = append(sts, leases.Statement{Kind: "time", Keyword: "ends", Never: true})
	} else {
		sts = append(sts, leases.Statement{Kind: "time", Keyword: "ends", Time: ends})
	}
	if uid != "" {
		sts = append(sts, leases.Statement{Kind: "uid", Keyword: "uid", Value: uid})
	}
	if hw != "" {
		sts = append(sts, leases.Statement{Kind: "hardware", Keyword: "hardware", Name: "ethernet", Value: hw})
	}
	return leases.Lease{Address: netip.MustParseAddr(addr), Statements: sts}
}

func prow(id, addr string, l leases.Lease) store.LeaseRow {
	b, _ := json.Marshal(l.Statements)
	return store.LeaseRow{ID: id, Address: addr, Statements: b, FirstSeen: tPast.Add(-time.Hour), LastSeen: tPast}
}

func noSubnet(netip.Addr) string { return "" }

func byAddr(rows []store.LeaseRow, a string) (store.LeaseRow, bool) {
	for _, r := range rows {
		if r.Address == a {
			return r, true
		}
	}
	return store.LeaseRow{}, false
}

const (
	hwA = "aa:00:00:00:00:01"
	hwC = "cc:00:00:00:00:03"
)

func TestPlanSnapshotNewKeptEnded(t *testing.T) {
	a := fl("10.0.0.10", "active", &tNext, "", hwA)
	b := fl("10.0.0.11", "active", &tNext, "", "bb:00:00:00:00:02")
	cur, ended, c := planSnapshot(tNow, tNow, []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}, []leases.Lease{a, b}, noSubnet)
	ra, _ := byAddr(cur, "10.0.0.10")
	rb, okb := byAddr(cur, "10.0.0.11")
	if len(cur) != 2 || ra.ID != "lease=A" || !okb || rb.ID == "" || rb.ID == "lease=A" || len(ended) != 0 {
		t.Fatalf("%+v %+v", cur, ended)
	}
	if !ra.LastSeen.Equal(tNow) || ra.FirstSeen.Equal(tNow) || !rb.FirstSeen.Equal(tNow) {
		t.Fatal("seen times")
	}
	if ra.ClientKey != "hw:ethernet:"+hwA || c.Added != 1 || c.Kept != 1 || c.Ended != 0 {
		t.Fatalf("%q %+v", ra.ClientKey, c)
	}
}

func TestPlanSnapshotActivePastEnds(t *testing.T) {
	a := fl("10.0.0.10", "active", &tPast, "", hwA)
	cur, ended, c := planSnapshot(tNow, tNow, []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}, []leases.Lease{a}, noSubnet)
	if len(cur) != 0 || len(ended) != 1 || ended[0].EndState != "expired" || ended[0].EndedAt == nil || !ended[0].EndedAt.Equal(tNow) || c.Ended != 1 {
		t.Fatalf("%+v %+v", ended, c)
	}
}

func TestPlanSnapshotReplaced(t *testing.T) {
	a := fl("10.0.0.10", "active", &tNext, "", hwA)
	c := fl("10.0.0.10", "active", &tNext, "", hwC)
	cur, ended, cnt := planSnapshot(tNow, tNow, []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}, []leases.Lease{c}, noSubnet)
	if len(cur) != 1 || cur[0].ID == "lease=A" || len(ended) != 1 || ended[0].EndState != "replaced" || cnt.Added != 1 || cnt.Ended != 1 {
		t.Fatalf("%+v %+v", cur, ended)
	}
}

func TestPlanSnapshotGone(t *testing.T) {
	a := fl("10.0.0.10", "active", &tNext, "", hwA)
	cur, ended, _ := planSnapshot(tNow, tNow, []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}, nil, noSubnet)
	if len(cur) != 0 || len(ended) != 1 || ended[0].EndState != "gone" {
		t.Fatalf("%+v", ended)
	}
}

func TestPlanSnapshotReleased(t *testing.T) {
	a := fl("10.0.0.10", "active", &tNext, "", hwA)
	f := fl("10.0.0.10", "free", &tPast, "", hwA)
	cur, ended, _ := planSnapshot(tNow, tNow, []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}, []leases.Lease{f}, noSubnet)
	if len(cur) != 0 || len(ended) != 1 || ended[0].EndState != "free" {
		t.Fatalf("%+v", ended)
	}
}

func TestPlanSnapshotUIDAppears(t *testing.T) {
	a := fl("10.0.0.10", "active", &tNext, "", hwA)
	f := fl("10.0.0.10", "active", &tNext, "01:aa", hwA)
	cur, ended, _ := planSnapshot(tNow, tNow, []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}, []leases.Lease{f}, noSubnet)
	if len(cur) != 1 || cur[0].ID != "lease=A" || len(ended) != 0 || cur[0].ClientKey != "uid:01:aa" {
		t.Fatalf("%+v %+v", cur, ended)
	}
}

func TestPlanSnapshotTruncated(t *testing.T) {
	a := fl("10.0.0.10", "active", &tNext, "", hwA)
	prev := []store.LeaseRow{prow("lease=A", "10.0.0.10", a)}
	cur, ended, c := planSnapshotT(tNow, tNow, prev, nil, noSubnet, true)
	if len(cur) != 1 || cur[0].ID != "lease=A" || !cur[0].LastSeen.Equal(tPast) || ended != nil || c.Added != 0 || c.Ended != 0 {
		t.Fatalf("%+v %+v", cur, c)
	}
}

func TestPlanSnapshotNever(t *testing.T) {
	a := fl("10.0.0.10", "active", nil, "", "")
	cur, ended, _ := planSnapshot(tNow, tNow, nil, []leases.Lease{a}, noSubnet)
	if len(cur) != 1 || cur[0].Ends != nil || cur[0].ClientKey != "addr:10.0.0.10" || len(ended) != 0 {
		t.Fatalf("%+v", cur)
	}
	// and kept again on the next read
	cur2, ended2, _ := planSnapshot(tNow, tNow, cur, []leases.Lease{a}, noSubnet)
	if len(cur2) != 1 || cur2[0].ID != cur[0].ID || len(ended2) != 0 {
		t.Fatal("addr-keyed lease not kept")
	}
}
