package expr

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// sig lexes src and drops trivia, as the parser's callers do.
func sig(t testing.TB, src string) []lexer.Token {
	t.Helper()
	all, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lex %q: %v", src, err)
	}
	var out []lexer.Token
	for _, tk := range all {
		if !tk.Kind.IsTrivia() {
			out = append(out, tk)
		}
	}
	return out
}

// sexp prints a tree as an s-expression for shape assertions.
func sexp(n Node) string {
	switch n := n.(type) {
	case *Binary:
		return "(" + n.Op + " " + sexp(n.L) + " " + sexp(n.R) + ")"
	case *Not:
		return "(not " + sexp(n.X) + ")"
	case *Paren:
		return "(paren " + sexp(n.X) + ")"
	case *Literal:
		switch n.Kind {
		case LitString:
			return fmt.Sprintf("%q", n.Bytes)
		case LitNumber:
			return fmt.Sprint(n.Num)
		}
		return fmt.Sprintf("0x%x", n.Bytes)
	case *OptionRef:
		if n.Space != "" {
			return "option:" + n.Space + "." + n.Name
		}
		return "option:" + n.Name
	case *VarRef:
		return "$" + n.Name
	case *Call:
		s := make([]string, 0, len(n.Args)+1)
		s = append(s, n.Name)
		for _, a := range n.Args {
			s = append(s, sexp(a))
		}
		return "(" + strings.Join(s, " ") + ")"
	}
	return "?"
}

func TestPrecedence(t *testing.T) {
	// dhcpd's op_precedence (common/tree.c:3200 over op_val) gives
	// "* / %" 1, "+ -" 2, "and or" 3, comparisons 4, "& | ^" 100, and
	// parse_expression recurses (parse.c:4633) only when the pending
	// operator's value is LOWER than the next one's. Equal or higher values
	// associate to the left, so dhcpd does not follow arithmetic precedence.
	cases := []struct {
		src  string
		want Type
		sexp string
	}{
		{`foo = bar and baz or qux`, Any, `(or (and (= $foo $bar) $baz) $qux)`},
		{`not known and static`, Boolean, `(and (not (known)) (static))`},
		{`1 + 2 * 3`, Numeric, `(* (+ 1 2) 3)`},
		{`1 * 2 + 3`, Numeric, `(* 1 (+ 2 3))`},
		{`1 + 2 + 3`, Numeric, `(+ (+ 1 2) 3)`},
		{`1 + 2 & 3`, Numeric, `(+ 1 (& 2 3))`},
		{`1 & 2 + 3`, Numeric, `(+ (& 1 2) 3)`},
		{`known or static and known`, Boolean, `(and (or (known) (static)) (known))`},
		{`(known or static) and known`, Boolean, `(and (paren (or (known) (static))) (known))`},
		{`option host-name = "a" and known`, Boolean, `(and (= option:host-name "a") (known))`},
		// Unspaced and spaced operators split the same way.
		{`1+2`, Numeric, `(+ 1 2)`},
		{`1 + 2`, Numeric, `(+ 1 2)`},
		{`4/2%3`, Numeric, `(% (/ 4 2) 3)`},
		{`foo+bar`, Numeric, `(+ $foo $bar)`},
		{`foo&bar`, Numeric, `(& $foo $bar)`},
		{`foo|bar^baz`, Numeric, `(^ (| $foo $bar) $baz)`},
		{`foo * bar`, Numeric, `(* $foo $bar)`},
		{`foo=bar`, Any, `(= $foo $bar)`},
		{`foo!=bar`, Any, `(!= $foo $bar)`},
		{`foo != bar`, Any, `(!= $foo $bar)`},
		{`foo ! = bar`, Any, `(!= $foo $bar)`},
		{`option host-name ~= "x"`, Boolean, `(~= option:host-name "x")`},
		{`option host-name ~~ "x"`, Boolean, `(~~ option:host-name "x")`},
		{`option host-name ~ = "x"`, Boolean, `(~= option:host-name "x")`},
		{`option host-name ~ ~ "x"`, Boolean, `(~~ option:host-name "x")`},
		// A name may contain "-"; a token starting with a digit or "-" and
		// running through name characters is one name, as in dhcpd.
		{`host-name + host-id`, Numeric, `(+ $host-name $host-id)`},
		{`1-2`, Numeric, `$1-2`},
		{`foo=vendor-class-identifier`, Any, `(= $foo $vendor-class-identifier)`},
	}
	for _, c := range cases {
		n, rest, err := Parse(sig(t, c.src), c.want)
		if err != nil {
			t.Errorf("%q: %v", c.src, err)
			continue
		}
		if got := sexp(n); got != c.sexp {
			t.Errorf("%q: got %s, want %s", c.src, got, c.sexp)
		}
		if len(rest) != 1 || rest[0].Kind != lexer.EOF {
			t.Errorf("%q: rest %v, want only EOF", c.src, rest)
		}
	}
}

