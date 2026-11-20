package catalogue_test

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// words lexes src and returns its significant tokens.
func words(t *testing.T, src string) []lexer.Token {
	t.Helper()
	all, err := lexer.Lex(src)
	if err != nil {
		t.Fatal(err)
	}
	var out []lexer.Token
	for _, tk := range all {
		if tk.Kind.IsTrivia() || tk.Kind == lexer.EOF {
			continue
		}
		out = append(out, tk)
	}
	return out
}

func TestParseDefinition(t *testing.T) {
	good := []struct{ src, space, name, format string }{
		{"option-128 code 128 = string", "dhcp", "option-128", "X"},
		{"x code 1 = text", "dhcp", "x", "t"},
		{"x code 1 = ip-address", "dhcp", "x", "I"},
		{"x code 1 = ip6-address", "dhcp", "x", "6"},
		{"x code 1 = array of ip-address", "dhcp", "x", "Ia"},
		{"x code 1 = { unsigned integer 8, ip-address }", "dhcp", "x", "BI"},
		{"x code 1 = { ip-address, array of unsigned integer 8 }", "dhcp", "x", "IBa"},
		{"x code 1 = array of { ip-address, unsigned integer 8 }", "dhcp", "x", "IBA"},
		{"x code 1 = encapsulate foo", "dhcp", "x", "Efoo."},
		{"x code 1 = { unsigned integer 8, encapsulate foo }", "dhcp", "x", "BEfoo."},
		{"x code 1 = domain-list compressed", "dhcp", "x", "Dc"},
		{"x code 1 = domain-list", "dhcp", "x", "D"},
		{"x code 1 = domain-name", "dhcp", "x", "d"},
		{"x code 1 = signed integer 16", "dhcp", "x", "s"},
		{"x code 1 = unsigned integer 32", "dhcp", "x", "L"},
		{"x code 1 = integer 8", "dhcp", "x", "b"},
		{"x code 1 = boolean", "dhcp", "x", "f"},
		{"x code 1 = zerolen", "dhcp", "x", "Z"},
		{"x code 1 = array of boolean", "dhcp", "x", "fa"},
		{"FOO.bar code 300 = TEXT", "FOO", "bar", "t"},
	}
	for _, c := range good {
		sp, n, _, f, err := catalogue.ParseOptionDefinition(words(t, c.src))
		if err != nil || sp != c.space || n != c.name || f != c.format {
			t.Errorf("%q: got %q %q %q err=%v; want %q %q %q", c.src, sp, n, f, err, c.space, c.name, c.format)
		}
	}
	bad := []string{
		"x code 256 = text",
		"x code = text",
		"x code 1 text",
		"x code 1 = bogus",
		"x code 1 = array of array of text",
		"x code 1 = array of text",
		"x code 1 = signed text",
		"x code 1 = integer 12",
		"x code 1 = { text, ip-address }",
		"x code 1 = { encapsulate foo, ip-address }",
		"x code 1 = array of encapsulate foo",
		"x code 1 = { ip-address",
		"x code 1 = text extra",
		"x code 1 = array text",
		"a.b.c code 1 = text",
		"x",
		"",
	}
	for _, src := range bad {
		if _, _, _, _, err := catalogue.ParseOptionDefinition(words(t, src)); err == nil {
			t.Errorf("%q: want error", src)
		}
	}
	if _, _, c, _, err := catalogue.ParseOptionDefinition(words(t, "x code 255 = text")); err != nil || c != 255 {
		t.Errorf("code 255: %d %v", c, err)
	}
}

func TestParseSpace(t *testing.T) {
	s, err := catalogue.ParseOptionSpace(words(t, "space foo"))
	if err != nil || s.Name != "foo" || s.CodeWidth != 1 || s.LengthWidth != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	s, err = catalogue.ParseOptionSpace(words(t, "space bar code width 2 length width 2 hash size 50"))
	if err != nil || s.CodeWidth != 2 || s.LengthWidth != 2 {
		t.Fatalf("%+v %v", s, err)
	}
	for _, src := range []string{
		"space", "space foo code width 3", "space foo code width", "space foo length width 4",
		"space foo length width 0", "space foo hash size", "space foo hash size -1", "space foo junk",
		"space foo code 2", "foo", "space 12",
	} {
		if _, err := catalogue.ParseOptionSpace(words(t, src)); err == nil {
			t.Errorf("%q: want error", src)
		}
	}
}

