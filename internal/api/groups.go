package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterGroups registers the group routes. A group is addressed by its
// id ("group=" and a uuid, model/ids.go) only: a name need not exist and
// need not be unique. Its members (hosts, subnets, shared networks,
// groups) join and leave through their own "parent" field.
func (s *Server) RegisterGroups() {
	s.HandleFunc("GET /v1/groups", s.handleGroupList)
	s.HandleFunc("GET /v1/groups/{id}", s.handleGroupGet)
	s.registerWrites("/v1/groups")
}

// groupAt is a group found in a model: the block, the key path of its
// enclosing region and its place in that region's Body.
type groupAt struct {
	group  *model.Group
	parent string
	body   reflect.Value
	index  int
}

func groupPath(id string) string { return "/v1/groups/" + id }

// findGroups returns every group of m at any depth, in model order.
func findGroups(m *model.Model) []groupAt {
	var out []groupAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		if g, ok := it.(*model.Group); ok {
			out = append(out, groupAt{g, parent, body, i})
		}
		return true
	})
	return out
}

// findGroupByID returns the group of m with the given id: entityByID's
// refusals, then its place in m.
func findGroupByID(m *model.Model, id string) (groupAt, error) {
	it, err := entityByID(m, id, model.KindGroup)
	if err != nil {
		return groupAt{}, err
	}
	for _, ga := range findGroups(m) {
		if ga.group == it {
			return ga, nil
		}
	}
	return groupAt{}, notFound()
}

// groupScope is the group with the given id: options and statements are
// placed after the last of their kind, else first.
func groupScope(id string) scope[model.GroupItem] {
	return scope[model.GroupItem]{
		path: groupPath(id),
		sum:  func(verb, what string) string { return verb + " " + what + " of group " + id },
		on: func(m *model.Model, f func([]model.GroupItem) ([]model.GroupItem, error)) (err error) {
			ga, err := findGroupByID(m, id)
			if err != nil {
				return err
			}
			ga.group.Body, err = f(ga.group.Body)
			return err
		},
		parseOption: func(path, op, optName, value string, late *lateOptions) (*model.Option, error) {
			return parseOptionIn(validate.Subnet, path, op, optName, value, late)
		},
		parseStatement: func(path, text string) (any, error) { return parseGroupStatement(path, text) },
		insOption:      firstOrAfter(isOption[model.GroupItem]),
		insStatement:   firstOrAfter(isStatement[model.GroupItem]),
	}
}

// parseGroupStatement builds a Param or Permit of a group from statement
// text through L2 (in a subnet-like scope; L3 checks the group on the final
// model). Any other kind is refused with a message naming where it belongs.
func parseGroupStatement(path, text string) (model.GroupItem, error) {
	it, err := validate.ParseStatement(validate.Subnet, text)
	if err != nil {
		return nil, atPath(err, path)
	}
	var msg string
	switch n := it.(type) {
	case *model.Param:
		if errs := validate.RefuseMasked(path, n); len(errs) > 0 {
			return nil, errs
		}
		return n, nil
	case *model.Permit:
		return n, nil
	case *model.Option:
		msg = "options are managed through PUT /v1/groups/{id}/options/{name}"
	default:
		msg = "this statement is not managed through /v1/groups/{id}/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// groupMember is one direct member of a group: its kind, stable id and name.
type groupMember struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// groupView is the group resource of ga, read from the masked model mm
// whose option definitions are defs.
func groupView(mm *model.Model, defs []model.GlobalItem, ga groupAt) (map[string]any, error) {
	g := ga.group
	// text renders it, without comments, alone in a group after the option
	// definitions and returns its lines, unindented, without the final ";".
	text := func(it model.GroupItem) (string, error) {
		wrap := model.Group{Body: []model.GroupItem{bareItem(it).(model.GroupItem)}}
		out, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: append(slices.Clone(defs), &wrap)}})
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		hdr := len(lines) - 1
		for hdr > 0 && lines[hdr] != "group" {
			hdr--
		}
		item := lines[min(hdr+2, len(lines)-1) : len(lines)-1]
		for i, l := range item {
			item[i] = strings.TrimPrefix(l, "\t")
		}
		return strings.TrimSuffix(strings.TrimSpace(strings.Join(item, "\n")), ";"), nil
	}
	opts := []globalOption{}
	stmts := []globalStatement{}
	other := []otherItem{}
	hosts, subnets, nets, groups := []string{}, []string{}, []string{}, []string{}
	members := []groupMember{}
	for _, it := range g.Body {
		switch n := it.(type) {
		case *model.Host:
			hosts = append(hosts, n.Name)
			members = append(members, groupMember{"host", n.ID, n.Name})
		case *model.Subnet:
			subnets = append(subnets, subnetKey(n))
			members = append(members, groupMember{"subnet", n.ID, subnetKey(n)})
		case *model.SharedNetwork:
			nets = append(nets, n.Name)
			members = append(members, groupMember{"shared-network", n.ID, n.Name})
		case *model.Group:
			groups = append(groups, n.ID)
			members = append(members, groupMember{"group", n.ID, n.Name})
		case *model.Option:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			val := strings.TrimSpace(strings.TrimPrefix(line, string(n.Op)+" "+optionName(n.Space, n.Name)))
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val, Items: optionItems(mm, n), Expression: n.Expr != nil})
		case *model.Param, *model.Permit:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			kw := ""
			if p, ok := n.(*model.Param); ok {
				kw = p.Name
			} else {
				kw = n.(*model.Permit).Keyword
			}
			stmts = append(stmts, newStatement(kw, line))
		default:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			other = append(other, otherItem{Kind: kindName(n), Text: line})
		}
	}
	return map[string]any{"id": g.ID, "name": g.Name, "parent": viewParent(mm, g), "options": opts, "statements": stmts,
		"hosts": hosts, "subnets": subnets, "shared_networks": nets, "groups": groups, "members": members,
		"comments": comments(g.Comments), "other": other}, nil
}

