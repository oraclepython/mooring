package model

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
)

// Mooring IDs (leg-7a design §2, leg-7b design §2). Every group and every
// block (If, Switch, On, Define) gets a stable Mooring ID, a family prefix
// ("g-" for a group, "b-" for a block) and 8 lower-case hex digits, unique
// in the model: random when the item is imported (FromFile) or created,
// then kept in the model JSON across revisions. The ID is Mooring's, not
// dhcpd's: the renderer never writes it and the semantic diff (package
// equiv) ignores it (MooringOnly).
//
// Two paths keep an ID across a re-import:
//
//   - the render self-check only compares the re-imported model (the
//     stored model is the one rendered), so its IDs never reach storage;
//     the draft's comment check copies them by anchor path (MooringIDs);
//   - a reconcile stores the live file's fresh import, so it calls
//     CarryIDs with the base first: an item keeps the base's ID by name,
//     else by content, else by anchor path.
//
// A model JSON from before these IDs decodes with IDs derived from each
// item's anchor path (UnmarshalJSON): the same on every decode, and kept
// from the first revision stored after it.

// idHex is the number of hex digits of a Mooring ID after its prefix.
const idHex = 8

// idFamily is one family of Mooring IDs: its prefix, the word messages use
// for it, and id, which returns the ID field and name ("" for none) of an
// item of the family (ok false for any other item).
type idFamily struct {
	prefix, what string
	id           func(it any) (id *string, name string, ok bool)
}

// families are the Mooring ID families, groups first.
var families = []idFamily{groupFamily, blockFamily}

// idTypes are the struct types holding a Mooring ID in their ID field.
var idTypes = map[reflect.Type]bool{
	reflect.TypeFor[Group](): true, reflect.TypeFor[If](): true, reflect.TypeFor[Switch](): true,
	reflect.TypeFor[On](): true, reflect.TypeFor[Define](): true,
}

// idKinds are the JSON kinds of idTypes (contentKey blanks their "id").
var idKinds = map[string]bool{"group": true, "if": true, "switch": true, "on": true, "define": true}

// MooringOnly reports whether field name of struct type t is Mooring's own,
// never in dhcpd.conf: the ID of a group or block. The semantic diff
// ignores such a field.
func MooringOnly(t reflect.Type, name string) bool { return name == "ID" && idTypes[t] }

// IDAt is an item holding a Mooring ID (a group or a block), with its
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

// MooringIDs returns every group and block of m at any depth, in model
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
	if len(id) != len(f.prefix)+idHex || id[:len(f.prefix)] != f.prefix {
		return false
	}
	for _, c := range id[len(f.prefix):] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// fresh returns a random ID of family f that taken does not hold.
func (f idFamily) fresh(taken map[string]bool) string {
	for {
		var b [idHex / 2]byte
		_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
		if id := f.prefix + hex.EncodeToString(b[:]); !taken[id] {
			return id
		}
	}
}

// idsIn is the set of the non-empty IDs of xs.
func idsIn(xs []idAt) map[string]bool {
	out := map[string]bool{}
	for _, x := range xs {
		if *x.id != "" {
			out[*x.id] = true
		}
	}
	return out
}

// AssignIDs gives each group and block of m without an ID a new random
// one, unique in m. Items that have one keep it.
func (m *Model) AssignIDs() {
	for _, f := range families {
		xs := f.of(m)
		taken := idsIn(xs)
		for _, x := range xs {
			if *x.id == "" {
				*x.id = f.fresh(taken)
				taken[*x.id] = true
			}
		}
	}
}

// CarryIDs gives the groups and blocks of m (a fresh import, e.g. of the
// live file at reconcile) the IDs of base's, so a re-import of an unchanged
// item keeps its ID. Each base ID goes to at most one item of its family,
// in passes, each pairing in model order (the k-th unmatched item of m with
// the k-th unclaimed base item of the same key):
//
//  1. a named item (a group with a name, a define) matches by name;
//  2. any other match is by content: the item's model JSON with every
//     Mooring ID inside it blanked and comments dropped (contentKey), so an
//     item inserted before an anonymous sibling shifts nothing;
//  3. what is left matches by anchor path (same enclosing regions and
//     branches, same ordinal), so an item whose body changed in place keeps
//     its ID;
//  4. anything still unmatched keeps its own ID, or gets a new random one
//     when it has none or it collides with a carried one.
//
// Limit: an item whose body changes while another of its kind is inserted
// ahead of it, in one reconcile, fails passes 2 and 3 and gets a new ID.
func (m *Model) CarryIDs(base *Model) {
	for _, f := range families {
		f.carry(m, base)
	}
}

// carry is CarryIDs for family f.
func (f idFamily) carry(m, base *Model) {
	bs, xs := f.of(base), f.of(m)
	claimed := make([]bool, len(bs))
	carried := make([]bool, len(xs))
	taken := map[string]bool{}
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
			if taken[*bs[j].id] {
				continue
			}
			*x.id, carried[i], claimed[j] = *bs[j].id, true, true
			taken[*x.id] = true
		}
	}
	pass(func(x idAt) (string, bool) { return x.name, x.name != "" })
	pass(func(x idAt) (string, bool) { k, err := contentKey(x.item); return k, err == nil })
	pass(func(x idAt) (string, bool) { return x.path, true })
	for i, x := range xs {
		if carried[i] {
			continue
		}
		if *x.id == "" || taken[*x.id] || !f.valid(*x.id) {
			*x.id = f.fresh(taken)
		}
		taken[*x.id] = true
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

// fillIDs gives each group and block of m without an ID one derived from
// its anchor path: the same on every call for the same model.
func (m *Model) fillIDs() {
	for _, f := range families {
		xs := f.of(m)
		taken := idsIn(xs)
		for _, x := range xs {
			if *x.id != "" {
				continue
			}
			for n := 0; ; n++ {
				sum := sha256.Sum256([]byte("mooring " + f.what + " id\x00" + x.path + "\x00" + strconv.Itoa(n)))
				if id := f.prefix + hex.EncodeToString(sum[:idHex/2]); !taken[id] {
					*x.id = id
					taken[id] = true
					break
				}
			}
		}
	}
}

// checkIDs refuses a malformed or repeated group or block ID; an empty one
// is allowed (an item not yet given one).
func checkIDs(m *Model) error {
	for _, f := range families {
		seen := map[string]bool{}
		for _, x := range f.of(m) {
			id := *x.id
			if id == "" {
				continue
			}
			if !f.valid(id) {
				return fmt.Errorf("model: %s: malformed %s id", x.path, f.what)
			}
			if seen[id] {
				return fmt.Errorf("model: %s: repeated %s id %s", x.path, f.what, id)
			}
			seen[id] = true
		}
	}
	return nil
}
