package catalogue_test

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

func knownSpaces() func(string) bool {
	m := map[string]bool{}
	for _, s := range catalogue.BuiltinSpaces() {
		m[s.Name] = true
	}
	return func(n string) bool { return m[n] }
}

func TestEveryBuiltinFormatCompiles(t *testing.T) {
	skip := map[string]bool{}
	for _, s := range catalogue.BuiltinSpaces() {
		if s.Unsupported != "" {
			skip[s.Name] = true
		}
	}
	n := 0
	for _, r := range readDhcpOptions(t) {
		if skip[r.space] {
			continue
		}
		n++
		if _, err := catalogue.FormatGrammar(r.format, knownSpaces()); err != nil {
			t.Errorf("%s.%s %q: %v", r.space, r.name, r.format, err)
		}
	}
	if n < 200 {
		t.Errorf("only %d formats checked", n)
	}
}

func TestFormatCompileErrors(t *testing.T) {
	for _, f := range []string{"Q", "IAB", "aI", "Ex", "Eunknown.", "Nnope.", "N", "o"} {
		if _, err := catalogue.FormatGrammar(f, knownSpaces()); err == nil {
			t.Errorf("format %q compiled", f)
		}
	}
}

func TestFormats(t *testing.T) {
	type c struct {
		format string
		ok     []string
		bad    []string
	}
	for _, tc := range []c{
		{"IA", []string{"192.0.2.1", "192.0.2.1, 192.0.2.2"}, []string{"", "192.0.2.1,", "192.0.2.1 192.0.2.2"}},
		{"Ia", []string{"192.0.2.1", "a.example, 192.0.2.2"}, []string{"", ",192.0.2.1"}},
		{"I", []string{"192.0.2.1", "host.example"}, []string{"", "192.0.2", "\"x\""}},
		{"IIA", []string{"1.1.1.1 2.2.2.2", "1.1.1.1 2.2.2.2, 3.3.3.3 4.4.4.4"}, []string{"1.1.1.1", "1.1.1.1 2.2.2.2,"}},
		{"t", []string{`"x"`, `x`}, []string{"", "42", `"a" "b"`}},
		{"X", []string{"01:02:0a", `"text"`}, []string{"", "01:02:zz", "01:"}},
		{"f", []string{"on", "false", "ignore"}, []string{"", "maybe", "1"}},
		{"fIa", []string{"on 1.1.1.1", "off 1.1.1.1, 2.2.2.2"}, []string{"on", "1.1.1.1"}},
		{"D", []string{`"a.example", "b.example"`, `"a.example."`}, []string{"", `a.example`, `"a..b"`, `"a",`}},
		{"Dc", []string{`"a.example"`}, []string{"", "a.example"}},
		{"d", []string{"example.com", "example.com."}, []string{"", `"example.com"`}},
		{"BBS", []string{"1 2 300"}, []string{"1 2", "1 2 70000", "256 1 1"}},
		{"B", []string{"255", "0x10"}, []string{"256", "-1", ""}},
		{"b", []string{"-128", "127", "255"}, []string{"256", "-129"}},
		{"S", []string{"65535"}, []string{"65536", "-1"}},
		{"s", []string{"-32768", "65535"}, []string{"65536"}},
		{"L", []string{"4294967295"}, []string{"4294967296", "-1", "x"}},
		{"l", []string{"-2147483648", "4294967295"}, []string{"4294967296"}},
		{"T", []string{"infinite", "3600"}, []string{"", "forever", "4294967296"}},
		{"U", []string{"abc", "a-b"}, []string{"", `"abc"`, "123"}},
		{"k", []string{"key.example", `"k"`}, []string{"", "a..b"}},
		{"6", []string{"2001:db8::1"}, []string{"", "192.0.2.1"}},
		{"Z", []string{""}, []string{"1", "x"}},
		{"fto", []string{"on", `on "x"`}, []string{"", `on "x" "y"`}},
		{"Evendor.", []string{"01:02", `"abc"`}, []string{"", "zz"}},
		{"Nddns-styles.", []string{"interim", "none"}, []string{"", "Interim", "bogus"}},
		{"Nsyslog-facilities.", []string{"local7", "daemon"}, []string{"", "local9"}},
		{"BA", []string{"1", "1, 2, 3"}, []string{"", "1 2"}},
		{"SA", []string{"1, 2"}, []string{"1,"}},
		{"Sa", []string{"1, 2"}, []string{"", "1 2"}},
		{"BB6Ia", []string{"1 2 2001:db8::1 1.1.1.1, 2.2.2.2"}, []string{"1 2 2001:db8::1"}},
		{"BX", []string{`1 "x"`, "1 0a:0b"}, []string{"1", `"x"`}},
	} {
		g, err := catalogue.FormatGrammar(tc.format, knownSpaces())
		if err != nil {
			t.Errorf("%q: %v", tc.format, err)
			continue
		}
		for _, s := range tc.ok {
			if err := g(sig(t, s)); err != nil {
				t.Errorf("%q should accept %q: %v", tc.format, s, err)
			}
		}
		for _, s := range tc.bad {
			if err := g(sig(t, s)); err == nil {
				t.Errorf("%q should reject %q", tc.format, s)
			}
		}
	}
}
