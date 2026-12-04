package model

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// Mooring IDs (leg-7a design §2, leg-7b design §2, leg-13a: every entity).
// Every entity (ids.go: KindOf) gets a stable id "<kind>=<uuid>", unique in
// the model by its uuid part: random when the entity is imported (FromFile)
// or created, then kept in the model JSON across revisions. The ID is
// Mooring's, not dhcpd's: the renderer writes it as a "# mooring-id:"
// marker in the entity's block (not for option spaces, option definitions
// or one-line subclasses), and the semantic diff (package equiv) ignores it
// (MooringOnly).
//
// Two paths keep an ID across a re-import:
//
//   - the marker: the import reads it back, and the render self-check
//     requires every marked entity to recover its id (IDsRecovered); the
//     draft's comment check copies ids by anchor path (MooringIDs) only
//     for the unmarked kinds;
//   - a reconcile stores the live file's fresh import, so it calls
//     CarryIDs with the base first: an entity keeps the base's ID by name,
//     else by content, else by anchor path.
//
// A model JSON from before these IDs decodes with IDs converted from the
// old ones or derived from each entity's anchor path (UnmarshalJSON): the
// same on every decode, and kept from the first revision stored after it.

// idFamily is one family of Mooring IDs, the entities of one kind: the word
// messages use for it (the kind), and id, which returns the ID field and
// name ("" for none) of an entity of the family (ok false for any other).
type idFamily struct {
	kind Kind
	id   func(it any) (id *string, name string, ok bool)
}

// families are the Mooring ID families, one per kind, in Kinds order.
var families = func() []idFamily {
	out := make([]idFamily, len(Kinds))
	for i, k := range Kinds {
		out[i] = idFamily{kind: k, id: func(it any) (*string, string, bool) {
			if kk, ok := KindOf(it); !ok || kk != k {
				return nil, "", false
			}
			id, name := entityID(it)
			return id, name, true
		}}
	}
	return out
}()

// entityID returns the ID field of entity it (a pointer for which KindOf is
// true) and the name that carries its ID across a re-import ("" for none).
func entityID(it any) (*string, string) {
	switch v := it.(type) {
	case *Host:
		return &v.ID, v.Name
	case *Subnet:
		return &v.ID, ""
	case *Pool:
		return &v.ID, ""
	case *SharedNetwork:
		return &v.ID, v.Name
	case *Group:
		return &v.ID, v.Name
	case *Class:
		return &v.ID, string(v.Name)
	case *Subclass:
		return &v.ID, ""
	case *Key:
		return &v.ID, v.Name
	case *Zone:
		return &v.ID, v.Name
	case *FailoverPeer:
		return &v.ID, string(v.Name)
	case *If:
		return &v.ID, ""
	case *Switch:
		return &v.ID, ""
	case *On:
		return &v.ID, ""
	case *Define:
		return &v.ID, v.Name
	case *OptionSpace:
		return &v.ID, v.Name
	case *OptionDefinition:
		space := v.Space
		if space == "" {
			space = "dhcp"
		}
		return &v.ID, space + "." + v.Name
	}
	return nil, ""
}

// idTypes are the struct types holding a Mooring ID in their ID field.
var idTypes = map[reflect.Type]bool{
	reflect.TypeFor[Host](): true, reflect.TypeFor[Subnet](): true, reflect.TypeFor[Pool](): true,
	reflect.TypeFor[SharedNetwork](): true, reflect.TypeFor[Group](): true, reflect.TypeFor[Class](): true,
	reflect.TypeFor[Subclass](): true, reflect.TypeFor[Key](): true, reflect.TypeFor[Zone](): true,
	reflect.TypeFor[FailoverPeer](): true, reflect.TypeFor[If](): true, reflect.TypeFor[Switch](): true,
	reflect.TypeFor[On](): true, reflect.TypeFor[Define](): true, reflect.TypeFor[OptionSpace](): true,
	reflect.TypeFor[OptionDefinition](): true,
}