// maskedGroups is the masked copy of m, its option definitions and its
// groups.
func maskedGroups(m *model.Model) (*model.Model, []model.GlobalItem, []groupAt, error) {
	mm, defs, _, err := maskedSubnets(m)
	if err != nil {
		return nil, nil, nil, err
	}
	return mm, defs, findGroups(mm), nil
}

// groupResource is the view of the group of m with the given id, or
// {"id": id} when there is none (after a delete).
func groupResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, _, err := maskedGroups(m)
		if err != nil {
			return nil, err
		}
		ga, err := findGroupByID(mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return groupView(mm, defs, ga)
	}
}

// groupView0 answers with the group whose id is the first path value.
func groupView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return groupResource(pv[0])
}

// groupRequest is the body of POST and PATCH /v1/groups. ID and name may
// be sent on POST only (an ID the client chose, so a batch can name the new
// group); members move through their own parent field.
type groupRequest struct {
	ID             json.RawMessage    `json:"id"`
	Name           *string            `json:"name"`
	Parent         json.RawMessage    `json:"parent"`
	Options        *[]globalOption    `json:"options"`
	Statements     *[]globalStatement `json:"statements"`
	Comments       json.RawMessage    `json:"comments"`
	Other          json.RawMessage    `json:"other"`
	Hosts          json.RawMessage    `json:"hosts"`
	Subnets        json.RawMessage    `json:"subnets"`
	SharedNetworks json.RawMessage    `json:"shared_networks"`
	Groups         json.RawMessage    `json:"groups"`
	Members        json.RawMessage    `json:"members"`
}

// groupFields is a parsed groupRequest.
type groupFields struct {
	id, name          string
	parent            *parentRef
	opts, stmts       []model.GroupItem
	optsSet, stmtsSet bool
	late              lateOptions
}

// parseGroup runs L1 and L2 on a group body; post allows name.
func parseGroup(body []byte, post bool) (groupFields, error) {
	var req groupRequest
	if err := decodeStrict(body, &req); err != nil {
		return groupFields{}, err
	}
	var p groupFields
	var errs validate.Errors
	collect := func(err error) {
		var e validate.Errors
		if errors.As(err, &e) {
			errs = append(errs, e...)
		}
	}
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"other", req.Other != nil}, {"hosts", req.Hosts != nil}, {"subnets", req.Subnets != nil},
		{"shared_networks", req.SharedNetworks != nil}, {"groups", req.Groups != nil}, {"members", req.Members != nil}, {"name", !post && req.Name != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	var e validate.Errors
	p.parent, e = parseParent(req.Parent)
	errs = append(errs, e...)
	if post {
		id, err := createID(req.ID, model.KindGroup)
		if err != nil {
			return groupFields{}, err
		}
		p.id = id
	}
	if post && req.Name != nil {
		switch {
		case keyNameErr("name", *req.Name) != nil:
			errs = append(errs, keyNameErr("name", *req.Name)...)
		case model.ValidGroupID(*req.Name):
			errs = append(errs, invalidValue("name", "a group name must not have the form of a group id"))
		default:
			if it, err := parseDecl("group \""+*req.Name+"\" {\n}\n", "group"); err != nil {
				collect(err)
			} else if g, ok := it.(*model.Group); !ok || g.Name != *req.Name {
				errs = append(errs, invalidValue("name", "name is not a group name"))
			} else {
				p.name = *req.Name
			}
		}
	}
	if req.Options != nil {
		p.optsSet = true
		for i, o := range *req.Options {
			src, err := optionSource("options["+strconv.Itoa(i)+"]", o.Value, o.Items)
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseOptionIn(validate.Subnet, "options["+strconv.Itoa(i)+"]", o.Op, optionName(o.Space, o.Name), src, &p.late)
			if err != nil {
				collect(err)
				continue
			}
			p.opts = append(p.opts, it)
		}
	}
	if req.Statements != nil {
		p.stmtsSet = true
		for i, st := range *req.Statements {
			src, err := st.source("statements[" + strconv.Itoa(i) + "]")
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseGroupStatement("statements["+strconv.Itoa(i)+"]", src)
			if err != nil {
				collect(err)
				continue
			}
			p.stmts = append(p.stmts, it)
		}
	}
	if len(errs) > 0 {
		return p, errs
	}
	if dups := repeated(p.opts, "options"); len(dups) > 0 {
		return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
	}
	if dups := repeated(p.stmts, "statements"); len(dups) > 0 {
		return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
	}
	return p, nil
}

