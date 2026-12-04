package model

import "testing"

func importNS(t *testing.T, src string) *Model {
	t.Helper()
	m, _, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func outcomeOf(ids []Identity, id string) string {
	for _, x := range ids {
		if x.ID == id {
			return x.Outcome
		}
	}
	return ""
}

func TestCarryMarkerBeatsName(t *testing.T) {
	base := importNS(t, "host a {\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	x := base.Global.Body[0].(*Host).ID
	live := importNS(t, "host b {\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	live.Global.Body[0].(*Host).ID = x
	ids := live.CarryIDs(base, map[string]bool{x: true})
	if live.Global.Body[0].(*Host).ID != x || outcomeOf(ids, x) != "kept" {
		t.Errorf("ids %+v", ids)
	}
	n := 0
	for _, i := range ids {
		if i.ID == x {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d entities hold %s", n, x)
	}
}

func TestCarryNaturalKey(t *testing.T) {
	src := "subnet 192.0.2.0 netmask 255.255.255.0 {\n  pool {\n    range 192.0.2.10 192.0.2.20;\n  }\n}\n"
	base := importNS(t, src)
	live := importNS(t, src)
	bs := base.Global.Body[0].(*Subnet)
	ls := live.Global.Body[0].(*Subnet)
	if bs.ID == ls.ID {
		t.Fatal("fixture ids equal")
	}
	ids := live.CarryIDs(base, nil)
	if ls.ID != bs.ID || outcomeOf(ids, bs.ID) != "matched" {
		t.Errorf("subnet %q want %q; %+v", ls.ID, bs.ID, ids)
	}
	var bp, lp *Pool
	for _, it := range bs.Body {
		if p, ok := it.(*Pool); ok {
			bp = p
		}
	}
	for _, it := range ls.Body {
		if p, ok := it.(*Pool); ok {
			lp = p
		}
	}
	if lp.ID != bp.ID || outcomeOf(ids, bp.ID) != "matched" {
		t.Errorf("pool %q want %q", lp.ID, bp.ID)
	}
}

func TestCarryHandRenameNoMarker(t *testing.T) {
	base := importNS(t, "host a {\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	x := base.Global.Body[0].(*Host).ID
	live := importNS(t, "host b {\n  hardware ethernet 02:00:00:00:00:09;\n  fixed-address 192.0.2.9;\n}\n")
	ids := live.CarryIDs(base, nil)
	h := live.Global.Body[0].(*Host)
	if h.ID == x || outcomeOf(ids, h.ID) != "new" {
		t.Errorf("id %q outcome %q", h.ID, outcomeOf(ids, h.ID))
	}
}
