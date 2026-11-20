package parser

import (
	"errors"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

var roundTripInputs = []string{
	"", "\n\n", "authoritative;", "authoritative;\n", "a;b;\n",
	"key rndc-key\n{\n\talgorithm hmac-sha256;\n\tsecret X;\n}\n",
	"subnet 192.168.10.0 netmask 255.255.255.0{}",
	"# top\n\nallow bootp; # why\n", "group {\n\tgroup { host h { fixed-address 10.0.0.1; } }\n}\n",
	"a; # c\n# trailing\n", "x {\n\ty;\n\t# last\n} # after\n",
	"option t code 240 = { unsigned integer 8, ip-address }; # rec\n",
}

func TestRoundTrip(t *testing.T) {
	for _, in := range roundTripInputs {
		f, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q): %v", in, err)
			continue
		}
		if got := cst.Print(f); got != in {
			t.Errorf("Print(Parse(%q)) = %q", in, got)
		}
	}
}

func mustParse(t *testing.T, src string) *cst.File {
	t.Helper()
	f, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q): %v", src, err)
	}
	return f
}

func kinds(tr cst.Trivia) []lexer.Kind {
	var ks []lexer.Kind
	for _, t := range tr {
		ks = append(ks, t.Kind)
	}
	return ks
}

func hasComment(tr cst.Trivia, text string) bool {
	for _, t := range tr {
		if t.Kind == lexer.Comment && t.Text == text {
			return true
		}
	}
	return false
}

func TestParseShape(t *testing.T) {
	f := mustParse(t, "a;\nb { c; }\n")
	if len(f.Items) != 2 {
		t.Fatalf("items = %d", len(f.Items))
	}
	s, ok := f.Items[0].(*cst.Statement)
	if !ok || s.Keyword() != "a" {
		t.Errorf("item 0 = %#v", f.Items[0])
	}
	b, ok := f.Items[1].(*cst.Block)
	if !ok || b.Keyword() != "b" || len(b.Body) != 1 {
		t.Fatalf("item 1 = %#v", f.Items[1])
	}
	if c, ok := b.Body[0].(*cst.Statement); !ok || c.Keyword() != "c" {
		t.Errorf("body 0 = %#v", b.Body[0])
	}

	f = mustParse(t, "key rndc-key\n{\n}\n")
	b = f.Items[0].(*cst.Block)
	hw := b.HeaderWords()
	if len(hw) != 2 || hw[0].Text != "key" || hw[1].Text != "rndc-key" {
		t.Errorf("HeaderWords = %v", hw)
	}
	if b.Header[len(b.Header)-1].Kind != lexer.Newline {
		t.Errorf("Header does not end with Newline")
	}

	f = mustParse(t, "a; # c\nb;")
	s1, s2 := f.Items[0].(*cst.Statement), f.Items[1].(*cst.Statement)
	if k := kinds(s1.Tail); len(k) != 2 || k[0] != lexer.Space || k[1] != lexer.Comment || s1.Tail[1].Text != "# c" {
		t.Errorf("Tail = %v", s1.Tail)
	}
	if k := kinds(s2.Leading); len(k) != 1 || k[0] != lexer.Newline {
		t.Errorf("Leading = %v", s2.Leading)
	}

	f = mustParse(t, "a;   \n")
	s1 = f.Items[0].(*cst.Statement)
	if len(s1.Tail) != 1 || s1.Tail[0].Kind != lexer.Space || s1.Tail[0].Text != "   " {
		t.Errorf("Tail = %v", s1.Tail)
	}
	if k := kinds(f.End); len(k) != 1 || k[0] != lexer.Newline {
		t.Errorf("End = %v", f.End)
	}

	f = mustParse(t, "# one\n\n# two\na;")
	g, ok := f.Items[0].(*cst.CommentGroup)
	if !ok || !hasComment(g.Trivia, "# one") || hasComment(g.Trivia, "# two") {
		t.Fatalf("item 0 = %#v", f.Items[0])
	}
	if s, ok := f.Items[1].(*cst.Statement); !ok || !hasComment(s.Leading, "# two") {
		t.Errorf("item 1 = %#v", f.Items[1])
	}

	f = mustParse(t, "x {\n\ty;\n\t# last\n}")
	if b := f.Items[0].(*cst.Block); !hasComment(b.Closing, "# last") {
		t.Errorf("Closing = %v", b.Closing)
	}

	f = mustParse(t, "x {\n\t# a\n\n\t# b\n\ty;\n}")
	b = f.Items[0].(*cst.Block)
	if len(b.Body) != 1 {
		t.Fatalf("body = %d items", len(b.Body))
	}
	if s := b.Body[0].(*cst.Statement); !hasComment(s.Leading, "# a") || !hasComment(s.Leading, "# b") {
		t.Errorf("Leading = %v", s.Leading)
	}
}

