package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/api/exprjson"
	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/parser"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// Conditional and switch blocks (leg-7b design §2-§3). An if or switch is
// addressed by its block ID ("b-" and 8 hex digits, model/blockid.go) at
// /v1/blocks/{id}, wherever it is declared; /v1/{scope}/blocks lists and
// creates the blocks of a scope's own body, /v1/blocks/{id}/blocks those
// nested in a block's branches. A block's branches are part of its
// structure, addressed by position: …/elsif/{n} and …/else of an if,
// …/cases/{n} and …/default of a switch.
//
// A block resource:
//
//	{"id", "kind": "if"|"switch", "parent", "expr", "expr_text", "body",
//	 "elsifs": [{"expr", "expr_text", "body", "comments"}], "else": {"body", "comments"}|null,   (if)
//	 "cases": [{"value", "value_text", "body", "comments"}], "default": {"body", "comments"}|null,
//	 "default_at": n|null,                                                                     (switch)
//	 "comments"}
//
// An expression field takes the JSON tree or {"text": "…"}
// (package exprjson); a view shows both (expr and expr_text). A body is a
// list of {"text": statement} (a statement or option parsed in the block's
// context, as …/statements parses one) and {"block": id} (a block nested
// there). A switch's body is the statements before its first label;
// default_at is the number of cases before the default label.
//
// PATCH replaces each field it sends. elsifs and cases are whole lists, so
// they add, remove and reorder branches: an entry {"elsif": n} (a case
// {"case": n}) keeps the block's current branch n, with its comments,
// replacing only the fields the entry sends. "else" and "default" null
// remove the branch. A nested block must stay somewhere in its block:
// one that a write would drop is a 422 (delete it first). DELETE removes
// the block with everything in it.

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

// blockScopes are the scopes that allow if and switch.
var blockScopes = []blockScope{
	{"/v1/global", func(m *model.Model, _ []string) (any, error) { return m.Global, nil }},
	{"/v1/subnets/{net}", func(m *model.Model, pv []string) (any, error) {
		sa, err := findSubnet(m, pv[0])
		if err != nil {
			return nil, err
		}
		return sa.subnet, nil
	}},
	{"/v1/subnets/{net}/pools/{range}", func(m *model.Model, pv []string) (any, error) {
		pa, err := findPool(m, pv[0], pv[1])
		if err != nil {
			return nil, err
		}
		return pa.pool, nil
	}},
	{"/v1/shared-networks/{name}", func(m *model.Model, pv []string) (any, error) {
		sa, err := findSharedNet(m, pv[0])
		if err != nil {
			return nil, err
		}
		return sa.sn, nil
	}},
	{"/v1/groups/{group}", func(m *model.Model, pv []string) (any, error) {
		ga, err := findGroup(m, pv[0])
		if err != nil {
			return nil, err
		}
		return ga.group, nil
	}},
	{"/v1/reservations/{host}", func(m *model.Model, pv []string) (any, error) {
		h, ok := findHost(m, pv[0])
		if !ok {
			return nil, notFound()
		}
		return h.host, nil
	}},
	{"/v1/classes/{name}", func(m *model.Model, pv []string) (any, error) {
		ca, err := findClass(m, pv[0])
		if err != nil {
			return nil, err
		}
		return ca.c, nil
	}},
	{"/v1/classes/{name}/subclasses/{data}", func(m *model.Model, pv []string) (any, error) {
		data, err := subclassKey(pv[1])
		if err != nil {
			return nil, err
		}
		sa, err := findSubclass(m, pv[0], data)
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
				"else": "else", "cases": "cases", "default": "default", "default_at": "default_at"})...)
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

// exprDefs is the one adapter from a model to what exprjson.Decode checks
// an expression against: the catalogue's option registry holding the
// model's option spaces and definitions, and the functions the model
// declares with define, by lower-case name, with their arity.
func exprDefs(m *model.Model) (exprjson.Defs, error) {
	prelude, err := definitionsText(m)
	if err != nil {
		return exprjson.Defs{}, err
	}
	f, err := parser.Parse(prelude)
	if err != nil {
		return exprjson.Defs{}, err
	}
	chk := catalogue.NewChecker()
	chk.Check(f)
	funcs := map[string]int{}
	for _, b := range model.Blocks(m) {
		if d, ok := b.Block.(*model.Define); ok {
			funcs[strings.ToLower(d.Name)] = len(d.Params)
		}
	}
	return exprjson.Defs{Options: chk.Registry().Resolver(), Funcs: funcs}, nil
}

// exprText is the canonical text of n in ctx, compared across paths: a
// tree and its text form, or a non-UTF-8 string and the hex data the JSON
// tree spells it as, are the same constant to dhcpd, so expressions are
// compared by the Format text of their JSON form, never by expr.Equal.
func exprText(n expr.Node, ctx expr.Type) string {
	if j, err := exprjson.Encode(n); err == nil {
		if n2, err := exprjson.Decode(j, ctx, exprjson.Defs{}); err == nil {
			n = n2
		}
	}
	s, _ := expr.Format(n, ctx)
	return s
}