// parseFormCases is the TestParseForms table, shared with the printer tests.
var parseFormCases = []struct {
	src  string
	want Type
	sexp string
	typ  Type
}{
	{`substring(option host-name, 0, 3)`, Data, `(substring option:host-name 0 3)`, Data},
	{`concat("a", "b")`, Data, `(concat "a" "b")`, Data},
	{`concat("a", "b", "c")`, Data, `(concat "a" "b" "c")`, Data},
	{`exists user-class`, Boolean, `(exists option:user-class)`, Boolean},
	{`exists dhcp6.client-id`, Boolean, `(exists option:dhcp6.client-id)`, Boolean},
	{`known`, Boolean, `(known)`, Boolean},
	{`static`, Boolean, `(static)`, Boolean},
	{`option routers`, Data, `option:routers`, Data},
	{`config-option domain-name`, Data, `(config-option option:domain-name)`, Data},
	{`packet(0, 1)`, Data, `(packet 0 1)`, Data},
	{`hardware`, Data, `(hardware)`, Data},
	{`leased-address`, Data, `(leased-address)`, Data},
	{`encode-int(1, 8)`, Data, `(encode-int 1 8)`, Data},
	{`extract-int(option routers, 16)`, Numeric, `(extract-int option:routers 16)`, Numeric},
	{`binary-to-ascii(10, 8, ".", leased-address)`, Data, `(binary-to-ascii 10 8 "." (leased-address))`, Data},
	{`pick-first-value(option routers, "x")`, Data, `(pick-first-value option:routers "x")`, Data},
	{`lcase(option host-name)`, Data, `(lcase option:host-name)`, Data},
	{`ucase(option host-name)`, Data, `(ucase option:host-name)`, Data},
	{`reverse(1, hardware)`, Data, `(reverse 1 (hardware))`, Data},
	{`suffix(hardware, 2)`, Data, `(suffix (hardware) 2)`, Data},
	{`gethostname()`, Data, `(gethostname)`, Data},
	{`gethostbyname("h")`, Data, `(gethostbyname "h")`, Data},
	{`v6relay(1, option routers)`, Data, `(v6relay 1 option:routers)`, Data},
	{`filename`, Data, `(filename)`, Data},
	{`server-name`, Data, `(server-name)`, Data},
	{`lease-time`, Numeric, `(lease-time)`, Numeric},
	{`client-state`, Numeric, `(client-state)`, Numeric},
	{`booting`, Numeric, `(booting)`, Numeric},
	{`ns-noerror`, Numeric, `(ns-noerror)`, Numeric},
	{`host-decl-name`, Data, `(host-decl-name)`, Data},
	{`null`, Data, `(null)`, Data},
	{`check "default"`, Boolean, `(check "default")`, Boolean},
	{`01:02`, Data, `0x0102`, Data},
	{`ab`, Data, `0xab`, Data},
	{`01:02:ff:A0`, Any, `0x0102ffa0`, Data},
	{`"abc"`, Data, `"abc"`, Data},
	{`"a\tb\n\x41\101\\\""`, Data, "\"a\\tb\\nAA\\\\\\\"\"", Data},
	{`12`, Numeric, `12`, Numeric},
	{`-5`, Numeric, `-5`, Numeric},
	{`12`, Data, `0x12`, Data},
	{`foo`, Any, `$foo`, Any},
	{`foo`, Boolean, `$foo`, Any},
	{`defined(foo)`, Boolean, `(defined $foo)`, Boolean},
	{`ddns-hostname`, Any, `$ddns-hostname`, Any},
	{`pick(option routers, "x")`, Data, `(pick-first-value option:routers "x")`, Data},
	{`1`, DataOrNumeric, `1`, Numeric},
	{`1 + 2`, DataOrNumeric, `(+ 1 2)`, Numeric},
	{`option routers`, DataOrNumeric, `option:routers`, Data},
	{`"a"`, DataOrNumeric, `"a"`, Data},
	{`foo(1, "a")`, Any, `(foo 0x01 "a")`, Any},
	{`foo(bar(1))`, Any, `(foo (bar 0x01))`, Any},
	{`(known)`, Boolean, `(paren (known))`, Boolean},
	{`not (known)`, Boolean, `(not (paren (known)))`, Boolean},
	{`KNOWN`, Boolean, `(known)`, Boolean},
	{`SubString(hardware,0,1)`, Data, `(substring (hardware) 0 1)`, Data},
}

