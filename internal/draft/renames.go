package draft

import (
	"regexp"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// HostNames maps the id of each host of m that has one to its name.
func HostNames(m *model.Model) map[string]string {
	out := map[string]string{}
	for _, x := range model.MooringIDs(m) {
		if h, ok := x.Item.(*model.Host); ok && h.ID != "" {
			out[h.ID] = h.Name
		}
	}
	return out
}

// RenamesOf maps the old name to the new one of each id in both from and to
// whose name differs; nil when there are none.
func RenamesOf(from, to map[string]string) map[string]string {
	var out map[string]string
	for id, n := range to {
		if o, ok := from[id]; ok && o != n {
			if out == nil {
				out = map[string]string{}
			}
			out[o] = n
		}
	}
	return out
}

// HostRenames is the host rename map from one model to another, found by
// id: each host of to whose id is the id of a host of from and whose name
// differs maps its old name to its new one. nil when there are none.
func HostRenames(from, to *model.Model) map[string]string {
	return RenamesOf(HostNames(from), HostNames(to))
}

var idInText = regexp.MustCompile(`[a-z][a-z-]*=[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// nameIDs replaces each entity id in the summary s by the entity's name,
// looked up in before, then in after; an id found in neither stays.
func nameIDs(s string, before, after *model.Model) string {
	return idInText.ReplaceAllStringFunc(s, func(id string) string {
		for _, m := range []*model.Model{before, after} {
			if m == nil {
				continue
			}
			if n, ok := model.NameByID(m, id); ok {
				return n
			}
		}
		return id
	})
}

// NameIDs is nameIDs for callers that word summaries outside the pipeline
// (a batch's per-step answers).
func NameIDs(s string, before, after *model.Model) string { return nameIDs(s, before, after) }