// idKinds are the JSON kinds of idTypes (contentKey blanks their "id").
var idKinds = map[string]bool{
	"host": true, "subnet": true, "pool": true, "shared-network": true, "group": true, "class": true,
	"subclass": true, "key": true, "zone": true, "failover-peer": true, "if": true, "switch": true,
	"on": true, "define": true, "option-space": true, "option-definition": true,
}

// MooringOnly reports whether field name of struct type t is Mooring's own,
// never in dhcpd.conf: the ID of an entity. The semantic diff
// ignores such a field.
func MooringOnly(t reflect.Type, name string) bool { return name == "ID" && idTypes[t] }

// IDAt is an entity holding a Mooring ID, with its
// anchor path (as CommentAnchors spells it, e.g. "Global/If#0/Else/On#0")
// and its ID field.
type IDAt struct {
	Path string
	Item any
	ID   *string
}

// idAt is an item of one family with its anchor path, ID field and name.
type idAt struct {
	path string
	item any
	id   *string
	name string
}

// MooringIDs returns every entity of m at any depth, in model
// order, with its anchor path and ID field.
func MooringIDs(m *Model) []IDAt {
	var out []IDAt
	walkItems(m, func(it any, path string) {
		for _, f := range families {
			if id, _, ok := f.id(it); ok {
				out = append(out, IDAt{path, it, id})
			}
		}
	})
	return out
}

// walkItems calls visit with every item of m that is a pointer to a struct,
// at any depth (bodies, elsif and else branches), in model order, with its
// anchor path.
func walkItems(m *Model, visit func(it any, path string)) {
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		s := reflect.Indirect(v)
		if f := s.FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			seen := map[string]int{}
			for i := range f.Len() {
				it := f.Index(i).Elem()
				if it.Kind() != reflect.Pointer || it.IsNil() || it.Elem().Kind() != reflect.Struct {
					continue
				}
				seg := segment(it)
				p := fmt.Sprintf("%s/%s#%d", path, seg, seen[seg])
				seen[seg]++
				visit(it.Interface(), p)
				walk(it, p)
			}
		}
		if f := s.FieldByName("Elsifs"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				walk(f.Index(i), fmt.Sprintf("%s/Elsif#%d", path, i))
			}
		}
		if f := s.FieldByName("Else"); f.IsValid() && f.Kind() == reflect.Pointer && !f.IsNil() {
			walk(f, path+"/Else")
		}
	}
	if m != nil && m.Global != nil {
		walk(reflect.ValueOf(m.Global), "Global")
	}
}

// of returns the items of m in family f, in model order.
func (f idFamily) of(m *Model) []idAt {
	var out []idAt
	walkItems(m, func(it any, path string) {
		if id, name, ok := f.id(it); ok {
			out = append(out, idAt{path, it, id, name})
		}
	})
	return out
}

// valid reports whether id has the form of an ID of family f.
func (f idFamily) valid(id string) bool {
	k, ok := ParseID(id)
	return ok && k == f.kind
}

// fresh returns a new ID of family f whose uuid part taken does not hold.
func (f idFamily) fresh(taken map[string]bool) string {
	for {
		if id := NewID(f.kind); !taken[uuidPart(id)] {
			return id
		}
	}
}

// takenIDs is the set of the uuid parts of the non-empty IDs of every
// family of m.
func takenIDs(m *Model) map[string]bool {
	out := map[string]bool{}
	for _, x := range MooringIDs(m) {
		if *x.ID != "" {
			out[uuidPart(*x.ID)] = true
		}
	}
	return out
}

// AssignIDs gives each entity of m without an ID a new random one, unique
// in m. Entities that have one keep it.
func (m *Model) AssignIDs() {
	taken := takenIDs(m)
	for _, f := range families {
		for _, x := range f.of(m) {
			if *x.id == "" {
				*x.id = f.fresh(taken)
				taken[uuidPart(*x.id)] = true
			}
		}
	}
}

// Identity is the outcome of CarryIDs for one entity of the model.
type Identity struct {
	ID      string
	Kind    Kind
	Path    string
	Outcome string // IdentityKept, IdentityMatched or IdentityNew
}

