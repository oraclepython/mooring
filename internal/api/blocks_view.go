package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/api/exprjson"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
)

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

// branchText is the expr_text or value_text the view shows for branch br
// ("elsif/N" or "cases/N") of block b; false when b has no such branch.
func branchText(b any, br string) (string, bool) {
	kind, num, _ := strings.Cut(br, "/")
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 || strconv.Itoa(n) != num {
		return "", false
	}
	v := map[string]any{}
	switch x := b.(type) {
	case *model.If:
		if kind == "elsif" && n < len(x.Elsifs) {
			exprView(v, "expr", x.Elsifs[n].Cond, expr.Boolean)
			return v["expr_text"].(string), true
		}
	case *model.Switch:
		_, arms := splitSwitch(x.Body)
		cs, _, _ := casesAndDefault(arms)
		if kind == "cases" && n < len(cs) {
			exprView(v, "value", cs[n].label.(*model.Case).Value, switchType(x.Expr))
			return v["value_text"].(string), true
		}
	}
	return "", false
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
	case *model.On:
		v["events"], v["comments"] = slices.Clone(n.Events), comments(n.Comments)
		if v["body"], err = bv.body(n, anyItems(n.Body)); err != nil {
			return nil, err
		}
	case *model.Define:
		v["name"], v["params"], v["comments"] = n.Name, append([]string{}, n.Params...), comments(n.Comments)
		if v["body"], err = bv.body(n, anyItems(n.Body)); err != nil {
			return nil, err
		}
	case *model.Switch:
		exprView(v, "expr", n.Expr, expr.DataOrNumeric)
		v["comments"] = comments(n.Comments)
		ty := switchType(n.Expr)
		_, arms := splitSwitch(n.Body) // the items before the first label never run: not shown
		cs, def, at := casesAndDefault(arms)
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
