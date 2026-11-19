package parser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

func FuzzParse(f *testing.F) {
	for _, in := range roundTripInputs {
		f.Add(in)
	}
	files, _ := filepath.Glob(filepath.Join(fixtureDir, "*.conf"))
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(string(b))
	}
	f.Fuzz(func(t *testing.T, in string) {
		file, err := Parse(in)
		if err != nil {
			var le *lexer.Error
			if errors.As(err, &le) && (le.Pos.Offset < 0 || le.Pos.Offset > len(in)) {
				t.Fatalf("error offset %d outside [0,%d]", le.Pos.Offset, len(in))
			}
			return
		}
		if cst.Print(file) != in {
			t.Fatalf("round trip differs for %q", in)
		}
		if msg := exactlyOnce(in, file); msg != "" {
			t.Fatal(msg)
		}
	})
}