// execCond is the condition of the if block a statement of an executable
// body is rendered in (lineText).
var execCond = func() expr.Node {
	toks, _ := lexer.Lex("exists host-name")
	var ts []lexer.Token
	for _, t := range toks {
		if !t.Kind.IsTrivia() && t.Kind != lexer.EOF {
			ts = append(ts, t)
		}
	}
	n, _, err := expr.ParseIn(ts, expr.Boolean)
	if err != nil {
		panic(err)
	}
	return model.PositionFree(n)
}()

// isBlock reports whether it is an if or switch: the blocks these routes
// edit.
func isBlock(it any) bool {
	switch it.(type) {
	case *model.If, *model.Switch:
		return true
	}
	return false
}

// blockKind is the kind word of a block.
func blockKind(b any) string {
	switch b.(type) {
	case *model.If:
		return "if"
	case *model.Switch:
		return "switch"
	case *model.On:
		return "on"
	case *model.Define:
		return "define"
	}
	return ""
}

// findBlock returns the if or switch of m with ID id (404 when none).
func findBlock(m *model.Model, id string) (any, error) {
	for _, b := range model.Blocks(m) {
		if model.BlockID(b.Block) == id && isBlock(b.Block) {
			return b.Block, nil
		}
	}
	return nil, notFound()
}

// declKind is the validate scope of the declaration region whose body
// holds target, through any blocks and branches: statements of a block's
// bodies are parsed in it.
func declKind(m *model.Model, target any) validate.Kind {
	var found any
	var walk func(v reflect.Value, decl any) bool
	walk = func(v reflect.Value, decl any) bool {
		it := v.Interface()
		switch it.(type) {
		case *model.If, *model.Elsif, *model.Else, *model.Switch, *model.On, *model.Define:
		default:
			decl = it
		}
		if it == target {
			found = decl
			return true
		}
		if f := v.Elem().FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				x := f.Index(i).Elem()
				if x.Kind() == reflect.Pointer && !x.IsNil() && x.Elem().Kind() == reflect.Struct && walk(x, decl) {
					return true
				}
			}
		}
		if f := v.Elem().FieldByName("Elsifs"); f.IsValid() {
			for i := range f.Len() {
				if walk(f.Index(i), decl) {
					return true
				}
			}
		}
		if f := v.Elem().FieldByName("Else"); f.IsValid() && !f.IsNil() {
			return walk(f, decl)
		}
		return false
	}
	walk(reflect.ValueOf(m.Global), m.Global)
	return regionKind(found)
}

// regionKind is the validate scope of declaration region r; a shared
// network and a group parse as a subnet (as their own statements do).
func regionKind(r any) validate.Kind {
	switch r.(type) {
	case *model.Host:
		return validate.Host
	case *model.Subnet, *model.SharedNetwork, *model.Group:
		return validate.Subnet
	case *model.Pool:
		return validate.Pool
	case *model.Class:
		return validate.Class
	case *model.Subclass:
		return validate.Subclass
	}
	return validate.Global
}

// arm is one labelled run of a switch body: its label (a Case or a
// SwitchDefault) and the items up to the next label.
type arm struct {
	label model.SwitchItem
	body  []model.SwitchItem
}

// splitSwitch splits a switch body into the items before its first label
// and its arms.
func splitSwitch(body []model.SwitchItem) (pre []model.SwitchItem, arms []arm) {
	for _, it := range body {
		switch it.(type) {
		case *model.Case, *model.SwitchDefault:
			arms = append(arms, arm{label: it})
			continue
		}
		if len(arms) == 0 {
			pre = append(pre, it)
		} else {
			arms[len(arms)-1].body = append(arms[len(arms)-1].body, it)
		}
	}
	return pre, arms
}

// joinSwitch is the switch body of pre and arms.
func joinSwitch(pre []model.SwitchItem, arms []arm) []model.SwitchItem {
	out := slices.Clone(pre)
	for _, a := range arms {
		out = append(append(out, a.label), a.body...)
	}
	return out
}

// casesAndDefault splits arms into the case arms, the default arm (nil
// when none) and the number of cases before the default.
func casesAndDefault(arms []arm) (cases []arm, def *arm, at int) {
	for i := range arms {
		if _, ok := arms[i].label.(*model.SwitchDefault); ok && def == nil {
			def, at = &arms[i], len(cases)
			continue
		}
		cases = append(cases, arms[i])
	}
	return cases, def, at
}

// switchType is the case type of a switch on n, as the renderer takes it.
func switchType(n expr.Node) expr.Type {
	if n != nil && n.Type() == expr.Data {
		return expr.Data
	}
	return expr.Numeric
}

