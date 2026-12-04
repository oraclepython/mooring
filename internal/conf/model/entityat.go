package model

import "strings"

// entityAt is the id of the deepest entity of paths holding path.
func entityAt(paths []IDAt, path string) (id string, ok bool) {
	best := -1
	for _, x := range paths {
		if (path == x.Path || strings.HasPrefix(path, x.Path+"/")) && len(x.Path) > best && *x.ID != "" {
			id, ok, best = *x.ID, true, len(x.Path)
		}
	}
	return id, ok
}

// IDOf is the id of entity it (a pointer for which KindOf is true), "" for
// any other item.
func IDOf(it any) string {
	if id, _ := entityID(it); id != nil {
		return *id
	}
	return ""
}

// EntityAt returns the id of the deepest entity of m whose anchor path
// (MooringIDs) is path or a prefix of it followed by "/": the entity a
// finding at path is about. ok is false when no entity holds path (global
// settings, a path of another model).
func EntityAt(m *Model, path string) (id string, ok bool) { return entityAt(MooringIDs(m), path) }

// WithEntityIDs sets EntityID on each finding of fs to the id of the entity
// at its Path (EntityAt) in m, in place, and returns fs.
func WithEntityIDs(m *Model, fs []SemanticFinding) []SemanticFinding {
	if len(fs) == 0 {
		return fs
	}
	paths := MooringIDs(m)
	for i := range fs {
		fs[i].EntityID, _ = entityAt(paths, fs[i].Path)
	}
	return fs
}
