package semantic

import "fmt"

// Severity is how much a finding matters: an Error blocks (dhcpd refuses
// the file, or the design says so), a Warning is shown but does not block
// (architecture §7).
type Severity uint8

// The severities.
const (
	Error Severity = iota + 1
	Warning
)

// String returns "error" or "warning".
func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	}
	return fmt.Sprintf("Severity(%d)", uint8(s))
}

// CheckID names a semantic check ("C1", "C4", ...).
type CheckID string

// Finding is one result of a semantic check.
//
// ID is the check plus a stable subject key, so leg 6 can compare findings
// against the baseline (R24). Path is the subject's key path in the form
// model.CommentAnchors uses. Msg is a fixed text naming the problem and
// Source the ISC-DHCP file:line that justifies the check. A finding never
// holds source text or a secret.
type Finding struct {
	ID       string
	Check    CheckID
	Severity Severity
	Path     string
	Msg      string
	Source   string
}