// Block request bodies.
type (
	// blockRequest is the body of POST and PATCH of a block.
	blockRequest struct {
		ID        json.RawMessage `json:"id"`
		Kind      *string         `json:"kind"`
		Branch    *string         `json:"branch"`
		Expr      json.RawMessage `json:"expr"`
		Body      *[]bodyEntry    `json:"body"`
		Elsifs    *[]elsifEntry   `json:"elsifs"`
		Else      json.RawMessage `json:"else"`
		Cases     *[]caseEntry    `json:"cases"`
		Default   json.RawMessage `json:"default"`
		DefaultAt *int            `json:"default_at"`
		ExprText  json.RawMessage `json:"expr_text"`
		Parent    json.RawMessage `json:"parent"`
		Comments  json.RawMessage `json:"comments"`
	}
	// bodyEntry is one item of a body: a statement's text or a nested
	// block's ID (kind, as a view shows it, is ignored).
	bodyEntry struct {
		Text  *string         `json:"text"`
		Block *string         `json:"block"`
		Kind  json.RawMessage `json:"kind"`
	}
	// elsifEntry is one elsif of an if; Elsif keeps the current branch.
	elsifEntry struct {
		Elsif    *int            `json:"elsif"`
		Expr     json.RawMessage `json:"expr"`
		Body     *[]bodyEntry    `json:"body"`
		ExprText json.RawMessage `json:"expr_text"`
		Comments json.RawMessage `json:"comments"`
	}
	// caseEntry is one case of a switch; Case keeps the current case.
	caseEntry struct {
		Case      *int            `json:"case"`
		Value     json.RawMessage `json:"value"`
		Body      *[]bodyEntry    `json:"body"`
		ValueText json.RawMessage `json:"value_text"`
		Comments  json.RawMessage `json:"comments"`
	}
	// branchEntry is an else or default branch.
	branchEntry struct {
		Body     *[]bodyEntry    `json:"body"`
		Comments json.RawMessage `json:"comments"`
	}
)

// isNull reports whether raw is the JSON null.
func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// parseBlock runs L1 on a block body: shapes and read-only fields. post
// allows id and kind, nested allows branch.
func parseBlock(body []byte, post, nested bool) (blockRequest, *branchEntry, *branchEntry, error) {
	var req blockRequest
	if err := decodeStrict(body, &req); err != nil {
		return req, nil, nil, err
	}
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"expr_text", req.ExprText != nil}, {"parent", req.Parent != nil}, {"branch", !nested && req.Branch != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	kind := ""
	if req.Kind != nil {
		kind = *req.Kind
	}
	if post {
		if kind != "if" && kind != "switch" {
			errs = append(errs, invalidValue("kind", `kind must be "if" or "switch"`))
		}
		if req.Expr == nil || isNull(req.Expr) {
			errs = append(errs, validate.FieldError{Path: "expr", Code: "required", Message: "expr is required"})
		}
		if req.ID != nil {
			var id string
			if json.Unmarshal(req.ID, &id) != nil || !model.ValidBlockID(id) {
				errs = append(errs, invalidValue("id", "id must be b- and 8 lower-case hex digits"))
			}
		}
	} else if req.Kind != nil {
		errs = append(errs, readOnly("kind"))
	}
	if req.Expr != nil && isNull(req.Expr) && !post {
		errs = append(errs, invalidValue("expr", "expr cannot be null"))
	}
	body1 := func(path string, b *[]bodyEntry) {
		if b == nil {
			return
		}
		for i, e := range *b {
			if (e.Text == nil) == (e.Block == nil) {
				errs = append(errs, invalidValue(path+"["+strconv.Itoa(i)+"]", `a body item is {"text": statement} or {"block": id}`))
			}
		}
	}
	body1("body", req.Body)
	if req.Elsifs != nil {
		for i, e := range *req.Elsifs {
			p := "elsifs[" + strconv.Itoa(i) + "]"
			if e.ExprText != nil {
				errs = append(errs, readOnly(p+".expr_text"))
			}
			if e.Comments != nil {
				errs = append(errs, readOnly(p+".comments"))
			}
			body1(p+".body", e.Body)
		}
	}
	if req.Cases != nil {
		for i, e := range *req.Cases {
			p := "cases[" + strconv.Itoa(i) + "]"
			if e.ValueText != nil {
				errs = append(errs, readOnly(p+".value_text"))
			}
			if e.Comments != nil {
				errs = append(errs, readOnly(p+".comments"))
			}
			body1(p+".body", e.Body)
		}
	}
	branch := func(name string, raw json.RawMessage) *branchEntry {
		if raw == nil || isNull(raw) {
			return nil
		}
		var e branchEntry
		if decodeStrict(raw, &e) != nil {
			errs = append(errs, invalidValue(name, name+` must be {"body": [...]} or null`))
			return nil
		}
		if e.Comments != nil {
			errs = append(errs, readOnly(name+".comments"))
		}
		body1(name+".body", e.Body)
		return &e
	}
	els, def := branch("else", req.Else), branch("default", req.Default)
	if post || kind != "" {
		for _, f := range []struct {
			name string
			set  bool
		}{{"elsifs", kind == "switch" && req.Elsifs != nil}, {"else", kind == "switch" && req.Else != nil},
			{"cases", kind == "if" && req.Cases != nil}, {"default", kind == "if" && req.Default != nil}, {"default_at", kind == "if" && req.DefaultAt != nil}} {
			if f.set {
				errs = append(errs, invalidValue(f.name, "an "+kind+" block has no "+f.name))
			}
		}
	}
	if len(errs) > 0 {
		return req, nil, nil, errs
	}
	return req, els, def, nil
}

