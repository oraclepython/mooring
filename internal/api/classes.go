package api

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterClasses registers the class and subclass routes. Classes are keyed
// by name (the exact bytes dhcpd compares); a subclass by its class and its
// data in dhcpd's text form (a quoted string or colon-separated hex),
// URL-encoded. Match expressions are accepted and shown as text.
func (s *Server) RegisterClasses() {
	s.HandleFunc("GET /v1/classes", s.handleClassList)
	s.HandleFunc("GET /v1/classes/{name}", s.handleClassGet)
	s.HandleFunc("GET /v1/classes/{name}/subclasses", s.handleSubclassList)
	s.HandleFunc("GET /v1/classes/{name}/subclasses/{data}", s.handleSubclassGet)
	s.registerWrites("/v1/classes")
}

// classL2 is the placeholder name of the synthetic class and subclass that
// statement text and views are rendered in.
const classL2 = "mooring-l2"

// classKeywords are the spellings of a class declaration.
var classKeywords = []string{"class", "vendor-class", "user-class"}

func classPath(name string) string { return "/v1/classes/" + url.PathEscape(name) }

func subclassPath(class string, data model.Value) string {
	return classPath(class) + "/subclasses/" + url.PathEscape(data.Canonical())
}

// dataBytes is the data of a subclass as dhcpd matches it: a quoted string
// and the same bytes in hex are the same subclass.
func dataBytes(v model.Value) []byte {
	switch d := v.(type) {
	case model.Text:
		return []byte(d)
	case model.HexData:
		return d
	}
	return []byte(v.Canonical())
}

// subclassEntityKey is the batch entity of the subclass the URL key key names
// (a key that is no data names none and stands for itself).
func subclassEntityKey(class, key string) string {
	if data, err := subclassKey(key); err == nil {
		return subclassEntity(class, data)
	}
	return "subclass/" + class + "/x:" + key
}

// subclassEntity is the batch entity of a subclass of class with data.
func subclassEntity(class string, data model.Value) string {
	return "subclass/" + class + "/" + hex.EncodeToString(dataBytes(data))
}

// classAt is a class found in a model: the block, the label of its
// enclosing region (viewParent) and its place in that region's Body.
type classAt struct {
	c      *model.Class
	parent string
	body   reflect.Value
	index  int
}

// subclassAt is a subclass found in a model.
type subclassAt struct {
	sc     *model.Subclass
	parent string
	body   reflect.Value
	index  int
}

// findClasses returns every class of m wherever it is declared, in model
// order.
func findClasses(m *model.Model) []classAt {
	var out []classAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		c, ok := it.(*model.Class)
		if ok {
			out = append(out, classAt{c, viewParent(m, c), body, i})
		}
		return !ok
	})
	return out
}

// findSubclasses returns every subclass of m, in model order.
func findSubclasses(m *model.Model) []subclassAt {
	var out []subclassAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		sc, ok := it.(*model.Subclass)
		if ok {
			out = append(out, subclassAt{sc, viewParent(m, sc), body, i})
		}
		return !ok
	})
	return out
}

// subclassesOf returns the subclasses of the class named name.
func subclassesOf(m *model.Model, name string) []subclassAt {
	return slices.DeleteFunc(findSubclasses(m), func(s subclassAt) bool { return string(s.sc.Class) != name })
}

// findClass returns the one class of m named name: 404 when there is none,
// 409 when the name is declared more than once.
func findClass(m *model.Model, name string) (classAt, error) {
	var hit []classAt
	for _, ca := range findClasses(m) {
		if string(ca.c.Name) == name {
			hit = append(hit, ca)
		}
	}
	switch len(hit) {
	case 0:
		return classAt{}, notFound()
	case 1:
		return hit[0], nil
	}
	return classAt{}, ambiguousName("classes")
}

// ambiguousName is the 409 for a name that several declarations share.
func ambiguousName(what string) error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "ambiguous", Message: "several " + what + " have this name; the request is ambiguous"}}}
}

// findSubclass returns the one subclass of class matching data (404 when
// there is none, 409 when several match).
func findSubclass(m *model.Model, class string, data model.Value) (subclassAt, error) {
	var hit []subclassAt
	for _, sa := range subclassesOf(m, class) {
		if bytes.Equal(dataBytes(sa.sc.Data), dataBytes(data)) {
			hit = append(hit, sa)
		}
	}
	switch len(hit) {
	case 0:
		return subclassAt{}, notFound()
	case 1:
		return hit[0], nil
	}
	return subclassAt{}, ambiguousName("subclasses")
}

