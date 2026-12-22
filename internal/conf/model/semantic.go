package model

import (
	"fmt"
	"strconv"
)

// The semantic finding types live here, not in package semantic, because
// import carries the findings in its report and package semantic imports
// this one; semantic re-exports them as aliases (semantic.Finding, ...).

// Severity is how much a semantic finding matters: SeverityError blocks
// (dhcpd refuses the file, or the design says so), SeverityWarning is shown
// but does not block (architecture §7).
type Severity uint8

// The severities.
const (
	SeverityError Severity = iota + 1
	SeverityWarning
)

// String returns "error" or "warning".
func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	}
	return fmt.Sprintf("Severity(%d)", uint8(s))
}

// CheckID names a semantic check ("S-ref-key", "S-host-outside", ...).
type CheckID string

// SemanticFinding is one result of a semantic check.
//
// ID is the check plus a stable subject key, so leg 6 can compare findings
// against the baseline (R24). Path is the subject's key path in the form
// CommentAnchors uses. Msg is a fixed text naming the problem and Source
// the ISC-DHCP file:line that justifies the check. A finding never holds
// source text or a secret.
type SemanticFinding struct {
	ID       string
	Check    CheckID
	Severity Severity
	Path     string
	Msg      string
	Source   string
	// EntityID is the id of the entity at Path (EntityAt), set by the draft
	// pipeline once it knows the model; "" for a path no entity holds.
	EntityID string
	// Step is the batch step (0-based) that brought the finding, set by the API for a batch; nil otherwise.
	Step *int
}

// SemanticError is the refusal of an import for the semantic findings that
// dhcpd itself refuses at parse time. Findings holds every one, in
// Analyze's order, with only Check and Path set; its message names the
// first check and key path and counts the rest.
type SemanticError struct{ Findings []SemanticFinding }

// Error returns "import refused: <check> at <path>", followed by " (<n>
// more)" when there are n more refused findings.
func (e *SemanticError) Error() string {
	if len(e.Findings) == 0 {
		return msgRefused + "semantic check"
	}
	f := e.Findings[0]
	msg := msgRefused + string(f.Check) + " at " + f.Path
	if n := len(e.Findings) - 1; n > 0 {
		msg += " (" + strconv.Itoa(n) + " more)"
	}
	return msg
}

// Analyzer is the semantic pass import runs on a built model: every
// finding in a fixed order, and whether dhcpd refuses a check's finding.
type Analyzer struct {
	Analyze      func(*Model) ([]SemanticFinding, error)
	DhcpdRefuses func(CheckID) bool
}

// analyzer is the registered semantic pass; nil until package semantic is
// linked in (its init registers it).
var analyzer *Analyzer

// RegisterAnalyzer installs the semantic pass FromFile runs. Package
// semantic calls it from init, so any program that links semantic gets
// semantic import; it exists only because semantic imports this package.
func RegisterAnalyzer(a *Analyzer) { analyzer = a }
