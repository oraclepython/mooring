package draft

import (
	"regexp"
	"strings"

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

var renameInText = regexp.MustCompile(`rename (reservation|key|class|failover peer) (` + idInText.String() + `) to `)

// editSameNames turns "rename WHAT ID to NAME" into "edit WHAT ID" where NAME
// is the entity's name in before: a PATCH sends the name it already has, and
// the routes word the summary before the model is read. NAME runs to the end
// of s or to "; ", and may itself hold either, so it is compared, not parsed.
func editSameNames(s string, before *model.Model) string {
	if before == nil {
		return s
	}
	// From the last match, so the earlier offsets stay good.
	found := renameInText.FindAllStringSubmatchIndex(s, -1)
	for i := len(found) - 1; i >= 0; i-- {
		at := found[i]
		what, id, rest := s[at[2]:at[3]], s[at[4]:at[5]], s[at[1]:]
		name, ok := model.NameByID(before, id)
		if ok && (rest == name || strings.HasPrefix(rest, name+"; ")) {
			s = s[:at[0]] + "edit " + what + " " + id + rest[len(name):]
		}
	}
	return s
}

// nameIDs replaces each entity id in the summary s by the entity's name,
// looked up in before, then in after; an id found in neither stays. A rename
// to the name the entity already has reads as an edit.
func nameIDs(s string, before, after *model.Model) string {
	return idInText.ReplaceAllStringFunc(editSameNames(s, before), func(id string) string {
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
