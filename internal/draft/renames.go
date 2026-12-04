package draft

import (
	"regexp"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// HostRenames is the host rename map from one model to another, found by
// id: each host of to whose id is the id of a host of from and whose name
// differs maps its old name to its new one. nil when there are none.
func HostRenames(from, to *model.Model) map[string]string {
	old := map[string]string{}
	for _, x := range model.MooringIDs(from) {
		if h, ok := x.Item.(*model.Host); ok && h.ID != "" {
			old[h.ID] = h.Name
		}
	}
	var out map[string]string
	for _, x := range model.MooringIDs(to) {
		h, ok := x.Item.(*model.Host)
		if !ok || h.ID == "" {
			continue
		}
		if n, ok := old[h.ID]; ok && n != h.Name {
			if out == nil {
				out = map[string]string{}
			}
			out[n] = h.Name
		}
	}
	return out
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