// parseSubclassData reads data, a subclass's match data in dhcpd's text
// form, through the importer; it must be exactly one string or hex value.
func parseSubclassData(data string) (model.Value, bool) {
	m, _, err := model.FromFileNoSemantic("subclass \"" + classL2 + "\" " + data + ";\n")
	if err != nil || len(m.Global.Body) != 1 || len(model.CommentAnchors(m)) != 0 {
		return nil, false
	}
	sc, ok := m.Global.Body[0].(*model.Subclass)
	if !ok || string(sc.Class) != classL2 || len(sc.Body) != 0 {
		return nil, false
	}
	switch sc.Data.(type) {
	case model.Text, model.HexData:
		return sc.Data, true
	}
	return nil, false
}

// subclassKey reads a URL key into subclass data: a key that is no data is
// a 404, as no subclass can have it.
func subclassKey(key string) (model.Value, error) {
	v, ok := parseSubclassData(key)
	if !ok {
		return nil, notFound()
	}
	return v, nil
}

// classExprText is the rendering of the match expression c, or "" when it
// cannot be rendered.
func classExprText(c *model.ClassExpr) string {
	out, err := render.Render(&model.Model{Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{
		&model.Class{Keyword: "class", Name: classL2, Body: []model.ClassItem{bareItem(c).(model.ClassItem)}}}}})
	if err != nil {
		return ""
	}
	return string(out)
}

// isClassExpr reports whether it is a match expression.
func isClassExpr(it any) bool { _, ok := it.(*model.ClassExpr); return ok }

// exprSlot is the dhcpd class field a class expression sets: "match if"
// sets the class's expression, "match" and "spawn with" both set its
// submatch (server/confpars.c: "can't override existing submatch/spawn").
// A class holds at most one expression per slot; "match if" and a
// submatch may share a class (the match if gates the submatch).
func exprSlot(keyword string) string {
	if keyword == "match if" {
		return keyword
	}
	return "submatch"
}

// classScope is the class named name: options and statements are placed
// after the last of their kind, else first.
func classScope(name string) scope[model.ClassItem] {
	return scope[model.ClassItem]{
		path: classPath(name),
		sum:  func(verb, what string) string { return verb + " " + what + " of class " + name },
		on: func(m *model.Model, f func([]model.ClassItem) ([]model.ClassItem, error)) (err error) {
			ca, err := findClass(m, name)
			if err != nil {
				return err
			}
			ca.c.Body, err = f(ca.c.Body)
			return err
		},
		parseOption: func(path, op, optName, value string, late *lateOptions) (*model.Option, error) {
			return parseOptionIn(validate.Class, path, op, optName, value, late)
		},
		parseStatement: func(path, text string) (any, error) { return parseClassStatement(validate.Class, path, text, nil) },
		parseStatementLate: func(path, text string, late *lateExprs) (any, error) {
			return parseClassStatement(validate.Class, path, text, late)
		},
		insOption:    firstOrAfter(isOption[model.ClassItem]),
		insStatement: firstOrAfter(isStatement[model.ClassItem]),
	}
}

// subclassScope is the subclass of class with data.
func subclassScope(class string, data model.Value) scope[model.SubclassItem] {
	return scope[model.SubclassItem]{
		path: subclassPath(class, data),
		sum: func(verb, what string) string {
			return verb + " " + what + " of subclass " + data.Canonical() + " of class " + class
		},
		on: func(m *model.Model, f func([]model.SubclassItem) ([]model.SubclassItem, error)) (err error) {
			sa, err := findSubclass(m, class, data)
			if err != nil {
				return err
			}
			sa.sc.Body, err = f(sa.sc.Body)
			return err
		},
		parseOption: func(path, op, optName, value string, late *lateOptions) (*model.Option, error) {
			return parseOptionIn(validate.Subclass, path, op, optName, value, late)
		},
		parseStatement: func(path, text string) (any, error) { return parseClassStatement(validate.Subclass, path, text, nil) },
		insOption:      firstOrAfter(isOption[model.SubclassItem]),
		insStatement:   firstOrAfter(isStatement[model.SubclassItem]),
	}
}