func TestParseForms(t *testing.T) {
	for _, c := range parseFormCases {
		n, _, err := Parse(sig(t, c.src), c.want)
		if err != nil {
			t.Errorf("%q: %v", c.src, err)
			continue
		}
		if got := sexp(n); got != c.sexp {
			t.Errorf("%q: got %s, want %s", c.src, got, c.sexp)
		}
		if n.Type() != c.typ {
			t.Errorf("%q: type %s, want %s", c.src, n.Type(), c.typ)
		}
	}
}

func TestVariableExistsAndEncapsulateAreNotExpressions(t *testing.T) {
	// dhcpd 4.4.3-P1 spells the variable test `defined (name)`;
	// parse.c:4304. `variable-exists` is only the internal operator name,
	// so it reads as a variable followed by another token.
	n, rest, err := Parse(sig(t, `variable-exists foo`), Any)
	if err != nil || sexp(n) != `$variable-exists` || len(rest) != 2 {
		t.Errorf("variable-exists: %v %v %v", n, rest, err)
	}
	// `encapsulate` is accepted only in option definitions (parse.c:1708);
	// parse_non_binary has no case for it (it falls into default, :4378).
	if _, _, err := Parse(sig(t, `encapsulate foo`), Data); err == nil {
		t.Error("encapsulate foo: want error")
	}
}

func TestRemaining(t *testing.T) {
	n, rest, err := Parse(sig(t, `"a": option x`), Data)
	if err != nil || sexp(n) != `"a"` || rest[0].Text != ":" || rest[1].Text != "option" {
		t.Fatalf("case value: %v %v %v", n, rest, err)
	}
	n, rest, err = Parse(sig(t, `foo; bar`), Any)
	if err != nil || sexp(n) != `$foo` || rest[0].Kind != lexer.Semi {
		t.Fatalf("semi: %v %v %v", n, rest, err)
	}
	// A split Word leaves the residue as a Word with an adjusted position.
	n, rest, err = Parse(sig(t, `foo:bar`), Any)
	if err != nil || sexp(n) != `$foo` || rest[0].Text != ":bar" ||
		rest[0].Pos != (pos.Pos{Offset: 3, Line: 1, Col: 4}) {
		t.Fatalf("residue: %v %v %v", n, rest, err)
	}
	// A lone "-" is a NUMBER, never the minus operator (conflex.c:687-691),
	// so subtraction ends the expression.
	n, rest, err = Parse(sig(t, "1 - 2"), Numeric)
	if err != nil || sexp(n) != `1` || rest[0].Text != "-" {
		t.Fatalf("minus: %v %v %v", n, rest, err)
	}
	// dhcpd reads a number with atoi (P:4201), so a lone "-" is 0 (probed:
	// encode-int(-, 8) passes dhcpd -t).
	n, rest, err = Parse(sig(t, "-"), Numeric)
	if err != nil || sexp(n) != `0` || len(rest) > 1 {
		t.Fatalf("lone minus: %v %v %v", n, rest, err)
	}
	if n, _, err = Parse(sig(t, "encode-int(-, 8)"), Data); err != nil {
		t.Fatalf("encode-int(-, 8): %v %v", n, err)
	}
	n, rest, err = Parse(sig(t, "foo bar"), Any)
	if err != nil || sexp(n) != `$foo` || rest[0].Text != "bar" {
		t.Fatalf("two names: %v %v %v", n, rest, err)
	}
}