// apply replaces the group's options and, or, statements in place.
func (p groupFields) apply(g *model.Group) {
	sc := groupScope("")
	if p.optsSet {
		g.Body = replaceItems(g.Body, isOption[model.GroupItem], p.opts, sc.insOption)
	}
	if p.stmtsSet {
		g.Body = replaceItems(g.Body, isStatement[model.GroupItem], p.stmts, sc.insStatement)
	}
}

// groupPost is the edit of POST /v1/groups, with the new group's id (the
// one sent, else a new one): an id an entity already has is a 409 id_taken;
// the group goes into its parent (default: the top level) after the last
// group there, else at the end. A repeated name is a 409.
func groupPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseGroup(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	// The pipeline words the id by the group's name; an anonymous group
	// keeps its id.
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/groups", Summary: "add group " + p.id}
	if p.parent != nil {
		desc.Summary += " in " + p.parent.String()
	}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		if p.name != "" {
			for _, ga := range findGroups(m) {
				if ga.group.Name == p.name {
					return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a group with this name is already declared"}}}
				}
			}
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		g := &model.Group{ID: p.id, Name: p.name}
		p.apply(g)
		r, err := parentRegion(m, p.parent, g)
		if err != nil {
			return err
		}
		return placeIn(r, g)
	}, desc, p.id, nil
}

// editGroupPatch is the edit of PATCH /v1/groups/{id}: whole-list
// replacement of the options and, or, the statements in place, and a move
// to another parent.
func editGroupPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseGroup(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: groupPath(id), Summary: "edit group " + id}
	if p.parent != nil {
		desc.Summary += "; move to " + p.parent.String()
	}
	return func(m *model.Model) error {
		ga, err := findGroupByID(m, id)
		if err != nil {
			return err
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		p.apply(ga.group)
		if p.parent != nil {
			return moveTo(m, ga.group, ga.body, ga.index, *p.parent)
		}
		return nil
	}, desc, nil
}

// editGroupDelete is the edit of DELETE /v1/groups/{id}. A group that
// still declares anything (hosts, subnets, shared networks, groups,
// classes, keys and zones) is a 409 naming them: a delete never cascades. Its
// own options and statements go with it.
func editGroupDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: groupPath(id), Summary: "delete group " + id}
	return func(m *model.Model) error {
		ga, err := findGroupByID(m, id)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, ga.group); err != nil {
			return err
		}
		var held []string
		for _, it := range ga.group.Body {
			switch n := it.(type) {
			case *model.Host:
				held = append(held, "host "+n.Name)
			case *model.Subnet:
				held = append(held, "subnet "+subnetKey(n))
			case *model.SharedNetwork:
				held = append(held, "shared network "+n.Name)
			case *model.Group:
				held = append(held, "group "+n.ID)
			case *model.Class, *model.Subclass, *model.Key, *model.Zone:
				held = append(held, strings.ToLower(kindName(n)))
			}
		}
		if len(held) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "group", Code: "not_empty",
				Message: "the group still declares: " + listNames(held)}}}
		}
		removeAt(ga.body, ga.index)
		return nil
	}, desc
}

func (s *Server) handleGroupList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, gs, err := maskedGroups(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, ga := range gs {
		v, err := groupView(mm, defs, ga)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "name")
	list, page := pageNamed(r, pg, list, "name", "name")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"groups": list, "page": page})
}

func (s *Server) handleGroupGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, _, err := maskedGroups(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ga, err := findGroupByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := groupView(mm, defs, ga)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