// subclassScopeKey is subclassScope for the URL key key; a key that is no
// data gives a scope whose edits are 404.
func subclassScopeKey(class, key string) scope[model.SubclassItem] {
	data, err := subclassKey(key)
	if err != nil {
		sc := subclassScope(class, model.Text(""))
		sc.path = classPath(class) + "/subclasses/" + url.PathEscape(key)
		sc.on = func(*model.Model, func([]model.SubclassItem) ([]model.SubclassItem, error)) error { return err }
		return sc
	}
	return subclassScope(class, data)
}

// parseClassStatement builds a Param, Permit or match expression of a class
// or subclass from statement text through L2 (the expression catalogue
// refuses a type error); any other kind is refused with a message naming
// where it belongs. Match expressions are text in this leg. A class
// expression ("match if", "match", "spawn with") that does not parse alone
// is deferred to late when late is not nil: it may name a custom option,
// which parses only after the model's definitions (lateExprs.resolve).
func parseClassStatement(kind validate.Kind, path, text string, late *lateExprs) (any, error) {
	return parseClassStatementAfter(kind, "", path, text, late)
}

// parseClassStatementAfter is parseClassStatement after the option
// definitions prelude.
func parseClassStatementAfter(kind validate.Kind, prelude, path, text string, late *lateExprs) (any, error) {
	it, err := validate.ParseStatementAfter(kind, prelude, text)
	if err != nil {
		if kw := exprKeyword(text); late != nil && kw != "" {
			ce := &model.ClassExpr{Keyword: kw}
			*late = append(*late, lateExpr{at: ce, kind: kind, path: path, text: text})
			return ce, nil
		}
		return nil, atPath(err, path)
	}
	var msg string
	switch n := it.(type) {
	case *model.Param:
		if errs := validate.RefuseMasked(path, n); len(errs) > 0 {
			return nil, errs
		}
		return n, nil
	case *model.Permit, *model.ClassExpr:
		return n, nil
	case *model.Option:
		msg = "options are managed through PUT …/options/{name}"
	default:
		msg = "this statement is not managed through …/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// exprKeyword is the class expression keyword text starts with ("match
// if", "match" or "spawn with"), or "".
func exprKeyword(text string) string {
	w := strings.Fields(strings.ToLower(text))
	switch {
	case len(w) > 1 && w[0] == "match" && w[1] == "if":
		return "match if"
	case len(w) > 0 && w[0] == "match":
		return "match"
	case len(w) > 1 && w[0] == "spawn" && w[1] == "with":
		return "spawn with"
	}
	return ""
}

// lateExpr is a class expression parsed at edit time, after the option
// definitions of the model edited (it may name a custom option): at is its
// placeholder, holding only the keyword until resolve fills it.
type lateExpr struct {
	at         *model.ClassExpr
	kind       validate.Kind
	path, text string
}

// lateExprs are the late class expressions of one request.
type lateExprs []lateExpr

// resolve parses each late expression against the definitions of m into
// its placeholder; the errors are those the statement would give alone.
func (l lateExprs) resolve(m *model.Model) error {
	if len(l) == 0 {
		return nil
	}
	prelude, err := definitionsText(m)
	if err != nil {
		return err
	}
	var errs validate.Errors
	for _, le := range l {
		it, err := parseClassStatementAfter(le.kind, prelude, le.path, le.text, nil)
		var e validate.Errors
		switch {
		case errors.As(err, &e):
			errs = append(errs, e...)
		case err != nil:
			return err
		default:
			ce, ok := it.(*model.ClassExpr)
			if !ok || ce.Keyword != le.at.Keyword {
				errs = append(errs, validate.FieldError{Path: le.path, Code: validate.CodeInvalidStatement, Message: "statement is not the class expression it starts as"})
				continue
			}
			ce.Comments = le.at.Comments
			*le.at = *ce
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// bodyParts is the view of a class or subclass body.
type bodyParts struct {
	opts  []globalOption
	stmts []globalStatement
	other []otherItem
}

// bodyView splits a body into options, statements and other items, each
// rendered (without comments) by text.
func bodyView[T model.Item](body []T, text func(T) (string, error)) (bodyParts, error) {
	p := bodyParts{opts: []globalOption{}, stmts: []globalStatement{}, other: []otherItem{}}
	for _, it := range body {
		line, err := text(it)
		if err != nil {
			return p, err
		}
		switch n := any(it).(type) {
		case *model.Option:
			val := strings.TrimSpace(strings.TrimPrefix(line, string(n.Op)+" "+optionName(n.Space, n.Name)))
			p.opts = append(p.opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val})
		case *model.Param:
			p.stmts = append(p.stmts, globalStatement{Keyword: n.Name, Text: line})
		case *model.Permit:
			p.stmts = append(p.stmts, globalStatement{Keyword: n.Keyword, Text: line})
		case *model.ClassExpr:
			p.stmts = append(p.stmts, globalStatement{Keyword: n.Keyword, Text: line})
		default:
			p.other = append(p.other, otherItem{Kind: kindName(it), Text: line})
		}
	}
	return p, nil
}

// renderIn renders wrap (a class or subclass holding one item) after the
// option definitions defs and returns the item's lines, unindented, without
// the final ";".
func renderIn(mm *model.Model, defs []model.GlobalItem, wrap model.GlobalItem) (string, error) {
	out, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: append(slices.Clone(defs), wrap)}})
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	hdr := len(lines) - 1
	for hdr > 0 && (lines[hdr] == "" || lines[hdr][0] == ' ' || lines[hdr][0] == '\t' || lines[hdr] == "}") {
		hdr--
	}
	item := lines[min(hdr+1, len(lines)-1) : len(lines)-1]
	for i, l := range item {
		item[i] = strings.TrimPrefix(l, "\t")
	}
	return strings.TrimSuffix(strings.TrimSpace(strings.Join(item, "\n")), ";"), nil
}

// classView is the class resource of ca, read from the masked model mm whose
// option definitions are defs.
func classView(mm *model.Model, defs []model.GlobalItem, ca classAt) (map[string]any, error) {
	c := ca.c
	p, err := bodyView(c.Body, func(it model.ClassItem) (string, error) {
		return renderIn(mm, defs, &model.Class{Keyword: c.Keyword, Name: classL2, Body: []model.ClassItem{bareItem(it).(model.ClassItem)}})
	})
	if err != nil {
		return nil, err
	}
	subs := []string{}
	for _, sa := range subclassesOf(mm, string(c.Name)) {
		subs = append(subs, sa.sc.Data.Canonical())
	}
	return map[string]any{"id": c.ID, "name": string(c.Name), "keyword": c.Keyword, "parent": ca.parent, "options": p.opts, "statements": p.stmts,
		"subclasses": subs, "comments": comments(c.Comments), "other": p.other}, nil
}

// subclassView is the subclass resource of sa.
func subclassView(mm *model.Model, defs []model.GlobalItem, sa subclassAt) (map[string]any, error) {
	sc := sa.sc
	p, err := bodyView(sc.Body, func(it model.SubclassItem) (string, error) {
		return renderIn(mm, defs, &model.Subclass{Class: classL2, Data: model.Text("x"), Body: []model.SubclassItem{bareItem(it).(model.SubclassItem)}})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": sc.ID, "class": string(sc.Class), "data": sc.Data.Canonical(), "parent": sa.parent, "options": p.opts, "statements": p.stmts,
		"comments": comments(sc.Comments), "other": p.other}, nil
}

// maskedClasses is the masked copy of m and its option definitions.
func maskedClasses(m *model.Model) (*model.Model, []model.GlobalItem, error) {
	mm, defs, _, err := maskedSubnets(m)
	return mm, defs, err
}

// classResource is the view of the class of m named name, or the name alone
// when there is none (after a delete).
func classResource(name string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, err := maskedClasses(m)
		if err != nil {
			return nil, err
		}
		ca, err := findClass(mm, name)
		if err != nil {
			return map[string]any{"name": name}, nil
		}
		return classView(mm, defs, ca)
	}
}

// subclassResource is the view of the subclass of class with data, or its
// key alone when there is none.
func subclassResource(class string, data model.Value) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, err := maskedClasses(m)
		if err != nil {
			return nil, err
		}
		sa, err := findSubclass(mm, class, data)
		if err != nil {
			return map[string]any{"class": class, "data": data.Canonical()}, nil
		}
		return subclassView(mm, defs, sa)
	}
}

