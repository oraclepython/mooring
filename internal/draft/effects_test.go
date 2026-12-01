package draft

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const realSecret = "TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs"

func fixture(t *testing.T, edit func(string) string) *model.Model {
	t.Helper()
	b, err := os.ReadFile("../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if edit != nil {
		old := src
		src = edit(src)
		if src == old {
			t.Fatal("edit changed nothing")
		}
	}
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// withSubnet50 adds a subnet, pool and host that inherit every global
// option (the fixture's other subnets and hosts override domain-name-servers).
func withSubnet50(s string) string {
	return s + "\nsubnet 192.168.50.0 netmask 255.255.255.0 { pool { range 192.168.50.100 192.168.50.200; } }\nhost inh { fixed-address 192.168.50.5; }\n"
}

func TestEffectsInheritance(t *testing.T) {
	base := fixture(t, func(s string) string { return withSubnet50(s) })
	head := fixture(t, func(s string) string {
		return strings.Replace(withSubnet50(s), "option domain-name-servers 192.168.10.10;", "option domain-name-servers 192.168.10.99;", 1)
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) == 0 {
		t.Fatal("no effects")
	}
	subj := map[string]bool{}
	for _, e := range es {
		if e.Key != "dhcp.domain-name-servers" || e.Kind != EffectChanged || e.Old != "192.168.10.10" || e.New != "192.168.10.99" {
			t.Errorf("unexpected effect %+v", e)
		}
		subj[e.Subject] = true
	}
	// host001 sits in subnet 30, which overrides the option: no effect.
	if subj["host host001"] {
		t.Error("host001 overrides domain-name-servers but has an effect")
	}
	if !subj["host inh"] || !subj["pool 192.168.50.0/24 192.168.50.100-192.168.50.200"] || len(subj) != 2 {
		t.Errorf("subjects: %v", subj)
	}
	for s := range subj {
		if strings.Contains(s, "192.168.30.") || strings.Contains(s, "192.168.40.") {
			t.Errorf("subnet 30/40 subject %q has an effect", s)
		}
	}
	if more, _ := Effects(base, base, nil); len(more) != 0 {
		t.Errorf("base=head: %v", more)
	}
}

func TestEffectsMovedSubnet(t *testing.T) {
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		return strings.Replace(s, "fixed-address 192.168.30.21;", "fixed-address 192.168.40.21;", 1)
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	var moved bool
	for _, e := range es {
		if e.Subject == "host host001" && e.Kind == EffectMovedSubnet {
			moved = e.Old == "192.168.30.0/24" && e.New == "192.168.40.0/24"
		}
	}
	if !moved {
		t.Errorf("no moved-subnet effect: %+v", es)
	}
}

func TestEffectsConditional(t *testing.T) {
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		return strings.Replace(s, "option ntp-servers 192.168.10.1;", `if exists agent.circuit-id { option ntp-servers 192.168.10.2; }`, 1)
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cond bool
	for _, e := range es {
		if e.Key == "dhcp.ntp-servers" && e.Conditional {
			cond = true
		}
	}
	if !cond {
		t.Errorf("no conditional effect: %+v", es)
	}
}

func TestDiffsMaskedAndEmpty(t *testing.T) {
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		return strings.Replace(s, "option domain-name-servers 192.168.10.10;", "option domain-name-servers 192.168.10.99;", 1)
	})
	td, err := TextDiff(base, head)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(td, "+option domain-name-servers 192.168.10.99;") || !strings.Contains(td, "-option domain-name-servers 192.168.10.10;") {
		t.Errorf("text diff:\n%s", td)
	}
	sd, err := SemanticDiff(base, head)
	if err != nil || len(sd) == 0 {
		t.Fatalf("semantic diff: %v %v", sd, err)
	}
	es, _ := Effects(base, head, nil)
	all := td
	for _, c := range sd {
		all += c.String()
	}
	for _, e := range es {
		all += e.Old + e.New + e.Subject
	}
	if strings.Contains(all, realSecret) {
		t.Fatal("real secret appears in a diff or effect")
	}
	// A diff that includes the key block: change the secret itself.
	head2 := fixture(t, func(s string) string { return strings.Replace(s, realSecret, "QUFBQUFBQUFBQUFBQUFBQQ==", 1) })
	td2, err := TextDiff(base, head2)
	sd2, err2 := SemanticDiff(base, head2)
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	out := td2
	for _, c := range sd2 {
		out += c.String() + c.Old + c.New
	}
	if strings.Contains(out, realSecret) || strings.Contains(out, "QUFBQUFBQUFBQUFBQUFBQQ==") {
		t.Errorf("secret leaked:\n%s", out)
	}
	if d, _ := TextDiff(base, base); d != "" {
		t.Errorf("text diff base=head: %q", d)
	}
	if d, err := SemanticDiff(base, base); err != nil || len(d) != 0 {
		t.Errorf("semantic diff base=head: %v %v", d, err)
	}
}