// The outcomes of an Identity.
const (
	IdentityKept    = "kept"    // the id came from a marker in the file
	IdentityMatched = "matched" // the id came from a base entity
	IdentityNew     = "new"     // the entity keeps its own id or got a fresh one
)

// CarryIDs gives the entities of m (a fresh import, e.g. of the live file
// at reconcile) the IDs of base's, so a re-import of an unchanged entity
// keeps its ID. An entity whose id is in marked (read from the file's
// markers) keeps it; the base entity with that id is not matched again.
// For the others, each base ID goes to at most one entity of its family,
// in passes, each pairing in model order (the k-th unmatched entity of m
// with the k-th unclaimed base entity of the same key):
//
//  1. an entity with a natural key (a name, a subnet's network, a pool's
//     ranges, a subclass's class and data) matches by it;
//  2. any other match is by content: the entity's model JSON with every
//     Mooring ID inside it blanked and comments dropped (contentKey), so an
//     entity inserted before an anonymous sibling shifts nothing;
//  3. what is left matches by anchor path (same enclosing regions and
//     branches, same ordinal), so an entity whose body changed in place
//     keeps its ID;
//  4. anything still unmatched keeps its own ID, or gets a new random one
//     when it has none or it collides with a carried one.
//
// It returns one Identity per entity of m, in model order.
//
// Limit: an entity whose body changes while another of its kind is inserted
// ahead of it, in one reconcile, fails passes 2 and 3 and gets a new ID.
func (m *Model) CarryIDs(base *Model, marked map[string]bool) []Identity {
	taken := map[string]bool{}
	outcome := map[*string]string{}
	for _, f := range families {
		for _, x := range f.of(m) {
			if marked[*x.id] && f.valid(*x.id) && !taken[uuidPart(*x.id)] {
				taken[uuidPart(*x.id)] = true
				outcome[x.id] = IdentityKept
			}
		}
	}
	for _, f := range families {
		f.carry(m, base, taken, outcome)
	}
	var out []Identity
	for _, x := range MooringIDs(m) {
		k, _ := KindOf(x.Item)
		out = append(out, Identity{ID: *x.ID, Kind: k, Path: x.Path, Outcome: outcome[x.ID]})
	}
	return out
}

// carry is CarryIDs for family f; taken holds the uuid parts carried so far,
// across families, and outcome the outcome by id field (kept ones are set).
func (f idFamily) carry(m, base *Model, taken map[string]bool, outcome map[*string]string) {
	bs, xs := f.of(base), f.of(m)
	claimed := make([]bool, len(bs))
	carried := make([]bool, len(xs))
	for i, x := range xs {
		carried[i] = outcome[x.id] == IdentityKept
	}
	pass := func(key func(idAt) (string, bool)) {
		free := map[string][]int{}
		for j, b := range bs {
			if k, ok := key(b); ok && !claimed[j] && *b.id != "" {
				free[k] = append(free[k], j)
			}
		}
		for i, x := range xs {
			k, ok := key(x)
			if carried[i] || !ok || len(free[k]) == 0 {
				continue
			}
			j := free[k][0]
			free[k] = free[k][1:]
			if taken[uuidPart(*bs[j].id)] {
				continue
			}
			*x.id, carried[i], claimed[j] = *bs[j].id, true, true
			taken[uuidPart(*x.id)] = true
			outcome[x.id] = IdentityMatched
		}
	}
	pass(func(x idAt) (string, bool) { k := naturalKey(x.item, x.name); return k, k != "" })
	pass(func(x idAt) (string, bool) { k, err := contentKey(x.item); return k, err == nil })
	pass(func(x idAt) (string, bool) { return x.path, true })
	for i, x := range xs {
		if carried[i] {
			continue
		}
		if *x.id == "" || taken[uuidPart(*x.id)] || !f.valid(*x.id) {
			*x.id = f.fresh(taken)
		}
		taken[uuidPart(*x.id)] = true
		outcome[x.id] = IdentityNew
	}
}