func classView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return classResource(pv[0])
}

func subclassView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	data, err := subclassKey(pv[1])
	if err != nil {
		return func(*model.Model) (map[string]any, error) { return map[string]any{"class": pv[0], "data": pv[1]}, nil }
	}
	return subclassResource(pv[0], data)
}

// classRequest is the body of POST and PATCH /v1/classes. Name and Keyword
// are the identity: read-only on PATCH.
type classRequest struct {
	ID         json.RawMessage    `json:"id"`
	Name       *string            `json:"name"`
	Keyword    *string            `json:"keyword"`
	Options    *[]globalOption    `json:"options"`
	Statements *[]globalStatement `json:"statements"`
	Comments   json.RawMessage    `json:"comments"`
	Parent     json.RawMessage    `json:"parent"`
	Other      json.RawMessage    `json:"other"`
	Subclasses json.RawMessage    `json:"subclasses"`
}

// subclassRequest is the body of POST and PATCH
// /v1/classes/{name}/subclasses. Data is the identity: read-only on PATCH.
type subclassRequest struct {
	ID         json.RawMessage    `json:"id"`
	Data       *string            `json:"data"`
	Options    *[]globalOption    `json:"options"`
	Statements *[]globalStatement `json:"statements"`
	Comments   json.RawMessage    `json:"comments"`
	Parent     json.RawMessage    `json:"parent"`
	Other      json.RawMessage    `json:"other"`
}

