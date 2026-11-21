package semantic

import "github.com/oraclepython/mooring/internal/conf/model"

// The finding types are defined in package model, because import carries
// the findings in its report; these aliases are their names here.

// Severity is how much a finding matters: an Error blocks (dhcpd refuses
// the file, or the design says so), a Warning is shown but does not block
// (architecture §7).
type Severity = model.Severity

// The severities.
const (
	Error   = model.SeverityError
	Warning = model.SeverityWarning
)

// CheckID names a semantic check ("S-ref-key", "S-host-outside", ...).
type CheckID = model.CheckID

// Finding is one result of a semantic check (model.SemanticFinding): a
// stable ID (check plus subject key, for leg 6's baseline comparison, R24),
// the subject's key path, a fixed message and the ISC-DHCP source line
// that justifies the check. A finding never holds source text or a secret.
type Finding = model.SemanticFinding
