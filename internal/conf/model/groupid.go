package model

// Group IDs: "group=" and a uuid (ids.go), on the Mooring ID mechanism
// (mooringid.go).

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
	for _, x := range families[familyIndex(KindGroup)].of(m) {
		out = append(out, GroupAt{x.path, x.item.(*Group)})
	}
	return out
}

// ValidGroupID reports whether id has the form of a group ID.
func ValidGroupID(id string) bool { k, ok := ParseID(id); return ok && k == KindGroup }

// NewGroupID returns a new group ID whose uuid part taken does not hold.
func NewGroupID(taken map[string]bool) string { return families[familyIndex(KindGroup)].fresh(taken) }

// familyIndex is the index in families of kind k.
func familyIndex(k Kind) int {
	for i, f := range families {
		if f.kind == k {
			return i
		}
	}
	panic("model: unknown kind " + string(k))
}