// classFields is a parsed class or subclass request body.
type classFields struct {
	name, keyword     string
	data              model.Value
	opts, stmts       []any
	optsSet, stmtsSet bool
	late              lateOptions
	lateExprs         lateExprs
}

// parseClassBody runs L1 and L2 on the options and statements of a class or
// subclass body; kind is the statement scope.
func (p *classFields) parseClassBody(kind validate.Kind, opts *[]globalOption, stmts *[]globalStatement, errs *validate.Errors) {
	collect := func(err error) {
		var e validate.Errors
		if errors.As(err, &e) {
			*errs = append(*errs, e...)
		}
	}
	if opts != nil {
		p.optsSet = true
		for i, o := range *opts {
			it, err := parseOptionIn(kind, "options["+strconv.Itoa(i)+"]", o.Op, optionName(o.Space, o.Name), o.Value, &p.late)
			if err != nil {
				collect(err)
				continue
			}
			p.opts = append(p.opts, it)
		}
	}
	if stmts != nil {
		p.stmtsSet = true
		for i, st := range *stmts {
			it, err := parseClassStatement(kind, "statements["+strconv.Itoa(i)+"]", st.Text, &p.lateExprs)
			if err != nil {
				collect(err)
				continue
			}
			p.stmts = append(p.stmts, it)
		}
	}
}

// resolve parses the request's late options and class expressions against
// the definitions of m.
func (p *classFields) resolve(m *model.Model) error {
	if err := p.late.resolve(m); err != nil {
		return err
	}
	return p.lateExprs.resolve(m)
}

// refuseRepeats is the 422 for options or statements that repeat within a
// request (a second class expression of one slot, exprSlot, counts).
func (p *classFields) refuseRepeats() error {
	for _, d := range []validate.Errors{repeated(p.opts, "options"), repeated(p.stmts, "statements")} {
		if len(d) > 0 {
			return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: d}
		}
	}
	return nil
}

