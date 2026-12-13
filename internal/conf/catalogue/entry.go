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
	// OptionStatement is an option, supersede, default, prepend or append
	// statement: its arguments are an option name and value checked by the
	// Checker against the file's Registry, not by Args.
	OptionStatement
	// Executable is an executable statement or block header (set, eval, log,
	// if, switch, define, ...): the Checker parses its expression or name
	// arguments itself (exprstmt.go); Args, when set, is the grammar of a
	// statement that carries no expression (break, add).
	Executable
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
	Keyword      string // space-separated, e.g. "allow unknown-clients"
	Form         Form
	Kind         Kind
	Allowed      Scope  // scopes where dhcpd accepts it and it has effect
	NoEffect     Scope  // scopes where dhcpd accepts but ignores it
	Unsupported  string // non-empty: refused everywhere, with this reason
	Args         Grammar
	Value        ValueType         // the value type of a Parameter or Permit (zero for other kinds)
	ScopeArgs    map[Scope]Grammar // overrides Args in the given scopes; see ArgsIn
	Repeatable   bool
	Inherited    bool
	Meaning      string
	Source       string
	Sample       string
	ServerOption string // Permit: the server option it stores, the repeat key shared with "option server.NAME"
	// Expr marks a Parameter that dhcpd also accepts as "keyword =
	// <data-expression>;": see param.
	Expr bool
	// ExprUnsupported, for an Expr parameter, is the reason Mooring refuses
	// its "= expression" form: see startupChecked.
	ExprUnsupported string
}

// ArgsIn returns the argument grammar of e in scope sc: the ScopeArgs entry
// for sc when there is one, else Args. A keyword shared by two block kinds
// can take different arguments in each (primary and secondary take an
// address list in a zone but nothing in a failover peer).
func (e *Entry) ArgsIn(sc Scope) Grammar {
	if g, ok := e.ScopeArgs[sc]; ok {
		return g
	}
	return e.Args
}
