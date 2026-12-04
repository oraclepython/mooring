// Package model is Mooring's typed, region-shaped model of a dhcpd.conf
// (architecture §5.4; leg-5a design §1). Import fills it from the CST, the
// renderer writes dhcpd.conf from it, the semantic diff compares two of
// them, and later legs store it as JSON and edit it through the API.
//
// Shape:
//
//   - One Go type per region (Global, SharedNetwork, Subnet, Pool, Group,
//     Host, Class, Subclass, Key, Zone, FailoverPeer) with typed identity
//     fields and an ordered Body of that region's item interface
//     (GlobalItem, HostItem, ...). Each interface has an unexported marker
//     method, implemented only by the item types the catalogue allows in
//     that region, so a Range in a Host cannot be built or decoded.
//   - Executable bodies (If with Elsif and Else, Switch, On, Define) hold
//     []ExecItem: dhcpd's executable statements. A Switch body holds
//     []SwitchItem, which adds the Case and SwitchDefault labels. An
//     executable body also takes the restrictions of the region it sits in
//     (an option or permit allowed there); that intersection is not
//     multiplied into types: the import and the checker enforce it.
//   - Param and Permit are generic: one type each for the many
//     keyword-plus-arguments statements (parameters, simple declarations,
//     and the substatements of key, zone, failover peer, host and class).
//     Their keyword is checked against the catalogue for the region, as
//     architecture §5.4 says; the model's keyword tables (ParamKeywords,
//     PermitKeywords) hold exactly the keywords Mooring accepts somewhere.
//   - Verbatim keeps a statement that dhcpd accepts but the checker
//     reports (ns10's ddns-txt lines), word for word.
//   - Comments are anchored (comments.go): each region and item has a
//     Comments field; free comments are FreeComment items in Global's body.
//
// The model carries no source positions: import stores expressions through
// PositionFree, and the JSON does not hold them. Nothing in it that
// reaches an error or finding carries source text or secrets: decode
// errors name only the JSON path, and Secret values print as Redacted.
package model

import (
	"bytes"
	"encoding/json"
	"net/netip"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// ModelVersion is the version of the model JSON (architecture §6.3).
// Decoding also reads versions 1 and 2, whose entities have no ids (or the
// old g-/b- ones): they decode with derived ids (mooringid.go); only
// ModelVersion is written.
const ModelVersion = 3

// Model is one dhcpd.conf: its version and its top-level region.
type Model struct {
	Version int
	Global  *Global
	// Profiles holds each site profile's own data by profile name
	// (architecture §5.7). The core stores and copies it and never
	// interprets it; it is not rendered.
	Profiles map[string]json.RawMessage
}

// ProfilesEqual reports whether m and o hold the same profile names with
// byte-equal compacted JSON values. A nil and an empty map are equal.
func (m *Model) ProfilesEqual(o *Model) bool {
	if len(m.Profiles) != len(o.Profiles) {
		return false
	}
	for k, a := range m.Profiles {
		b, ok := o.Profiles[k]
		if !ok || compactJSON(a) != compactJSON(b) {
			return false
		}
	}
	return true
}

func compactJSON(r json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, r) != nil {
		return string(r)
	}
	return buf.String()
}

// Global is the top level of the file.
type Global struct {
	Comments []Comment
	Body     []GlobalItem
}

// SharedNetwork is a shared-network block.
type SharedNetwork struct {
	ID       string // the entity id (ids.go), never rendered
	Name     string
	Comments []Comment
	Body     []SharedNetworkItem
}

// Subnet is a subnet block, identified by its network and netmask.
type Subnet struct {
	ID       string // the entity id (ids.go), never rendered
	Network  netip.Addr
	Netmask  netip.Addr
	Comments []Comment
	Body     []SubnetItem
}

// Pool is a pool block. It has no name; its ranges identify it.
type Pool struct {
	ID       string // the entity id (ids.go), never rendered
	Comments []Comment
	Body     []PoolItem
}

// Group is a group block; Name is empty for an anonymous group. ID is
// Mooring's stable identifier of the group (groupid.go): kept in the model
// JSON, never rendered into dhcpd.conf and ignored by the semantic diff.
type Group struct {
	ID       string
	Name     string
	Comments []Comment
	Body     []GroupItem
}

