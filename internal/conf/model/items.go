package model

import (
	"net/netip"

	"github.com/oraclepython/mooring/internal/conf/expr"
)

// Item is any element of a body. The per-region interfaces below narrow it;
// the marker methods are unexported, so only this package's types
// implement them.
type Item interface{ item() }

// Per-region item interfaces. The registry (registry.go) lists the item
// types; TestItemsMatchCatalogue binds each interface's implementations to
// the catalogue's placement.
type (
	// GlobalItem may appear at the top level.
	GlobalItem interface {
		Item
		globalItem()
	}
	// SharedNetworkItem may appear in a SharedNetwork.
	SharedNetworkItem interface {
		Item
		sharedNetworkItem()
	}
	// SubnetItem may appear in a Subnet.
	SubnetItem interface {
		Item
		subnetItem()
	}
	// PoolItem may appear in a Pool.
	PoolItem interface {
		Item
		poolItem()
	}
	// GroupItem may appear in a Group.
	GroupItem interface {
		Item
		groupItem()
	}
	// HostItem may appear in a Host.
	HostItem interface {
		Item
		hostItem()
	}
	// ClassItem may appear in a Class.
	ClassItem interface {
		Item
		classItem()
	}
	// SubclassItem may appear in a Subclass.
	SubclassItem interface {
		Item
		subclassItem()
	}
	// KeyItem may appear in a Key.
	KeyItem interface {
		Item
		keyItem()
	}
	// ZoneItem may appear in a Zone.
	ZoneItem interface {
		Item
		zoneItem()
	}
	// FailoverPeerItem may appear in a FailoverPeer.
	FailoverPeerItem interface {
		Item
		failoverPeerItem()
	}
	// ExecItem may appear in an executable body (If, Elsif, Else, On,
	// Define). Whether it is also allowed in the enclosing region is the
	// import's and the checker's business.
	ExecItem interface {
		Item
		execItem()
	}
	// SwitchItem may appear in a Switch body: every ExecItem plus the
	// Case and SwitchDefault labels.
	SwitchItem interface {
		Item
		switchItem()
	}
)

// Param is a keyword with typed arguments: a server parameter
// ("default-lease-time 600;"), a simple declaration ("server-identifier",
// "include", "failover peer" in a pool), or a substatement of a key, zone,
// failover peer, host or class ("secret", "primary", "uid", "lease limit").
// Name is the catalogue keyword in lower case; ParamShape gives the shape
// of Args. Whether Name is allowed in the enclosing region is the
// catalogue's decision (architecture §5.4).
type Param struct {
	Name     string
	Args     []Value
	Comments []Comment
}

// Permit is an allow, deny or ignore statement. Keyword is the full
// catalogue keyword ("allow unknown-clients", "deny members of"); Args
// holds the class name of "members of" (Text) or the date of "after"
// (Date).
type Permit struct {
	Keyword  string
	Args     []Value
	Comments []Comment
}

// OptionOp is the statement keyword of an Option.
type OptionOp string

// Option statement keywords.
const (
	OpOption    OptionOp = "option"
	OpSupersede OptionOp = "supersede"
	OpDefault   OptionOp = "default"
	OpPrepend   OptionOp = "prepend"
	OpAppend    OptionOp = "append"
	OpSend      OptionOp = "send"
)

// Option sets an option: Op space.name followed by either Values (one
// typed value per element of the option's format, repeated for arrays) or,
// for the "= expression" form, Expr. Exactly one of Values and Expr is set.
type Option struct {
	Op       OptionOp
	Space    string
	Name     string
	Values   []Value
	Expr     expr.Node
	Comments []Comment
}

// OptionDefinition is "option space.name code N = format;". Format is the
// dhcpd format string.
type OptionDefinition struct {
	Space    string
	Name     string
	Code     int
	Format   string
	Comments []Comment
}

// OptionSpace is "option space name [code width N] [length width N]
// [hash size N];". A zero width or size was not given.
type OptionSpace struct {
	Name        string
	CodeWidth   int
	LengthWidth int
	HashSize    int
	Comments    []Comment
}

// Range is "range [dynamic-bootp] low [high];". High is the zero Addr for a
// single-address range.
type Range struct {
	DynamicBootp bool
	Low          netip.Addr
	High         netip.Addr
	Comments     []Comment
}

// Hardware is a host's "hardware type address;".
type Hardware struct {
	MAC      MAC
	Comments []Comment
}