func TestRenderMaskedFallback(t *testing.T) {
	old := renderFn
	defer func() { renderFn = old }()
	// A renderer that refuses the redacted secret, as a base64-only one would.
	renderFn = func(m *model.Model) ([]byte, error) {
		b, err := old(m)
		if err == nil && strings.Contains(string(b), model.Redacted) {
			return nil, errors.New("secret is not base64")
		}
		return b, err
	}
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		return strings.Replace(s, "option ntp-servers 192.168.10.1;", "option ntp-servers 192.168.10.7;", 1)
	})
	out, masked, err := renderMasked(base)
	if err != nil || !masked || !strings.Contains(out, secretPlaceholder) || strings.Contains(out, realSecret) {
		t.Fatalf("fallback: err=%v masked=%v", err, masked)
	}
	td, err := TextDiff(base, head)
	if err != nil || !strings.Contains(td, "secret masked") || strings.Contains(td, realSecret) {
		t.Errorf("header: %v\n%s", err, td)
	}
}

func TestEffectsNeverHoldSecret(t *testing.T) {
	const newSecret = "QUFBQUFBQUFBQUFBQUFBQQ=="
	base := fixture(t, withSubnet50)
	head := fixture(t, func(s string) string {
		s = strings.Replace(withSubnet50(s), realSecret, newSecret, 1)
		return strings.Replace(s, "option domain-name-servers 192.168.10.10;", "option domain-name-servers 192.168.10.99;", 1)
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e := find(es, "host inh", EffectChanged); e == nil || e.Key != "dhcp.domain-name-servers" || e.New != "192.168.10.99" {
		t.Errorf("option effect missing: %+v", es)
	}
	if all := fmt.Sprintf("%+v %#v", es, es); strings.Contains(all, realSecret) || strings.Contains(all, newSecret) {
		t.Error("secret in effects")
	}
}

func find(es []Effect, subj string, k EffectKind) *Effect {
	for i := range es {
		if es[i].Subject == subj && es[i].Kind == k {
			return &es[i]
		}
	}
	return nil
}

func TestEffectsOneSided(t *testing.T) {
	base := fixture(t, func(s string) string { return withSubnet50(s) })
	head := fixture(t, func(s string) string {
		return withSubnet50(s) + "host extra { fixed-address 192.168.50.6; }\nsubnet 192.168.60.0 netmask 255.255.255.0 { pool { range 192.168.60.10 192.168.60.20; } }\n"
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e := find(es, "host extra", EffectAdded); e == nil || e.Key != "" {
		t.Errorf("add host: %+v", es)
	}
	if find(es, "pool 192.168.60.0/24 192.168.60.10-192.168.60.20", EffectAdded) == nil {
		t.Errorf("add pool: %+v", es)
	}
	es, _ = Effects(head, base, nil)
	if find(es, "host extra", EffectRemoved) == nil || find(es, "pool 192.168.60.0/24 192.168.60.10-192.168.60.20", EffectRemoved) == nil {
		t.Errorf("remove: %+v", es)
	}
}

func TestEffectsRename(t *testing.T) {
	base := fixture(t, func(s string) string { return withSubnet50(s) })
	head := fixture(t, func(s string) string {
		return strings.Replace(withSubnet50(s), "host inh {", "host inh2 {", 1)
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	if find(es, "host inh", EffectRemoved) == nil || find(es, "host inh2", EffectAdded) == nil {
		t.Errorf("no map: %+v", es)
	}
	es, err = Effects(base, head, map[string]string{"inh": "inh2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 0 {
		t.Errorf("pure rename should have no effects: %+v", es)
	}
	// A rename that also moves the host is compared under the new name.
	head2 := fixture(t, func(s string) string {
		return strings.Replace(withSubnet50(s), "host inh { fixed-address 192.168.50.5;", "host inh2 { fixed-address 192.168.30.5;", 1)
	})
	es, err = Effects(base, head2, map[string]string{"inh": "inh2"})
	if err != nil || find(es, "host inh2", EffectMovedSubnet) == nil {
		t.Errorf("renamed+moved: %v %+v", err, es)
	}
}

func TestEffectsRenameReuseAndSwap(t *testing.T) {
	// g→g2, then a new host takes the name g: g2 compares with the old g
	// and the new g is added.
	base := fixture(t, func(s string) string { return withSubnet50(s) })
	head := fixture(t, func(s string) string {
		return strings.Replace(withSubnet50(s), "host inh {", "host inh { fixed-address 192.168.50.6; }\nhost inh2 {", 1)
	})
	es, err := Effects(base, head, map[string]string{"inh": "inh2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || find(es, "host inh", EffectAdded) == nil {
		t.Errorf("reuse: %+v", es)
	}
	// b→c, then a→b: composed {b: c, a: b}.
	two := func(a, b string) func(string) string {
		return func(s string) string {
			return s + "\nsubnet 192.168.50.0 netmask 255.255.255.0 { }\nhost " + a + " { fixed-address 192.168.50.5; }\nhost " + b + " { fixed-address 192.168.30.5; }\n"
		}
	}
	es, err = Effects(fixture(t, two("pa", "pb")), fixture(t, two("pb", "pc")), map[string]string{"pb": "pc", "pa": "pb"})
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 0 {
		t.Errorf("swap should have no effects: %+v", es)
	}
}

func TestEffectsNotPlaced(t *testing.T) {
	lost := func(s string) string { return withSubnet50(s) + "host lost { fixed-address 10.99.0.1; }\n" }
	base, head := fixture(t, lost), fixture(t, lost)
	es, err := Effects(base, head, nil)
	if err != nil || len(es) != 0 {
		t.Fatalf("unplaced on both sides: %v %+v", err, es)
	}
	out := fixture(t, func(s string) string {
		return strings.Replace(withSubnet50(s), "fixed-address 192.168.50.5;", "fixed-address 10.99.0.2;", 1)
	})
	es, err = Effects(fixture(t, func(s string) string { return withSubnet50(s) }), out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e := find(es, "host inh", EffectMovedSubnet); e == nil || e.New != "" || e.Old != "192.168.50.0/24" {
		t.Errorf("moved out: %+v", es)
	}
	es, err = Effects(out, fixture(t, func(s string) string { return withSubnet50(s) }), nil)
	if err != nil || find(es, "host inh", EffectMovedSubnet) == nil {
		t.Errorf("moved in: %v %+v", err, es)
	}
}

// BenchmarkEffectsNS10 times Effects on the ns10 fixture for a one-key global change.
func BenchmarkEffectsNS10(b *testing.B) {
	t := &testing.T{}
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		return strings.Replace(s, "option ntp-servers 192.168.10.1;", "option ntp-servers 192.168.10.7;", 1)
	})
	b.ResetTimer()
	for b.Loop() {
		if _, err := Effects(base, head, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRevisionCopyAndRetain(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d := setup(t, st)
	m, _, err := p.Revision(ctx, d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := m.MarshalJSON()
	m.Global.Body = nil // a caller mutating its copy
	m2, _, err := p.Revision(ctx, d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := m2.MarshalJSON()
	if string(before) != string(after) {
		t.Error("cache changed by a caller's mutation")
	}
	// Effects and diffs leave the cached model unchanged.
	r, err := p.Apply(ctx, ETag(d.HeadID), desc(), setLease(7200))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Effects) == 0 {
		t.Error("Apply returned no effects for a global lease change")
	}
	h, _, _ := p.Revision(ctx, r.Draft.HeadID)
	b0, _, _ := p.Revision(ctx, r.Draft.BaseID)
	j := func(m *model.Model) string { x, _ := m.MarshalJSON(); return string(x) }
	s0, s1 := j(b0), j(h)
	if _, err := Effects(b0, h, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := TextDiff(b0, h); err != nil {
		t.Fatal(err)
	}
	if _, err := SemanticDiff(b0, h); err != nil {
		t.Fatal(err)
	}
	b1, _, _ := p.Revision(ctx, r.Draft.BaseID)
	h1, _, _ := p.Revision(ctx, r.Draft.HeadID)
	if j(b1) != s0 || j(h1) != s1 {
		t.Error("cached models changed by Effects or diffs")
	}
	// A second write evicts the first head: only base and head stay cached.
	r2, err := p.Apply(ctx, ETag(r.Draft.HeadID), desc(), setLease(7300))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.snaps) != 2 || p.snaps[r2.Draft.BaseID] == nil || p.snaps[r2.Draft.HeadID] == nil {
		t.Errorf("cache holds %d snapshots", len(p.snaps))
	}
}

func TestEffectsHostIdentity(t *testing.T) {
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		s = strings.Replace(s, "fixed-address 192.168.30.21;", "fixed-address 192.168.30.29;", 1)
		s = strings.Replace(s, `"client-001"`, `"client-009"`, 1)
		return strings.Replace(s, "hardware ethernet 02:00:00:00:00:01;", "hardware ethernet 02:00:00:00:00:0a;", 1)
	})
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Effect{
		"host host001 fixed-address": {Old: "192.168.30.21", New: "192.168.30.29"},
		"host host001 client-id":     {Old: `"client-001"`, New: `"client-009"`},
		"host host003 hardware":      {Old: "ethernet 02:00:00:00:00:01", New: "ethernet 02:00:00:00:00:0a"},
	}
	got := 0
	for _, e := range es {
		w, ok := want[e.Subject+" "+e.Key]
		if !ok {
			continue
		}
		got++
		if e.Kind != EffectChanged || e.Old != w.Old || e.New != w.New {
			t.Errorf("%s %s: %+v", e.Subject, e.Key, e)
		}
	}
	if got != len(want) {
		t.Errorf("identity effects %d of %d: %+v", got, len(want), es)
	}
}

// TestEffectsReportParentMove: a host moved into a group (same subnet, no
// value changes) gets a "moved" Effect naming its old and new parent.
func TestEffectsReportParentMove(t *testing.T) {
	base, _, err := model.FromFile("subnet 10.0.0.0 netmask 255.255.255.0 {\n}\n" +
		"host a {\n\tfixed-address 10.0.0.5;\n}\ngroup {\n\tdefault-lease-time 600;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	b, err := base.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	head := new(model.Model)
	if err := head.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	h, g := head.Global.Body[1].(*model.Host), head.Global.Body[2].(*model.Group)
	head.Global.Body = []model.GlobalItem{head.Global.Body[0], g}
	g.Body = append(g.Body, h)
	es, err := Effects(base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := find(es, "host a", EffectMovedParent)
	if e == nil || e.Key != "parent" || e.Old != "global" || e.New != "group:"+g.ID {
		t.Fatalf("effects %+v", es)
	}
	if es, _ := Effects(base, base, nil); find(es, "host a", EffectMovedParent) != nil {
		t.Errorf("unmoved host reported: %+v", es)
	}
}
