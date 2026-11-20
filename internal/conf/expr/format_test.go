package expr

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// allCtx are the five parse contexts.
var allCtx = []Type{Boolean, Data, Numeric, Any, DataOrNumeric}

// atEnd reports whether only the EOF token is left.
func atEnd(rest []lexer.Token) bool {
	return len(rest) == 0 || len(rest) == 1 && rest[0].Kind == lexer.EOF
}

// stripParens returns a copy of n without Paren nodes.
func stripParens(n Node) Node {
	switch n := n.(type) {
	case *Paren:
		return stripParens(n.X)
	case *Binary:
		return &Binary{P: n.P, Op: n.Op, L: stripParens(n.L), R: stripParens(n.R)}
	case *Not:
		return &Not{P: n.P, X: stripParens(n.X)}
	case *Call:
		c := &Call{P: n.P, Name: n.Name, T: n.T}
		for _, a := range n.Args {
			c.Args = append(c.Args, stripParens(a))
		}
		return c
	}
	return n
}

// roundTrip fails unless Format(n, ctx) succeeds, is the same for the tree
// without Paren nodes, and re-parses in ctx to a tree equal to n.
func roundTrip(t testing.TB, src string, n Node, ctx Type) {
	t.Helper()
	out, err := Format(n, ctx)
	if err != nil {
		t.Fatalf("%q (%s): %v", src, ctx, err)
	}
	if twin, err := Format(stripParens(n), ctx); err != nil || twin != out {
		t.Fatalf("%q (%s): %q but stripped %q (%v)", src, ctx, out, twin, err)
	}
	m, rest, err := Parse(sig(t, out), ctx)
	if err != nil || !atEnd(rest) || !Equal(n, m) {
		t.Fatalf("%q (%s) -> %q: err %v\n got %s\nwant %s", src, ctx, out, err, sexp(m), sexp(n))
	}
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
		{`1+2*3`, Numeric, `(1 + 2) * 3`},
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
		if got, err := Format(n, c.want); err != nil || got != c.out {
			t.Errorf("%q: got %q (%v) want %q", c.src, got, err, c.out)
		}
		roundTrip(t, c.src, n, c.want)
	}
}

// TestFormatParenIndependence: the tree of ` (00%0X%(0%0X))` prints the
// same with and without its Paren nodes, and reads back in Numeric.
func TestFormatParenIndependence(t *testing.T) {
	src := ` (00%0X%(0%0X))`
	n, _, err := Parse(sig(t, src), Numeric)
	if err != nil {
		t.Fatal(err)
	}
	a, err1 := Format(n, Numeric)
	b, err2 := Format(stripParens(n), Numeric)
	if err1 != nil || err2 != nil || a != b {
		t.Fatalf("%q %v / %q %v", a, err1, b, err2)
	}
	roundTrip(t, src, n, Numeric)
}

// TestFormatHandBuilt: a tree built without a parser, as the API model does.
func TestFormatHandBuilt(t *testing.T) {
	num := func(v int64) Node { return &Literal{Kind: LitNumber, Num: v} }
	v := &VarRef{Name: "xy"}
	n := &Binary{Op: "%", L: &Binary{Op: "&", L: num(1), R: v}, R: &Binary{Op: "+", L: num(2), R: num(3)}}
	roundTrip(t, "hand", n, Numeric)
	// A number after a variable has no numeric context inside parentheses.
	if _, err := Format(&Binary{Op: "%", L: &Binary{Op: "&", L: v, R: num(1)}, R: num(2)}, Numeric); err == nil {
		t.Error("want error for a number after a variable in a group")
	}
	hex := &Literal{Kind: LitHex, Bytes: []byte{0x10}}
	if _, err := Format(hex, Numeric); err == nil {
		t.Error("hex 10 in a numeric context reads as a number; want error")
	}
	if _, err := Format(num(1), Data); err == nil {
		t.Error("number in a data context reads as hex; want error")
	}
	roundTrip(t, "hex", hex, Data)
	c := &Call{Name: "concat", T: Data, Args: []Node{&Literal{Kind: LitString, Bytes: []byte("a\x00")}, &OptionRef{Name: "n"}}}
	roundTrip(t, "call", c, Data)
}

// TestFormatRoundTrip covers the shared TestParseForms table in all five
// contexts.
func TestFormatRoundTrip(t *testing.T) {
	for _, c := range parseFormCases {
		for _, ctx := range allCtx {
			if n, _, err := Parse(sig(t, c.src), ctx); err == nil {
				roundTrip(t, c.src, n, ctx)
			}
		}
	}
}

func TestPrecedenceRoundTrip(t *testing.T) {
	for _, src := range []string{
		`1 + 2 * 3 + 4`, `1 * 2 + 3 * 4`, `1 + 2 + 3`, `1 - 2 - 3`,
		`1 & 2 + 3`, `1 + 2 & 3 * 4`, `known and static or known`,
		`known or static and known`, `option a = "x" and option b = "y"`,
		`(1 + 2) * 3`, `1 + (2 * 3)`, `1 * (2 + 3) + 4`, `x % y & 1 % 2`,
	} {
		for _, ctx := range allCtx {
			if n, _, err := Parse(sig(t, src), ctx); err == nil {
				roundTrip(t, src, n, ctx)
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

// size counts the nodes of n.
func size(n Node) int {
	switch n := n.(type) {
	case *Paren:
		return 1 + size(n.X)
	case *Binary:
		return 1 + size(n.L) + size(n.R)
	case *Not:
		return 1 + size(n.X)
	case *Call:
		s := 1
		for _, a := range n.Args {
			s += size(a)
		}
		return s
	}
	return 1
}

func FuzzFormat(f *testing.F) {
	for _, s := range []string{
		`foo = bar and baz or qux`, `1+2*3`, `substring(option host-name, 0, 3)`,
		`concat("a", "b")`, `01:02:ff`, `exists dhcp6.x`, `not known`, `foo ! = bar`,
		`binary-to-ascii(10, 8, ".", leased-address)`, `"\x41\101\n"`, `foo(bar(1))`,
		`extract-int(option x, 16)`, `((((known))))`, `a~=b`, `-`, `1+2+3*4&5`,
		`known and static or known`, `check "default"`, `gethostname()`,
		` (00%0X%(0%0X))`, `00%0X&00`, `0%-X0&0%0`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		all, err := lexer.Lex(in)
		if err != nil {
			return
		}
		var toks []lexer.Token
		for _, tk := range all {
			if !tk.Kind.IsTrivia() {
				toks = append(toks, tk)
			}
		}
		for _, ctx := range allCtx {
			n, _, err := Parse(toks, ctx)
			if err != nil {
				continue
			}
			out, err := Format(n, ctx)
			if err != nil {
				// The source text is a faithful text, so an error is only
				// a search limit on a very large tree.
				if size(n) < 40 {
					t.Fatalf("%q (%s): no text: %v", in, ctx, err)
				}
				continue
			}
			roundTrip(t, in, n, ctx)
			_ = out
		}
	})
}
