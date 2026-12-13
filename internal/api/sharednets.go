package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterSharedNetworks registers the shared-network routes. Shared
// networks are addressed by id; their subnets stay addressable through
// /v1/subnets/{id} and are also listed under the shared network.
func (s *Server) RegisterSharedNetworks() {
	s.HandleFunc("GET /v1/shared-networks", s.handleSharedNetList)
	s.HandleFunc("GET /v1/shared-networks/{id}", s.handleSharedNetGet)
	s.HandleFunc("GET /v1/shared-networks/{id}/subnets", s.handleSharedNetSubnets)
	s.registerWrites("/v1/shared-networks")
}

// sharedNetAt is a shared network found in a model: the block, the key path
// of its enclosing region and its place in that region's Body.
type sharedNetAt struct {
	sn     *model.SharedNetwork
	parent string
	body   reflect.Value
	index  int
}

// sharedNetKey is the form of a shared-network name dhcpd compares: ASCII
// case folded.
func sharedNetKey(name string) string { return keyID(name) }

func sharedNetPath(id string) string { return "/v1/shared-networks/" + id }

// findSharedNets returns every shared network of m wherever it is declared,
// in model order.
func findSharedNets(m *model.Model) []sharedNetAt {
	var out []sharedNetAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		sn, ok := it.(*model.SharedNetwork)
		if ok {
			out = append(out, sharedNetAt{sn, parent, body, i})
		}
		return !ok
	})
	return out
}

// findSharedNetByID returns the shared network of m with the given id:
// entityByID's refusals, then its place in m.
func findSharedNetByID(m *model.Model, id string) (sharedNetAt, error) {
	it, err := entityByID(m, id, model.KindSharedNetwork)
	if err != nil {
		return sharedNetAt{}, err
	}
	for _, sa := range findSharedNets(m) {
		if sa.sn == it {
			return sa, nil
		}
	}
	return sharedNetAt{}, notFound()
}

// sharedNetScope is the shared network with the given id: options and
// statements are placed after the last of their kind, else first. Summaries
// name it by id (the pipeline words it by name).
func sharedNetScope(id string) scope[model.SharedNetworkItem] {
	return scope[model.SharedNetworkItem]{
		path: sharedNetPath(id),
		sum:  func(verb, what string) string { return verb + " " + what + " of shared network " + id },
		on: func(m *model.Model, f func([]model.SharedNetworkItem) ([]model.SharedNetworkItem, error)) (err error) {
			sa, err := findSharedNetByID(m, id)
			if err != nil {
				return err
			}
			sa.sn.Body, err = f(sa.sn.Body)
			return err
		},
		parseOption: func(path, op, optName, value string, late *lateOptions) (*model.Option, error) {
			return parseOptionIn(validate.Subnet, path, op, optName, value, late)
		},
		parseStatement: func(path, text string) (any, error) { return parseSharedNetStatement(path, text) },
		insOption:      firstOrAfter(isOption[model.SharedNetworkItem]),
		insStatement:   firstOrAfter(isStatement[model.SharedNetworkItem]),
	}
}

