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
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterFailoverPeers registers the failover peer routes. A peer is
// addressed by its id and holds the peer's substatements (primary, address, mclt, split, ...) as statement
// text.
func (s *Server) RegisterFailoverPeers() {
	s.HandleFunc("GET /v1/failover-peers", s.handlePeerList)
	s.HandleFunc("GET /v1/failover-peers/{id}", s.handlePeerGet)
	s.registerWrites("/v1/failover-peers")
}

func peerPath(id string) string { return "/v1/failover-peers/" + id }

// peerAt is a failover peer found in a model: the block, the key path of its
// enclosing region and its place in that region's Body.
type peerAt struct {
	p      *model.FailoverPeer
	parent string
	body   reflect.Value
	index  int
}

// findPeers returns every failover peer of m wherever it is declared, in
// model order.
func findPeers(m *model.Model) []peerAt {
	var out []peerAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		p, ok := it.(*model.FailoverPeer)
		if ok {
			out = append(out, peerAt{p, parent, body, i})
		}
		return !ok
	})
	return out
}

// findPeerByID returns the failover peer of m with the given id:
// entityByID's refusals, then its place in m.
func findPeerByID(m *model.Model, id string) (peerAt, error) {
	it, err := entityByID(m, id, model.KindFailoverPeer)
	if err != nil {
		return peerAt{}, err
	}
	for _, pa := range findPeers(m) {
		if pa.p == it {
			return pa, nil
		}
	}
	return peerAt{}, notFound()
}

// peerNamed reports whether m declares a failover peer named name.
func peerNamed(m *model.Model, name string) bool {
	return slices.ContainsFunc(findPeers(m), func(pa peerAt) bool { return string(pa.p.Name) == name })
}

// peerStatement builds the Param of a failover peer from statement text
// through L2; any other kind is refused with a message naming where it
// belongs.
func peerStatement(path, text string) (any, error) {
	it, err := validate.ParseStatement(validate.FailoverPeer, text)
	if err != nil {
		return nil, atPath(err, path)
	}
	if p, ok := it.(*model.Param); ok {
		return p, nil
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: "a failover peer takes its own statements only"}}
}

// peerView is the failover peer resource of pa, read from the masked model
// mm whose option definitions are defs.
func peerView(mm *model.Model, defs []model.GlobalItem, pa peerAt) (map[string]any, error) {
	p := pa.p
	parts, err := bodyView(mm, p.Body, func(it model.FailoverPeerItem) (string, error) {
		return renderIn(mm, defs, &model.FailoverPeer{Name: classL2, Body: []model.FailoverPeerItem{bareItem(it).(model.FailoverPeerItem)}})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": p.ID, "name": string(p.Name), "parent": viewParent(mm, p), "statements": parts.stmts,
		"comments": comments(p.Comments), "other": parts.other}, nil
}

// peerResource is the view of the peer of m with the given id, or
// {"id": id} when there is none (after a delete).
func peerResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, err := maskedClasses(m)
		if err != nil {
			return nil, err
		}
		pa, err := findPeerByID(mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return peerView(mm, defs, pa)
	}
}

func peerView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return peerResource(pv[0])
}

// peerRequest is the body of POST and PATCH /v1/failover-peers. ID may be
// sent on POST only; name is required on POST, read-only on PATCH.
type peerRequest struct {
	ID         json.RawMessage    `json:"id"`
	Name       *string            `json:"name"`
	Statements *[]globalStatement `json:"statements"`
	Comments   json.RawMessage    `json:"comments"`
	Parent     json.RawMessage    `json:"parent"`
	Other      json.RawMessage    `json:"other"`
}

// peerFields is a parsed peer request body.
type peerFields struct {
	id, name string
	stmts    []any
	stmtsSet bool
}