// FixedAddress is a host's "fixed-address a, b;"; each entry is an Addr or
// a HostName.
type FixedAddress struct {
	Addrs    []Value
	Comments []Comment
}

// HostIdentifier is a host's "host-identifier option space.name value;".
type HostIdentifier struct {
	Space    string
	Name     string
	Values   []Value
	Comments []Comment
}

// ClassExpr is one of a class's expression statements: Keyword is "match",
// "match if" or "spawn with".
type ClassExpr struct {
	Keyword  string
	Expr     expr.Node
	Comments []Comment
}

// Set is "set name = expr;", or "define name = expr;" when Define is true.
type Set struct {
	Name     string
	Define   bool
	Expr     expr.Node
	Comments []Comment
}

// Unset is "unset name;".
type Unset struct {
	Name     string
	Comments []Comment
}

// Eval is "eval expr;".
type Eval struct {
	Expr     expr.Node
	Comments []Comment
}

// Log is "log ([priority,] expr);"; Priority is empty, error, info or
// debug (fatal is refused).
type Log struct {
	Priority string
	Expr     expr.Node
	Comments []Comment
}

// Return is "return expr;".
type Return struct {
	Expr     expr.Node
	Comments []Comment
}

// Break is "break;".
type Break struct {
	Comments []Comment
}

// Add is "add "class";".
type Add struct {
	Class    Text
	Comments []Comment
}

// Verbatim is a statement dhcpd accepts but the checker reports, kept word
// for word so the round trip holds (ns10's ddns-txt lines; Dan's decision,
// leg-5a §3). Words are the normalised token texts; they never appear in an
// error or finding.
type Verbatim struct {
	Words    []string
	Comments []Comment
}

// Marker methods: the placement of each item type. Keep in step with the
// catalogue; TestItemsMatchCatalogue fails otherwise.

// Allowed in every region and body (keyword checked against the catalogue).
func (*Param) item()                 {}
func (*Param) globalItem()           {}
func (*Param) sharedNetworkItem()    {}
func (*Param) subnetItem()           {}
func (*Param) poolItem()             {}
func (*Param) groupItem()            {}
func (*Param) hostItem()             {}
func (*Param) classItem()            {}
func (*Param) subclassItem()         {}
func (*Param) keyItem()              {}
func (*Param) zoneItem()             {}
func (*Param) failoverPeerItem()     {}
func (*Param) execItem()             {}
func (*Param) switchItem()           {}
func (*Verbatim) item()              {}
func (*Verbatim) globalItem()        {}
func (*Verbatim) sharedNetworkItem() {}
func (*Verbatim) subnetItem()        {}
func (*Verbatim) poolItem()          {}
func (*Verbatim) groupItem()         {}
func (*Verbatim) hostItem()          {}
func (*Verbatim) classItem()         {}
func (*Verbatim) subclassItem()      {}
func (*Verbatim) keyItem()           {}
func (*Verbatim) zoneItem()          {}
func (*Verbatim) failoverPeerItem()  {}
func (*Verbatim) execItem()          {}
func (*Verbatim) switchItem()        {}

