package catalogue_test

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// TestFormatRoundTrip checks expr.Format on every expression text of the
// corpus generator: it re-parses to an equal tree in every context the
// original parses in.
func TestFormatRoundTrip(t *testing.T) {
	for _, src := range catalogue.ExprFormTexts() {
		all, err := lexer.Lex(src)
		if err != nil {
			t.Fatalf("lex %q: %v", src, err)
		}
		var toks []lexer.Token
		for _, tk := range all {
			if !tk.Kind.IsTrivia() {
				toks = append(toks, tk)
			}
		}
		parsed := 0
		for _, want := range []expr.Type{expr.Boolean, expr.Data, expr.Numeric, expr.Any, expr.DataOrNumeric} {
			n, _, err := expr.Parse(toks, want)
			if err != nil {
				continue
			}
			parsed++
			out, err := expr.Format(n, want)
			if err != nil {
				t.Fatalf("%q (%v): %v", src, want, err)
			}
			lt, err := lexer.Lex(out)
			if err != nil {
				t.Fatalf("%q -> %q: lex: %v", src, out, err)
			}
			var rt []lexer.Token
			for _, tk := range lt {
				if !tk.Kind.IsTrivia() {
					rt = append(rt, tk)
				}
			}
			m, rest, err := expr.Parse(rt, want)
			atEnd := len(rest) == 0 || len(rest) == 1 && rest[0].Kind == lexer.EOF
			if err != nil || !atEnd || !expr.Equal(n, m) {
				t.Errorf("%q (%v) -> %q: err %v atEnd %v", src, want, out, err, atEnd)
			}
		}
		if parsed == 0 && !isStatement(src) {
			t.Errorf("%q parses in no context", src)
		}
	}
}

// isStatement reports whether src is a statement form, not an expression.
func isStatement(src string) bool {
	for _, p := range []string{"execute(", "ns-update(", "update(", "delete("} {
		if strings.HasPrefix(src, p) {
			return true
		}
	}
	return false
}
