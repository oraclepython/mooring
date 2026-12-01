package semantic

import (
	"reflect"
	"sort"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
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
	// CheckDefineUnboundRead: a define body reads a name that is neither a
	// parameter nor set anywhere; dhcpd -t accepts it and the read is empty.
	CheckDefineUnboundRead CheckID = "S-define-unbound-read"
)

const (
	srcDefineHexParam = "common/conflex.c (a word of hex digits lexes as a number, not a name); dhcpd -t accepts the file " +
		"(probe 2026-12-01, the pinned 4.4.3-P1)"
)

const srcDefineUnboundRead = "dhcpd -t accepts a define body reading a name nothing binds (probe 2026-12-01, the pinned 4.4.3-P1)"

// UnboundDefineReads returns the sorted, de-duplicated lower-case names read
// in d's body (at any depth) that are neither a parameter of d nor the name
// of a set/define variable statement anywhere in m. dhcpd compares binding
// names without case.
func UnboundDefineReads(m *model.Model, d *model.Define) []string {
	bound := map[string]bool{}
	for _, p := range d.Params {
		bound[strings.ToLower(p)] = true
	}
	if m != nil && m.Global != nil {
		visitValue(reflect.ValueOf(m.Global), func(x any) {
			if s, ok := x.(*model.Set); ok {
				bound[strings.ToLower(s.Name)] = true
			}
		})
	}
	seen := map[string]bool{}
	var out []string
	visitValue(reflect.ValueOf(d.Body), func(x any) {
		if r, ok := x.(*expr.VarRef); ok {
			n := strings.ToLower(r.Name)
			if !bound[n] && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	})
	sort.Strings(out)
	return out
}

// visitValue calls f with every pointer to a struct reachable from v through
// exported fields, slices and interfaces.
func visitValue(v reflect.Value, f func(any)) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			visitValue(v.Elem(), f)
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Elem().Kind() == reflect.Struct {
			f(v.Interface())
		}
		visitValue(v.Elem(), f)
	case reflect.Slice:
		for i := range v.Len() {
			visitValue(v.Index(i), f)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range v.NumField() {
			if t.Field(i).IsExported() {
				visitValue(v.Field(i), f)
			}
		}
	}
}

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
			if un := UnboundDefineReads(m, it); len(un) > 0 {
				add(CheckDefineUnboundRead, v, "function "+it.Name+" reads "+un[0]+", which is neither a parameter nor set anywhere; it is empty at run time", srcDefineUnboundRead)
			}
		}
	}, func(*visit) {})
	return out
}
