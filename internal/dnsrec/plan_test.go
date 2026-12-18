package dnsrec

import (
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
)

var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func rec(name, typ, val string) dnsclient.Record {
	return dnsclient.Record{Name: name, Type: typ, Value: val, TTL: 300}
}

func des(host string, r dnsclient.Record) semantic.DesiredRecord {
	return semantic.DesiredRecord{HostID: host, Record: r, Zone: "wired.example."}
}

func desRev(host string, r dnsclient.Record) semantic.DesiredRecord {
	return semantic.DesiredRecord{HostID: host, Record: r, Zone: revZone}
}

const (
	revZone = "30.168.192.in-addr.arpa."
	h5A     = "h5.wired.example."
	h5PTR   = "5.30.168.192.in-addr.arpa."
	dyn77A  = "dyn-192-168-30-77.wired.example."
	dyn77P  = "77.30.168.192.in-addr.arpa."
)

func TestPlan(t *testing.T) {
	a5 := rec(h5A, "A", "192.168.30.5")
	p5 := rec(h5PTR, "PTR", h5A)
	dA := []semantic.DesiredRecord{des("h5", a5)}
	dBoth := []semantic.DesiredRecord{des("h5", a5), des("h5", p5)}
	ended := func(ago time.Duration) []Lease {
		return []Lease{{Address: "192.168.30.77", EndedAt: now.Add(-ago)}}
	}
	active := []Lease{{Address: "192.168.30.77", Active: true, MAC: "aa:bb:cc:dd:ee:ff"}}
	grace := time.Hour
	dynA, dynP := rec(dyn77A, "A", "192.168.30.77"), rec(dyn77P, "PTR", dyn77A)

	tests := []struct {
		name string
		in   PlanInput
		want []Action
	}{
		{"1 missing A and PTR", PlanInput{Desired: dBoth}, []Action{
			{Kind: KindWrite, Reason: ReasonMissing, HostID: "h5", New: rp(p5)},
			{Kind: KindWrite, Reason: ReasonMissing, HostID: "h5", New: rp(a5)},
		}},
		{"2 A wrong ip", PlanInput{Desired: dA, Observed: []dnsclient.Record{rec(h5A, "A", "192.168.30.9")}}, []Action{
			{Kind: KindOverwrite, Reason: ReasonWrong, HostID: "h5", Old: rp(rec(h5A, "A", "192.168.30.9")), New: rp(a5)},
		}},
		{"3 PTR wrong name", PlanInput{Zone: revZone, Desired: []semantic.DesiredRecord{desRev("h5", p5)}, Observed: []dnsclient.Record{rec(h5PTR, "PTR", "other.wired.example.")}}, []Action{
			{Kind: KindOverwrite, Reason: ReasonWrong, HostID: "h5", Old: rp(rec(h5PTR, "PTR", "other.wired.example.")), New: rp(p5)},
		}},
		{"4a equal A", PlanInput{Zone: "wired.example.", Desired: dA, Observed: []dnsclient.Record{a5}}, nil},
		{"4b equal PTR", PlanInput{Zone: revZone, Desired: []semantic.DesiredRecord{desRev("h5", p5)}, Observed: []dnsclient.Record{p5}}, nil},
		{"5 renamed host", PlanInput{
			Desired:  []semantic.DesiredRecord{des("h5", rec("new.wired.example.", "A", "192.168.30.5"))},
			Owned:    []Owned{{Zone: "wired.example.", Name: "old.wired.example.", Type: "A", Value: "192.168.30.5", HostID: "h5"}},
			Observed: []dnsclient.Record{rec("old.wired.example.", "A", "192.168.30.5")}}, []Action{
			{Kind: KindWrite, Reason: ReasonMissing, HostID: "h5", New: rp(rec("new.wired.example.", "A", "192.168.30.5"))},
			{Kind: KindRemove, Reason: ReasonLeftover, HostID: "h5", Old: rp(rec("old.wired.example.", "A", "192.168.30.5"))},
		}},
		{"6 stray unattributed", PlanInput{Observed: []dnsclient.Record{rec("stray.wired.example.", "A", "192.168.30.5")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("stray.wired.example.", "A", "192.168.30.5"))},
		}},
		{"7a dynamic active ok", PlanInput{Leases: active, Observed: []dnsclient.Record{dynA, dynP}}, nil},
		{"7b dynamic active wrong name", PlanInput{Leases: active, Observed: []dnsclient.Record{rec("other.wired.example.", "A", "192.168.30.77")}}, []Action{
			{Kind: KindReport, Reason: ReasonDynMismatch, Old: rp(rec("other.wired.example.", "A", "192.168.30.77"))},
		}},
		{"8 ended within grace", PlanInput{Leases: ended(30 * time.Minute), Observed: []dnsclient.Record{dynA, dynP}}, nil},
		{"9a ended past grace A", PlanInput{Zone: "wired.example.", Leases: ended(2 * time.Hour), Observed: []dnsclient.Record{dynA}}, []Action{
			{Kind: KindRemove, Reason: ReasonDynLeftover, Old: rp(dynA)},
		}},
		{"9b ended past grace PTR", PlanInput{Zone: revZone, Leases: ended(2 * time.Hour), Observed: []dnsclient.Record{dynP}}, []Action{
			{Kind: KindRemove, Reason: ReasonDynLeftover, Old: rp(dynP)},
		}},
		{"10 newer active lease", PlanInput{Leases: append(ended(2*time.Hour), active...), Observed: []dnsclient.Record{dynA, dynP}}, nil},
		{"11 dyn no lease row, other lease present", PlanInput{Leases: []Lease{{Address: "192.168.30.99", EndedAt: now.Add(-3 * time.Hour)}}, Observed: []dnsclient.Record{dynA}}, []Action{
			{Kind: KindRemove, Reason: ReasonDynLeftover, Old: rp(dynA)},
		}},
		{"12 reserved name holds active lease addr", PlanInput{Desired: dA, Leases: []Lease{{Address: "192.168.30.9", Active: true, MAC: "aa:bb:cc:dd:ee:ff"}},
			Observed: []dnsclient.Record{rec(h5A, "A", "192.168.30.9")}}, []Action{
			{Kind: KindOverwrite, Reason: ReasonReservedName, HostID: "h5", Old: rp(rec(h5A, "A", "192.168.30.9")), New: rp(a5), MAC: "aa:bb:cc:dd:ee:ff"},
		}},
		{"13 non A/PTR ignored", PlanInput{Desired: dA, Observed: []dnsclient.Record{a5, rec(h5A, "DHCID", "x"), rec("z.wired.example.", "TXT", "y"), rec("wired.example.", "SOA", "s")}}, nil},
		{"14 per-name no unattributed", PlanInput{PerName: true, Observed: []dnsclient.Record{rec("stray.wired.example.", "A", "192.168.30.5")}}, nil},
		{"15 two fixed addresses", PlanInput{Desired: []semantic.DesiredRecord{des("h5", a5), des("h5", rec(h5A, "A", "192.168.30.6"))}, Observed: []dnsclient.Record{a5}}, []Action{
			{Kind: KindWrite, Reason: ReasonMissing, HostID: "h5", New: rp(rec(h5A, "A", "192.168.30.6")), Present: []dnsclient.Record{a5}},
		}},
		{"16 extra second A", PlanInput{Desired: dA, Observed: []dnsclient.Record{a5, rec(h5A, "A", "192.168.30.9")}}, []Action{
			{Kind: KindRemove, Reason: ReasonWrong, HostID: "h5", Old: rp(rec(h5A, "A", "192.168.30.9"))},
		}},
		{"17 reserved stray with ended lease", PlanInput{Reserved: []string{"192.168.30.5"}, Leases: []Lease{{Address: "192.168.30.5", EndedAt: now.Add(-3 * time.Hour)}},
			Observed: []dnsclient.Record{rec("old.wired.example.", "A", "192.168.30.5")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("old.wired.example.", "A", "192.168.30.5"))},
		}},
		{"18 reserved dyn-named A no lease", PlanInput{Reserved: []string{"192.168.30.5"},
			Observed: []dnsclient.Record{rec("dyn-192-168-30-5.wired.example.", "A", "192.168.30.5")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("dyn-192-168-30-5.wired.example.", "A", "192.168.30.5"))},
		}},
		{"19 reserved PTR with ended lease", PlanInput{Zone: revZone, Reserved: []string{"192.168.30.5"}, Leases: []Lease{{Address: "192.168.30.5", EndedAt: now.Add(-3 * time.Hour)}},
			Observed: []dnsclient.Record{rec(h5PTR, "PTR", "old.wired.example.")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec(h5PTR, "PTR", "old.wired.example."))},
		}},
		{"20 PTR with 3 numeric labels not dynamic", PlanInput{Zone: "168.192.in-addr.arpa.",
			Observed: []dnsclient.Record{rec("30.168.192.in-addr.arpa.", "PTR", dyn77A)}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("30.168.192.in-addr.arpa.", "PTR", dyn77A))},
		}},
		{"21 non-dyn A on ended lease addr", PlanInput{Leases: ended(2 * time.Hour), Observed: []dnsclient.Record{rec("printer.wired.example.", "A", "192.168.30.77")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("printer.wired.example.", "A", "192.168.30.77"))},
		}},
		{"22 non-dyn PTR on ended lease addr", PlanInput{Zone: revZone, Leases: ended(2 * time.Hour), Observed: []dnsclient.Record{rec(dyn77P, "PTR", "printer.wired.example.")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec(dyn77P, "PTR", "printer.wired.example."))},
		}},
		{"23a dyn-less lease data empty A", PlanInput{Zone: "wired.example.", Observed: []dnsclient.Record{dynA}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(dynA)},
		}},
		{"23b dyn-less lease data empty PTR", PlanInput{Zone: revZone, Observed: []dnsclient.Record{dynP}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(dynP)},
		}},
		{"24 dyn no lease row but other lease data", PlanInput{Leases: []Lease{{Address: "192.168.30.99", EndedAt: now.Add(-3 * time.Hour)}}, Observed: []dnsclient.Record{dynA}}, []Action{
			{Kind: KindRemove, Reason: ReasonDynLeftover, Old: rp(dynA)},
		}},
		{"25 untracked host fixed addr reserved", PlanInput{Reserved: []string{"192.168.30.77"}, Leases: ended(2 * time.Hour), Observed: []dnsclient.Record{rec("u.wired.example.", "A", "192.168.30.77")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("u.wired.example.", "A", "192.168.30.77"))},
		}},
		{"26 glue outside zone ignored", PlanInput{Observed: []dnsclient.Record{rec("ns.example.", "A", "192.0.2.53")}}, nil},
		{"27 apex A ignored", PlanInput{Observed: []dnsclient.Record{rec("wired.example.", "A", "192.0.2.1")}}, nil},
		{"28 dns-sd PTR ignored", PlanInput{Observed: []dnsclient.Record{rec("b._dns-sd._udp.wired.example.", "PTR", "printer.example.")}}, nil},
		{"29 stale host still unattributed", PlanInput{Observed: []dnsclient.Record{
			rec("ns.example.", "A", "192.0.2.53"), rec("wired.example.", "A", "192.0.2.1"),
			rec("b._dns-sd._udp.wired.example.", "PTR", "printer.example."), rec("old.wired.example.", "A", "192.168.30.99")}}, []Action{
			{Kind: KindReport, Reason: ReasonUnattributed, Old: rp(rec("old.wired.example.", "A", "192.168.30.99"))},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.Now, in.Grace, in.DynamicCleanup = now, grace, true
			if in.Zone == "" {
				in.Zone = "wired.example."
			}
			got := Plan(in)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestPlanDeterministic(t *testing.T) {
	in := PlanInput{
		Zone: "wired.example.", Now: now, Grace: time.Hour, DynamicCleanup: true,
		Desired: []semantic.DesiredRecord{
			des("a", rec("a.wired.example.", "A", "192.168.30.1")),
			des("a", rec("a.wired.example.", "A", "192.168.30.2")),
			des("b", rec("b.wired.example.", "A", "192.168.30.3")),
			des("b", rec("3.30.168.192.in-addr.arpa.", "PTR", "b.wired.example.")),
		},
		Owned: []Owned{{Name: "old.wired.example.", Type: "A", Value: "192.168.30.8", HostID: "a"}},
		Observed: []dnsclient.Record{
			rec("a.wired.example.", "A", "192.168.30.7"), rec("a.wired.example.", "A", "192.168.30.9"),
			rec("old.wired.example.", "A", "192.168.30.8"), rec("s.wired.example.", "A", "192.168.30.4"),
			rec(dyn77A, "A", "192.168.30.77"), rec(dyn77P, "PTR", dyn77A),
		},
		Leases: []Lease{{Address: "192.168.30.9", Active: true, MAC: "m"}, {Address: "192.168.30.77", EndedAt: now.Add(-3 * time.Hour)}},
	}
	want := Plan(in)
	if len(want) < 5 {
		t.Fatalf("too few actions: %+v", want)
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 50; i++ {
		c := in
		c.Desired = append([]semantic.DesiredRecord(nil), in.Desired...)
		c.Observed = append([]dnsclient.Record(nil), in.Observed...)
		c.Leases = append([]Lease(nil), in.Leases...)
		r.Shuffle(len(c.Desired), func(i, j int) { c.Desired[i], c.Desired[j] = c.Desired[j], c.Desired[i] })
		r.Shuffle(len(c.Observed), func(i, j int) { c.Observed[i], c.Observed[j] = c.Observed[j], c.Observed[i] })
		r.Shuffle(len(c.Leases), func(i, j int) { c.Leases[i], c.Leases[j] = c.Leases[j], c.Leases[i] })
		if got := Plan(c); !reflect.DeepEqual(got, want) {
			t.Fatalf("run %d differs:\n%+v\n%+v", i, got, want)
		}
	}
}

func TestHostRecord(t *testing.T) {
	for _, c := range []struct {
		zone, name string
		want       bool
	}{
		{"wired.example.", "h5.wired.example.", true},
		{"wired.example.", "H5.Wired.Example.", true},
		{"wired.example", "h5.wired.example", true},
		{"wired.example.", "wired.example.", false},
		{"wired.example.", "ns.example.", false},
		{"wired.example.", "h5.wifi.example.", false},
		{"wired.example.", "b._dns-sd._udp.wired.example.", false},
		{"30.168.192.in-addr.arpa.", "5.30.168.192.in-addr.arpa.", true},
		{"30.168.192.in-addr.arpa.", "lb._dns-sd._udp.0.30.168.192.in-addr.arpa.", false},
	} {
		if got := HostRecord(c.zone, c.name); got != c.want {
			t.Errorf("HostRecord(%q, %q) = %v, want %v", c.zone, c.name, got, c.want)
		}
	}
}

func TestPlanDynamicCleanupOff(t *testing.T) {
	dynA := rec("dyn-192-168-30-99.wired.example.", "A", "192.168.30.99")
	in := PlanInput{Zone: "wired.example.", Now: now, Grace: time.Hour, DynamicCleanup: false,
		Leases:   []Lease{{Address: "192.168.30.99", EndedAt: now.Add(-3 * time.Hour)}},
		Observed: []dnsclient.Record{dynA}}
	got := Plan(in)
	want := []Action{{Kind: KindReport, Reason: ReasonDynLeftoverKept, Old: rp(dynA)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("off: got %+v want %+v", got, want)
	}
	in.DynamicCleanup = true
	got = Plan(in)
	want = []Action{{Kind: KindRemove, Reason: ReasonDynLeftover, Old: rp(dynA)}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("on: got %+v want %+v", got, want)
	}
}
