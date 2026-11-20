package expr

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// roundTrip fails unless Format(n) re-parses in context want to a tree
// equal to n.
func roundTrip(t testing.TB, src string, n Node, want Type) {
	t.Helper()
	out := Format(n)
	m, rest, err := Parse(sig(t, out), want)
	if err != nil || !atEnd(rest) || !Equal(n, m) {
		t.Fatalf("%q -> %q: err %v rest %d\n got %s\nwant %s", src, out, err, len(rest), sexp(m), sexp(n))
	}
}

// atEnd reports whether only the EOF token is left.
func atEnd(rest []lexer.Token) bool {
	return len(rest) == 0 || len(rest) == 1 && rest[0].Kind == lexer.EOF
}

func TestFormatText(t *testing.T) {
	cases := []struct {
		src  string
		want Type
		out  string
	}{
		{`pick(option a,"x")`, Data, `pick-first-value(option a, "x")`},
		{`option dhcp6.name = "a\"b\\c\x41\n"`, Boolean, `option dhcp6.name = "a\"b\\cA\012"`},
		{`01:AB:c`, Data, `01:ab:0c`},
		{`1+2*3`, Numeric, `(1 + 2) * 3`}, // dhcpd precedence is not arithmetic
		{`1*2+3`, Numeric, `1 * (2 + 3)`},
		{`not (known and static)`, Boolean, `not (known and static)`},
		{`((known))`, Boolean, `known`},
		{`gethostname()`, Data, `gethostname()`},
		{`check "default"`, Boolean, `check "default"`},
		{`exists dhcp6.x`, Boolean, `exists dhcp6.x`},
		{`encode-int(-, 8)`, Data, `encode-int(0, 8)`},
		{"\"\xe9\"", Data, `"\351"`},
	}
	for _, c := range cases {
		n, _, err := Parse(sig(t, c.src), c.want)
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		if got := Format(n); got != c.out {
			t.Errorf("%q: got %q want %q", c.src, got, c.out)
		}
		roundTrip(t, c.src, n, c.want)
	}
}

// TestFormatPrecedence: dhcpd's own precedence quirks survive printing.
func TestFormatPrecedence(t *testing.T) {
	for _, src := range []string{
		`1 + 2 * 3 + 4`, `1 * 2 + 3 * 4`, `1 + 2 + 3`, `1 - 2 - 3`,
		`1 & 2 + 3`, `1 + 2 & 3 * 4`, `known and static or known`,
		`known or static and known`, `option a = "x" and option b = "y"`,
		`(1 + 2) * 3`, `1 + (2 * 3)`, `1 * (2 + 3) + 4`,
	} {
		want := Numeric
		if _, _, err := Parse(sig(t, src), Numeric); err != nil {
			want = Boolean
			if _, _, err = Parse(sig(t, src), Boolean); err != nil {
				t.Fatalf("%q: %v", src, err)
			}
		}
		n, _, _ := Parse(sig(t, src), want)
		roundTrip(t, src, n, want)
	}
}

func TestFormatRoundTripForms(t *testing.T) {
	for _, src := range []string{
		`substring(option host-name, 0, 3)`, `concat("a", "b", "c")`, `exists user-class`,
		`known`, `static`, `config-option domain-name`, `packet(0, 1)`, `hardware`,
		`binary-to-ascii(16, 8, ":", hardware)`, `foo(bar(1))`, `defined(x)`,
		`gethostbyname("192.0.2.1")`, `extract-int(option x, 16)`, `v6relay(1, option x)`,
		`a ~= "x"`, `a ~~ "x"`, `a != b`, `"\000\377"`,
	} {
		for _, want := range []Type{Boolean, Data, Numeric, Any} {
			if n, _, err := Parse(sig(t, src), want); err == nil {
				roundTrip(t, src, n, want)
			}
		}
	}
}

func TestEqual(t *testing.T) {
	a, _, _ := Parse(sig(t, `(known) and static`), Boolean)
	b, _, _ := Parse(sig(t, `known  and  (static)`), Boolean)
	c, _, _ := Parse(sig(t, `known or static`), Boolean)
	if !Equal(a, b) || Equal(a, c) || Equal(a, nil) {
		t.Fatal("Equal ignores parens and positions only")
	}
}

func FuzzFormat(f *testing.F) {
	for _, s := range []string{
		`foo = bar and baz or qux`, `1+2*3`, `substring(option host-name, 0, 3)`,
		`concat("a", "b")`, `01:02:ff`, `exists dhcp6.x`, `not known`, `foo ! = bar`,
		`binary-to-ascii(10, 8, ".", leased-address)`, `"\x41\101\n"`, `foo(bar(1))`,
		`extract-int(option x, 16)`, `((((known))))`, `a~=b`, `-`, `1+2+3*4&5`,
		`known and static or known`, `check "default"`, `gethostname()`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		for _, want := range []Type{Boolean, Data, Numeric, Any} {
			n, _, err := Parse(sigOrNil(in), want)
			if err != nil {
				continue
			}
			roundTrip(t, in, n, want)
		}
	})
}

// sigOrNil is sig for fuzz input: unlexable text gives no tokens.
func sigOrNil(in string) []lexer.Token {
	all, err := lexer.Lex(in)
	if err != nil {
		return nil
	}
	var out []lexer.Token
	for _, tk := range all {
		if !tk.Kind.IsTrivia() {
			out = append(out, tk)
		}
	}
	return out
}
