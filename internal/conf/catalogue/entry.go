package catalogue

import "github.com/oraclepython/mooring/internal/conf/lexer"

// Kind classifies a catalogue entry.
type Kind uint8

// Entry kinds.
const (
	Declaration Kind = iota
	Parameter
	Permit
	Substatement
	Deferred
)

// Form says whether an entry describes a statement or a block. A keyword can
// exist in both forms with different scopes (key, failover peer).
type Form uint8

// Entry forms.
const (
	Statement Form = iota
	Block
)

// Grammar validates the argument tokens of a statement.
type Grammar func([]lexer.Token) error

// Entry describes one statement or block keyword.
type Entry struct {
	Keyword     string // space-separated, e.g. "allow unknown-clients"
	Form        Form
	Kind        Kind
	Allowed     Scope  // scopes where dhcpd accepts it and it has effect
	NoEffect    Scope  // scopes where dhcpd accepts but ignores it
	Unsupported string // non-empty: refused everywhere, with this reason
	Args        Grammar
	Repeatable  bool
	Inherited   bool
	Meaning     string
	Source      string
	Sample      string
}
