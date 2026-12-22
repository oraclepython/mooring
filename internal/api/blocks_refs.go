package api

import (
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// calledRefusal is the 409 for define d of m called outside block outer
// (d or a block holding it; nil when it is not), naming where it is
// called; what says what the write would do to it.
func calledRefusal(m *model.Model, outer any, d *model.Define, what string) error {
	callers := defineCallers(m, outer, d.Name)
	if len(callers) == 0 {
		return nil
	}
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "called",
		Message: "function " + d.Name + " is called in " + listNames(callers) + "; it cannot be " + what + " while called"}}}
}

// defineCallers are the places of m, outside block outer, holding a call
// of the defined function name: "ID" for the expression of a block
// or its branch, else the parent label of the statement holding it (as a
// block's parent is named), sorted, each once.
func defineCallers(m *model.Model, outer any, name string) []string {
	seen := map[string]bool{}
	var walk func(v reflect.Value, owner string)
	walk = func(v reflect.Value, owner string) {
		it := v.Interface()
		if it == outer {
			return
		}
		if id := model.BlockID(it); id != "" {
			owner = id
		}
		e := v.Elem()
		for i := range e.NumField() {
			f, field := e.Field(i), e.Type().Field(i).Name
			switch {
			case field == "Body" && f.Kind() == reflect.Slice:
				for k := range f.Len() {
					x := f.Index(k).Elem()
					if x.Kind() == reflect.Pointer && !x.IsNil() && x.Elem().Kind() == reflect.Struct {
						walk(x, owner)
					}
				}
			case field == "Elsifs":
				for k := range f.Len() {
					walk(f.Index(k), owner)
				}
			case field == "Else" && f.Kind() == reflect.Pointer && !f.IsNil():
				walk(f, owner)
			case f.CanInterface():
				if n, ok := f.Interface().(expr.Node); ok && n != nil && callsFunc(n, name) {
					label := owner
					switch x := it.(type) {
					case *model.Case, *model.SwitchDefault:
						label = model.ParentLabelOf(m, it)
					case *model.Elsif:
						label = elsifLabel(m, x, owner)
					default:
						if model.BlockID(it) == "" {
							label = blockParent(m, it)
						}
					}
					seen[label] = true
				}
			}
		}
	}
	walk(reflect.ValueOf(m.Global), "global")
	return slices.Sorted(maps.Keys(seen))
}

// elsifLabel names elsif e as "ID/elsif/N" (owner when none holds it).
func elsifLabel(m *model.Model, e *model.Elsif, owner string) string {
	for _, b := range model.Blocks(m) {
		if iff, ok := b.Block.(*model.If); ok {
			if n := slices.Index(iff.Elsifs, e); n >= 0 {
				return iff.ID + "/elsif/" + strconv.Itoa(n)
			}
		}
	}
	return owner
}

// callsFunc reports whether n calls the defined function name (a call of
// a name that is no supported built-in, as expr.Check tells them apart).
func callsFunc(n expr.Node, name string) bool {
	switch x := n.(type) {
	case *expr.Call:
		if l := strings.ToLower(x.Name); l == name {
			if f, ok := expr.Lookup(l); !ok || f.Unsupported != "" {
				return true
			}
		}
		for _, a := range x.Args {
			if callsFunc(a, name) {
				return true
			}
		}
	case *expr.Binary:
		return callsFunc(x.L, name) || callsFunc(x.R, name)
	case *expr.Not:
		return callsFunc(x.X, name)
	case *expr.Paren:
		return callsFunc(x.X, name)
	}
	return false
}

// unboundReads is, per define of m, the names its body reads that nothing
// binds (semantic.UnboundDefineReads), taken before a write.
func unboundReads(m *model.Model) map[*model.Define][]string {
	out := map[*model.Define][]string{}
	for _, b := range model.Blocks(m) {
		if d, ok := b.Block.(*model.Define); ok {
			out[d] = semantic.UnboundDefineReads(m, d)
		}
	}
	return out
}

// unboundRefusal is the 422 when the write of block b (a define, or a block
// in one) left its define reading a name nothing binds that it did not read
// before (before: unboundReads taken ahead of the write), else nil. Names
// an imported define already reads do not block other edits. Deleting the
// global set that a define relies on is not guarded here (the importer's
// S-define-unbound-read warning shows it).
func unboundRefusal(m *model.Model, b any, before map[*model.Define][]string, params bool) error {
	_, ex := enclosing(m, b)
	d, ok := ex.(*model.Define)
	if !ok {
		return nil
	}
	for _, n := range semantic.UnboundDefineReads(m, d) {
		if slices.Contains(before[d], n) {
			continue
		}
		path := "body"
		if params {
			path = "params"
		}
		return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: path, Code: "unbound_read",
			Message: "function " + d.Name + " would read " + n + ", which is neither a parameter nor set anywhere"}}}
	}
	return nil
}

// regionDefinesCalled is the 409 for deleting region (a group, subnet, host
// and the like) when it holds a define called outside it, else nil.
func regionDefinesCalled(m *model.Model, region any) error {
	for _, b := range model.Blocks(m) {
		d, ok := b.Block.(*model.Define)
		if !ok {
			continue
		}
		for p := model.ParentOf(m, d); p != nil; p = model.ParentOf(m, p) {
			if p == region {
				if err := calledRefusal(m, region, d, "deleted"); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}
