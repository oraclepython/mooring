package api

import (
	"reflect"
	"strings"

	"github.com/oraclepython/mooring/internal/api/exprjson"
	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/parser"
	"github.com/oraclepython/mooring/internal/validate"
)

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

// isBlock reports whether it is an if, switch, on or define: the blocks
// these routes edit.
func isBlock(it any) bool {
	switch it.(type) {
	case *model.If, *model.Switch, *model.On, *model.Define:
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

// findBlock returns the block of m with ID id (404 when none).
func findBlock(m *model.Model, id string) (any, error) {
	for _, b := range model.Blocks(m) {
		if model.BlockID(b.Block) == id && isBlock(b.Block) {
			return b.Block, nil
		}
	}
	return nil, notFound()
}

// enclosing returns the declaration region whose body holds target,
// through any blocks and branches (statements of a block's bodies are
// parsed in its scope), and the innermost on or define holding
// target (target itself when it is one; nil when none): the block whose
// header sets the context of target's bodies.
func enclosing(m *model.Model, target any) (decl, exec any) {
	var walk func(v reflect.Value, decl, exec any) bool
	walk = func(v reflect.Value, d, ex any) bool {
		it := v.Interface()
		switch it.(type) {
		case *model.On, *model.Define:
			ex = it
		case *model.If, *model.Elsif, *model.Else, *model.Switch:
		default:
			d = it
		}
		if it == target {
			decl, exec = d, ex
			return true
		}
		if f := v.Elem().FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				x := f.Index(i).Elem()
				if x.Kind() == reflect.Pointer && !x.IsNil() && x.Elem().Kind() == reflect.Struct && walk(x, d, ex) {
					return true
				}
			}
		}
		if f := v.Elem().FieldByName("Elsifs"); f.IsValid() {
			for i := range f.Len() {
				if walk(f.Index(i), d, ex) {
					return true
				}
			}
		}
		if f := v.Elem().FieldByName("Else"); f.IsValid() && !f.IsNil() {
			return walk(f, d, ex)
		}
		return false
	}
	walk(reflect.ValueOf(m.Global), m.Global, nil)
	return decl, exec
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

// blockHolds reports whether block b holds block x at any depth.
func blockHolds(b, x any) bool {
	for _, it := range branchItems(b) {
		if it == x || model.BlockID(it) != "" && blockHolds(it, x) {
			return true
		}
	}
	return false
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
