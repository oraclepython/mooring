package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// Conditional, switch, event and function blocks (leg-7b design §2-§3). An
// if, switch, on or define is addressed by its block ID ("<kind>=<uuid>",
// model/ids.go) at /v1/blocks/{id}, wherever it is declared; /v1/{scope}/blocks lists and
// creates the blocks of a scope's own body, /v1/blocks/{id}/blocks those
// nested in a block's branches. A block's branches are part of its
// structure, addressed by position: …/elsif/{n} and …/else of an if,
// …/cases/{n} and …/default of a switch.
//
// A block resource:
//
//	{"id", "kind": "if"|"switch"|"on"|"define", "parent", "body" (not a switch), "comments",
//	 "expr", "expr_text",                                                                      (if, switch)
//	 "elsifs": [{"expr", "expr_text", "body", "comments"}], "else": {"body", "comments"}|null,   (if)
//	 "cases": [{"value", "value_text", "body", "comments"}], "default": {"body", "comments"}|null,
//	 "default_at": n|null,                                                                     (switch)
//	 "events": ["commit"|"release"|"expiry", …],                                               (on)
//	 "name", "params": [name, …]}                                                              (define)
//
// An expression field takes the JSON tree or {"text": "…"}
// (package exprjson); a view shows both (expr and expr_text). A body is a
// list of {"text": statement} (a statement or option parsed in the block's
// context, as …/statements parses one) and {"block": id} (a block nested
// there). A switch has no body: dhcpd never runs the statements before
// its first label, so sending one is 400 no_meaning. default_at is the
// number of cases before the default label. A case value is a constant
// of the switch's type, every case re-checked when expr changes; in a
// data switch a hex constant is the string of those bytes.
//
// An on body holds what the catalogue allows for its events (an expiry has
// no packet; return is a define's); its events are a non-empty set of
// commit, release and expiry, each once, kept in order. A define's name and
// parameters are dhcpd variable names, its name unique in the model (dhcpd
// would let a later define silently replace an earlier one). A define that
// is called anywhere (outside itself) is not deleted, renamed or given
// another number of parameters: 409 naming the callers.
//
// PATCH replaces each field it sends. elsifs and cases are whole lists, so
// they add, remove and reorder branches: an entry {"elsif": n} (a case
// {"case": n}, each n once) keeps the block's current branch n, with its comments,
// replacing only the fields the entry sends. "else" and "default" null
// remove the branch. A nested block must stay somewhere in its block:
// one that a write would drop is a 422 (delete it first). DELETE removes
// the block with everything in it. Two defines that call each other cannot
// be deleted one at a time (each is called): delete the block holding both,
// or edit one so it no longer calls the other first.

// RegisterBlocks registers the block routes: those of /v1/blocks and the
// …/blocks routes of every scope (blockScopes).
func (s *Server) RegisterBlocks() {
	for _, sc := range blockScopes {
		s.HandleFunc("GET "+sc.pattern+"/blocks", s.handleScopeBlocks(sc))
	}
	s.HandleFunc("GET /v1/blocks/{id}", s.handleBlockGet)
	s.HandleFunc("GET /v1/blocks/{id}/blocks", s.handleNestedBlocks)
	for _, br := range []string{"elsif/{n}", "else", "cases/{n}", "default"} {
		s.HandleFunc("GET /v1/blocks/{id}/"+br, s.handleBranchGet(strings.TrimSuffix(br, "/{n}")))
	}
	s.registerWrites("/v1/blocks")
}

// blockScope is a scope whose body may hold blocks: its URL pattern and
// the region it names.
type blockScope struct {
	pattern string
	region  func(m *model.Model, pv []string) (any, error)
}

// blockScopes are the scopes that allow blocks.
var blockScopes = []blockScope{
	{"/v1/global", func(m *model.Model, _ []string) (any, error) { return m.Global, nil }},
	{"/v1/subnets/{id}", func(m *model.Model, pv []string) (any, error) {
		sa, err := findSubnetByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return sa.subnet, nil
	}},
	{"/v1/pools/{id}", func(m *model.Model, pv []string) (any, error) {
		pa, err := findPoolByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return pa.pool, nil
	}},
	{"/v1/shared-networks/{id}", func(m *model.Model, pv []string) (any, error) {
		sa, err := findSharedNetByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return sa.sn, nil
	}},
	{"/v1/groups/{id}", func(m *model.Model, pv []string) (any, error) {
		ga, err := findGroupByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return ga.group, nil
	}},
	{"/v1/reservations/{id}", func(m *model.Model, pv []string) (any, error) {
		h, err := findHostByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return h.host, nil
	}},
	{"/v1/classes/{id}", func(m *model.Model, pv []string) (any, error) {
		ca, err := findClassByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return ca.c, nil
	}},
	{"/v1/subclasses/{id}", func(m *model.Model, pv []string) (any, error) {
		sa, err := findSubclassByID(m, pv[0])
		if err != nil {
			return nil, err
		}
		return sa.sc, nil
	}},
}

func init() { writeRoutes = append(writeRoutes, blockWriteRoutes()...) }

// blockRoute reports whether pattern is a block route.
func blockRoute(pattern string) bool {
	return strings.HasPrefix(pattern, "/v1/blocks") || strings.HasSuffix(pattern, "/blocks")
}

// blockWriteRoutes are the block write endpoints of the route table.
func blockWriteRoutes() []writeRoute {
	created := func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
		return blockResource(op.target.answer)
	}
	location := func(op plannedOp) string { return blockPath(op.target.answer) }
	var out []writeRoute
	for _, sc := range blockScopes {
		out = append(out, writeRoute{method: http.MethodPost, pattern: sc.pattern + "/blocks", status: http.StatusCreated,
			view: created, location: location, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
				return blockPost(b, scopePath(sc.pattern, pv), "", func(m *model.Model) (any, error) { return sc.region(m, pv) })
			}})
	}
	return append(out,
		writeRoute{method: http.MethodPost, pattern: "/v1/blocks/{id}/blocks", status: http.StatusCreated,
			view: created, location: location, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
				return blockPost(b, blockPath(pv[0]), pv[0], nil)
			}},
		writeRoute{method: http.MethodPatch, pattern: "/v1/blocks/{id}", view: blockView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
			p, err := opOf(blockPatch(pv[0], b))
			p.target = entityTarget("block/"+pv[0], present(b, map[string]string{"expr": "expr", "body": "body", "elsifs": "elsifs",
				"else": "else", "cases": "cases", "default": "default", "default_at": "default_at",
				"events": "events", "name": "name", "params": "params"})...)
			return p, err
		}},
		writeRoute{method: http.MethodDelete, pattern: "/v1/blocks/{id}", view: blockView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
			edit, desc := blockDelete(pv[0])
			return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "block/" + pv[0], fields: one(""), removes: one("")}}, nil
		}},
	)
}

// scopePath is pattern with its path variables replaced by pv.
func scopePath(pattern string, pv []string) string {
	seg := strings.Split(pattern, "/")
	i := 0
	for k, s := range seg {
		if strings.HasPrefix(s, "{") && i < len(pv) {
			seg[k] = url.PathEscape(pv[i])
			i++
		}
	}
	return strings.Join(seg, "/")
}

func blockPath(id string) string { return "/v1/blocks/" + url.PathEscape(id) }

// blockView0 answers with the block named by the first path value.
func blockView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return blockResource(pv[0])
}