// Executable statements and bodies, options, permits, key and zone: every
// declaration region with statements, and executable and switch bodies.
func (*Option) item()              {}
func (*Option) globalItem()        {}
func (*Option) sharedNetworkItem() {}
func (*Option) subnetItem()        {}
func (*Option) poolItem()          {}
func (*Option) groupItem()         {}
func (*Option) hostItem()          {}
func (*Option) classItem()         {}
func (*Option) subclassItem()      {}
func (*Option) execItem()          {}
func (*Option) switchItem()        {}
func (*Permit) item()              {}
func (*Permit) globalItem()        {}
func (*Permit) sharedNetworkItem() {}
func (*Permit) subnetItem()        {}
func (*Permit) poolItem()          {}
func (*Permit) groupItem()         {}
func (*Permit) hostItem()          {}
func (*Permit) classItem()         {}
func (*Permit) subclassItem()      {}
func (*Permit) execItem()          {}
func (*Permit) switchItem()        {}
func (*Set) item()                 {}
func (*Set) globalItem()           {}
func (*Set) sharedNetworkItem()    {}
func (*Set) subnetItem()           {}
func (*Set) poolItem()             {}
func (*Set) groupItem()            {}
func (*Set) hostItem()             {}
func (*Set) classItem()            {}
func (*Set) subclassItem()         {}
func (*Set) execItem()             {}
func (*Set) switchItem()           {}
func (*Unset) item()               {}
func (*Unset) globalItem()         {}
func (*Unset) sharedNetworkItem()  {}
func (*Unset) subnetItem()         {}
func (*Unset) poolItem()           {}
func (*Unset) groupItem()          {}
func (*Unset) hostItem()           {}
func (*Unset) classItem()          {}
func (*Unset) subclassItem()       {}
func (*Unset) execItem()           {}
func (*Unset) switchItem()         {}
func (*Eval) item()                {}
func (*Eval) globalItem()          {}
func (*Eval) sharedNetworkItem()   {}
func (*Eval) subnetItem()          {}
func (*Eval) poolItem()            {}
func (*Eval) groupItem()           {}
func (*Eval) hostItem()            {}
func (*Eval) classItem()           {}
func (*Eval) subclassItem()        {}
func (*Eval) execItem()            {}
func (*Eval) switchItem()          {}
func (*Log) item()                 {}
func (*Log) globalItem()           {}
func (*Log) sharedNetworkItem()    {}
func (*Log) subnetItem()           {}
func (*Log) poolItem()             {}
func (*Log) groupItem()            {}
func (*Log) hostItem()             {}
func (*Log) classItem()            {}
func (*Log) subclassItem()         {}
func (*Log) execItem()             {}
func (*Log) switchItem()           {}
func (*Return) item()              {}
func (*Return) globalItem()        {}
func (*Return) sharedNetworkItem() {}
func (*Return) subnetItem()        {}
func (*Return) poolItem()          {}
func (*Return) groupItem()         {}
func (*Return) hostItem()          {}
func (*Return) classItem()         {}
func (*Return) subclassItem()      {}
func (*Return) execItem()          {}
func (*Return) switchItem()        {}
func (*Break) item()               {}
func (*Break) globalItem()         {}
func (*Break) sharedNetworkItem()  {}
func (*Break) subnetItem()         {}
func (*Break) poolItem()           {}
func (*Break) groupItem()          {}
func (*Break) hostItem()           {}
func (*Break) classItem()          {}
func (*Break) subclassItem()       {}
func (*Break) execItem()           {}
func (*Break) switchItem()         {}
func (*Add) item()                 {}
func (*Add) globalItem()           {}
func (*Add) sharedNetworkItem()    {}
func (*Add) subnetItem()           {}
func (*Add) poolItem()             {}
func (*Add) groupItem()            {}
func (*Add) hostItem()             {}
func (*Add) classItem()            {}
func (*Add) subclassItem()         {}
func (*Add) execItem()             {}
func (*Add) switchItem()           {}
func (*If) item()                  {}
func (*If) globalItem()            {}
func (*If) sharedNetworkItem()     {}
func (*If) subnetItem()            {}
func (*If) poolItem()              {}
func (*If) groupItem()             {}
func (*If) hostItem()              {}
func (*If) classItem()             {}
func (*If) subclassItem()          {}
func (*If) execItem()              {}
func (*If) switchItem()            {}
func (*Switch) item()              {}
func (*Switch) globalItem()        {}
func (*Switch) sharedNetworkItem() {}
func (*Switch) subnetItem()        {}
func (*Switch) poolItem()          {}
func (*Switch) groupItem()         {}
func (*Switch) hostItem()          {}
func (*Switch) classItem()         {}
func (*Switch) subclassItem()      {}
func (*Switch) execItem()          {}
func (*Switch) switchItem()        {}
func (*On) item()                  {}
func (*On) globalItem()            {}
func (*On) sharedNetworkItem()     {}
func (*On) subnetItem()            {}
func (*On) poolItem()              {}
func (*On) groupItem()             {}
func (*On) hostItem()              {}
func (*On) classItem()             {}
func (*On) subclassItem()          {}
func (*On) execItem()              {}
func (*On) switchItem()            {}
func (*Define) item()              {}
func (*Define) globalItem()        {}
func (*Define) sharedNetworkItem() {}
func (*Define) subnetItem()        {}
func (*Define) poolItem()          {}
func (*Define) groupItem()         {}
func (*Define) hostItem()          {}
func (*Define) classItem()         {}
func (*Define) subclassItem()      {}
func (*Define) execItem()          {}
func (*Define) switchItem()        {}
func (*Key) item()                 {}
func (*Key) globalItem()           {}
func (*Key) sharedNetworkItem()    {}
func (*Key) subnetItem()           {}
func (*Key) poolItem()             {}
func (*Key) groupItem()            {}
func (*Key) hostItem()             {}
func (*Key) classItem()            {}
func (*Key) subclassItem()         {}
func (*Key) execItem()             {}
func (*Key) switchItem()           {}
func (*Zone) item()                {}
func (*Zone) globalItem()          {}
func (*Zone) sharedNetworkItem()   {}
func (*Zone) subnetItem()          {}
func (*Zone) poolItem()            {}
func (*Zone) groupItem()           {}
func (*Zone) hostItem()            {}
func (*Zone) classItem()           {}
func (*Zone) subclassItem()        {}
func (*Zone) execItem()            {}
func (*Zone) switchItem()          {}

