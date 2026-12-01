package semantic

import "testing"

func TestDefineHexParam(t *testing.T) {
	const w = `S-define-hex-param warning S-define-hex-param:Global/Define(fn)#0`
	eq(t, ids(Executables(load(t, "define fn(ab) {\nreturn ab;\n}\n"))), []string{w})
	eq(t, ids(Executables(load(t, "define fn(px, Cafe) {\nreturn px;\n}\n"))), []string{w})
	eq(t, ids(Executables(load(t, "define fn(px) {\nreturn px;\n}\n"))), nil)
}
