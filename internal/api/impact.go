package api

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

// RegisterImpact registers the impact notes: what each setting, option and
// statement of a scope does to the current configuration (leg 17c1).
func (s *Server) RegisterImpact() {
	s.HandleFunc("GET /v1/impact", s.handleImpact)
}

type impactFrom struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
	Name string  `json:"name"`
}

type impactNote struct {
	Kind   string      `json:"kind"`
	Name   string      `json:"name"`
	Value  string      `json:"value"`
	Origin string      `json:"origin"`
	From   *impactFrom `json:"from"`
	Note   string      `json:"note"`
	// Occurrence is the 0-based count of earlier "here" notes of the same
	// scope with the same name and group (option, statement, verbatim).
	Occurrence int `json:"occurrence"`
}

// impactScope is the scope notes are asked for.
type impactScope struct {
	id   string // "" for the global scope
	kind string
	item any // *model.Global or the entity
	path string
	sc   catalogue.Scope
}

var impactKinds = []model.Kind{model.KindHost, model.KindSubnet, model.KindPool, model.KindSharedNetwork,
	model.KindGroup, model.KindClass, model.KindSubclass}

var impactCatScope = map[model.Kind]catalogue.Scope{
	model.KindHost: catalogue.Host, model.KindSubnet: catalogue.Subnet, model.KindPool: catalogue.Pool,
	model.KindSharedNetwork: catalogue.SharedNetwork, model.KindGroup: catalogue.Group,
	model.KindClass: catalogue.Class, model.KindSubclass: catalogue.Subclass,
}

func (s *Server) handleImpact(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, err := m.Masked()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sc := impactScope{kind: "global", item: mm.Global, path: "Global", sc: catalogue.Global}
	if id := r.URL.Query().Get("id"); id != "" {
		it, err := entityByID(mm, id, impactKinds...)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		_, path, _ := model.FindByID(mm, id)
		k, _ := model.KindOf(it)
		sc = impactScope{id: id, kind: string(k), item: it, path: path, sc: impactCatScope[k]}
	}
	im := &impactor{m: mm, sc: sc, ids: model.MooringIDs(mm), log: s.log}
	notes, err := im.run()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var id any
	if sc.id != "" {
		id = sc.id
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "kind": sc.kind, "notes": notes, "skipped": im.skipped})
}

// target is a host or pool with its chain keys and effective values.
type impactTarget struct {
	item   any
	chain  []semantic.Scope
	inKeys map[string]bool
	eff    map[string]semantic.Value
}

// effective is semantic.Effective; tests replace it.
var effective = semantic.Effective

type impactor struct {
	m       *model.Model
	sc      impactScope
	ids     []model.IDAt
	targets []impactTarget
	loaded  bool
	defs    []model.GlobalItem
	skipped int
	log     *slog.Logger
}