// builder builds a block's new content from a request at edit time, in
// the model's context: the block's declaration scope, the option
// definitions and the expression defs. old are the nested blocks the block
// holds now and pool its other items, whose comments a statement sent
// again keeps.
type builder struct {
	kind    validate.Kind
	prelude string
	defs    exprjson.Defs
	old     map[string]any
	used    map[string]int
	pool    []any
	taken   []bool
	errs    validate.Errors
}

// newBuilder is the builder for block b (nil for a new block) whose
// statements parse in scope kind.
func newBuilder(m *model.Model, b any, kind validate.Kind) (*builder, error) {
	defs, err := exprDefs(m)
	if err != nil {
		return nil, err
	}
	prelude, err := definitionsText(m)
	if err != nil {
		return nil, err
	}
	bd := &builder{kind: kind, prelude: prelude, defs: defs, old: map[string]any{}, used: map[string]int{}}
	if b != nil {
		for _, it := range branchItems(b) {
			if id := model.BlockID(it); id != "" {
				bd.old[id] = it
			} else {
				bd.pool = append(bd.pool, it)
			}
		}
		bd.taken = make([]bool, len(bd.pool))
	}
	return bd, nil
}

// branchItems are the items of every body of block b (not deeper).
func branchItems(b any) []any {
	var out []any
	switch n := b.(type) {
	case *model.If:
		for _, it := range n.Body {
			out = append(out, it)
		}
		for _, e := range n.Elsifs {
			for _, it := range e.Body {
				out = append(out, it)
			}
		}
		if n.Else != nil {
			for _, it := range n.Else.Body {
				out = append(out, it)
			}
		}
	case *model.Switch:
		for _, it := range n.Body {
			switch it.(type) {
			case *model.Case, *model.SwitchDefault:
				continue
			}
			out = append(out, it)
		}
	}
	return out
}

// expr decodes the expression raw at path where ctx is required.
func (bd *builder) expr(path string, raw json.RawMessage, ctx expr.Type) expr.Node {
	n, err := exprjson.Decode(raw, ctx, bd.defs)
	var es exprjson.Errors
	if errors.As(err, &es) {
		for _, e := range es {
			p := path
			if e.Path != "" {
				p += "." + e.Path
			}
			bd.errs = append(bd.errs, validate.FieldError{Path: p, Code: e.Code, Message: e.Message})
		}
		return nil
	}
	if err != nil {
		bd.errs = append(bd.errs, validate.FieldError{Path: path, Code: exprjson.CodeShape, Message: "expression is not valid"})
		return nil
	}
	return model.PositionFree(n)
}

// body builds the items of a body at path.
func (bd *builder) body(path string, es []bodyEntry) []model.ExecItem {
	out := []model.ExecItem{}
	for i, e := range es {
		p := path + "[" + strconv.Itoa(i) + "]"
		if e.Block != nil {
			b, ok := bd.old[*e.Block]
			if !ok {
				bd.errs = append(bd.errs, validate.FieldError{Path: p + ".block", Code: "unknown_block",
					Message: "the block holds no nested block with this id; create one through …/blocks"})
				continue
			}
			bd.used[*e.Block]++
			out = append(out, b.(model.ExecItem))
			continue
		}
		it, err := validate.ParseExecStatementAfter(bd.kind, bd.prelude, *e.Text)
		if err != nil {
			var fe validate.Errors
			if errors.As(atPath(err, p+".text"), &fe) {
				bd.errs = append(bd.errs, fe...)
			}
			continue
		}
		if errs := validate.RefuseMasked(p+".text", it); len(errs) > 0 {
			bd.errs = append(bd.errs, errs...)
			continue
		}
		bare := bareItem(it)
		for k, x := range bd.pool {
			if !bd.taken[k] && reflect.DeepEqual(bareItem(x), bare) {
				bd.taken[k] = true
				setComments(it, slices.Clone(commentsOf(x)))
				break
			}
		}
		out = append(out, it)
	}
	return out
}

// switchBody is body for a switch.
func (bd *builder) switchBody(path string, es []bodyEntry) []model.SwitchItem {
	var out []model.SwitchItem
	for _, it := range bd.body(path, es) {
		out = append(out, it.(model.SwitchItem))
	}
	return out
}

// checkKept refuses a write that drops or repeats a nested block of the
// block, now holding items.
func (bd *builder) checkKept(items []any) {
	n := map[string]int{}
	for _, it := range items {
		if id := model.BlockID(it); id != "" {
			n[id]++
		}
	}
	var dropped []string
	for id := range bd.old {
		switch {
		case n[id] == 0:
			dropped = append(dropped, id)
		case n[id] > 1:
			bd.errs = append(bd.errs, validate.FieldError{Code: "repeated_block", Message: "nested block " + id + " is placed more than once"})
		}
	}
	if len(dropped) > 0 {
		slices.Sort(dropped)
		bd.errs = append(bd.errs, validate.FieldError{Code: "drops_block",
			Message: "the write drops the nested blocks " + listNames(dropped) + "; delete them through /v1/blocks/{id} first"})
	}
}

