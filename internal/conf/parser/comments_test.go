package parser

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

var commentKindCases = []struct {
	in   string
	want []string
}{
	{"# a\nx;", []string{"1:1 before x@2 # a"}},
	{"# a\n\nx;", []string{"1:1 free file # a"}},
	{"x; # a\n", []string{"1:4 inline x@1 # a"}},
	{"b { # a\n}", []string{"1:5 inline b@1 # a"}},
	{"b {\n\ty;\n\t# a\n}", []string{"3:2 trailing b@1 # a"}},
	{"b {\n} # a", []string{"2:3 inline b@1 # a"}},
	{"b { # a\n} # z", []string{"1:5 inline b@1 # a", "2:3 trailing b@1 # z"}},
	{"x;\n# end", []string{"2:1 free file # end"}},
	{"a; b; # c\n", []string{"1:7 inline b@1 # c"}},
	{"option x \"a\", # c\n \"b\";", []string{"1:15 interior option@1 # c"}},
	{"####\n# S\nhost h { }", []string{"1:1 section host@3 ####", "2:1 section host@3 # S"}},
	{"g {\n####\nhost h { }\n}", []string{"2:1 before host@3 ####"}},
	{"# x\n####\nhost h { }", []string{"1:1 before host@3 # x", "2:1 before host@3 ####"}},
}

func TestCommentKinds(t *testing.T) {
	for _, c := range commentKindCases {
		var got []string
		for _, a := range cst.Comments(mustParse(t, c.in)) {
			got = append(got, a.String())
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("Comments(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCommentsExactlyOnce(t *testing.T) {
	inputs := slices.Clone(roundTripInputs)
	for _, c := range commentKindCases {
		inputs = append(inputs, c.in)
	}
	for _, in := range inputs {
		if msg := exactlyOnce(in, mustParse(t, in)); msg != "" {
			t.Error(msg)
		}
	}
}

// exactlyOnce checks that every lexer Comment is attached exactly once, in
// strictly ascending offset order. It returns "" on success.
func exactlyOnce(in string, f *cst.File) string {
	toks, err := lexer.Lex(in)
	if err != nil {
		return fmt.Sprintf("Lex(%q): %v", in, err)
	}
	var want []int
	for _, tk := range toks {
		if tk.Kind == lexer.Comment {
			want = append(want, tk.Pos.Offset)
		}
	}
	var got []int
	for _, a := range cst.Comments(f) {
		got = append(got, a.Comment.Pos.Offset)
	}
	if len(got) != len(want) {
		return fmt.Sprintf("%q: %d comments, lexer has %d", in, len(got), len(want))
	}
	for i := range got {
		if i > 0 && got[i] <= got[i-1] {
			return fmt.Sprintf("%q: offsets not strictly ascending at %d: %v", in, i, got)
		}
		if got[i] != want[i] {
			return fmt.Sprintf("%q: comment %d at offset %d, lexer has %d", in, i, got[i], want[i])
		}
	}
	return ""
}