// parsePeer runs L1 and L2 on a peer body; post requires name.
func parsePeer(body []byte, post bool) (peerFields, error) {
	var req peerRequest
	if err := decodeStrict(body, &req); err != nil {
		return peerFields{}, err
	}
	var p peerFields
	if post {
		id, err := createID(req.ID, model.KindFailoverPeer)
		if err != nil {
			return peerFields{}, err
		}
		p.id = id
	}
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"parent", req.Parent != nil}, {"other", req.Other != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if post || req.Name != nil {
		switch {
		case req.Name == nil:
			errs = append(errs, required("name"))
		case *req.Name == "" || len(*req.Name) > 255 || strings.ContainsFunc(*req.Name, func(r rune) bool { return r < ' ' || r == 0x7f }):
			errs = append(errs, invalidValue("name", "name must be a failover peer name: 1 to 255 characters, no control character"))
		default:
			src := "failover peer " + model.Text(*req.Name).Canonical() + " {\n}\n"
			if m, _, err := model.FromFileNoSemantic(src); err != nil || len(m.Global.Body) != 1 {
				errs = append(errs, invalidValue("name", "name is not a failover peer name"))
			} else if fp, ok := m.Global.Body[0].(*model.FailoverPeer); !ok || string(fp.Name) != *req.Name {
				errs = append(errs, invalidValue("name", "name is not a failover peer name"))
			} else {
				p.name = *req.Name
			}
		}
	}
	if req.Statements != nil {
		p.stmtsSet = true
		for i, st := range *req.Statements {
			src, err := st.source("statements[" + strconv.Itoa(i) + "]")
			if err != nil {
				var e validate.Errors
				if errors.As(err, &e) {
					errs = append(errs, e...)
				}
				continue
			}
			it, err := peerStatement("statements["+strconv.Itoa(i)+"]", src)
			var e validate.Errors
			if errors.As(err, &e) {
				errs = append(errs, e...)
				continue
			}
			p.stmts = append(p.stmts, it)
		}
	}
	if len(errs) > 0 {
		return p, errs
	}
	if d := repeated(p.stmts, "statements"); len(d) > 0 {
		return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: d}
	}
	return p, nil
}

// apply replaces the peer's statements in place, when the request has them.
func (p peerFields) apply(fp *model.FailoverPeer) {
	if p.stmtsSet {
		fp.Body = replaceItems(fp.Body, isStatement[model.FailoverPeerItem], convertItems[model.FailoverPeerItem](p.stmts), firstOrAfter(isStatement[model.FailoverPeerItem]))
	}
}

// placePeer inserts fp at the top level after the last top-level peer, else
// after the last top-level key, else after the global settings, else first:
// before any pool that may name it (a pool's peer must be declared before it).
func placePeer(g *model.Global, fp *model.FailoverPeer) {
	g.Body = insertAfter(g.Body, model.GlobalItem(fp), func(it model.GlobalItem) bool { _, ok := it.(*model.FailoverPeer); return ok },
		func(it model.GlobalItem) bool { _, ok := it.(*model.Key); return ok || isSetting(it) }, false)
}

// peerPost is the edit of POST /v1/failover-peers, with the new peer's id
// (the one sent, else a new one); an id an entity already has is a 409
// id_taken.
// L3 refuses a peer that no pool names (422 S-peer-unused), so a new peer
// goes in one batch with a pool naming it.
func peerPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parsePeer(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/failover-peers", Summary: "add failover peer " + p.id}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		if peerNamed(m, p.name) {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a failover peer with this name is already declared"}}}
		}
		fp := &model.FailoverPeer{ID: p.id, Name: model.Text(p.name)}
		p.apply(fp)
		placePeer(m.Global, fp)
		return nil
	}, desc, p.id, nil
}

// editPeerPatch is the edit of PATCH /v1/failover-peers/{id}: whole-list
// replacement of the statements, in place. A name given renames the peer,
// and every "failover peer" statement naming it follows.
func editPeerPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parsePeer(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: peerPath(id), Summary: "edit failover peer " + id}
	if p.name != "" {
		desc.Summary = "rename failover peer " + id + " to " + p.name
	}
	return func(m *model.Model) error {
		pa, err := findPeerByID(m, id)
		if err != nil {
			return err
		}
		if old := string(pa.p.Name); p.name != "" && p.name != old {
			if peerNamed(m, p.name) {
				return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a failover peer with this name is already declared"}}}
			}
			renamePeerRefs(m, old, p.name)
			pa.p.Name = model.Text(p.name)
		}
		p.apply(pa.p)
		return nil
	}, desc, nil
}

// editPeerDelete is the edit of DELETE /v1/failover-peers/{id}. A peer
// that a pool's or shared network's "failover peer" names is refused by L3
// (422 S-ref-peer, naming the pool) on the final state, so a batch that
// removes the reference and the peer together succeeds.
func editPeerDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: peerPath(id), Summary: "delete failover peer " + id}
	return func(m *model.Model) error {
		pa, err := findPeerByID(m, id)
		if err != nil {
			return err
		}
		removeAt(pa.body, pa.index)
		return nil
	}, desc
}

func (s *Server) handlePeerList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, err := maskedClasses(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, pa := range findPeers(mm) {
		v, err := peerView(mm, defs, pa)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "name")
	list, page := pageNamed(r, pg, list, "name", "name")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"failover_peers": list, "page": page})
}

func (s *Server) handlePeerGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, err := maskedClasses(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pa, err := findPeerByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := peerView(mm, defs, pa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
