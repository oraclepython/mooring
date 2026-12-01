package semantic

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// The executable-block check, a silent failure dhcpd accepts: the file
// parses, but the function does not do what it says. (Statements before a
// switch's first label are already refused at import, L4-no-meaning.)
const (
	// CheckDefineHexParam: a define parameter spelled only with hex digits.
	// dhcpd lexes that word in the body as a number (ab is 0xab), never as
	// the parameter, so the parameter can not be read.
	CheckDefineHexParam CheckID = "S-define-hex-param"
)

const (
	srcDefineHexParam = "common/conflex.c (a word of hex digits lexes as a number, not a name); dhcpd -t accepts the file " +
		"(probe 2026-12-01, the pinned 4.4.3-P1)"
)

// isHexWord reports whether s is non-empty and only hex digits.
func isHexWord(s string) bool {
	return s != "" && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

// Executables checks each define's parameters (S-define-hex-param). A hex-like
// parameter is reported whether or not the body names it: the importer keeps
// decoded expressions only, so a read of ab (0xab) can not be told from a
// written number, and such a parameter can never be read anyway.
func Executables(m *model.Model) []Finding {
	var out []Finding
	add := func(c CheckID, v *visit, msg, src string) {
		out = append(out, Finding{ID: string(c) + ":" + v.id, Check: c, Severity: Warning, Path: v.path, Msg: msg, Source: src})
	}
	walk(m, func(v *visit) {
		switch it := v.it.(type) {
		case *model.Define:
			for _, p := range it.Params {
				if isHexWord(p) {
					add(CheckDefineHexParam, v, "parameter "+p+" of function "+it.Name+" reads as a number in the body; rename it", srcDefineHexParam)
					break
				}
			}
		}
	}, func(*visit) {})
	return out
}
