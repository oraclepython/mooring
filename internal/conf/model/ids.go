package model

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// Entity ids (leg 13a design §5.1): every entity of the model has a
// synthetic key of the form "<kind>=<uuid>", a lower-case UUID; the uuid
// part never repeats in a model, across kinds. The id is Mooring's, never
// rendered into dhcpd.conf by itself (MooringOnly); the mechanism that
// assigns and carries it is in mooringid.go.

// Kind is the kind of an entity, the part of its id before "=".
type Kind string

// The entity kinds.
const (
	KindHost          Kind = "host"
	KindSubnet        Kind = "subnet"
	KindPool          Kind = "pool"
	KindSharedNetwork Kind = "shared-network"
	KindGroup         Kind = "group"
	KindClass         Kind = "class"
	KindSubclass      Kind = "subclass"
	KindKey           Kind = "key"
	KindZone          Kind = "zone"
	KindFailoverPeer  Kind = "failover-peer"
	KindIf            Kind = "if"
	KindSwitch        Kind = "switch"
	KindOn            Kind = "on"
	KindDefine        Kind = "define"
	KindOptionSpace   Kind = "option-space"
	KindOptionDef     Kind = "option-def"
)

// KindLease is the kind of a lease id (leg 9b). Leases are not config
// entities: it is not in Kinds, so markers, POST /v1/ids and ParseID refuse it.
const KindLease Kind = "lease"

// Kinds lists every kind.
var Kinds = []Kind{
	KindHost, KindSubnet, KindPool, KindSharedNetwork, KindGroup, KindClass, KindSubclass,
	KindKey, KindZone, KindFailoverPeer, KindIf, KindSwitch, KindOn, KindDefine,
	KindOptionSpace, KindOptionDef,
}

var uuidForm = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// NewID returns a new random id of kind k (a UUIDv7).
func NewID(k Kind) string { return string(k) + "=" + uuid.Must(uuid.NewV7()).String() }

// NewLeaseID returns a new lease id.
func NewLeaseID() string { return NewID(KindLease) }

// IsLeaseID reports whether id is "lease=" and a lower-case uuid.
func IsLeaseID(id string) bool {
	rest, ok := strings.CutPrefix(id, "lease=")
	return ok && uuidForm.MatchString(rest)
}

// ParseID returns the kind of id, and whether id has the form of an id: a
// known kind, "=", and a lower-case uuid.
func ParseID(id string) (Kind, bool) {
	ks, rest, ok := strings.Cut(id, "=")
	if !ok || !uuidForm.MatchString(rest) {
		return "", false
	}
	for _, k := range Kinds {
		if string(k) == ks {
			return k, true
		}
	}
	return "", false
}

// DerivedID returns an id of kind k derived from seed: the same on every
// call (a UUID of version 8, RFC 9562).
func DerivedID(k Kind, seed string) string {
	sum := sha256.Sum256([]byte("mooring id\x00" + string(k) + "\x00" + seed))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%s=%x-%x-%x-%x-%x", k, b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// uuidPart is the part of id after the first "=".
func uuidPart(id string) string {
	_, rest, _ := strings.Cut(id, "=")
	return rest
}

// KindOf returns the kind of entity it (a pointer to its struct), ok false
// for anything that is not an entity with an id.
func KindOf(it any) (Kind, bool) {
	switch it.(type) {
	case *Host:
		return KindHost, true
	case *Subnet:
		return KindSubnet, true
	case *Pool:
		return KindPool, true
	case *SharedNetwork:
		return KindSharedNetwork, true
	case *Group:
		return KindGroup, true
	case *Class:
		return KindClass, true
	case *Subclass:
		return KindSubclass, true
	case *Key:
		return KindKey, true
	case *Zone:
		return KindZone, true
	case *FailoverPeer:
		return KindFailoverPeer, true
	case *If:
		return KindIf, true
	case *Switch:
		return KindSwitch, true
	case *On:
		return KindOn, true
	case *Define:
		return KindDefine, true
	case *OptionSpace:
		return KindOptionSpace, true
	case *OptionDefinition:
		return KindOptionDef, true
	}
	return "", false
}

// FindByID returns the entity of m whose ID is exactly id, and its anchor
// path.
func FindByID(m *Model, id string) (it any, path string, ok bool) {
	for _, e := range MooringIDs(m) {
		if e.ID != nil && *e.ID == id {
			return e.Item, e.Path, true
		}
	}
	return nil, "", false
}

// IDTaken reports whether the uuid part of id is the uuid part of the ID of
// any entity of m, of any kind.
func IDTaken(m *Model, id string) bool { return takenIDs(m)[uuidPart(id)] }

// PoolRangeKey is the key of the range low-high: "low-high", with a single
// address (high not valid) written "low-low".
func PoolRangeKey(low, high netip.Addr) string {
	if !high.IsValid() {
		high = low
	}
	return low.String() + "-" + high.String()
}

// PoolKey is a pool's natural key below its subnet: its first range,
// "low-high" ("low-low" for a single address); "" for a pool without one.
func PoolKey(p *Pool) string {
	for _, it := range p.Body {
		if r, ok := it.(*Range); ok {
			return PoolRangeKey(r.Low, r.High)
		}
	}
	return ""
}

// NameByID returns the name of the entity of m with the given id; ok is
// false when there is none or it has no name. A subnet's name is its key
// (SubnetKey), a pool's its first range (PoolKey), a subclass's its data.
func NameByID(m *Model, id string) (string, bool) {
	it, _, found := FindByID(m, id)
	if !found {
		return "", false
	}
	switch v := it.(type) {
	case *Subnet:
		return SubnetKey(v), true
	case *Pool:
		if k := PoolKey(v); k != "" {
			return k, true
		}
		return "", false
	case *Subclass:
		// A subclass has no name; its data (as the API shows it) stands for it.
		if v.Data != nil {
			return v.Data.Canonical(), true
		}
		return "", false
	}
	if _, name := entityID(it); name != "" {
		return name, true
	}
	return "", false
}