// TestLabelEndsBody checks that a switch label may be the last item of a
// body, as a Statement without ";".
func TestLabelEndsBody(t *testing.T) {
	for _, src := range []string{"s {\ncase 1:\n}", "s {\ndefault:\n}", "s {\ndefault :\n}", "s {\n\tcase 1: # c\n\t# d\n}",
		// A label may end any body (the parser does not know switch);
		// the checker refuses it outside a switch, as dhcpd does (probed).
		"if exists a {\ncase 1:\n}", "group {\ndefault:\n}"} {
		f := mustParse(t, src)
		b := f.Items[0].(*cst.Block)
		if len(b.Body) != 1 {
			t.Fatalf("%q: body = %d items", src, len(b.Body))
		}
		if _, ok := b.Body[0].(*cst.Statement); !ok {
			t.Errorf("%q: item = %#v", src, b.Body[0])
		}
		if cst.Print(f) != src {
			t.Errorf("%q: round trip differs", src)
		}
	}
	if _, err := Parse("s {\nfoo:\n}"); err == nil {
		t.Error("non-label before } accepted")
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		in        string
		msg       string
		line, col int
	}{
		{"}", "unexpected }", 1, 1},
		{"a {\n b;\n", "missing } for block", 1, 3},
		{"a b", "unterminated statement", 1, 1},
		{"a; ;", "empty statement", 1, 4},
		{"{ a; }", "block without a header", 1, 1},
		{"a } b;", "unexpected } inside a statement", 1, 3},
		{"option t code 240 = { text", "unterminated option record", 1, 21},
		{"option t code 240 = { a; }", "unexpected token inside an option record", 1, 24},
		{"option t code 240 = array of { a, { b } }", "unexpected token inside an option record", 1, 35},
	}
	for _, tc := range tests {
		_, err := Parse(tc.in)
		var le *pos.Error
		if !errors.As(err, &le) {
			t.Errorf("Parse(%q) err = %v", tc.in, err)
			continue
		}
		if le.Msg != tc.msg || le.Pos.Line != tc.line || le.Pos.Col != tc.col {
			t.Errorf("Parse(%q) = %q at %d:%d, want %q at %d:%d", tc.in, le.Msg, le.Pos.Line, le.Pos.Col, tc.msg, tc.line, tc.col)
		}
	}
}

// TestParseOptionRecord checks that a record type in an option definition
// stays inside the statement, while other braces still open blocks.
func TestParseOptionRecord(t *testing.T) {
	for _, in := range []string{
		"option t code 240 = { unsigned integer 8, ip-address };",
		"OPTION sp.t CODE 240 = array of { ip-address, text };",
	} {
		f := mustParse(t, in)
		if len(f.Items) != 1 {
			t.Fatalf("Parse(%q) = %d items", in, len(f.Items))
		}
		if _, ok := f.Items[0].(*cst.Statement); !ok {
			t.Errorf("Parse(%q) item = %T, want statement", in, f.Items[0])
		}
	}
	f := mustParse(t, "option t code 240 x { y; }")
	if _, ok := f.Items[0].(*cst.Block); !ok {
		t.Errorf("non-definition header item = %T, want block", f.Items[0])
	}
}