// refusal is the 422 of the builder's errors, nil when none.
func (bd *builder) refusal() error {
	if len(bd.errs) == 0 {
		return nil
	}
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: bd.errs}
}

// applyIf applies req to iff (a new if when fresh).
func (bd *builder) applyIf(iff *model.If, req blockRequest, els *branchEntry, fresh bool) error {
	n := *iff
	if req.Expr != nil {
		n.Cond = bd.expr("expr", req.Expr, expr.Boolean)
	}
	if req.Body != nil {
		n.Body = bd.body("body", *req.Body)
	}
	if req.Elsifs != nil {
		n.Elsifs = []*model.Elsif{}
		for i, e := range *req.Elsifs {
			p := "elsifs[" + strconv.Itoa(i) + "]"
			el := &model.Elsif{Body: []model.ExecItem{}}
			if e.Elsif != nil {
				if *e.Elsif < 0 || *e.Elsif >= len(iff.Elsifs) || fresh {
					bd.errs = append(bd.errs, validate.FieldError{Path: p + ".elsif", Code: "unknown_branch", Message: "the if has no elsif with this index"})
					continue
				}
				c := *iff.Elsifs[*e.Elsif]
				el = &c
			} else if e.Expr == nil {
				bd.errs = append(bd.errs, validate.FieldError{Path: p + ".expr", Code: "required", Message: "a new elsif needs expr"})
				continue
			}
			if e.Expr != nil {
				el.Cond = bd.expr(p+".expr", e.Expr, expr.Boolean)
			}
			if e.Body != nil {
				el.Body = bd.body(p+".body", *e.Body)
			}
			n.Elsifs = append(n.Elsifs, el)
		}
		if len(n.Elsifs) == 0 {
			n.Elsifs = nil
		}
	}
	if req.Else != nil {
		n.Else = nil
		if els != nil {
			e := &model.Else{Body: []model.ExecItem{}}
			if iff.Else != nil {
				c := *iff.Else
				e = &c
			}
			if els.Body != nil {
				e.Body = bd.body("else.body", *els.Body)
			}
			n.Else = e
		}
	}
	var items []any
	for _, it := range n.Body {
		items = append(items, it)
	}
	for _, e := range n.Elsifs {
		for _, it := range e.Body {
			items = append(items, it)
		}
	}
	if n.Else != nil {
		for _, it := range n.Else.Body {
			items = append(items, it)
		}
	}
	bd.checkKept(items)
	if err := bd.refusal(); err != nil {
		return err
	}
	*iff = n
	return nil
}

// applySwitch applies req to sw (a new switch when fresh).
func (bd *builder) applySwitch(sw *model.Switch, req blockRequest, def *branchEntry, fresh bool) error {
	n := *sw
	pre, arms := splitSwitch(sw.Body)
	oldCases, oldDef, oldAt := casesAndDefault(arms)
	if req.Expr != nil {
		n.Expr = bd.expr("expr", req.Expr, expr.DataOrNumeric)
	}
	ty := switchType(n.Expr)
	if req.Body != nil {
		pre = bd.switchBody("body", *req.Body)
	}
	cases := oldCases
	if req.Cases != nil {
		cases = nil
		for i, e := range *req.Cases {
			p := "cases[" + strconv.Itoa(i) + "]"
			a := arm{label: &model.Case{}}
			if e.Case != nil {
				if *e.Case < 0 || *e.Case >= len(oldCases) || fresh {
					bd.errs = append(bd.errs, validate.FieldError{Path: p + ".case", Code: "unknown_branch", Message: "the switch has no case with this index"})
					continue
				}
				c := *oldCases[*e.Case].label.(*model.Case)
				a = arm{label: &c, body: oldCases[*e.Case].body}
			} else if e.Value == nil {
				bd.errs = append(bd.errs, validate.FieldError{Path: p + ".value", Code: "required", Message: "a new case needs value"})
				continue
			}
			if e.Value != nil {
				a.label.(*model.Case).Value = bd.caseValue(p+".value", e.Value, ty)
			}
			if e.Body != nil {
				a.body = bd.switchBody(p+".body", *e.Body)
			}
			cases = append(cases, a)
		}
	}
	var dflt *arm
	at := oldAt
	if oldDef != nil {
		c := *oldDef
		dflt = &c
	}
	if req.Default != nil {
		dflt = nil
		if def != nil {
			a := arm{label: &model.SwitchDefault{}}
			if oldDef != nil {
				a = *oldDef
			} else {
				at = len(cases)
			}
			if def.Body != nil {
				a.body = bd.switchBody("default.body", *def.Body)
			}
			dflt = &a
		}
	}
	if req.DefaultAt != nil {
		if dflt == nil || *req.DefaultAt < 0 || *req.DefaultAt > len(cases) {
			bd.errs = append(bd.errs, validate.FieldError{Path: "default_at", Code: "invalid_value",
				Message: "default_at must be from 0 to the number of cases, with a default"})
		}
		at = *req.DefaultAt
	}
	at = max(0, min(at, len(cases)))
	// Case values: each a constant once.
	seen := map[string]int{}
	for i, a := range cases {
		v := a.label.(*model.Case).Value
		if v == nil {
			continue
		}
		k := exprText(v, ty)
		if j, ok := seen[k]; ok {
			bd.errs = append(bd.errs, validate.FieldError{Path: "cases[" + strconv.Itoa(i) + "].value", Code: "duplicate_case",
				Message: "case " + strconv.Itoa(j) + " has the same value; this case would never match"})
		}
		seen[k] = i
	}
	var all []arm
	all = append(all, cases[:at]...)
	if dflt != nil {
		all = append(all, *dflt)
	}
	all = append(all, cases[at:]...)
	n.Body = joinSwitch(pre, all)
	bd.checkKept(branchItems(&n))
	if err := bd.refusal(); err != nil {
		return err
	}
	*sw = n
	return nil
}

