package model

// Group IDs (leg-7a design §2): "g-" and 8 lower-case hex digits, on the
// Mooring ID mechanism (mooringid.go).

// groupFamily is the Mooring ID family of groups; a named group is carried
// by its name.
var groupFamily = idFamily{prefix: "g-", what: "group", id: func(it any) (*string, string, bool) {
	if g, ok := it.(*Group); ok {
		return &g.ID, g.Name, true
	}
	return nil, "", false
}}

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
	for _, x := range groupFamily.of(m) {
		out = append(out, GroupAt{x.path, x.item.(*Group)})
	}
	return out
}

// ValidGroupID reports whether id has the form of a group ID: "g-" and 8
// lower-case hex digits.
func ValidGroupID(id string) bool { return groupFamily.valid(id) }

// NewGroupID returns a random group ID that taken does not hold.
func NewGroupID(taken map[string]bool) string { return groupFamily.fresh(taken) }