func (im *impactor) run() ([]impactNote, error) {
	for _, it := range im.m.Global.Body {
		switch it.(type) {
		case *model.OptionDefinition, *model.OptionSpace:
			im.defs = append(im.defs, it)
		}
	}
	notes := []impactNote{}
	seen := map[string]int{}
	occ := map[string]int{}
	for _, it := range bodyItems(im.sc.item) {
		seg := model.Segment(it)
		path := im.sc.path + "/" + seg + "#" + strconv.Itoa(seen[seg])
		seen[seg]++
		n, key, ok, err := im.describe(it)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		n.Origin = "here"
		grp := "statement"
		switch n.Kind {
		case "option", "verbatim":
			grp = n.Kind
		}
		n.Occurrence = occ[grp+"\x00"+n.Name]
		occ[grp+"\x00"+n.Name]++
		n.Note, err = im.hereNote(it, key, path)
		if err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
	inh, err := im.inherited()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(inh, func(i, j int) bool { return inh[i].Name < inh[j].Name })
	return append(notes, inh...), nil
}

// describe fills kind, name and value of a direct item; ok is false for any
// other kind of item. key is the key Effective uses for it.
func (im *impactor) describe(it any) (n impactNote, key string, ok bool, err error) {
	switch v := it.(type) {
	case *model.Verbatim:
		n.Kind = "verbatim"
		if len(v.Words) > 0 {
			n.Name = v.Words[0]
			n.Value = strings.Join(v.Words[1:], " ")
		}
		return n, "", true, nil
	case *model.Param:
		c := *v
		c.Comments = nil
		line, err := im.text(&c)
		if err != nil {
			return n, "", false, err
		}
		n.Kind, n.Name, key = "parameter", v.Name, v.Name
		n.Value = strings.TrimSpace(strings.TrimPrefix(line, v.Name))
		return n, key, true, nil
	case *model.Permit:
		c := *v
		c.Comments = nil
		line, err := im.text(&c)
		if err != nil {
			return n, "", false, err
		}
		n.Kind, n.Name = "permit", v.Keyword
		n.Value = strings.TrimSpace(strings.TrimPrefix(line, v.Keyword))
		if e, _, found := catalogue.Lookup(strings.Fields(v.Keyword), false); found {
			key = e.ServerOption
		}
		return n, key, true, nil
	case *model.Option:
		c := *v
		c.Comments = nil
		line, err := im.text(&c)
		if err != nil {
			return n, "", false, err
		}
		n.Kind, n.Name = "option", optionName(v.Space, v.Name)
		n.Value = strings.TrimSpace(strings.TrimPrefix(line, string(v.Op)+" "+n.Name))
		return n, impactOptionKey(v), true, nil
	}
	return n, "", false, nil
}

func impactOptionKey(o *model.Option) string {
	switch o.Space {
	case "server":
		return o.Name
	case "":
		return "dhcp." + o.Name
	}
	return o.Space + "." + o.Name
}

// text renders it after the option definitions, as globalView does.
func (im *impactor) text(it model.GlobalItem) (string, error) {
	body := append(slices.Clone(im.defs), it)
	out, err := render.Render(&model.Model{Version: im.m.Version, Global: &model.Global{Body: body}})
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSuffix(strings.TrimSpace(lines[len(lines)-1]), ";"), nil
}

func (im *impactor) hereNote(it any, key, path string) (string, error) {
	if _, ok := it.(*model.Verbatim); ok {
		return "Kept as written: Mooring does not know this statement's effect.", nil
	}
	if im.sc.sc&(catalogue.Class|catalogue.Subclass) != 0 {
		return "Applies to clients that match this class, wherever they are.", nil
	}
	var entry *catalogue.Entry
	switch v := it.(type) {
	case *model.Permit:
		if im.sc.sc == catalogue.Pool {
			return "Controls which clients may get an address from this pool.", nil
		}
		var found bool
		entry, _, found = catalogue.Lookup(strings.Fields(v.Keyword), false)
		if !found {
			return "Mooring does not know this permit's effect.", nil
		}
	case *model.Param:
		entry, _, _ = catalogue.Lookup(strings.Fields(v.Name), false)
	case *model.Option:
		sp := v.Space
		if sp == "" {
			sp = "dhcp"
		}
		if o, ok := catalogue.BuiltinOption(sp, v.Name); ok && o.NoEffect&im.sc.sc != 0 {
			return noEffect(catalogue.AllDeclScopes &^ o.NoEffect), nil
		}
	}
	if entry != nil && entry.NoEffect&im.sc.sc != 0 {
		return noEffect(entry.Allowed), nil
	}
	if p, ok := it.(*model.Param); ok && entry != nil {
		if entry.Allowed == catalogue.Global {
			return "Server-wide: dhcpd reads it once at start; it takes effect when the next deploy restarts dhcpd.", nil
		}
		if p.Name == "authoritative" {
			return "dhcpd reads it per subnet or shared network, not per client.", nil
		}
	}
	return im.reach(key, path)
}

func noEffect(allowed catalogue.Scope) string {
	return "dhcpd accepts this here but ignores it; it has effect in: " + allowed.String() + "."
}

func (im *impactor) load() error {
	if im.loaded {
		return nil
	}
	im.loaded = true
	for _, e := range im.ids {
		switch e.Item.(type) {
		case *model.Host, *model.Pool:
		default:
			continue
		}
		chain, err := semantic.Chain(im.m, e.Item)
		if errors.Is(err, semantic.ErrNotPlaced) {
			continue
		}
		if err == nil {
			var eff map[string]semantic.Value
			eff, err = effective(im.m, e.Item)
			if errors.Is(err, semantic.ErrNotPlaced) {
				continue
			}
			if err == nil {
				t := impactTarget{item: e.Item, chain: chain, inKeys: map[string]bool{}, eff: eff}
				for _, c := range chain {
					t.inKeys[c.Key] = true
				}
				im.targets = append(im.targets, t)
				continue
			}
		}
		im.skipped++
		if im.log != nil {
			id := ""
			if e.ID != nil {
				id = *e.ID
			}
			im.log.Warn("impact: a target was left out", "id", id, "err_type", errType(err))
		}
	}
	return nil
}

// fromPath is true when the effective value comes from the statement at
// path (or from inside it, an if body).
func fromPath(from, path string) bool {
	for _, p := range strings.Split(from, " + ") {
		if p == path || strings.HasPrefix(p, path+"/") {
			return true
		}
	}
	return false
}

// statementKey is the key Effective uses for a direct item of a scope; ""
// when it has none.
func statementKey(it any) string {
	switch v := it.(type) {
	case *model.Param:
		return v.Name
	case *model.Permit:
		if e, _, found := catalogue.Lookup(strings.Fields(v.Keyword), false); found {
			return e.ServerOption
		}
	case *model.Option:
		return impactOptionKey(v)
	}
	return ""
}

// definiteOwner is the scope after the one at path, in t's chain, that last
// sets key unconditionally (class scopes skipped); nil when none does.
func definiteOwner(t impactTarget, path, key string) any {
	var owner any
	after := false
	for _, sc := range t.chain {
		if sc.Kind == semantic.KindConditionalClasses {
			continue
		}
		if sc.Key == path {
			after = true
			continue
		}
		if !after {
			continue
		}
		for _, it := range bodyItems(sc.Node) {
			if statementKey(it) == key {
				owner = sc.Node
			}
		}
	}
	return owner
}

// sameScope is true when the statement at from (first of a joined list) is a
// direct statement of the scope being viewed.
func (im *impactor) sameScope(from string) bool {
	o := im.ownerOf(from)
	if im.sc.id == "" {
		return o.ID == nil
	}
	return o.ID != nil && *o.ID == im.sc.id
}

// reach is N1, N2, N8, N11 and N12: which pools and reservations take the
// statement at path, which override it, which clients may get another value
// from a class, and whether a later statement of this scope replaces it.
func (im *impactor) reach(key, path string) (string, error) {
	if err := im.load(); err != nil {
		return "", err
	}
	var pools, hosts, opools, ohosts int
	var overriders, conditional []string
	laterHere := false
	addName := func(list *[]string, name string) {
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	for _, t := range im.targets {
		if !t.inKeys[im.sc.path] || key == "" {
			continue
		}
		v, ok := t.eff[key]
		if !ok {
			continue
		}
		_, isPool := t.item.(*model.Pool)
		take := func() {
			if isPool {
				pools++
			} else {
				hosts++
			}
		}
		override := func(name string) {
			if isPool {
				opools++
			} else {
				ohosts++
			}
			addName(&overriders, name)
		}
		if fromPath(v.From, path) {
			take()
			continue
		}
		if !v.Conditional && im.sameScope(v.From) {
			laterHere = true
			continue
		}
		if v.Conditional {
			addName(&conditional, im.ownerOf(v.From).Name)
			if o := definiteOwner(t, im.sc.path, key); o != nil {
				override(im.fromOf(o).Name)
			} else {
				take()
			}
			continue
		}
		override(im.ownerOf(v.From).Name)
	}
	var out []string
	if pools+hosts > 0 {
		out = append(out, "Takes effect for "+counts(pools, hosts)+".")
	}
	if opools+ohosts > 0 {
		out = append(out, "Overridden for "+counts(opools, ohosts)+" by "+nameList(overriders)+".")
	}
	if len(conditional) > 0 {
		out = append(out, "Clients matching "+nameList(conditional)+" may get another value.")
	}
	if laterHere {
		out = append(out, "A later statement in this scope replaces it.")
	}
	if len(out) == 0 {
		return "No pool or reservation takes this value from here.", nil
	}
	return strings.Join(out, " "), nil
}

func counts(pools, hosts int) string {
	var parts []string
	if pools > 0 {
		parts = append(parts, countOf(pools, "pool"))
	}
	if hosts > 0 {
		parts = append(parts, countOf(hosts, "reservation"))
	}
	return strings.Join(parts, " and ")
}

func countOf(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

func nameList(names []string) string {
	if len(names) > 5 {
		return strings.Join(names[:5], ", ") + " and " + strconv.Itoa(len(names)-5) + " more"
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// ownerOf is the entity owning the statement at from (the first of a joined
// list); the global scope when none does.
func (im *impactor) ownerOf(from string) *impactFrom {
	first, _, _ := strings.Cut(from, " + ")
	if id, ok := model.EntityAt(im.m, first); ok {
		if it, _, found := model.FindByID(im.m, id); found {
			k, _ := model.KindOf(it)
			i := id
			return &impactFrom{Kind: string(k), ID: &i, Name: im.scopeName(it)}
		}
	}
	return globalFrom()
}

func globalFrom() *impactFrom {
	return &impactFrom{Kind: "global", Name: "the global scope"}
}

func (im *impactor) scopeName(it any) string {
	id := model.IDOf(it)
	name, _ := model.NameByID(im.m, id)
	switch it.(type) {
	case *model.Global:
		return "the global scope"
	case *model.Subnet:
		return "subnet " + strings.ReplaceAll(name, "_", "/")
	case *model.Pool:
		return "pool " + name
	case *model.Host:
		return "reservation " + name
	case *model.Group:
		if name == "" {
			return "an unnamed group"
		}
		return "group " + name
	case *model.SharedNetwork:
		return "shared network " + name
	case *model.Class:
		return "class " + name
	case *model.Subclass:
		return "subclass " + name
	}
	return name
}

func (im *impactor) fromOf(it any) *impactFrom {
	if _, ok := it.(*model.Global); ok {
		return globalFrom()
	}
	k, _ := model.KindOf(it)
	id := model.IDOf(it)
	return &impactFrom{Kind: string(k), ID: &id, Name: im.scopeName(it)}
}

func inheritedNote(from *impactFrom, value string, conditional bool) string {
	s := "Inherited from " + from.Name + ", where it is " + value + "."
	if conditional {
		s += " It applies only when its condition or class matches."
	}
	return s
}

func (im *impactor) inherited() ([]impactNote, error) {
	var out []impactNote
	switch im.sc.item.(type) {
	case *model.Host, *model.Pool:
		eff, err := semantic.Effective(im.m, im.sc.item)
		if errors.Is(err, semantic.ErrNotPlaced) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		for key, v := range eff {
			if strings.HasPrefix(v.From, im.sc.path+"/") {
				continue
			}
			n := impactNote{Kind: "parameter", Name: strings.TrimPrefix(key, "dhcp."), Value: v.Value, Origin: "inherited"}
			if strings.Contains(key, ".") {
				n.Kind = "option"
			}
			n.From = im.ownerOf(v.From)
			n.Note = inheritedNote(n.From, v.Value, v.Conditional)
			out = append(out, n)
		}
	case *model.Subnet, *model.SharedNetwork, *model.Group:
		own := map[string]bool{}
		for _, it := range bodyItems(im.sc.item) {
			if _, key, ok, err := im.describe(it); err == nil && ok && key != "" {
				own[key] = true
			}
		}
		var p any = im.sc.item
		for {
			p = model.ParentOf(im.m, p)
			if p == nil {
				break
			}
			switch p.(type) {
			case *model.SharedNetwork, *model.Subnet, *model.Group, *model.Global:
			default:
				continue
			}
			from := im.fromOf(p)
			last := map[string]impactNote{}
			var order []string
			for _, it := range bodyItems(p) {
				n, key, ok, err := im.describe(it)
				if err != nil {
					return nil, err
				}
				if !ok || key == "" || n.Kind == "verbatim" {
					continue
				}
				if n.Value == "" {
					n.Value = "true"
					if pm, isPermit := it.(*model.Permit); isPermit {
						n.Value, _, _ = strings.Cut(pm.Keyword, " ")
					}
				}
				if _, seen := last[key]; !seen {
					order = append(order, key)
				}
				last[key] = n
			}
			for _, key := range order {
				if own[key] {
					continue
				}
				own[key] = true
				n := last[key]
				n.Origin, n.From = "inherited", from
				n.Note = inheritedNote(from, n.Value, false)
				out = append(out, n)
			}
			if _, isGlobal := p.(*model.Global); isGlobal {
				break
			}
		}
	}
	return out, nil
}

// bodyItems is the direct items of a scope's body.
func bodyItems(node any) []any {
	var out []any
	add := func(n int, at func(int) any) {
		for i := range n {
			out = append(out, at(i))
		}
	}
	switch n := node.(type) {
	case *model.Global:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.SharedNetwork:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.Subnet:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.Group:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.Pool:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.Host:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.Class:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	case *model.Subclass:
		add(len(n.Body), func(i int) any { return n.Body[i] })
	}
	return out
}