// Option definitions: declaration regions only (not executable bodies).
func (*OptionDefinition) item()              {}
func (*OptionDefinition) globalItem()        {}
func (*OptionDefinition) sharedNetworkItem() {}
func (*OptionDefinition) subnetItem()        {}
func (*OptionDefinition) poolItem()          {}
func (*OptionDefinition) groupItem()         {}
func (*OptionDefinition) hostItem()          {}
func (*OptionDefinition) classItem()         {}
func (*OptionDefinition) subclassItem()      {}
func (*OptionSpace) item()                   {}
func (*OptionSpace) globalItem()             {}
func (*OptionSpace) sharedNetworkItem()      {}
func (*OptionSpace) subnetItem()             {}
func (*OptionSpace) poolItem()               {}
func (*OptionSpace) groupItem()              {}
func (*OptionSpace) hostItem()               {}
func (*OptionSpace) classItem()              {}
func (*OptionSpace) subclassItem()           {}

// Region-specific items.
func (*FreeComment) item()               {}
func (*FreeComment) globalItem()         {}
func (*Range) item()                     {}
func (*Range) subnetItem()               {}
func (*Range) poolItem()                 {}
func (*Hardware) item()                  {}
func (*Hardware) hostItem()              {}
func (*FixedAddress) item()              {}
func (*FixedAddress) hostItem()          {}
func (*HostIdentifier) item()            {}
func (*HostIdentifier) hostItem()        {}
func (*ClassExpr) item()                 {}
func (*ClassExpr) classItem()            {}
func (*Case) item()                      {}
func (*Case) switchItem()                {}
func (*SwitchDefault) item()             {}
func (*SwitchDefault) switchItem()       {}
func (*SharedNetwork) item()             {}
func (*SharedNetwork) globalItem()       {}
func (*SharedNetwork) poolItem()         {}
func (*SharedNetwork) groupItem()        {}
func (*Subnet) item()                    {}
func (*Subnet) globalItem()              {}
func (*Subnet) sharedNetworkItem()       {}
func (*Subnet) poolItem()                {}
func (*Subnet) groupItem()               {}
func (*Pool) item()                      {}
func (*Pool) sharedNetworkItem()         {}
func (*Pool) subnetItem()                {}
func (*Group) item()                     {}
func (*Group) globalItem()               {}
func (*Group) sharedNetworkItem()        {}
func (*Group) subnetItem()               {}
func (*Group) poolItem()                 {}
func (*Group) groupItem()                {}
func (*Host) item()                      {}
func (*Host) globalItem()                {}
func (*Host) sharedNetworkItem()         {}
func (*Host) subnetItem()                {}
func (*Host) poolItem()                  {}
func (*Host) groupItem()                 {}
func (*Class) item()                     {}
func (*Class) globalItem()               {}
func (*Class) sharedNetworkItem()        {}
func (*Class) subnetItem()               {}
func (*Class) poolItem()                 {}
func (*Class) groupItem()                {}
func (*Class) hostItem()                 {}
func (*Subclass) item()                  {}
func (*Subclass) globalItem()            {}
func (*Subclass) sharedNetworkItem()     {}
func (*Subclass) subnetItem()            {}
func (*Subclass) poolItem()              {}
func (*Subclass) groupItem()             {}
func (*Subclass) hostItem()              {}
func (*FailoverPeer) item()              {}
func (*FailoverPeer) globalItem()        {}
func (*FailoverPeer) sharedNetworkItem() {}
