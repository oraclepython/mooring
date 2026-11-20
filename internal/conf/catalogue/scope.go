// Package catalogue describes every dhcpd.conf statement Mooring knows: where
// it is allowed, its argument grammar and its provenance.
package catalogue

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Scope is a bitset of dhcpd.conf scopes.
type Scope uint16

// The scopes a statement or block can live in.
const (
	Global Scope = 1 << iota
	SharedNetwork
	Subnet
	Pool
	Group
	Host
	Class
	Subclass
	Key
	Zone
	FailoverPeer
)

// AllDeclScopes is every scope that holds ordinary declarations.
const AllDeclScopes = Global | SharedNetwork | Subnet | Pool | Group | Host | Class | Subclass

var scopeNames = []string{
	"global", "shared-network", "subnet", "pool", "group", "host",
	"class", "subclass", "key", "zone", "failover-peer",
}

// String lists the set scopes in kebab-case, joined by ", ".
func (s Scope) String() string {
	var parts []string
	for i, n := range scopeNames {
		if s&(1<<i) != 0 {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, ", ")
}

// Context is where a statement is checked.
//
// Scope is the enclosing declaration scope: the scope rules of options and
// parameters, and the Scope of findings, are those of the nearest
// declaration, also inside an executable body.
//
// Exec is true inside an executable body (if, elsif, else, on, switch,
// define), which dhcpd parses with parse_executable_statements
// (common/parse.c:2079): only parse_executable_statement's cases are
// accepted there, a parameter is parsed as a supersede of its server option
// (the config_universe fallback, common/parse.c:2714-2727), and declarations
// are refused.
//
// Flags are the things that may be present when the statement runs (see the
// expression context map: Packet|Lease in a declaration scope, if and else
// bodies inherit, an on body replaces them with its events'). CheckStatement
// treats zero Flags as Packet|Lease, the declaration-scope value.
//
// InDefine is true in a define body and in the if, elsif and else bodies
// nested in it (an on body runs later, on a lease event, so it resets it).
//
// Switch is the case type (expr.Data or expr.Numeric) directly inside a
// switch body, where case and default labels may start a statement; zero
// (expr.Boolean, never a case type) means not in a switch body.
//
// Build a Context with DeclContext and BodyContext, the context map the
// file walk uses.
type Context struct {
	Scope    Scope
	Exec     bool
	Flags    expr.Context
	InDefine bool
	Switch   expr.Type
}

var blockScopes = map[string]Scope{
	"shared-network": SharedNetwork, "subnet": Subnet, "pool": Pool,
	"group": Group, "host": Host, "class": Class, "subclass": Subclass,
	"key": Key, "zone": Zone,
}

// BlockScope maps a block header to the scope of its body. Blocks with an
// executable body (if, elsif, else, on, switch, define) report
// executable=true and no scope: their statements keep the enclosing
// declaration scope (see BodyContext). An unknown header reports ok=false.
func BlockScope(b *cst.Block) (s Scope, executable bool, ok bool) {
	return headerScope(b.HeaderWords())
}

// headerScope is BlockScope of the block whose header words are w.
func headerScope(w []lexer.Token) (s Scope, executable bool, ok bool) {
	if len(w) == 0 {
		return 0, false, false
	}
	switch kw := strings.ToLower(w[0].Text); kw {
	case "if", "elsif", "else", "on", "switch", "define":
		return 0, true, true
	case "failover":
		if len(w) > 1 && strings.EqualFold(w[1].Text, "peer") {
			return FailoverPeer, false, true
		}
	default:
		if s, found := blockScopes[kw]; found {
			return s, false, true
		}
	}
	return 0, false, false
}