// parseClass runs L1 and L2 on a class body; post allows name and keyword.
func parseClass(body []byte, post bool) (classFields, error) {
	var req classRequest
	if err := decodeStrict(body, &req); err != nil {
		return classFields{}, err
	}
	p := classFields{keyword: "class"}
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", req.ID != nil}, {"parent", req.Parent != nil}, {"other", req.Other != nil}, {"subclasses", req.Subclasses != nil},
		{"name", !post && req.Name != nil}, {"keyword", !post && req.Keyword != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if post {
		if req.Keyword != nil {
			if !slices.Contains(classKeywords, *req.Keyword) {
				errs = append(errs, invalidValue("keyword", "keyword must be class, vendor-class or user-class"))
			} else {
				p.keyword = *req.Keyword
			}
		}
		switch {
		case req.Name == nil:
			errs = append(errs, required("name"))
		case *req.Name == "" || len(*req.Name) > 255 || strings.ContainsFunc(*req.Name, func(r rune) bool { return r < ' ' || r == 0x7f }):
			errs = append(errs, invalidValue("name", "name must be a class name: 1 to 255 characters, no control character"))
		default:
			src := p.keyword + " " + model.Text(*req.Name).Canonical() + " {\n}\n"
			if m, _, err := model.FromFileNoSemantic(src); err != nil || len(m.Global.Body) != 1 {
				errs = append(errs, invalidValue("name", "name is not a class name"))
			} else if c, ok := m.Global.Body[0].(*model.Class); !ok || string(c.Name) != *req.Name {
				errs = append(errs, invalidValue("name", "name is not a class name"))
			} else {
				p.name = *req.Name
			}
		}
	}
	p.parseClassBody(validate.Class, req.Options, req.Statements, &errs)
	if len(errs) > 0 {
		return p, errs
	}
	return p, p.refuseRepeats()
}

// parseSubclass runs L1 and L2 on a subclass body; post requires data.
func parseSubclass(body []byte, post bool) (classFields, error) {
	var req subclassRequest
	if err := decodeStrict(body, &req); err != nil {
		return classFields{}, err
	}
	var p classFields
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", req.ID != nil}, {"parent", req.Parent != nil}, {"other", req.Other != nil}, {"data", !post && req.Data != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if post {
		if req.Data == nil {
			errs = append(errs, required("data"))
		} else if v, ok := parseSubclassData(*req.Data); !ok {
			errs = append(errs, invalidValue("data", "data must be a quoted string or colon-separated hex, as in dhcpd.conf"))
		} else {
			p.data = v
		}
	}
	p.parseClassBody(validate.Subclass, req.Options, req.Statements, &errs)
	if len(errs) > 0 {
		return p, errs
	}
	return p, p.refuseRepeats()
}

// convertItems converts parsed items to the body item type T.
func convertItems[T any](xs []any) []T {
	out := make([]T, len(xs))
	for i, x := range xs {
		out[i] = x.(T)
	}
	return out
}

// applyClass replaces the class's options and, or, statements in place.
func (p classFields) applyClass(c *model.Class) {
	sc := classScope("")
	if p.optsSet {
		c.Body = replaceItems(c.Body, isOption[model.ClassItem], convertItems[model.ClassItem](p.opts), sc.insOption)
	}
	if p.stmtsSet {
		c.Body = replaceItems(c.Body, isStatement[model.ClassItem], convertItems[model.ClassItem](p.stmts), sc.insStatement)
	}
}

// applySubclass replaces the subclass's options and, or, statements.
func (p classFields) applySubclass(c *model.Subclass) {
	sc := subclassScope("", model.Text(""))
	if p.optsSet {
		c.Body = replaceItems(c.Body, isOption[model.SubclassItem], convertItems[model.SubclassItem](p.opts), sc.insOption)
	}
	if p.stmtsSet {
		c.Body = replaceItems(c.Body, isStatement[model.SubclassItem], convertItems[model.SubclassItem](p.stmts), sc.insStatement)
	}
}

// placeClass inserts c at the top level after the last top-level class, else
// at the end.
func placeClass(g *model.Global, c *model.Class) {
	g.Body = insertAfter(g.Body, model.GlobalItem(c), func(it model.GlobalItem) bool { _, ok := it.(*model.Class); return ok }, nil, true)
}

// classPost is the edit of POST /v1/classes, with the new class's name.
func classPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseClass(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/classes", Summary: "add " + p.keyword + " " + p.name}
	return func(m *model.Model) error {
		if _, err := findClass(m, p.name); err == nil || !isNotFound(err) {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a class with this name is already declared"}}}
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		c := &model.Class{Keyword: p.keyword, Name: model.Text(p.name)}
		p.applyClass(c)
		placeClass(m.Global, c)
		return nil
	}, desc, p.name, nil
}

// editClassPatch is the edit of PATCH /v1/classes/{name}: whole-list
// replacement of the options and, or, the statements, in place.
func editClassPatch(name string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseClass(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: classPath(name), Summary: "edit class " + name}
	return func(m *model.Model) error {
		ca, err := findClass(m, name)
		if err != nil {
			return err
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		p.applyClass(ca.c)
		return nil
	}, desc, nil
}

// editClassDelete is the edit of DELETE /v1/classes/{name}. A class that
// still has subclasses is a 409 naming them: a delete never cascades. A
// class that a pool's "allow members of" (or a subclass's or statement's
// reference) names is refused by L3 (S-ref-class) on the final state, so a
// batch deleting the users first succeeds.
func editClassDelete(name string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: classPath(name), Summary: "delete class " + name}
	return func(m *model.Model) error {
		ca, err := findClass(m, name)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, ca.c); err != nil {
			return err
		}
		var subs []string
		for _, sa := range subclassesOf(m, name) {
			subs = append(subs, sa.sc.Data.Canonical())
		}
		if len(subs) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "subclasses", Code: "not_empty",
				Message: "the class still has subclasses: " + listNames(subs)}}}
		}
		removeAt(ca.body, ca.index)
		return nil
	}, desc
}