// parseSharedNetStatement builds a Param or Permit of a shared network from
// statement text through L2; any other kind is refused with a message
// naming where it belongs.
func parseSharedNetStatement(path, text string) (model.SharedNetworkItem, error) {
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
		msg = "options are managed through PUT /v1/shared-networks/{id}/options/{name}"
	default:
		msg = "this statement is not managed through /v1/shared-networks/{id}/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// sharedNetView is the shared-network resource of sa, read from the masked
// model mm whose option definitions are defs.
func sharedNetView(mm *model.Model, defs []model.GlobalItem, sa sharedNetAt) (map[string]any, error) {
	sn := sa.sn
	// text renders it, without comments, alone in a shared network after the
	// option definitions and returns its lines, unindented, without the
	// final ";".
	text := func(it model.SharedNetworkItem) (string, error) {
		wrap := model.SharedNetwork{Name: "mooring-l2", Body: []model.SharedNetworkItem{bareItem(it).(model.SharedNetworkItem)}}
		out, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: append(slices.Clone(defs), &wrap)}})
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		hdr := len(lines) - 1
		for hdr > 0 && !strings.HasPrefix(lines[hdr], "shared-network ") {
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
	subnets := []string{}
	for _, it := range sn.Body {
		switch n := it.(type) {
		case *model.Subnet:
			subnets = append(subnets, subnetKey(n))
		case *model.Host:
			// A reservation, managed through /v1/reservations.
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
	return map[string]any{"id": sn.ID, "name": sn.Name, "parent": viewParent(mm, sn), "options": opts, "statements": stmts,
		"subnets": subnets, "comments": comments(sn.Comments), "other": other}, nil
}

// maskedSharedNets is the masked copy of m, its option definitions and its
// shared networks.
func maskedSharedNets(m *model.Model) (*model.Model, []model.GlobalItem, []sharedNetAt, error) {
	mm, defs, _, err := maskedSubnets(m)
	if err != nil {
		return nil, nil, nil, err
	}
	return mm, defs, findSharedNets(mm), nil
}

// sharedNetResource is the view of the shared network of m with the given
// id, or {"id": id} when there is none (after a delete).
func sharedNetResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, _, err := maskedSharedNets(m)
		if err != nil {
			return nil, err
		}
		sa, err := findSharedNetByID(mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return sharedNetView(mm, defs, sa)
	}
}

// sharedNetView0 answers with the shared network whose id is the first
// path value.
func sharedNetView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return sharedNetResource(pv[0])
}

// sharedNetRequest is the body of POST and PATCH /v1/shared-networks. ID
// and name may be sent on POST only.
type sharedNetRequest struct {
	ID         json.RawMessage    `json:"id"`
	Name       *string            `json:"name"`
	Options    *[]globalOption    `json:"options"`
	Statements *[]globalStatement `json:"statements"`
	Comments   json.RawMessage    `json:"comments"`
	Parent     json.RawMessage    `json:"parent"`
	Other      json.RawMessage    `json:"other"`
	Subnets    json.RawMessage    `json:"subnets"`
}

// sharedNetFields is a parsed sharedNetRequest.
type sharedNetFields struct {
	id, name          string
	opts, stmts       []model.SharedNetworkItem
	optsSet, stmtsSet bool
	late              lateOptions
	parent            *parentRef // PATCH only: move (parents.go)
}

// parseSharedNet runs L1 and L2 on a shared-network body; post allows name.
func parseSharedNet(body []byte, post bool) (sharedNetFields, error) {
	var req sharedNetRequest
	if err := decodeStrict(body, &req); err != nil {
		return sharedNetFields{}, err
	}
	var p sharedNetFields
	if post {
		id, err := createID(req.ID, model.KindSharedNetwork)
		if err != nil {
			return sharedNetFields{}, err
		}
		p.id = id
	}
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
	}{{"id", !post && req.ID != nil}, {"parent", post && req.Parent != nil}, {"other", req.Other != nil}, {"subnets", req.Subnets != nil}, {"name", !post && req.Name != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if !post {
		var e validate.Errors
		p.parent, e = parseParent(req.Parent)
		errs = append(errs, e...)
	}
	if post {
		if req.Name == nil {
			errs = append(errs, required("name"))
		} else if e := keyNameErr("name", *req.Name); e != nil {
			errs = append(errs, e...)
		} else if it, err := parseDecl("shared-network \""+*req.Name+"\" {\n}\n", "shared network"); err != nil {
			collect(err)
		} else if sn, ok := it.(*model.SharedNetwork); !ok || sn.Name != *req.Name {
			errs = append(errs, invalidValue("name", "name is not a shared-network name"))
		} else {
			p.name = *req.Name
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
			it, err := parseSharedNetStatement("statements["+strconv.Itoa(i)+"]", src)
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

// apply replaces the shared network's options and, or, statements in place.
func (p sharedNetFields) apply(sn *model.SharedNetwork) {
	sc := sharedNetScope("")
	if p.optsSet {
		sn.Body = replaceItems(sn.Body, isOption[model.SharedNetworkItem], p.opts, sc.insOption)
	}
	if p.stmtsSet {
		sn.Body = replaceItems(sn.Body, isStatement[model.SharedNetworkItem], p.stmts, sc.insStatement)
	}
}

// placeSharedNet inserts sn at the top level after the last top-level
// shared network, else at the end.
func placeSharedNet(g *model.Global, sn *model.SharedNetwork) {
	g.Body = insertAfter(g.Body, model.GlobalItem(sn), func(it model.GlobalItem) bool { _, ok := it.(*model.SharedNetwork); return ok }, nil, true)
}

// sharedNetPost is the edit of POST /v1/shared-networks, with the new
// shared network's id (the one sent, else a new one); an id an entity
// already has is a 409 id_taken. It is created empty at the top level; dhcpd
// refuses an empty shared network, so L3 refuses it (S-sharednet-empty)
// unless the same batch moves or adds a subnet into it.
func sharedNetPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseSharedNet(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/shared-networks", Summary: "add shared network " + p.id}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		if slices.ContainsFunc(findSharedNets(m), func(sa sharedNetAt) bool { return sharedNetKey(sa.sn.Name) == sharedNetKey(p.name) }) {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a shared network with this name is already declared"}}}
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		c := &model.SharedNetwork{ID: p.id, Name: p.name}
		p.apply(c)
		placeSharedNet(m.Global, c)
		return nil
	}, desc, p.id, nil
}

