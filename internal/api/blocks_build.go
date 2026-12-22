package api

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/api/exprjson"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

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

// builder builds a block's new content from a request at edit time, in
// the model's context: the block's declaration scope, the option
// definitions, the expression defs and the header of the innermost on or
// define its bodies run in (exec; "" for none). old are the nested blocks
// the block holds now and pool its other items, whose comments a statement
// sent again keeps.
type builder struct {
	kind    validate.Kind
	prelude string
	defs    exprjson.Defs
	exec    string
	old     map[string]any
	used    map[string]int
	pool    []any
	taken   []bool
	errs    validate.Errors
}

// newBuilder is the builder for block b (nil for a new block) whose
// statements sit under where: b itself, or the region or block a new block
// is created in.
func newBuilder(m *model.Model, b, where any) (*builder, error) {
	defs, err := exprDefs(m)
	if err != nil {
		return nil, err
	}
	prelude, err := definitionsText(m)
	if err != nil {
		return nil, err
	}
	decl, ex := enclosing(m, where)
	bd := &builder{kind: regionKind(decl), prelude: prelude, defs: defs, old: map[string]any{}, used: map[string]int{}}
	switch x := ex.(type) {
	case *model.On:
		bd.setOn(x.Events)
	case *model.Define:
		bd.setDefine(x.Name, x.Params)
	}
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

// setOn sets the context of an on body with events: its header, and the
// expression flags of its events (catalogue.BodyContext).
func (bd *builder) setOn(events []string) {
	bd.exec = "on " + strings.Join(events, " or ")
	bd.defs.Flags = 0
	for _, e := range events {
		if e == "expiry" {
			bd.defs.Flags |= expr.Lease
		} else {
			bd.defs.Flags |= expr.Packet | expr.Lease
		}
	}
}

// setDefine sets the context of the body of a define of name and params.
func (bd *builder) setDefine(name string, params []string) {
	bd.exec = "define " + name + "(" + strings.Join(params, ", ") + ")"
	bd.defs.Flags = expr.Packet | expr.Lease
}

// branchItems are the items of every body of block b (not deeper).
func branchItems(b any) []any {
	var out []any
	switch n := b.(type) {
	case *model.On:
		for _, it := range n.Body {
			out = append(out, it)
		}
	case *model.Define:
		for _, it := range n.Body {
			out = append(out, it)
		}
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
		it, err := validate.ParseExecStatementIn(bd.kind, bd.prelude, validate.ExecBody{Header: bd.exec, Funcs: bd.defs.Funcs}, *e.Text)
		if err != nil {
			var fe validate.Errors
			if errors.As(atPath(err, p+".text"), &fe) {
				bd.errs = append(bd.errs, fe...)
			} else {
				bd.errs = append(bd.errs, invalidValue(p+".text", "the statement is not valid: "+err.Error()))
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
	// typed: the switch's type is known; after a failed expr the case
	// values are decoded in either context and not type-checked.
	typed, ctx := true, expr.DataOrNumeric
	if req.Expr != nil {
		n.Expr = bd.expr("expr", req.Expr, expr.DataOrNumeric)
		typed = n.Expr != nil
	}
	ty := switchType(n.Expr)
	if typed {
		ctx = ty
	}
	cases := oldCases
	paths := make([]string, len(cases))
	for i := range paths {
		paths[i] = "cases[" + strconv.Itoa(i) + "].value"
	}
	if req.Cases != nil {
		cases, paths = nil, nil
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
				a.label.(*model.Case).Value = bd.caseValue(p+".value", e.Value, ctx)
			}
			if e.Body != nil {
				a.body = bd.switchBody(p+".body", *e.Body)
			}
			cases = append(cases, a)
			paths = append(paths, p+".value")
		}
	}
	// Every case of the result, kept or new, is a constant of the
	// switch's type: a PATCH of expr re-checks the kept ones.
	if typed {
		for i, a := range cases {
			if v := a.label.(*model.Case).Value; v != nil && !caseTyped(v, ty) {
				bd.errs = append(bd.errs, validate.FieldError{Path: paths[i], Code: "case_type",
					Message: "a case value must be a constant of the switch's type (" + ty.String() + ")"})
			}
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
			bd.errs = append(bd.errs, validate.FieldError{Path: paths[i], Code: "duplicate_case",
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

// caseValue decodes a case value in context ctx. In a data switch a hex
// constant is the string of those bytes: dhcpd's case grammar takes no
// colon-separated hex (case ff:61: does not parse), and a non-UTF-8
// string's view spells it as hex, so GET → PATCH round-trips.
func (bd *builder) caseValue(path string, raw json.RawMessage, ctx expr.Type) expr.Node {
	v := bd.expr(path, raw, ctx)
	if lit, ok := unparen(v).(*expr.Literal); ok && ctx == expr.Data && lit.Kind == expr.LitHex {
		lit.Kind = expr.LitString
	}
	return v
}

// unparen is n without enclosing parentheses.
func unparen(n expr.Node) expr.Node {
	for {
		p, ok := n.(*expr.Paren)
		if !ok {
			return n
		}
		n = p.X
	}
}

// caseTyped reports whether case value v is a constant of type ty.
func caseTyped(v expr.Node, ty expr.Type) bool {
	lit, ok := unparen(v).(*expr.Literal)
	return ok && (lit.Kind == expr.LitNumber) == (ty == expr.Numeric)
}

// apply applies req to block b of m at edit time.
func (bd *builder) apply(m *model.Model, b any, req blockRequest, els, def *branchEntry, fresh bool) error {
	switch n := b.(type) {
	case *model.If:
		return bd.applyIf(n, req, els, fresh)
	case *model.Switch:
		return bd.applySwitch(n, req, def, fresh)
	case *model.On:
		return bd.applyOn(m, n, req)
	case *model.Define:
		return bd.applyDefine(m, n, req)
	}
	return notFound()
}

// recheckNested re-parses the statements of the blocks nested in block n
// (the changed copy of orig, a block of m) under the builder's header, which
// a write of events or parameters may have changed: each error is a 422 at
// body naming the nested block.
func (bd *builder) recheckNested(m *model.Model, orig, n any) {
	decl, _ := enclosing(m, orig)
	_, defs, _, err := maskedSubnets(m)
	if err != nil {
		bd.errs = append(bd.errs, invalidValue("body", err.Error()))
		return
	}
	var walk func(b any)
	walk = func(b any) {
		for _, it := range branchItems(b) {
			id := model.BlockID(it)
			if id == "" {
				continue
			}
			switch it.(type) {
			case *model.If, *model.Switch:
			default:
				continue
			}
			for _, st := range branchItems(it) {
				if model.BlockID(st) != "" {
					continue
				}
				text, err := lineText(defs, decl, st)
				if err == nil {
					_, err = validate.ParseExecStatementIn(bd.kind, bd.prelude, validate.ExecBody{Header: bd.exec, Funcs: bd.defs.Funcs}, text)
				}
				if err != nil {
					bd.errs = append(bd.errs, invalidValue("body", "in nested block "+id+": "+err.Error()))
				}
			}
			walk(it)
		}
	}
	walk(n)
}

// applyOn applies req to on: its events, then its body in their context.
func (bd *builder) applyOn(m *model.Model, on *model.On, req blockRequest) error {
	n := *on
	if req.Events != nil {
		n.Events = lowerAll(*req.Events)
		bd.setOn(n.Events)
	}
	if req.Body != nil {
		n.Body = bd.body("body", *req.Body)
	}
	bd.checkKept(branchItems(&n))
	bd.recheckNested(m, on, &n)
	if err := bd.refusal(); err != nil {
		return err
	}
	*on = n
	return nil
}

// applyDefine applies req to d, a define of m (new when d.Name is ""):
// its name and parameters, then its body, where the function itself is
// callable with its new arity. A name another define has is a 409; so is
// a new name or arity for a function called outside itself.
func (bd *builder) applyDefine(m *model.Model, d *model.Define, req blockRequest) error {
	n := *d
	if req.Name != nil {
		n.Name = strings.ToLower(*req.Name)
	}
	if req.Params != nil {
		n.Params = slices.Clone(*req.Params)
	}
	for _, b := range model.Blocks(m) {
		if o, ok := b.Block.(*model.Define); ok && o != d && o.Name == n.Name {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists",
				Message: "a function of this name is already defined (" + model.BlockID(o) + "); dhcpd would let one silently replace the other"}}}
		}
	}
	if d.Name != "" && (n.Name != d.Name || len(n.Params) != len(d.Params)) {
		if err := calledRefusal(m, d, d, "renamed or given another number of parameters"); err != nil {
			return err
		}
	}
	funcs := maps.Clone(bd.defs.Funcs)
	if funcs == nil {
		funcs = map[string]int{}
	}
	delete(funcs, d.Name)
	funcs[n.Name] = len(n.Params)
	bd.defs.Funcs = funcs
	bd.setDefine(n.Name, n.Params)
	if req.Body != nil {
		n.Body = bd.body("body", *req.Body)
	}
	bd.checkKept(branchItems(&n))
	bd.recheckNested(m, d, &n)
	if err := bd.refusal(); err != nil {
		return err
	}
	*d = n
	return nil
}
