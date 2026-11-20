package expr

import (
	"strings"
	"testing"
)

func TestFormatRefusesMalformed(t *testing.T) {
	deep := Node(&Literal{Kind: LitString, Bytes: []byte("a")})
	deep = &Binary{Op: "=", L: deep, R: &Literal{Kind: LitString, Bytes: []byte("b")}}
	for range 5000 {
		deep = &Not{X: deep}
	}
	for name, n := range map[string]Node{
		"nil":           nil,
		"typed nil":     (*Not)(nil),
		"nil paren":     &Paren{},
		"nil binary L":  &Binary{Op: "=", R: &VarRef{Name: "x"}},
		"nil binary R":  &Binary{Op: "=", L: &VarRef{Name: "x"}},
		"typed nil arg": &Call{Name: "exists", Args: []Node{(*OptionRef)(nil)}, T: Boolean},
		"5000 deep not": deep,
	} {
		if _, err := Format(n, Boolean); err == nil {
			t.Errorf("%s: Format accepted", name)
		}
	}
}

// TestValidateAcceptsParsed: the deepest nesting the parser takes, and a
// long left associative chain, pass Validate.
func TestValidateAcceptsParsed(t *testing.T) {
	for name, gen := range map[string]func(k int) string{
		"not":   func(k int) string { return strings.Repeat("not ", k) + "exists host-name" },
		"paren": func(k int) string { return strings.Repeat("(", k) + "1" + strings.Repeat(")", k) + " = 1" },
		"chain": func(k int) string { return "exists host-name" + strings.Repeat(" and exists host-name", k) },
		"call": func(k int) string {
			return strings.Repeat("substring(", k) + `"a"` + strings.Repeat(", 0, 1)", k) + ` = "a"`
		},
	} {
		parsed := 0
		for k := 600; k > 0; k-- {
			toks := sig(t, gen(k))
			n, _, err := Parse(toks[:len(toks)-1], Boolean)
			if err != nil {
				continue
			}
			parsed = k
			if err := Validate(n); err != nil {
				t.Errorf("%s depth %d: parsed but %v", name, k, err)
			}
			break
		}
		if parsed == 0 {
			t.Errorf("%s: nothing parsed", name)
		}
	}
}