// editSharedNetPatch is the edit of PATCH /v1/shared-networks/{id}:
// whole-list replacement of the options and, or, the statements, in place.
func editSharedNetPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseSharedNet(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: sharedNetPath(id), Summary: "edit shared network " + id}
	return func(m *model.Model) error {
		sa, err := findSharedNetByID(m, id)
		if err != nil {
			return err
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		p.apply(sa.sn)
		if p.parent != nil {
			return moveTo(m, sa.sn, sa.body, sa.index, *p.parent)
		}
		return nil
	}, desc, nil
}

// editSharedNetDelete is the edit of DELETE /v1/shared-networks/{id}. A
// shared network that still holds subnets (or hosts, pools, groups, classes
// and the like) is a 409 naming them: a delete never cascades. A batch
// deleting them first succeeds.
func editSharedNetDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: sharedNetPath(id), Summary: "delete shared network " + id}
	return func(m *model.Model) error {
		sa, err := findSharedNetByID(m, id)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, sa.sn); err != nil {
			return err
		}
		var subnets, rest []string
		for _, it := range sa.sn.Body {
			switch n := it.(type) {
			case *model.Subnet:
				subnets = append(subnets, subnetKey(n))
			case *model.Host:
				rest = append(rest, "host "+n.Name)
			case *model.Pool, *model.Group, *model.Class, *model.Subclass, *model.Key, *model.Zone, *model.FailoverPeer:
				rest = append(rest, strings.ToLower(kindName(n)))
			}
		}
		var errs validate.Errors
		if len(subnets) > 0 {
			errs = append(errs, validate.FieldError{Path: "subnets", Code: "not_empty", Message: "the shared network still holds subnets: " + listNames(subnets)})
		}
		if len(rest) > 0 {
			errs = append(errs, validate.FieldError{Path: "other", Code: "not_empty", Message: "the shared network still holds: " + listNames(rest)})
		}
		if len(errs) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: errs}
		}
		removeAt(sa.body, sa.index)
		return nil
	}, desc
}

func (s *Server) handleSharedNetList(w http.ResponseWriter, r *http.Request) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, nets, err := maskedSharedNets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, sa := range nets {
		v, err := sharedNetView(mm, defs, sa)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "name")
	q := r.URL.Query().Get("q")
	list = slices.DeleteFunc(list, func(v map[string]any) bool { return !matchQ(q, strOf(v["name"])) })
	sort.SliceStable(list, func(i, j int) bool { return strOf(list[i]["name"]) < strOf(list[j]["name"]) })
	list, page := applyPage(list, pg)
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"shared_networks": list, "page": page})
}

func (s *Server) handleSharedNetGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, _, err := maskedSharedNets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sa, err := findSharedNetByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := sharedNetView(mm, defs, sa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// handleSharedNetSubnets lists the subnets declared directly in a shared
// network, as /v1/subnets shows them.
func (s *Server) handleSharedNetSubnets(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, subnets, err := maskedSubnets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sa, err := findSharedNetByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, sub := range subnets {
		if !slices.ContainsFunc(sa.sn.Body, func(it model.SharedNetworkItem) bool { return it == model.SharedNetworkItem(sub.subnet) }) {
			continue
		}
		v, err := subnetView(mm, defs, sub)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"subnets": list})
}
