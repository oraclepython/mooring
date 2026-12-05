package draft

import (
	"bytes"
	"encoding/json"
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
	// Entity-level entries: every entity in only one model, or whose content
	// differs, whatever the diff path names (a pool's range is part of its
	// path, which resolves to the subnet). Parents count when a child changes.
	bids, lids := model.MooringIDs(base), model.MooringIDs(lm)
	bj := make(map[string][]byte, len(bids))
	for _, x := range bids {
		js, err := json.Marshal(x.Item)
		if err != nil {
			return nil, err
		}
		bj[*x.ID] = js
	}
	lj := make(map[string][]byte, len(lids))
	for _, x := range lids {
		js, err := json.Marshal(x.Item)
		if err != nil {
			return nil, err
		}
		lj[*x.ID] = js
	}
	add := func(id string) {
		dc := store.DriftChange{EntityID: id}
		if !seen[dc] {
			seen[dc] = true
			out = append(out, dc)
		}
	}
	for _, x := range bids {
		if l, ok := lj[*x.ID]; !ok || !bytes.Equal(l, bj[*x.ID]) {
			add(*x.ID)
		}
	}
	for _, x := range lids {
		if _, ok := bj[*x.ID]; !ok {
			add(*x.ID)
		}
	}
	return out, nil
}