func TestOptionNameKeywords(t *testing.T) {
	// option names go through is_identifier, which accepts keywords.
	for _, src := range []string{`option host`, `exists class`, `config-option option`} {
		if _, _, err := Parse(sig(t, src), Any); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
	n, _, _ := Parse(sig(t, "  exists foo"), Boolean)
	if o := n.(*Call).Args[0]; o.Pos().Offset != 2 {
		t.Errorf("option ref position %v, want the keyword's", o.Pos())
	}
}

func TestPositions(t *testing.T) {
	n, _, err := Parse(sig(t, "  foo = bar"), Any)
	if err != nil {
		t.Fatal(err)
	}
	b := n.(*Binary)
	if b.Pos().Offset != 2 || b.R.Pos().Offset != 8 {
		t.Errorf("positions %v %v", b.Pos(), b.R.Pos())
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		src  string
		want Type
		off  int
		msg  string
	}{
		{``, Any, 0, "expression expected"},
		{`)`, Any, 0, "expression expected"},
		{`and`, Any, 0, "expression expected"},
		{`encapsulate foo`, Data, 0, "expression expected"},
		{`foo =`, Any, 5, "expecting right-hand side"},
		{`foo ! bar`, Any, 6, "! in boolean context without ="},
		{`foo ~ bar`, Any, 6, "expecting ~= or ~~ operator"},
		{`(foo`, Any, 4, "right paren expected"},
		{`()`, Any, 1, "expression expected"},
		{`substring(1)`, Data, 11, "comma expected"},
		{`substring 1`, Data, 10, "left paren expected"},
		{`substring(hardware, 1, 2`, Data, 24, "right paren expected"},
		{`concat("a")`, Data, 10, "comma expected"},
		{`extract-int(option routers, 7)`, Numeric, 28, "width must be 8, 16 or 32"},
		{`extract-int(option routers, foo)`, Numeric, 28, "number expected"},
		{`encode-int(1, 64)`, Data, 14, "width must be 8, 16 or 32"},
		{`not foo`, Boolean, 4, "boolean expression expected"},
		{`1 + 2`, Any, 4, "expecting numeric expressions"},
		{`"a" and known`, Boolean, 8, "illegal expression relating different types"},
		{`known = known`, Any, 8, "expecting data/numeric expression"},
		{`foo + 1`, Numeric, 6, "expecting numeric expressions"},
		{`"abc"`, Boolean, 0, "expecting a boolean expression"},
		{`known`, Data, 0, "expecting a data expression"},
		{`"abc"`, Numeric, 0, "expecting a numeric expression"},
		{`foo ~= known`, Any, 7, "expecting data expression"},
		{`option`, Data, 6, "option name expected"},
		{`option 12`, Data, 7, "option name expected"},
		{`exists "x"`, Boolean, 7, "option name expected"},
		{`config-option`, Data, 13, "option name expected"},
		{`foo(`, Any, 4, "expression expected"},
		{`foo()`, Any, 4, "expression expected"},
		{`foo(1`, Any, 5, "right paren expected"},
		{`defined(1)`, Boolean, 8, "variable name expected"},
		{`defined foo`, Boolean, 8, "left paren expected"},
		{`gethostname(1)`, Data, 12, "right paren expected"},
		{`gethostbyname(1)`, Data, 14, "string expected"},
		{`check "x"`, Boolean, 6, "unknown collection"},
		{`check "Default"`, Boolean, 6, "unknown collection"},
		{`host`, Any, 0, "expression expected"},
		{`class`, Any, 0, "expression expected"},
		{`HOST + 1`, Numeric, 0, "expression expected"},
		{`add`, Data, 0, "expression expected"},
		{`host(1)`, Any, 0, "expression expected"},
		{`defined(host)`, Boolean, 8, "variable name expected"},
		{`defined(known)`, Boolean, 8, "variable name expected"},
		{`1 + pick(foo)`, Numeric, 4, "illegal expression relating different types"},
		{`foo + pick(bar)`, Numeric, 6, "expecting numeric expressions"},
		{`check 1`, Boolean, 6, "string expected"},
		{`1ff:01`, Data, 0, "invalid hex byte"},
		{`01:zz`, Data, 3, "hexadecimal byte expected"},
		{`01:`, Data, 3, "hexadecimal byte expected"},
		{`"\xZ"`, Data, 0, "invalid string escape"},
		{`"\1"`, Data, 0, "invalid string escape"},
		{`99999999999999999999`, Numeric, 0, "number out of range"},
		{`;`, Any, 0, "expression expected"},
		{`+`, Any, 0, "expression expected"},
		{`foo +`, Numeric, 5, "expecting right-hand side"},
	}
	for _, c := range cases {
		_, _, err := Parse(sig(t, c.src), c.want)
		var pe *pos.Error
		if !errors.As(err, &pe) {
			t.Errorf("%q: got %v, want *pos.Error", c.src, err)
			continue
		}
		if pe.Msg != c.msg || pe.Pos.Offset != c.off {
			t.Errorf("%q: got offset %d %q, want %d %q", c.src, pe.Pos.Offset, pe.Msg, c.off, c.msg)
		}
	}
}

func TestDeepNesting(t *testing.T) {
	src := strings.Repeat("(", 5000) + "known" + strings.Repeat(")", 5000)
	_, _, err := Parse(sig(t, src), Boolean)
	var pe *pos.Error
	if !errors.As(err, &pe) || pe.Msg != "expression too deeply nested" {
		t.Errorf("got %v", err)
	}
}

// TestParseIn checks parse_expression in a case context (P:3263): the
// context steers literals, the result type is not checked.
func TestParseIn(t *testing.T) {
	cases := []struct {
		src  string
		ctx  Type
		want Type
	}{
		{`"a"`, Numeric, Data},
		{`1`, Numeric, Numeric},
		{`1`, Data, Data},
		{`"a"`, Data, Data},
	}
	for _, c := range cases {
		n, rest, err := ParseIn(sig(t, c.src), c.ctx)
		if err != nil || len(rest) > 1 || n.Type() != c.want {
			t.Errorf("%q in %v: %v %v %v", c.src, c.ctx, n, rest, err)
		}
	}
	if _, _, err := Parse(sig(t, `"a"`), Numeric); err == nil {
		t.Error(`Parse("a", Numeric) accepted`)
	}
}
