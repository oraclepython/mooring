package lexer

import (
	"github.com/oraclepython/mooring/internal/conf/pos"
	"strings"
	"testing"
)

func kinds(toks []Token) []Kind {
	var ks []Kind
	for _, t := range toks[:len(toks)-1] {
		ks = append(ks, t.Kind)
	}
	return ks
}

func texts(toks []Token) []string {
	var ss []string
	for _, t := range toks[:len(toks)-1] {
		ss = append(ss, t.Text)
	}
	return ss
}

func join(toks []Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.Text)
	}
	return b.String()
}

var tokenCases = []struct {
	in    string
	kinds []Kind
	texts []string
}{
	{"authoritative;", []Kind{Word, Semi}, []string{"authoritative", ";"}},
	{"a  b\t;\n", []Kind{Word, Space, Word, Space, Semi, Newline}, []string{"a", "  ", "b", "\t", ";", "\n"}},
	{"x # c ;\r\n", []Kind{Word, Space, Comment, Space, Newline}, []string{"x", " ", "# c ;", "\r", "\n"}},
	{`s "a\"b;#" t`, []Kind{Word, Space, String, Space, Word}, []string{"s", " ", `"a\"b;#"`, " ", "t"}},
	{`"a\\"b`, []Kind{String, Word}, []string{`"a\\"`, "b"}},
	{"\"two\nlines\"", []Kind{String}, []string{"\"two\nlines\""}},
	{"hardware ethernet 00:A0:c9:00:00:00;", []Kind{Word, Space, Word, Space, Word, Semi},
		[]string{"hardware", " ", "ethernet", " ", "00:A0:c9:00:00:00", ";"}},
	{"secret abc+/==;", []Kind{Word, Space, Word, Equals, Equals, Semi}, []string{"secret", " ", "abc+/", "=", "=", ";"}},
	{`ddns-txt="v";`, []Kind{Word, Equals, String, Semi}, []string{"ddns-txt", "=", `"v"`, ";"}},
	{"a{b}c(d,e)", []Kind{Word, LBrace, Word, RBrace, Word, LParen, Word, Comma, Word, RParen},
		[]string{"a", "{", "b", "}", "c", "(", "d", ",", "e", ")"}},
	{"x!=y z~=w q~~r !n ~m",
		[]Kind{Word, Op, Word, Space, Word, Op, Word, Space, Word, Op, Word, Space, Word, Space, Word},
		[]string{"x", "!=", "y", " ", "z", "~=", "w", " ", "q", "~~", "r", " ", "!n", " ", "~m"}},
	{"zone wifi.example.net. {", []Kind{Word, Space, Word, Space, LBrace}, []string{"zone", " ", "wifi.example.net.", " ", "{"}},
	{"#\r\n", []Kind{Comment, Space, Newline}, []string{"#", "\r", "\n"}},
	{"# x\r", []Kind{Comment}, []string{"# x\r"}},
	{"#\r", []Kind{Comment}, []string{"#\r"}},
	{"", nil, nil},
}

func TestLexTokens(t *testing.T) {
	for _, c := range tokenCases {
		toks, err := Lex(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if last := toks[len(toks)-1]; last.Kind != EOF || last.Text != "" {
			t.Errorf("%q: last token %v", c.in, last)
		}
		if got := kinds(toks); !equal(got, c.kinds) {
			t.Errorf("%q: kinds %v, want %v", c.in, got, c.kinds)
		}
		if got := texts(toks); !equal(got, c.texts) {
			t.Errorf("%q: texts %q, want %q", c.in, got, c.texts)
		}
	}
}

func equal[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestLexPositions(t *testing.T) {
	toks, err := Lex("a;\n\tbb # c\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		text string
		pos  pos.Pos
	}{
		{"a", pos.Pos{Offset: 0, Line: 1, Col: 1}}, {";", pos.Pos{Offset: 1, Line: 1, Col: 2}}, {"\n", pos.Pos{Offset: 2, Line: 1, Col: 3}}, {"\t", pos.Pos{Offset: 3, Line: 2, Col: 1}},
		{"bb", pos.Pos{Offset: 4, Line: 2, Col: 2}}, {" ", pos.Pos{Offset: 6, Line: 2, Col: 4}}, {"# c", pos.Pos{Offset: 7, Line: 2, Col: 5}}, {"\n", pos.Pos{Offset: 10, Line: 2, Col: 8}}, {"", pos.Pos{Offset: 11, Line: 3, Col: 1}},
	}
	if len(toks) != len(want) {
		t.Fatalf("got %d tokens, want %d", len(toks), len(want))
	}
	for i, w := range want {
		if toks[i].Text != w.text || toks[i].Pos != w.pos {
			t.Errorf("token %d: %q@%v, want %q@%v", i, toks[i].Text, toks[i].Pos, w.text, w.pos)
		}
	}

	toks, _ = Lex("\"a\nb\" x")
	if p := toks[1].Pos; p != (pos.Pos{Offset: 5, Line: 2, Col: 3}) {
		t.Errorf("space after string at %v", p)
	}
	if p := toks[2].Pos; p != (pos.Pos{Offset: 6, Line: 2, Col: 4}) {
		t.Errorf("word after string at %v", p)
	}
}

func TestLexConcatenationIsInput(t *testing.T) {
	for _, c := range tokenCases {
		toks, _ := Lex(c.in)
		if got := join(toks); got != c.in {
			t.Errorf("%q: concatenation %q", c.in, got)
		}
	}
}

func TestLexBytesUnchanged(t *testing.T) {
	for _, in := range []string{"# Ștefan ü\n", "\"caf\xc3\xa9\"", "# \xff\xfe bad utf8\n", "w\x00x;"} {
		toks, err := Lex(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := join(toks); got != in {
			t.Errorf("%q: concatenation %q", in, got)
		}
	}
}

func TestLexUnterminatedString(t *testing.T) {
	_, err := Lex(`key k { secret "abc`)
	e, ok := err.(*pos.Error)
	if !ok {
		t.Fatalf("error %T, want *Error", err)
	}
	if e.Pos != (pos.Pos{Offset: 15, Line: 1, Col: 16}) || e.Msg != "unterminated string" {
		t.Errorf("got %v %q", e.Pos, e.Msg)
	}
	if strings.Contains(e.Error(), "abc") {
		t.Errorf("error leaks source: %q", e.Error())
	}
	if e.Error() != "line 1, column 16: unterminated string" {
		t.Errorf("Error() = %q", e.Error())
	}
}

func TestDecodeString(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{`"a\"b"`, `a"b`, true},
		{`"\\"`, `\`, true},
		{`"\000x"`, "\x00x", true},
		{`"\x41"`, "A", true},
		{`"\t"`, "\t", true},
		{`"\4"`, "4", true}, // first digit above 3: the character itself, as dhcpd
		{`"\01"`, "", false},
		{`"\018"`, "", false},
		{`"\x4"`, "", false},
		{`"\"`, "", false},
	} {
		got, ok := DecodeString(tc.in)
		if ok != tc.ok || ok && string(got) != tc.want {
			t.Errorf("DecodeString(%s) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