// caseValue decodes a case value: a constant of the switch's type ty.
func (bd *builder) caseValue(path string, raw json.RawMessage, ty expr.Type) expr.Node {
	v := bd.expr(path, raw, ty)
	if v == nil {
		return nil
	}
	x := v
	for {
		p, ok := x.(*expr.Paren)
		if !ok {
			break
		}
		x = p.X
	}
	lit, ok := x.(*expr.Literal)
	if !ok || (lit.Kind == expr.LitNumber) != (ty == expr.Numeric) {
		bd.errs = append(bd.errs, validate.FieldError{Path: path, Code: "case_type",
			Message: "a case value must be a constant of the switch's type (" + ty.String() + ")"})
		return nil
	}
	return v
}

// apply applies req to block b at edit time.
func (bd *builder) apply(b any, req blockRequest, els, def *branchEntry, fresh bool) error {
	switch n := b.(type) {
	case *model.If:
		return bd.applyIf(n, req, els, fresh)
	case *model.Switch:
		return bd.applySwitch(n, req, def, fresh)
	}
	return notFound()
}

// blockPost is the edit of POST …/blocks: a new if or switch at the end of
// the scope's body (after its last block of the same kind) or, nested
// (parent is the ID of a block), at the end of the parent's branch named
// by the request's branch ("" the if's body; "elsif/N", "else",
// "cases/N", "default"). The block's ID is the one sent (409 when a block
// has it), else one drawn when the request is planned.
func blockPost(body []byte, path, parent string, region func(*model.Model) (any, error)) (plannedOp, error) {
	req, els, def, err := parseBlock(body, true, parent != "")
	if err != nil {
		return plannedOp{}, err
	}
	var id string
	if req.ID != nil {
		_ = json.Unmarshal(req.ID, &id)
	}
	sent := id != ""
	if !sent {
		id = model.NewBlockID(nil)
	}
	branch := ""
	if req.Branch != nil {
		branch = *req.Branch
	}
	sum := "add " + *req.Kind + " block " + id + " in " + strings.TrimPrefix(path, "/v1/")
	if branch != "" {
		sum += "/" + branch
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: path + "/blocks", Summary: sum}
	edit := func(m *model.Model) error {
		for _, b := range model.Blocks(m) {
			if model.BlockID(b.Block) == id {
				if sent {
					return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "id", Code: "exists", Message: "a block with this id is already declared"}}}
				}
				return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "id_collision", Message: "the drawn block id is in use; send the request again"}}}
			}
		}
		var b any = &model.If{ID: id, Body: []model.ExecItem{}}
		if *req.Kind == "switch" {
			b = &model.Switch{ID: id, Body: []model.SwitchItem{}}
		}
		if region != nil {
			r, err := region(m)
			if err != nil {
				return err
			}
			bd, err := newBuilder(m, nil, declKind(m, r))
			if err != nil {
				return err
			}
			if err := bd.apply(b, req, els, def, true); err != nil {
				return err
			}
			return placeIn(r, b)
		}
		pb, err := findBlock(m, parent)
		if err != nil {
			return err
		}
		bd, err := newBuilder(m, nil, declKind(m, pb))
		if err != nil {
			return err
		}
		if err := bd.apply(b, req, els, def, true); err != nil {
			return err
		}
		return placeInBranch(pb, branch, b.(model.ExecItem))
	}
	return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "block/" + id, fields: one(""), adds: one(""), created: one(""), answer: id}}, nil
}

// branchRefusal is the 422 for a branch the block does not have.
func branchRefusal() error {
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "branch", Code: "unknown_branch",
		Message: `branch must name a branch of the block: "" (an if's body), "elsif/N", "else", "cases/N" or "default"`}}}
}

