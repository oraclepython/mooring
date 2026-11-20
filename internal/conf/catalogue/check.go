package catalogue

import (
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// CheckID names one L2 or L3 check.
type CheckID string

// The L2 checks.
const (
	CheckUnknown     CheckID = "L2-unknown"
	CheckPlacement   CheckID = "L2-placement"
	CheckNoEffect    CheckID = "L2-no-effect"
	CheckUnsupported CheckID = "L2-unsupported"
	CheckArgs        CheckID = "L2-args"
	CheckRepeat      CheckID = "L2-repeat"
)

// The L3 checks, on option statements, definitions and space declarations.
const (
	// CheckUnknownOption: the option space or option name is not known.
	CheckUnknownOption CheckID = "L3-unknown-option"
	// CheckUndefined: the option is defined later in the file, so it is used
	// before its definition (R11).
	CheckUndefined CheckID = "L3-undefined"
	// CheckValue: the value does not match the option's format.
	CheckValue CheckID = "L3-value"
	// CheckDefinition: a bad or refused definition or space declaration.
	CheckDefinition CheckID = "L3-definition"
	// CheckScope: a definition or space declaration not at global scope.
	CheckScope CheckID = "L3-scope"
	// CheckOptionNoEffect: dhcpd accepts the option statement but it has no
	// effect.
	CheckOptionNoEffect CheckID = "L3-no-effect"
	// CheckOptionUnsupported: the option or its space is refused.
	CheckOptionUnsupported CheckID = "L3-unsupported"
)

// The L4 checks, on statements that carry expressions.
const (
	// CheckType: an expression or argument has the wrong type, or a call
	// has the wrong number of arguments.
	CheckType CheckID = "L4-type"
	// CheckNoMeaning: a function can never yield a value where it is used,
	// or a construct can never have its effect.
	CheckNoMeaning CheckID = "L4-no-meaning"
	// CheckSyntax: the statement or expression does not parse.
	CheckSyntax CheckID = "L4-syntax"
	// CheckExprUnsupported: Mooring refuses the statement or function.
	CheckExprUnsupported CheckID = "L4-unsupported"
	// CheckPairing: else or elsif without an if before it.
	CheckPairing CheckID = "L4-pairing"
	// CheckUnknownClass: add names a class not declared before it; dhcpd
	// looks the class up while parsing (common/parse.c:2158) and fails.
	CheckUnknownClass CheckID = "L4-unknown-class"
)

// Finding is one L2, L3 or L4 problem. It never carries source token text.
type Finding struct {
	Check   CheckID
	Pos     pos.Pos
	Keyword string // catalogue keyword; empty for L2-unknown
	Scope   Scope  // scope the statement appears in
	Allowed Scope  // L2-placement only: scopes the statement is allowed in
	Msg     string
	// Source is the dhcpd source that proves an L4-no-meaning finding with
	// a fixed message (one without "source:" text of its own): the
	// construct parses but has no effect. Empty otherwise.
	Source string
}

// String renders "<line>:<col> <check> <keyword> in <scope>: <msg>". For
// L2-unknown the empty keyword is omitted: "<line>:<col> L2-unknown in <scope>: <msg>".
func (f Finding) String() string {
	kw := ""
	if f.Keyword != "" {
		kw = f.Keyword + " "
	}
	return fmt.Sprintf("%d:%d %s %sin %s: %s", f.Pos.Line, f.Pos.Col, f.Check, kw, f.Scope, f.Msg)
}

// Check applies the catalogue to a parsed file and returns findings in file
// order. The bodies of if, elsif, else, on, define and switch are checked
// with dhcpd's executable-statement rules, switch bodies with their case and
// default labels too. It is NewChecker().Check(f).
func Check(f *cst.File) []Finding {
	return NewChecker().Check(f)
}
