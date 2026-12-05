package draft

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

// DriftChanges lists the entities and fields the semantic diff from base to lm
// touches, in diff order without repeats. entity_id is the entity holding the
// path (in lm for an added item, else in base), "" for the global scope;
// field is the path after the entity's anchor.
func DriftChanges(base, lm *model.Model) ([]store.DriftChange, error) {
	cs, err := SemanticDiff(base, lm)
	if err != nil {
		return nil, err
	}
	var out []store.DriftChange
	seen := map[store.DriftChange]bool{}
	for _, ch := range cs {
		m := base
		if ch.Kind == equiv.Added {
			m = lm
		}
		dc := store.DriftChange{Field: ch.Path}
		if id, ok := model.EntityAt(m, ch.Path); ok {
			dc.EntityID = id
			for _, x := range model.MooringIDs(m) {
				if *x.ID == id && (ch.Path == x.Path || strings.HasPrefix(ch.Path, x.Path+"/")) {
					dc.Field = strings.TrimPrefix(strings.TrimPrefix(ch.Path, x.Path), "/")
					break
				}
			}
		}
		if !seen[dc] {
			seen[dc] = true
			out = append(out, dc)
		}
	}
	return out, nil
}
