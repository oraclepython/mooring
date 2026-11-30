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

// Group IDs (leg-7a design §2). Every group gets a stable Mooring ID,
// "g-" and 8 lower-case hex digits, unique in the model: random when the
// group is imported (FromFile) or created, then kept in the model JSON
// across revisions. The ID is Mooring's, not dhcpd's: the renderer never
// writes it and the semantic diff (package equiv) ignores it.
//
// Two paths keep an ID across a re-import:
//
//   - the render self-check only compares the re-imported model (the
//     stored model is the one rendered), so its IDs never reach storage;
//   - a reconcile stores the live file's fresh import, so it calls
//     CarryGroupIDs with the base first: a group keeps the base's ID by
//     name, else by content, else by anchor path.
//
// A model JSON from before group IDs decodes with IDs derived from each
// group's anchor path (UnmarshalJSON): the same on every decode, and kept
// from the first revision stored after it.

// groupIDHex is the number of hex digits of a group ID after "g-".
const groupIDHex = 8

// GroupAt is a group of a model with its anchor path (as CommentAnchors
// spells it, e.g. "Global/SharedNetwork(sn)#0/Group#1").
type GroupAt struct {
	Path  string
	Group *Group
}

// Groups returns every group of m at any depth, in model order, with its
// anchor path.
func Groups(m *Model) []GroupAt {
	var out []GroupAt
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		f := reflect.Indirect(v).FieldByName("Body")
		if !f.IsValid() || f.Kind() != reflect.Slice {
			return
		}
		seen := map[string]int{}
		for i := range f.Len() {
			it := f.Index(i).Elem()
			if it.Kind() != reflect.Pointer || it.Elem().Kind() != reflect.Struct {
				continue
			}
			seg := segment(it)
			p := fmt.Sprintf("%s/%s#%d", path, seg, seen[seg])
			seen[seg]++
			if g, ok := it.Interface().(*Group); ok {
				out = append(out, GroupAt{p, g})
			}
			walk(it, p)
		}
	}
	if m != nil && m.Global != nil {
		walk(reflect.ValueOf(m.Global), "Global")
	}
	return out
}

// ValidGroupID reports whether id has the form of a group ID: "g-" and 8
// lower-case hex digits.
func ValidGroupID(id string) bool {
	if len(id) != 2+groupIDHex || id[:2] != "g-" {
		return false
	}
	for _, c := range id[2:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// NewGroupID returns a random group ID that taken does not hold.
func NewGroupID(taken map[string]bool) string {
	for {
		var b [groupIDHex / 2]byte
		_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
		if id := "g-" + hex.EncodeToString(b[:]); !taken[id] {
			return id
		}
	}
}

// groupIDsIn is the set of the non-empty IDs of gs.
func groupIDsIn(gs []GroupAt) map[string]bool {
	out := map[string]bool{}
	for _, g := range gs {
		if g.Group.ID != "" {
			out[g.Group.ID] = true
		}
	}
	return out
}

// AssignGroupIDs gives each group of m without an ID a new random one,
// unique in m. Groups that have one keep it.
func (m *Model) AssignGroupIDs() {
	gs := Groups(m)
	taken := groupIDsIn(gs)
	for _, g := range gs {
		if g.Group.ID == "" {
			g.Group.ID = NewGroupID(taken)
			taken[g.Group.ID] = true
		}
	}
}

// CarryGroupIDs gives the groups of m (a fresh import, e.g. of the live
// file at reconcile) the IDs of base's groups, so a re-import of an
// unchanged group keeps its ID. Each base ID goes to at most one group, in
// passes, each pairing in model order (the k-th unmatched group of m with
// the k-th unclaimed base group of the same key):
//
//  1. a named group matches by name;
//  2. any other match is by content: the group's model JSON with every
//     group ID inside it blanked and comments dropped (contentKey), so a
//     group inserted before an anonymous sibling shifts nothing;
//  3. what is left matches by anchor path (same enclosing regions, same
//     ordinal), so a group whose body changed in place keeps its ID;
//  4. anything still unmatched keeps its own ID, or gets a new random one
//     when it has none or it collides with a carried one.
//
// Limit: a group whose body changes while another group is inserted ahead
// of it, in one reconcile, fails passes 2 and 3 and gets a new ID.
func (m *Model) CarryGroupIDs(base *Model) {
	bs, gs := Groups(base), Groups(m)
	claimed := make([]bool, len(bs))
	carried := make([]bool, len(gs))
	taken := map[string]bool{}
	pass := func(key func(GroupAt) (string, bool)) {
		free := map[string][]int{}
		for j, b := range bs {
			if k, ok := key(b); ok && !claimed[j] && b.Group.ID != "" {
				free[k] = append(free[k], j)
			}
		}
		for i, g := range gs {
			k, ok := key(g)
			if carried[i] || !ok || len(free[k]) == 0 {
				continue
			}
			j := free[k][0]
			free[k] = free[k][1:]
			if taken[bs[j].Group.ID] {
				continue
			}
			g.Group.ID, carried[i], claimed[j] = bs[j].Group.ID, true, true
			taken[g.Group.ID] = true
		}
	}
	pass(func(g GroupAt) (string, bool) { return g.Group.Name, g.Group.Name != "" })
	pass(func(g GroupAt) (string, bool) { k, err := contentKey(g.Group); return k, err == nil })
	pass(func(g GroupAt) (string, bool) { return g.Path, true })
	for i, g := range gs {
		if carried[i] {
			continue
		}
		if g.Group.ID == "" || taken[g.Group.ID] || !ValidGroupID(g.Group.ID) {
			g.Group.ID = NewGroupID(taken)
		}
		taken[g.Group.ID] = true
	}
}

// contentKey is a group's content fingerprint for CarryGroupIDs: its model
// JSON (secrets included: it is compared, never shown) without comments and
// with every group ID blanked, its own and its nested groups'.
func contentKey(g *Group) (string, error) {
	b, err := MarshalItem(g)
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
			if v["kind"] == "group" {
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

// fillGroupIDs gives each group of m without an ID one derived from its
// anchor path: the same on every call for the same model.
func (m *Model) fillGroupIDs() {
	gs := Groups(m)
	taken := groupIDsIn(gs)
	for _, g := range gs {
		if g.Group.ID != "" {
			continue
		}
		for n := 0; ; n++ {
			sum := sha256.Sum256([]byte("mooring group id\x00" + g.Path + "\x00" + strconv.Itoa(n)))
			if id := "g-" + hex.EncodeToString(sum[:groupIDHex/2]); !taken[id] {
				g.Group.ID = id
				taken[id] = true
				break
			}
		}
	}
}

// checkGroupIDs refuses a malformed or repeated group ID; an empty one is
// allowed (a group not yet given one).
func checkGroupIDs(m *Model) error {
	seen := map[string]bool{}
	for _, g := range Groups(m) {
		id := g.Group.ID
		if id == "" {
			continue
		}
		if !ValidGroupID(id) {
			return fmt.Errorf("model: %s: malformed group id", g.Path)
		}
		if seen[id] {
			return fmt.Errorf("model: %s: repeated group id %s", g.Path, id)
		}
		seen[id] = true
	}
	return nil
}