// Host is a host block.
type Host struct {
	ID       string // the entity id (ids.go), never rendered
	Name     string
	Comments []Comment
	Body     []HostItem
}

// Class is a class block. Keyword is "class", "vendor-class" or
// "user-class" (dhcpd treats them alike; the spelling is kept).
type Class struct {
	ID       string // the entity id (ids.go), never rendered
	Keyword  string
	Name     Text
	Comments []Comment
	Body     []ClassItem
}

// Subclass is a subclass of Class with its match data (Text or HexData). A
// subclass with an empty Body renders as the statement form
// ("subclass "c" data;"); dhcpd gives both forms the same meaning.
type Subclass struct {
	ID       string // the entity id (ids.go), never rendered
	Class    Text
	Data     Value
	Comments []Comment
	Body     []SubclassItem
}

// Key is a TSIG key block; its algorithm and secret are Params of its body.
type Key struct {
	ID       string // the entity id (ids.go), never rendered
	Name     string
	Comments []Comment
	Body     []KeyItem
}

// Zone is a DNS zone block (primary, secondary, key).
type Zone struct {
	ID       string // the entity id (ids.go), never rendered
	Name     string
	Comments []Comment
	Body     []ZoneItem
}

// FailoverPeer is a "failover peer" block.
type FailoverPeer struct {
	ID       string // the entity id (ids.go), never rendered
	Name     Text
	Comments []Comment
	Body     []FailoverPeerItem
}

// If is an if block with its elsif and else branches.
type If struct {
	ID       string // the block ID (blockid.go), never rendered
	Cond     expr.Node
	Comments []Comment
	Body     []ExecItem
	Elsifs   []*Elsif
	Else     *Else
}

// Elsif is one elsif branch of an If.
type Elsif struct {
	Cond     expr.Node
	Comments []Comment
	Body     []ExecItem
}

// Else is the else branch of an If.
type Else struct {
	Comments []Comment
	Body     []ExecItem
}

// Switch is a switch block. Its body is the statements and labels in
// order, as dhcpd runs them: from the first matching Case (or the
// SwitchDefault) to the next Break.
type Switch struct {
	ID       string // the block ID (blockid.go), never rendered
	Expr     expr.Node
	Comments []Comment
	Body     []SwitchItem
}

// Case is a "case value:" label of a Switch.
type Case struct {
	Value    expr.Node
	Comments []Comment
}

// SwitchDefault is the "default:" label of a Switch.
type SwitchDefault struct {
	Comments []Comment
}

// On is an "on events { ... }" block; Events are commit, release and
// expiry, in source order.
type On struct {
	ID       string // the block ID (blockid.go), never rendered
	Events   []string
	Comments []Comment
	Body     []ExecItem
}

// Define is a function definition "define name(params) { ... }".
type Define struct {
	ID       string // the block ID (blockid.go), never rendered
	Name     string
	Params   []string
	Comments []Comment
	Body     []ExecItem
}

// PositionFree returns a copy of expression n with every position zeroed:
// the form the model stores, so that equal expressions are DeepEqual
// whatever their place in the source. n is not changed.
func PositionFree(n expr.Node) expr.Node {
	switch n := n.(type) {
	case *expr.Call:
		c := *n
		c.P = pos.Pos{}
		if n.Args != nil {
			c.Args = make([]expr.Node, len(n.Args))
			for i, a := range n.Args {
				c.Args[i] = PositionFree(a)
			}
		}
		return &c
	case *expr.Binary:
		return &expr.Binary{Op: n.Op, L: PositionFree(n.L), R: PositionFree(n.R)}
	case *expr.Not:
		return &expr.Not{X: PositionFree(n.X)}
	case *expr.Paren:
		return &expr.Paren{X: PositionFree(n.X)}
	case *expr.Literal:
		c := *n
		c.P = pos.Pos{}
		c.Bytes = slices.Clone(n.Bytes)
		return &c
	case *expr.OptionRef:
		return &expr.OptionRef{Space: n.Space, Name: n.Name}
	case *expr.VarRef:
		return &expr.VarRef{Name: n.Name}
	}
	return n
}
