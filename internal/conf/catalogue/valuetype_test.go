package catalogue_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

func TestParameterValueTypes(t *testing.T) {
	for _, e := range catalogue.Entries() {
		if e.Kind == catalogue.Parameter && e.Unsupported == "" && e.Value.Kind == "" {
			t.Errorf("%s: empty value type", e.Keyword)
		}
	}
	checks := []struct {
		kw   string
		want catalogue.ValueType
	}{
		{"default-lease-time", catalogue.ValueType{Kind: catalogue.KindDuration, Infinite: true}},
		{"min-secs", catalogue.ValueType{Kind: catalogue.KindUint, Bits: 8}},
		{"ddns-update-style", catalogue.ValueType{Kind: catalogue.KindEnum, Enum: []string{"none", "ad-hoc", "interim", "standard"}}},
		{"filename", catalogue.ValueType{Kind: catalogue.KindText}},
		{"ping-timeout-ms", catalogue.ValueType{Kind: catalogue.KindUint, Bits: 32}},
		{"dynamic-bootp-lease-cutoff", catalogue.ValueType{Kind: catalogue.KindRecord, Format: "date"}},
		{"site-option-space", catalogue.ValueType{Kind: catalogue.KindText}},
		{"authoritative", catalogue.ValueType{Kind: catalogue.KindNone}},
		{"one-lease-per-client", catalogue.ValueType{Kind: catalogue.KindFlag}},
	}
	for _, c := range checks {
		e, _, ok := catalogue.Lookup(strings.Fields(c.kw), false)
		if !ok {
			t.Errorf("%s: not found", c.kw)
			continue
		}
		if !reflect.DeepEqual(e.Value, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.kw, e.Value, c.want)
		}
	}
}

func TestPermitValueTypes(t *testing.T) {
	want := map[string]catalogue.ValueType{
		"allow unknown-clients": {Kind: catalogue.KindNone},
		"allow members of":      {Kind: catalogue.KindText},
		"allow after":           {Kind: catalogue.KindRecord, Format: "date"},
	}
	seen := map[string]bool{}
	for _, e := range catalogue.Entries() {
		if e.Kind != catalogue.Permit {
			continue
		}
		if e.Value.Kind == "" {
			t.Errorf("%s: empty value type", e.Keyword)
		}
		if w, ok := want[e.Keyword]; ok {
			seen[e.Keyword] = true
			if !reflect.DeepEqual(e.Value, w) {
				t.Errorf("%s: got %+v, want %+v", e.Keyword, e.Value, w)
			}
		}
	}
	for k := range want {
		if !seen[k] {
			t.Errorf("%s: not found", k)
		}
	}
}

func TestOptionType(t *testing.T) {
	ipv4 := catalogue.ValueType{Kind: catalogue.KindIPv4}
	u := func(b int) catalogue.ValueType { return catalogue.ValueType{Kind: catalogue.KindUint, Bits: b} }
	i := func(b int) catalogue.ValueType { return catalogue.ValueType{Kind: catalogue.KindInt, Bits: b} }
	k := func(s string) catalogue.ValueType { return catalogue.ValueType{Kind: s} }
	rec := func(f string) catalogue.ValueType { return catalogue.ValueType{Kind: catalogue.KindRecord, Format: f} }
	tests := []struct {
		f    string
		want catalogue.ValueType
	}{
		{"", k(catalogue.KindNone)}, {"Z", k(catalogue.KindNone)},
		{"f", k(catalogue.KindFlag)}, {"t", k(catalogue.KindText)},
		{"d", k(catalogue.KindDomain)}, {"D", k(catalogue.KindDomainList)}, {"Dc", k(catalogue.KindDomainList)},
		{"X", k(catalogue.KindHex)}, {"I", ipv4},
		{"T", catalogue.ValueType{Kind: catalogue.KindDuration, Infinite: true}},
		{"k", k(catalogue.KindKeyName)}, {"U", k(catalogue.KindIdentifier)},
		{"B", u(8)}, {"S", u(16)}, {"L", u(32)}, {"b", i(8)}, {"s", i(16)}, {"l", i(32)},
		{"Nddns-styles.", catalogue.ValueType{Kind: catalogue.KindEnum, Enum: []string{"none", "ad-hoc", "interim", "standard"}}},
		{"Nfoo.", rec("Nfoo.")},
		{"IA", catalogue.ValueType{Kind: catalogue.KindList, Of: &ipv4}},
		{"Ia", catalogue.ValueType{Kind: catalogue.KindList, Of: &ipv4}},
		{"SA", catalogue.ValueType{Kind: catalogue.KindList, Of: &catalogue.ValueType{Kind: catalogue.KindUint, Bits: 16}}},
		{"BA", catalogue.ValueType{Kind: catalogue.KindList, Of: &catalogue.ValueType{Kind: catalogue.KindUint, Bits: 8}}},
		{"IIA", rec("IIA")}, {"BB6Ia", rec("BB6Ia")}, {"BIID", rec("BIID")}, {"fIa", rec("fIa")},
		{"fto", rec("fto")}, {"BX", rec("BX")}, {"BBB", rec("BBB")}, {"E.", rec("E.")},
	}
	for _, c := range tests {
		if got := catalogue.OptionType(c.f); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %+v, want %+v", c.f, got, c.want)
		}
	}
}

func TestOptionTypeBuiltins(t *testing.T) {
	for _, s := range catalogue.BuiltinSpaces() {
		for _, o := range catalogue.BuiltinOptions(s.Name) {
			if o.Unsupported != "" {
				continue
			}
			v := catalogue.OptionType(o.Format)
			if v.Kind == "" {
				t.Errorf("%s.%s %q: empty kind", s.Name, o.Name, o.Format)
			}
			if o.Format == "IA" && (v.Kind != catalogue.KindList || v.Of == nil || v.Of.Kind != catalogue.KindIPv4) {
				t.Errorf("%s.%s: IA is %+v", s.Name, o.Name, v)
			}
		}
	}
	found := false
	for _, o := range catalogue.BuiltinOptions("dhcp") {
		if o.Name == "domain-name-servers" {
			found = true
			if v := catalogue.OptionType(o.Format); v.Kind != catalogue.KindList {
				t.Errorf("domain-name-servers: %+v", v)
			}
		}
	}
	if !found {
		t.Error("domain-name-servers missing")
	}
}