func TestRegistryDefine(t *testing.T) {
	r := catalogue.NewRegistry()
	def := func(src string) error {
		sp, n, c, f, err := catalogue.ParseOptionDefinition(words(t, src))
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		return r.Define(&catalogue.Option{Space: sp, Name: n, Code: c, Format: f})
	}
	if err := def("option-128 code 128 = string"); err != nil {
		t.Fatal(err)
	}
	if o, ok := r.Option("dhcp", "option-128"); !ok || o.Code != 128 {
		t.Fatal("not found")
	}
	if err := def("option-128 code 128 = string"); err != nil {
		t.Errorf("identical redefinition: %v", err)
	}
	if def("option-128 code 128 = text") == nil {
		t.Error("changed user definition accepted")
	}
	if def("other code 128 = text") == nil {
		t.Error("code clash with user option accepted")
	}
	if def("other code 3 = text") == nil {
		t.Error("code clash with built-in accepted")
	}
	if def("ntp-servers code 99 = array of ip-address") == nil {
		t.Error("built-in recode accepted")
	}
	if r.Define(&catalogue.Option{Space: "dhcp", Name: "ntp-servers", Code: 42, Format: "IA"}) != nil {
		t.Error("built-in identical rejected")
	}
	if def("ntp-servers code 42 = text") == nil {
		t.Error("built-in reformat accepted")
	}
	if def("nosuch.x code 1 = text") == nil {
		t.Error("unknown space accepted")
	}
	if def("e code 200 = encapsulate nosuch") == nil {
		t.Error("unknown encapsulated space accepted")
	}
	if r.Define(&catalogue.Option{Space: "dhcp", Name: "z", Code: 200, Format: "?"}) == nil {
		t.Error("bad format accepted")
	}
	if r.Define(&catalogue.Option{Space: "dhcp6", Name: "z", Code: 200, Format: "t"}) == nil {
		t.Error("unsupported space accepted")
	}
	if r.Define(&catalogue.Option{Space: "dhcp", Name: "z", Code: 256, Format: "t"}) == nil {
		t.Error("code beyond width accepted")
	}
	// user spaces
	sp, _ := catalogue.ParseOptionSpace(words(t, "space foo code width 2"))
	if err := r.DefineSpace(sp); err != nil {
		t.Fatal(err)
	}
	if r.DefineSpace(sp) == nil {
		t.Error("duplicate space accepted")
	}
	if r.DefineSpace(&catalogue.OptionSpace{Name: "dhcp", CodeWidth: 1, LengthWidth: 1}) == nil {
		t.Error("built-in space redefined")
	}
	if def("foo.big code 1000 = text") != nil {
		t.Error("16-bit code rejected")
	}
	if def("e2 code 201 = encapsulate foo") != nil {
		t.Error("encapsulate user space rejected")
	}
	if _, ok := r.Space("foo"); !ok {
		t.Error("space missing")
	}
	// a fresh registry does not see another's definitions
	if _, ok := catalogue.NewRegistry().Option("dhcp", "option-128"); ok {
		t.Error("registries share state")
	}
}

func TestRedefineBuiltinSemantic(t *testing.T) {
	r := catalogue.NewRegistry()
	def := func(src string) error {
		sp, n, c, f, err := catalogue.ParseOptionDefinition(words(t, src))
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		return r.Define(&catalogue.Option{Space: sp, Name: n, Code: c, Format: f})
	}
	for _, src := range []string{
		"routers code 3 = array of ip-address",
		"ntp-servers code 42 = array of ip-address",
	} {
		if err := def(src); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
	if def("routers code 3 = text") == nil {
		t.Error("different redefinition accepted")
	}
	// user definitions: IBA (array of record) differs from IBa (array inside).
	if def("rec code 200 = array of { ip-address, unsigned integer 8 }") != nil {
		t.Fatal("define rec")
	}
	if def("rec code 200 = { ip-address, array of unsigned integer 8 }") == nil {
		t.Error("IBA and IBa treated as the same")
	}
	if def("arr code 201 = array of unsigned integer 16") != nil ||
		r.Define(&catalogue.Option{Space: "dhcp", Name: "arr", Code: 201, Format: "SA"}) != nil {
		t.Error("SA and Sa treated as different")
	}
}
