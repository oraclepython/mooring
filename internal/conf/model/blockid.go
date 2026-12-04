package model

// Block IDs (leg-7b design §2): every If, Switch, On and Define has a
// Mooring ID, "<kind>=<uuid>" (ids.go), on the Mooring ID mechanism
// (mooringid.go). A block's elsif, else, case and default branches have no
// ID of their own: they are addressed by position inside their block.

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
	walkItems(m, func(it any, path string) {
		if isBlockKind(it) {
			out = append(out, BlockAt{path, it})
		}
	})
	return out
}

// BlockID returns the ID of block b, or "" when b is not a block.
func BlockID(b any) string {
	if isBlockKind(b) {
		id, _ := entityID(b)
		return *id
	}
	return ""
}

// isBlockKind reports whether it is a *If, *Switch, *On or *Define.
func isBlockKind(it any) bool {
	k, ok := KindOf(it)
	return ok && (k == KindIf || k == KindSwitch || k == KindOn || k == KindDefine)
}

// ValidBlockID reports whether id has the form of a block ID: an if, switch,
// on or define id.
func ValidBlockID(id string) bool {
	k, ok := ParseID(id)
	return ok && (k == KindIf || k == KindSwitch || k == KindOn || k == KindDefine)
}

// NewBlockID returns a new random block ID of kind k (an if, switch, on or
// define) whose uuid part taken does not hold.
func NewBlockID(k Kind, taken map[string]bool) string { return families[familyIndex(k)].fresh(taken) }
