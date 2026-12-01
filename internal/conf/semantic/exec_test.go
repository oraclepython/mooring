package semantic

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestDefineHexParam(t *testing.T) {
	const w = `S-define-hex-param warning S-define-hex-param:Global/Define(fn)#0`
	eq(t, ids(Executables(load(t, "define fn(ab) {\nreturn ab;\n}\n"))), []string{w})
	eq(t, ids(Executables(load(t, "define fn(px, Cafe) {\nreturn px;\n}\n"))), []string{w})
	eq(t, ids(Executables(load(t, "define fn(px) {\nreturn px;\n}\n"))), nil)
}

// Analyze runs the executables check (Executables alone would not show it).
func TestAnalyzeRunsDefineHexParam(t *testing.T) {
	fs, err := Analyze(load(t, "define fn(ab) {\nreturn ab;\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids(fs), []string{`S-define-hex-param warning S-define-hex-param:Global/Define(fn)#0`})
}

func TestUnboundDefineReads(t *testing.T) {
	const w = `S-define-unbound-read warning S-define-unbound-read:Global/Define(fn)#0`
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"unbound", "define fn(py) {\nreturn px;\n}\n", []string{w}},
		{"param", "define fn(px) {\nreturn px;\n}\n", nil},
		{"param case", "define fn(PX) {\nreturn px;\n}\n", nil},
		{"global set", "set px = \"a\";\ndefine fn(py) {\nreturn px;\n}\n", nil},
		{"set after", "define fn(py) {\nreturn px;\n}\nset PX = \"a\";\n", nil},
		{"nested", "define fn(py) {\nif py = \"a\" {\nreturn qq;\n}\n}\n", []string{w}},
	} {
		t.Run(c.name, func(t *testing.T) {
			eq(t, ids(Executables(load(t, c.text))), c.want)
		})
	}
	m := load(t, "define fn(py) {\nreturn concat(qq, px, qq);\n}\n")
	var d *model.Define
	for _, it := range m.Global.Body {
		if x, ok := it.(*model.Define); ok {
			d = x
		}
	}
	eq(t, UnboundDefineReads(m, d), []string{"px", "qq"})
}

func TestAnalyzeRunsDefineUnboundRead(t *testing.T) {
	fs, err := Analyze(load(t, "define fn(py) {\nreturn px;\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids(fs), []string{`S-define-unbound-read warning S-define-unbound-read:Global/Define(fn)#0`})
}