// placeInBranch appends it to the body of branch br of block b.
func placeInBranch(b any, br string, it model.ExecItem) error {
	kind, n := br, -1
	if k, num, ok := strings.Cut(br, "/"); ok {
		v, err := strconv.Atoi(num)
		if err != nil || v < 0 || strconv.Itoa(v) != num {
			return branchRefusal()
		}
		kind, n = k, v
	}
	switch x := b.(type) {
	case *model.If:
		switch {
		case kind == "" && n < 0:
			x.Body = append(x.Body, it)
		case kind == "elsif" && n >= 0 && n < len(x.Elsifs):
			x.Elsifs[n].Body = append(x.Elsifs[n].Body, it)
		case kind == "else" && n < 0 && x.Else != nil:
			x.Else.Body = append(x.Else.Body, it)
		default:
			return branchRefusal()
		}
		return nil
	case *model.Switch:
		pre, arms := splitSwitch(x.Body)
		cases := 0
		for i, a := range arms {
			_, isCase := a.label.(*model.Case)
			hit := isCase && kind == "cases" && cases == n || !isCase && kind == "default" && n < 0
			if isCase {
				cases++
			}
			if hit {
				arms[i].body = append(arms[i].body, it.(model.SwitchItem))
				x.Body = joinSwitch(pre, arms)
				return nil
			}
		}
	}
	return branchRefusal()
}

// blockPatch is the edit of PATCH /v1/blocks/{id}.
func blockPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	req, els, def, err := parseBlock(body, false, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: blockPath(id), Summary: "edit block " + id}
	return func(m *model.Model) error {
		b, err := findBlock(m, id)
		if err != nil {
			return err
		}
		kind := blockKind(b)
		for _, f := range []struct {
			name string
			set  bool
		}{{"elsifs", kind == "switch" && req.Elsifs != nil}, {"else", kind == "switch" && req.Else != nil},
			{"cases", kind == "if" && req.Cases != nil}, {"default", kind == "if" && req.Default != nil}, {"default_at", kind == "if" && req.DefaultAt != nil}} {
			if f.set {
				return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{invalidValue(f.name, "an "+kind+" block has no "+f.name)}}
			}
		}
		bd, err := newBuilder(m, b, declKind(m, b))
		if err != nil {
			return err
		}
		return bd.apply(b, req, els, def, false)
	}, desc, nil
}

// blockDelete is the edit of DELETE /v1/blocks/{id}: the block goes with
// everything in it.
func blockDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: blockPath(id), Summary: "delete block " + id}
	return func(m *model.Model) error {
		b, err := findBlock(m, id)
		if err != nil {
			return err
		}
		r := model.ParentOf(m, b)
		body := bodyOf(r)
		for i := range body.Len() {
			if body.Index(i).Interface() == b {
				removeAt(body, i)
				return nil
			}
		}
		return notFound()
	}, desc
}

// Views.

// blockViewer renders the views of the blocks of a masked model.
type blockViewer struct {
	mm   *model.Model
	defs []model.GlobalItem
}

// newBlockViewer is the viewer of the masked copy of m.
func newBlockViewer(m *model.Model) (*blockViewer, error) {
	mm, defs, _, err := maskedSubnets(m)
	if err != nil {
		return nil, err
	}
	return &blockViewer{mm: mm, defs: defs}, nil
}

// blockParent is the parent field of block b: viewParent, with the
// declarations it names by type named as their comment anchors are
// ("reservation:HOST", "pool:RANGE", "class:NAME", "subclass:CLASS/DATA").
func blockParent(m *model.Model, b any) string {
	switch r := model.ParentOf(m, b).(type) {
	case *model.Host:
		return "reservation:" + r.Name
	case *model.Pool:
		return "pool:" + poolKey(r)
	case *model.Class:
		return "class:" + string(r.Name)
	case *model.Subclass:
		return "subclass:" + string(r.Class) + "/" + r.Data.Canonical()
	}
	return viewParent(m, b)
}

// exprView is the expr (tree) and text of n in ctx under keys.
func exprView(v map[string]any, key string, n expr.Node, ctx expr.Type) {
	v[key], v[key+"_text"] = nil, ""
	if n == nil {
		return
	}
	if j, err := exprjson.Encode(n); err == nil {
		v[key] = j
	}
	v[key+"_text"], _ = expr.Format(n, ctx)
}

// body is the view of the items of a body of region.
func (bv *blockViewer) body(region any, items []any) ([]map[string]any, error) {
	out := []map[string]any{}
	for _, it := range items {
		if id := model.BlockID(it); id != "" {
			out = append(out, map[string]any{"block": id, "kind": blockKind(it)})
			continue
		}
		t, err := lineText(bv.defs, region, it)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"text": t})
	}
	return out, nil
}

// anyItems converts a typed body to []any.
func anyItems[T any](b []T) []any {
	out := make([]any, len(b))
	for i, x := range b {
		out[i] = x
	}
	return out
}

