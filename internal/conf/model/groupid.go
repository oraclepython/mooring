package model

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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
//     CarryGroupIDs with the base first: a group at the same anchor path
//     keeps the base's ID.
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

// CarryGroupIDs gives each group of m the ID of base's group at the same
// anchor path (same chain of enclosing regions, and the same name and
// ordinal among its siblings of that name), so a re-import of an unchanged
// group keeps its ID. A group with no counterpart keeps its own ID, or
// gets a new random one when it has none or it collides with a carried one.
func (m *Model) CarryGroupIDs(base *Model) {
	from := map[string]string{}
	for _, g := range Groups(base) {
		from[g.Path] = g.Group.ID
	}
	gs := Groups(m)
	taken := map[string]bool{}
	carried := make([]bool, len(gs))
	for i, g := range gs {
		if id := from[g.Path]; id != "" && !taken[id] {
			g.Group.ID, carried[i] = id, true
			taken[id] = true
		}
	}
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
