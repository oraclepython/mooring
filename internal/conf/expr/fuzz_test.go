package expr

import (
	"errors"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		`foo = bar and baz or qux`, `1+2*3`, `substring(option host-name, 0, 3)`,
		`concat("a", "b")`, `01:02:ff`, `exists dhcp6.x`, `not known`, `foo ! = bar`,
		`binary-to-ascii(10, 8, ".", leased-address)`, `"\x41\101"`, `foo(bar(1))`,
		`extract-int(option x, 16)`, `((((known))))`, `a~=b`, "foo:bar", `-`,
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
		for _, want := range []Type{Boolean, Data, Numeric, Any} {
			n, rest, err := Parse(toks, want)
			if err != nil {
				var pe *pos.Error
				if !errors.As(err, &pe) || pe.Pos.Offset < 0 || pe.Pos.Offset > len(in) {
					t.Fatalf("bad error %v for %q", err, in)
				}
				continue
			}
			if n == nil || len(rest) > len(toks)+1 {
				t.Fatalf("bad result for %q", in)
			}
		}
	})
}
