package model

// Block IDs (leg-7b design §2): every If, Switch, On and Define has a
// Mooring ID, "b-" and 8 lower-case hex digits, on the Mooring ID mechanism
// (mooringid.go). A block's elsif, else, case and default branches have no
// ID of their own: they are addressed by position inside their block.

// blockFamily is the Mooring ID family of blocks; a define is carried by
// its name.
var blockFamily = idFamily{prefix: "b-", what: "block", id: func(it any) (*string, string, bool) {
	switch v := it.(type) {
	case *If:
		return &v.ID, "", true
	case *Switch:
		return &v.ID, "", true
	case *On:
		return &v.ID, "", true
	case *Define:
		return &v.ID, v.Name, true
	}
	return nil, "", false
}}

// BlockAt is a block of a model (an *If, *Switch, *On or *Define) with its
// anchor path (as CommentAnchors spells it, e.g. "Global/If#0/Else/On#0").
type BlockAt struct {
	Path  string
	Block any
}

// Blocks returns every block of m at any depth, branches included, in
// model order, with its anchor path.
func Blocks(m *Model) []BlockAt {
	var out []BlockAt
	for _, x := range blockFamily.of(m) {
		out = append(out, BlockAt{x.path, x.item})
	}
	return out
}

// BlockID returns the ID of block b, or "" when b is not a block.
func BlockID(b any) string {
	if id, _, ok := blockFamily.id(b); ok {
		return *id
	}
	return ""
}

// ValidBlockID reports whether id has the form of a block ID: "b-" and 8
// lower-case hex digits.
func ValidBlockID(id string) bool { return blockFamily.valid(id) }

// NewBlockID returns a random block ID that taken does not hold.
func NewBlockID(taken map[string]bool) string { return blockFamily.fresh(taken) }
