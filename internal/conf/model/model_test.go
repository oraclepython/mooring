package model

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

var declScopes = []catalogue.Scope{
	catalogue.Global, catalogue.SharedNetwork, catalogue.Subnet, catalogue.Pool,
	catalogue.Group, catalogue.Host, catalogue.Class, catalogue.Subclass,
	catalogue.Key, catalogue.Zone, catalogue.FailoverPeer,
}

// refused lists entries the catalogue places but Mooring never accepts
// anywhere: execute is refused by the expression layer
// (CheckExprUnsupported), and case is a switch label (Allowed is empty; the
// Switch body models it).
var refused = map[string]bool{"execute": true, "case": true}

// inBody mirrors catalogue.inBody (checker.go): what dhcpd's
// parse_executable_statement accepts in an if, switch, on or define body.
func inBody(e *catalogue.Entry) bool {
	switch e.Kind {
	case catalogue.Executable, catalogue.OptionStatement, catalogue.Deferred:
		return true
	case catalogue.Permit:
		return e.ServerOption != ""
	}
	switch e.Keyword {
	case "db-time-format", "parse-vendor-option":
		return e.Form == catalogue.Statement
	case "key", "zone":
		return e.Form == catalogue.Block
	}
	return false
}

func kindOf(e *catalogue.Entry) ItemKind {
	return ItemKind{Keyword: e.Keyword, Block: e.Form == catalogue.Block}
}

func diffKinds(t *testing.T, where string, want, got []ItemKind) {
	t.Helper()
	for _, k := range want {
		if !slices.Contains(got, k) {
			t.Errorf("%s: catalogue allows %v, model has no item for it", where, k)
		}
	}
	for _, k := range got {
		if !slices.Contains(want, k) {
			t.Errorf("%s: model has an item for %v, catalogue does not allow it", where, k)
		}
	}
}

func TestItemsMatchCatalogue(t *testing.T) {
	var exec []ItemKind
	for _, sc := range declScopes {
		var want []ItemKind
		for _, e := range catalogue.Entries() {
			if e.Unsupported != "" || refused[e.Keyword] || e.Allowed&sc == 0 {
				continue
			}
			if k := kindOf(e); !slices.Contains(want, k) {
				want = append(want, k)
			}
			if inBody(e) && sc&catalogue.AllDeclScopes != 0 && !slices.Contains(exec, kindOf(e)) {
				exec = append(exec, kindOf(e))
			}
		}
		diffKinds(t, sc.String(), want, ItemKindsFor(sc))
	}
	diffKinds(t, "executable body", exec, ExecItemKinds())
	sw := append(slices.Clone(exec), ItemKind{Keyword: "case"})
	diffKinds(t, "switch body", sw, SwitchItemKinds())
}

func TestTablesHoldOnlyAcceptedKeywords(t *testing.T) {
	for _, kw := range append(ParamKeywords(), PermitKeywords()...) {
		e, _, ok := catalogue.Lookup(strings.Fields(kw), false)
		if !ok || e.Keyword != kw {
			t.Errorf("%q: not a catalogue statement", kw)
			continue
		}
		if e.Unsupported != "" || e.Allowed == 0 {
			t.Errorf("%q: catalogue refuses it everywhere; the model must not carry it", kw)
		}
	}
}

func TestEveryGenericItemIsUsed(t *testing.T) {
	// A generic item (Param, Permit) must not implement a region interface
	// in which no keyword of its table is allowed.
	for _, sc := range declScopes {
		for _, g := range genericItems {
			if !implements(g.proto, scopeIface[sc]) {
				continue
			}
			if len(g.keys(sc)) == 0 {
				t.Errorf("%T implements the %s item interface but no keyword of it is allowed there", g.proto, sc)
			}
		}
	}
}

