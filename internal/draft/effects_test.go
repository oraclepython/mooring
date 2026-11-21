package draft

import (
	"context"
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
	es, err := Effects(base, head)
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
	if more, _ := Effects(base, base); len(more) != 0 {
		t.Errorf("base=head: %v", more)
	}
}

func TestEffectsMovedSubnet(t *testing.T) {
	base := fixture(t, nil)
	head := fixture(t, func(s string) string {
		return strings.Replace(s, "fixed-address 192.168.30.21;", "fixed-address 192.168.40.21;", 1)
	})
	es, err := Effects(base, head)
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
	es, err := Effects(base, head)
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
	es, _ := Effects(base, head)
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
	m := fixture(t, nil)
	out, masked, err := renderMasked(m)
	if err != nil || strings.Contains(out, realSecret) {
		t.Fatalf("renderMasked: %v masked=%v", err, masked)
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
	if _, err := Effects(b0, h); err != nil {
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