func TestParseDepthLimit(t *testing.T) {
	ok := strings.Repeat("g {", 64) + strings.Repeat("}", 64)
	if _, err := Parse(ok); err != nil {
		t.Errorf("depth 64: %v", err)
	}
	bad := strings.Repeat("g {", 65) + strings.Repeat("}", 65)
	_, err := Parse(bad)
	var le *pos.Error
	if !errors.As(err, &le) || le.Msg != "blocks nested too deeply" {
		t.Fatalf("depth 65 err = %v", err)
	}
	if want := 64*3 + 3; le.Pos.Col != want {
		t.Errorf("col = %d, want %d", le.Pos.Col, want)
	}
	if _, err := Parse(strings.Repeat("{", 10000)); err == nil {
		t.Error("10000 braces: no error")
	}
}

func TestErrorsDoNotQuoteSource(t *testing.T) {
	for _, in := range []string{`key k { secret "S3CR3T`, `key k { secret S3CR3T`, `secret S3CR3T }`} {
		_, err := Parse(in)
		if err == nil {
			t.Errorf("Parse(%q): no error", in)
		} else if strings.Contains(err.Error(), "S3CR3T") {
			t.Errorf("error quotes source: %v", err)
		}
	}
}

func TestIncludeIsAStatement(t *testing.T) {
	f := mustParse(t, `include "/etc/x.conf";`)
	if s, ok := f.Items[0].(*cst.Statement); !ok || s.Keyword() != "include" {
		t.Errorf("item = %#v", f.Items[0])
	}
}

func TestParseShapeEOFAndGroups(t *testing.T) {
	f := mustParse(t, "a;\n# c\n")
	g, ok := f.Items[1].(*cst.CommentGroup)
	if len(f.Items) != 2 || !ok || !hasComment(g.Trivia, "# c") {
		t.Fatalf("EOF comment: items = %#v", f.Items)
	}
	if k := kinds(f.End); len(k) != 1 || k[0] != lexer.Newline {
		t.Errorf("End = %v", f.End)
	}

	f = mustParse(t, "# a\n  \nx;")
	if _, ok := f.Items[0].(*cst.CommentGroup); !ok || len(f.Items) != 2 {
		t.Errorf("space blank line: %#v", f.Items)
	} else if _, ok := f.Items[1].(*cst.Statement); !ok {
		t.Errorf("item 1 = %#v", f.Items[1])
	}

	f = mustParse(t, "# a\n# b\n\nx;")
	g, ok = f.Items[0].(*cst.CommentGroup)
	if len(f.Items) != 2 || !ok || !hasComment(g.Trivia, "# a") || !hasComment(g.Trivia, "# b") {
		t.Errorf("one group: %#v", f.Items)
	}

	f = mustParse(t, "# a\n\n# b\n\nx;")
	if len(f.Items) != 3 {
		t.Fatalf("two groups: %d items", len(f.Items))
	}
	for i := range 2 {
		if _, ok := f.Items[i].(*cst.CommentGroup); !ok {
			t.Errorf("item %d = %#v", i, f.Items[i])
		}
	}

	f = mustParse(t, "x { # c\n}")
	if b := f.Items[0].(*cst.Block); !hasComment(b.OpenTail, "# c") {
		t.Errorf("OpenTail = %v", b.OpenTail)
	}
	f = mustParse(t, "x {\n} # c")
	if b := f.Items[0].(*cst.Block); !hasComment(b.Tail, "# c") {
		t.Errorf("Tail = %v", b.Tail)
	}
}

func TestLexErrorPassesThrough(t *testing.T) {
	_, perr := Parse("a \"b")
	_, lerr := lexer.Lex("a \"b")
	var pe, le *pos.Error
	if !errors.As(perr, &pe) || !errors.As(lerr, &le) {
		t.Fatalf("errors: %v / %v", perr, lerr)
	}
	if pe.Pos != le.Pos || pe.Msg != le.Msg {
		t.Errorf("parse %v != lex %v", pe, le)
	}
}
