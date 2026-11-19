// Package catalogue describes every dhcpd.conf statement Mooring knows: where
// it is allowed, its argument grammar and its provenance.
package catalogue

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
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

var blockScopes = map[string]Scope{
	"shared-network": SharedNetwork, "subnet": Subnet, "pool": Pool,
	"group": Group, "host": Host, "class": Class, "subclass": Subclass,
	"key": Key, "zone": Zone,
}

// BlockScope maps a block header to the scope of its body. Conditional
// blocks (if, elsif, else, on, switch) report deferred=true. An unknown
// header reports ok=false.
func BlockScope(b *cst.Block) (s Scope, deferred bool, ok bool) {
	w := b.HeaderWords()
	if len(w) == 0 {
		return 0, false, false
	}
	switch kw := strings.ToLower(w[0].Text); kw {
	case "if", "elsif", "else", "on", "switch":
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