func TestValuesCanonical(t *testing.T) {
	cases := []struct {
		v    Value
		want string
	}{
		{Flag(true), "on"},
		{Flag(false), "off"},
		{Integer(-7), "-7"},
		{LeaseTime{Seconds: 600}, "600"},
		{LeaseTime{Infinite: true}, "infinite"},
		{Text("a\"b\\c\n"), `"a\"b\\c\n"`},
		{Text("\x01"), `"\001"`},
		{Identifier("rndc-key"), "rndc-key"},
		{Enum("Interim"), "Interim"},
		{mustAddr("192.0.2.1"), "192.0.2.1"},
		{HostName("NS1.Example.NET"), "ns1.example.net"},
		{HexData{0x1, 0xab}, "01:ab"},
		{MAC{Type: "Ethernet", Addr: []byte{0, 0x1a, 0x2b, 3, 4, 5}}, "ethernet 00:1a:2b:03:04:05"},
		{DomainList{"a.example", "b.example"}, `"a.example", "b.example"`},
		{Date{Never: true}, "never"},
		{Date{Epoch: true, Unix: 1700000000}, "epoch 1700000000"},
		{Date{Unix: 0}, "4 1970/01/01 00:00:00"},
		{Secret("c2VjcmV0"), Redacted},
	}
	for _, c := range cases {
		if got := c.v.Canonical(); got != c.want {
			t.Errorf("%T: Canonical() = %q, want %q", c.v, got, c.want)
		}
		if !c.v.Equal(c.v) {
			t.Errorf("%T: not Equal to itself", c.v)
		}
	}
	if !HostName("A.b").Equal(HostName("a.B")) {
		t.Error("case-insensitive values must compare equal")
	}
	// dhcpd matches enumerations with strcmp (common/parse.c:71), and keeps
	// domain-list spellings.
	if Enum("Interim").Equal(Enum("interim")) || (DomainList{"A.b"}).Equal(DomainList{"a.b"}) {
		t.Error("case-sensitive values must compare unequal")
	}
	if Secret("a").Equal(Secret("b")) || !Secret("a").Equal(Secret("a")) {
		t.Error("Secret.Equal must compare the secret, not its canonical form")
	}
	if Integer(1).Equal(Flag(true)) {
		t.Error("values of different types must not be Equal")
	}
	if s := fmt.Sprintf("%v %s %q %#v", Secret("x9"), Secret("x9"), Secret("x9"), Secret("x9")); slices.Contains([]rune(s), '9') {
		t.Errorf("formatted Secret leaks its value: %s", s)
	}
}

func TestOptionDefinitionsGlobalOnly(t *testing.T) {
	// Option definitions and space declarations share the catalogue
	// keyword "option" with Option, so TestItemsMatchCatalogue cannot see
	// them; dhcpd accepts them at the top level only (confpars.c:733-759).
	for _, proto := range []Item{(*OptionDefinition)(nil), (*OptionSpace)(nil)} {
		for sc, iface := range scopeIface {
			if implements(proto, iface) != (sc == catalogue.Global) {
				t.Errorf("%T: implements %s item = %v", proto, sc, implements(proto, iface))
			}
		}
		for _, iface := range []reflect.Type{reflect.TypeFor[ExecItem](), reflect.TypeFor[SwitchItem]()} {
			if implements(proto, iface) {
				t.Errorf("%T implements %s", proto, iface)
			}
		}
	}
}

func TestLeaseTimeInfinite(t *testing.T) {
	if !(LeaseTime{Infinite: true}).Equal(LeaseTime{Seconds: 0xffffffff}) || (LeaseTime{Seconds: 0xffffffff}).Canonical() != "infinite" {
		t.Error("infinite and 0xffffffff must be the same lease time")
	}
}

func TestHexDataEmptyIsNil(t *testing.T) {
	var h HexData
	if err := h.UnmarshalText(nil); err != nil || h != nil {
		t.Errorf("empty hex decodes to %#v (%v), want nil", h, err)
	}
}