// subclassPost is the edit of POST /v1/classes/{name}/subclasses, with the
// new subclass's data in dhcpd's text form. The subclass is placed after the
// last subclass of its class in the class's region, else after the class.
func subclassPost(class string, body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseSubclass(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	key := p.data.Canonical()
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: classPath(class) + "/subclasses", Summary: "add subclass " + key + " of class " + class}
	return func(m *model.Model) error {
		ca, err := findClass(m, class)
		if err != nil {
			return err
		}
		if _, err := findSubclass(m, class, p.data); err == nil || !isNotFound(err) {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "data", Code: "exists", Message: "a subclass with this data is already declared"}}}
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		sc := &model.Subclass{Class: model.Text(class), Data: p.data}
		p.applySubclass(sc)
		// The class's region may have moved under late: look it up again.
		ca, err = findClass(m, class)
		if err != nil {
			return err
		}
		at := ca.index
		for i := ca.index + 1; i < ca.body.Len(); i++ {
			if s, ok := ca.body.Index(i).Interface().(*model.Subclass); ok && string(s.Class) == class {
				at = i
			}
		}
		insertAt(ca.body, at+1, sc)
		return nil
	}, desc, key, nil
}

// insertAt inserts it into the region Body body at index i.
func insertAt(body reflect.Value, i int, it any) {
	body.Set(reflect.Append(body, reflect.Zero(body.Type().Elem())))
	reflect.Copy(body.Slice(i+1, body.Len()), body.Slice(i, body.Len()-1))
	body.Index(i).Set(reflect.ValueOf(it))
}

// editSubclassPatch is the edit of PATCH …/subclasses/{data}.
func editSubclassPatch(class, key string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseSubclass(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	sc := subclassScopeKey(class, key)
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: sc.path, Summary: "edit subclass " + key + " of class " + class}
	return func(m *model.Model) error {
		data, err := subclassKey(key)
		if err != nil {
			return err
		}
		sa, err := findSubclass(m, class, data)
		if err != nil {
			return err
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		p.applySubclass(sa.sc)
		return nil
	}, desc, nil
}

// editSubclassDelete is the edit of DELETE …/subclasses/{data}.
func editSubclassDelete(class, key string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: classPath(class) + "/subclasses/" + url.PathEscape(key), Summary: "delete subclass " + key + " of class " + class}
	return func(m *model.Model) error {
		data, err := subclassKey(key)
		if err != nil {
			return err
		}
		sa, err := findSubclass(m, class, data)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, sa.sc); err != nil {
			return err
		}
		removeAt(sa.body, sa.index)
		return nil
	}, desc
}

func (s *Server) handleClassList(w http.ResponseWriter, r *http.Request) {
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
	for _, ca := range findClasses(mm) {
		v, err := classView(mm, defs, ca)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "name")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"classes": list})
}

func (s *Server) handleClassGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, err := maskedClasses(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ca, err := findClass(mm, r.PathValue("name"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := classView(mm, defs, ca)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// handleSubclassList lists the subclasses of a class.
func (s *Server) handleSubclassList(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, err := maskedClasses(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := r.PathValue("name")
	if _, err := findClass(mm, name); err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, sa := range subclassesOf(mm, name) {
		v, err := subclassView(mm, defs, sa)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "data")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"subclasses": list})
}

// handleSubclassGet answers one subclass; the key is its data in dhcpd's
// text form, and the same bytes in another spelling find the same subclass.
func (s *Server) handleSubclassGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, err := maskedClasses(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := subclassKey(r.PathValue("data"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sa, err := findSubclass(mm, r.PathValue("name"), data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := subclassView(mm, defs, sa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
