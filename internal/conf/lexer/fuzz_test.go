package lexer

import "testing"

func FuzzLex(f *testing.F) {
	for _, c := range tokenCases {
		f.Add(c.in)
	}
	f.Add("# \xff\xfe\n")
	f.Fuzz(func(t *testing.T, in string) {
		toks, err := Lex(in)
		if err != nil {
			return
		}
		if join(toks) != in {
			t.Fatalf("concatenation differs for %q", in)
		}
		if toks[len(toks)-1].Kind != EOF {
			t.Fatal("last token not EOF")
		}
		for i := 1; i < len(toks); i++ {
			if toks[i].Pos.Offset <= toks[i-1].Pos.Offset {
				t.Fatalf("offsets not increasing at %d", i)
			}
		}
	})
}