// contentKey is an item's content fingerprint for CarryIDs: its model JSON
// (secrets included: it is compared, never shown) without comments and
// with every Mooring ID blanked, its own and its nested items'.
func contentKey(it any) (string, error) {
	b, err := MarshalItem(it)
	if err != nil {
		return "", err
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		return "", err
	}
	var strip func(any)
	strip = func(x any) {
		switch v := x.(type) {
		case map[string]any:
			delete(v, "comments")
			if k, ok := v["kind"].(string); ok && idKinds[k] {
				delete(v, "id")
			}
			for _, y := range v {
				strip(y)
			}
		case []any:
			for _, y := range v {
				strip(y)
			}
		}
	}
	strip(x)
	out, err := json.Marshal(x) // map keys sorted: a canonical form
	return string(out), err
}

// legacyID is the form of a group or block id before entity ids: "g-" or
// "b-" and 8 lower-case hex digits.
var legacyID = regexp.MustCompile(`^[gb]-[0-9a-f]{8}$`)

// convertLegacyIDs replaces each old-form group, if, switch and on id (a
// model of version 1 or 2) by the id derived from it, so it is the same on
// every decode.
func (m *Model) convertLegacyIDs() {
	walkItems(m, func(it any, _ string) {
		switch it.(type) {
		case *Group, *If, *Switch, *On, *Define:
		default:
			return
		}
		k, _ := KindOf(it)
		id, _ := entityID(it)
		if legacyID.MatchString(*id) {
			*id = DerivedID(k, "legacy\x00"+*id)
		}
	})
}

// naturalKey is the key that identifies entity it among its siblings
// ("" for none): what its derived id is seeded from.
func naturalKey(it any, name string) string {
	switch v := it.(type) {
	case *Subnet:
		return v.Network.String() + "/" + v.Netmask.String()
	case *Pool:
		var rs []string
		for _, b := range v.Body {
			if r, ok := b.(*Range); ok {
				s := r.Low.String()
				if r.High.IsValid() {
					s += "-" + r.High.String()
				}
				rs = append(rs, s)
			}
		}
		return strings.Join(rs, ",")
	case *Subclass:
		if v.Data == nil {
			return ""
		}
		return string(v.Class) + "\x00" + v.Data.Canonical()
	}
	return name
}

// fillIDs gives each entity of m without an ID a derived one, the same on
// every call for the same model: seeded by its parent entity's id and its
// natural key (name, network, ranges), else by its anchor path. Entities
// are filled in model order, so a parent has its id before its children.
func (m *Model) fillIDs() {
	taken := takenIDs(m)
	ids := map[string]*string{} // anchor path -> id of the entity there
	walkItems(m, func(it any, path string) {
		if _, ok := KindOf(it); !ok {
			return
		}
		id, name := entityID(it)
		ids[path] = id
		if *id != "" {
			return
		}
		k, _ := KindOf(it)
		var seed string
		if key := naturalKey(it, name); key != "" {
			parent := ""
			for p := path; ; {
				i := strings.LastIndex(p, "/")
				if i < 0 {
					break
				}
				p = p[:i]
				if pid, ok := ids[p]; ok {
					parent = *pid
					break
				}
			}
			seed = parent + "\x00key\x00" + key
		} else {
			seed = "path\x00" + path
		}
		cand := DerivedID(k, seed)
		for n := 1; taken[uuidPart(cand)]; n++ {
			cand = DerivedID(k, seed+"\x00"+strconv.Itoa(n))
		}
		*id = cand
		taken[uuidPart(cand)] = true
	})
}

// checkIDs refuses a malformed ID, or a uuid part repeated in m (across
// kinds); an empty ID is allowed (an entity not yet given one).
func checkIDs(m *Model) error {
	seen := map[string]bool{}
	for _, f := range families {
		for _, x := range f.of(m) {
			id := *x.id
			if id == "" {
				continue
			}
			if !f.valid(id) {
				return fmt.Errorf("model: %s: malformed %s id", x.path, f.kind)
			}
			if seen[uuidPart(id)] {
				return fmt.Errorf("model: %s: repeated id %s", x.path, uuidPart(id))
			}
			seen[uuidPart(id)] = true
		}
	}
	return nil
}
