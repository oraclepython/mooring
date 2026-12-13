package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// RegisterCatalogue registers the read-only catalogue lists the UI builds its
// pickers and typed inputs from (leg 17b).
func (s *Server) RegisterCatalogue() {
	s.HandleFunc("GET /v1/catalogue/parameters", s.handleCatalogueParameters)
	s.HandleFunc("GET /v1/catalogue/options", s.handleCatalogueOptions)
}

var catalogueScopes = map[string]catalogue.Scope{
	"global": catalogue.Global, "shared-network": catalogue.SharedNetwork, "subnet": catalogue.Subnet,
	"pool": catalogue.Pool, "group": catalogue.Group, "host": catalogue.Host,
	"class": catalogue.Class, "subclass": catalogue.Subclass,
}

// scopeParam reads ?scope=; absent or empty gives (0, false, nil).
func scopeParam(r *http.Request) (catalogue.Scope, bool, error) {
	v := r.URL.Query().Get("scope")
	if v == "" {
		return 0, false, nil
	}
	sc, ok := catalogueScopes[v]
	if !ok {
		return 0, false, badRequest("scope", "invalid_value", "scope must be one of global, shared-network, subnet, pool, group, host, class, subclass")
	}
	return sc, true, nil
}

// scopeList lists the scopes of s as names; an empty set is an empty list.
func scopeList(s catalogue.Scope) []string {
	if s == 0 {
		return []string{}
	}
	return strings.Split(s.String(), ", ")
}

func (s *Server) handleCatalogueParameters(w http.ResponseWriter, r *http.Request) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sc, scoped, err := scopeParam(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query().Get("q")
	list := []map[string]any{}
	for _, e := range catalogue.Entries() {
		if e.Form != catalogue.Statement || e.Unsupported != "" ||
			(e.Kind != catalogue.Parameter && e.Kind != catalogue.Permit) {
			continue
		}
		if scoped && sc == catalogue.Pool && e.Kind == catalogue.Permit {
			continue // a pool's permits are its own permits field
		}
		if scoped && (e.Allowed|e.NoEffect)&sc == 0 {
			continue
		}
		if !matchQ(q, e.Keyword) {
			continue
		}
		kind := "parameter"
		if e.Kind == catalogue.Permit {
			kind = "permit"
		}
		list = append(list, map[string]any{
			"name": e.Keyword, "kind": kind, "type": e.Value,
			"allowed": scopeList(e.Allowed), "no_effect": scopeList(e.NoEffect),
			"repeatable": e.Repeatable, "inherited": e.Inherited,
			"expression": e.Expr && e.ExprUnsupported == "",
			"meaning":    e.Meaning, "sample": e.Sample, "section": string(e.Section()),
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if a, b := strOf(list[i]["name"]), strOf(list[j]["name"]); a != b {
			return a < b
		}
		return strings.Join(list[i]["allowed"].([]string), ",") < strings.Join(list[j]["allowed"].([]string), ",")
	})
	list, page := applyPage(list, pg)
	writeJSON(w, http.StatusOK, map[string]any{"parameters": list, "page": page})
}

func (s *Server) handleCatalogueOptions(w http.ResponseWriter, r *http.Request) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sc, scoped, err := scopeParam(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	q := r.URL.Query().Get("q")
	space := r.URL.Query().Get("space")
	keep := func(sp, name string) bool {
		return (space == "" || strings.EqualFold(space, sp)) && matchQ(q, name, sp+"."+name)
	}
	list := []map[string]any{}
	for _, sp := range catalogue.BuiltinSpaces() {
		if sp.Unsupported != "" || sp.Name == "server" {
			continue
		}
		for _, o := range catalogue.BuiltinOptions(sp.Name) {
			if o.Unsupported != "" || !keep(sp.Name, o.Name) || (scoped && o.NoEffect&sc != 0) {
				continue
			}
			list = append(list, map[string]any{
				"space": sp.Name, "name": o.Name, "code": o.Code, "format": o.Format,
				"type": catalogue.OptionType(o.Format), "source": "builtin",
				"meaning": o.Meaning, "no_effect": scopeList(o.NoEffect),
				"section": string(o.Section()),
			})
		}
	}
	for _, it := range m.Global.Body {
		d, ok := it.(*model.OptionDefinition)
		if !ok {
			continue
		}
		v, err := defView(m, d)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sp := strOf(v["space"])
		if !keep(sp, d.Name) {
			continue
		}
		format := d.Format
		list = append(list, map[string]any{
			"space": sp, "name": d.Name, "code": d.Code, "format": format,
			"type": catalogue.OptionType(format), "source": "defined",
			"definition_id": d.ID, "meaning": "", "no_effect": []string{},
			"section": string(catalogue.SectionOther),
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if a, b := strOf(list[i]["space"]), strOf(list[j]["space"]); a != b {
			return a < b
		}
		return strOf(list[i]["name"]) < strOf(list[j]["name"])
	})
	list, page := applyPage(list, pg)
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"options": list, "page": page})
}