// view is the resource of block b, with its branches.
func (bv *blockViewer) view(b any) (map[string]any, error) {
	v := map[string]any{"id": model.BlockID(b), "kind": blockKind(b), "parent": blockParent(bv.mm, b)}
	var err error
	switch n := b.(type) {
	case *model.If:
		exprView(v, "expr", n.Cond, expr.Boolean)
		v["comments"] = comments(n.Comments)
		if v["body"], err = bv.body(n, anyItems(n.Body)); err != nil {
			return nil, err
		}
		elsifs := []map[string]any{}
		for _, e := range n.Elsifs {
			ev := map[string]any{"comments": comments(e.Comments)}
			exprView(ev, "expr", e.Cond, expr.Boolean)
			if ev["body"], err = bv.body(e, anyItems(e.Body)); err != nil {
				return nil, err
			}
			elsifs = append(elsifs, ev)
		}
		v["elsifs"], v["else"] = elsifs, nil
		if n.Else != nil {
			ev := map[string]any{"comments": comments(n.Else.Comments)}
			if ev["body"], err = bv.body(n.Else, anyItems(n.Else.Body)); err != nil {
				return nil, err
			}
			v["else"] = ev
		}
	case *model.Switch:
		exprView(v, "expr", n.Expr, expr.DataOrNumeric)
		v["comments"] = comments(n.Comments)
		ty := switchType(n.Expr)
		pre, arms := splitSwitch(n.Body)
		cs, def, at := casesAndDefault(arms)
		if v["body"], err = bv.body(n, anyItems(pre)); err != nil {
			return nil, err
		}
		cases := []map[string]any{}
		for _, a := range cs {
			c := a.label.(*model.Case)
			cv := map[string]any{"comments": comments(c.Comments)}
			exprView(cv, "value", c.Value, ty)
			if cv["body"], err = bv.body(n, anyItems(a.body)); err != nil {
				return nil, err
			}
			cases = append(cases, cv)
		}
		v["cases"], v["default"], v["default_at"] = cases, nil, nil
		if def != nil {
			dv := map[string]any{"comments": comments(commentsOf(def.label))}
			if dv["body"], err = bv.body(n, anyItems(def.body)); err != nil {
				return nil, err
			}
			v["default"], v["default_at"] = dv, at
		}
	}
	return v, nil
}

// blockResource is the view of the block of m with ID id, or the ID alone
// when there is none (after a delete).
func blockResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		bv, err := newBlockViewer(m)
		if err != nil {
			return nil, err
		}
		b, err := findBlock(bv.mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return bv.view(b)
	}
}

// blockList answers with the views of the blocks of body.
func (s *Server) blockList(w http.ResponseWriter, r *http.Request, bv *blockViewer, tag string, body []any) {
	list := []map[string]any{}
	for _, it := range body {
		if !isBlock(it) {
			continue
		}
		v, err := bv.view(it)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"blocks": list})
}

// handleScopeBlocks lists the blocks of scope sc's own body.
func (s *Server) handleScopeBlocks(sc blockScope) http.HandlerFunc {
	vars := writeRoute{pattern: sc.pattern}.vars()
	return func(w http.ResponseWriter, r *http.Request) {
		m, tag, ok := s.readModel(w, r)
		if !ok {
			return
		}
		bv, err := newBlockViewer(m)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var pv []string
		for _, v := range vars {
			pv = append(pv, r.PathValue(v))
		}
		reg, err := sc.region(bv.mm, pv)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		body := bodyOf(reg)
		var its []any
		for i := range body.Len() {
			its = append(its, body.Index(i).Interface())
		}
		s.blockList(w, r, bv, tag, its)
	}
}

// readBlock reads the model and the block of the request's id.
func (s *Server) readBlock(w http.ResponseWriter, r *http.Request) (*blockViewer, any, string, bool) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return nil, nil, "", false
	}
	bv, err := newBlockViewer(m)
	if err != nil {
		s.fail(w, r, err)
		return nil, nil, "", false
	}
	b, err := findBlock(bv.mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return nil, nil, "", false
	}
	return bv, b, tag, true
}

func (s *Server) handleBlockGet(w http.ResponseWriter, r *http.Request) {
	bv, b, tag, ok := s.readBlock(w, r)
	if !ok {
		return
	}
	v, err := bv.view(b)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// handleNestedBlocks lists the blocks nested in a block's branches.
func (s *Server) handleNestedBlocks(w http.ResponseWriter, r *http.Request) {
	bv, b, tag, ok := s.readBlock(w, r)
	if !ok {
		return
	}
	s.blockList(w, r, bv, tag, branchItems(b))
}

// handleBranchGet answers with one branch of a block: kind is "elsif",
// "else", "cases" or "default".
func (s *Server) handleBranchGet(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bv, b, tag, ok := s.readBlock(w, r)
		if !ok {
			return
		}
		v, err := bv.view(b)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var br any
		name := kind
		switch kind {
		case "elsif", "cases":
			list, _ := v[map[string]string{"elsif": "elsifs", "cases": "cases"}[kind]].([]map[string]any)
			n, err := strconv.Atoi(r.PathValue("n"))
			if err == nil && n >= 0 && n < len(list) && strconv.Itoa(n) == r.PathValue("n") {
				br = list[n]
			}
			name += "/" + r.PathValue("n")
		default:
			if m, ok := v[kind].(map[string]any); ok {
				br = m
			}
		}
		bm, ok := br.(map[string]any)
		if !ok {
			s.fail(w, r, notFound())
			return
		}
		bm["block"], bm["branch"] = v["id"], name
		w.Header().Set("ETag", tag)
		writeJSON(w, http.StatusOK, bm)
	}
}
