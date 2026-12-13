package api

import (
	"bytes"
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

// RegisterClasses registers the class and subclass routes. Classes and
// subclasses are addressed by id, both flat: a subclass names its class by
// the class's id in its body (class) and in ?class= on the list. Match
// expressions are accepted and shown as text.
func (s *Server) RegisterClasses() {
	s.HandleFunc("GET /v1/classes", s.handleClassList)
	s.HandleFunc("GET /v1/classes/{id}", s.handleClassGet)
	s.HandleFunc("GET /v1/subclasses", s.handleSubclassList)
	s.HandleFunc("GET /v1/subclasses/{id}", s.handleSubclassGet)
	s.registerWrites("/v1/classes")
	s.registerWrites("/v1/subclasses")
}

// classL2 is the placeholder name of the synthetic class and subclass that
// statement text and views are rendered in.
const classL2 = "mooring-l2"

// classKeywords are the spellings of a class declaration.
var classKeywords = []string{"class", "vendor-class", "user-class"}

func classPath(id string) string { return "/v1/classes/" + id }

func subclassPath(id string) string { return "/v1/subclasses/" + id }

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

// findClassByID returns the class of m with the given id: entityByID's
// refusals, then its place in m.
func findClassByID(m *model.Model, id string) (classAt, error) {
	it, err := entityByID(m, id, model.KindClass)
	if err != nil {
		return classAt{}, err
	}
	for _, ca := range findClasses(m) {
		if ca.c == it {
			return ca, nil
		}
	}
	return classAt{}, notFound()
}

// findClassByName returns the first class of m named name, for the places
// that follow a name the model keeps (a subclass names its class).
func findClassByName(m *model.Model, name string) (classAt, bool) {
	for _, ca := range findClasses(m) {
		if string(ca.c.Name) == name {
			return ca, true
		}
	}
	return classAt{}, false
}

// findSubclassByID returns the subclass of m with the given id.
func findSubclassByID(m *model.Model, id string) (subclassAt, error) {
	it, err := entityByID(m, id, model.KindSubclass)
	if err != nil {
		return subclassAt{}, err
	}
	for _, sa := range findSubclasses(m) {
		if sa.sc == it {
			return sa, nil
		}
	}
	return subclassAt{}, notFound()
}

// subclassWithData returns the subclass of the class named class that
// matches data, if any.
func subclassWithData(m *model.Model, class string, data model.Value) (subclassAt, bool) {
	for _, sa := range subclassesOf(m, class) {
		if bytes.Equal(dataBytes(sa.sc.Data), dataBytes(data)) {
			return sa, true
		}
	}
	return subclassAt{}, false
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

// classScope is the class with the given id: options and statements are
// placed after the last of their kind, else first.
func classScope(id string) scope[model.ClassItem] {
	return scope[model.ClassItem]{
		path: classPath(id),
		sum:  func(verb, what string) string { return verb + " " + what + " of class " + id },
		on: func(m *model.Model, f func([]model.ClassItem) ([]model.ClassItem, error)) (err error) {
			ca, err := findClassByID(m, id)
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

// subclassScope is the subclass with the given id.
func subclassScope(id string) scope[model.SubclassItem] {
	return scope[model.SubclassItem]{
		path: subclassPath(id),
		sum:  func(verb, what string) string { return verb + " " + what + " of subclass " + id },
		on: func(m *model.Model, f func([]model.SubclassItem) ([]model.SubclassItem, error)) (err error) {
			sa, err := findSubclassByID(m, id)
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
func bodyView[T model.Item](mm *model.Model, body []T, text func(T) (string, error)) (bodyParts, error) {
	p := bodyParts{opts: []globalOption{}, stmts: []globalStatement{}, other: []otherItem{}}
	for _, it := range body {
		line, err := text(it)
		if err != nil {
			return p, err
		}
		switch n := any(it).(type) {
		case *model.Option:
			val := strings.TrimSpace(strings.TrimPrefix(line, string(n.Op)+" "+optionName(n.Space, n.Name)))
			p.opts = append(p.opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val, Items: optionItems(mm, n), Expression: n.Expr != nil})
		case *model.Param:
			p.stmts = append(p.stmts, newStatement(n.Name, line))
		case *model.Permit:
			p.stmts = append(p.stmts, newStatement(n.Keyword, line))
		case *model.ClassExpr:
			p.stmts = append(p.stmts, newStatement(n.Keyword, line))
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
	p, err := bodyView(mm, c.Body, func(it model.ClassItem) (string, error) {
		return renderIn(mm, defs, &model.Class{Keyword: c.Keyword, Name: classL2, Body: []model.ClassItem{bareItem(it).(model.ClassItem)}})
	})
	if err != nil {
		return nil, err
	}
	subs := []map[string]string{}
	for _, sa := range subclassesOf(mm, string(c.Name)) {
		subs = append(subs, map[string]string{"id": sa.sc.ID, "data": sa.sc.Data.Canonical()})
	}
	return map[string]any{"id": c.ID, "name": string(c.Name), "keyword": c.Keyword, "parent": ca.parent, "options": p.opts, "statements": p.stmts,
		"subclasses": subs, "comments": comments(c.Comments), "other": p.other}, nil
}

// subclassView is the subclass resource of sa.
func subclassView(mm *model.Model, defs []model.GlobalItem, sa subclassAt) (map[string]any, error) {
	sc := sa.sc
	p, err := bodyView(mm, sc.Body, func(it model.SubclassItem) (string, error) {
		return renderIn(mm, defs, &model.Subclass{Class: classL2, Data: model.Text("x"), Body: []model.SubclassItem{bareItem(it).(model.SubclassItem)}})
	})
	if err != nil {
		return nil, err
	}
	// The model keeps the class's name; the API shows the class's id and
	// the name beside it (null when no class of that name is declared).
	var class any
	if ca, ok := findClassByName(mm, string(sc.Class)); ok {
		class = ca.c.ID
	}
	return map[string]any{"id": sc.ID, "class": class, "class_name": string(sc.Class), "data": sc.Data.Canonical(), "parent": sa.parent, "options": p.opts, "statements": p.stmts,
		"comments": comments(sc.Comments), "other": p.other}, nil
}

// maskedClasses is the masked copy of m and its option definitions.
func maskedClasses(m *model.Model) (*model.Model, []model.GlobalItem, error) {
	mm, defs, _, err := maskedSubnets(m)
	return mm, defs, err
}

// classResource is the view of the class of m with the given id, or
// {"id": id} when there is none (after a delete).
func classResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, err := maskedClasses(m)
		if err != nil {
			return nil, err
		}
		ca, err := findClassByID(mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return classView(mm, defs, ca)
	}
}

// subclassResource is the view of the subclass of m with the given id, or
// {"id": id} when there is none.
func subclassResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, err := maskedClasses(m)
		if err != nil {
			return nil, err
		}
		sa, err := findSubclassByID(mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return subclassView(mm, defs, sa)
	}
}

func classView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return classResource(pv[0])
}

func subclassView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return subclassResource(pv[0])
}

// classRequest is the body of POST and PATCH /v1/classes. ID, name and
// keyword may be sent on POST only.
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

// subclassRequest is the body of POST and PATCH /v1/subclasses. ID, class
// (a class id, required) and data may be sent on POST only; class_name is
// read-only.
type subclassRequest struct {
	ID         json.RawMessage    `json:"id"`
	Class      json.RawMessage    `json:"class"`
	ClassName  json.RawMessage    `json:"class_name"`
	Data       *string            `json:"data"`
	Options    *[]globalOption    `json:"options"`
	Statements *[]globalStatement `json:"statements"`
	Comments   json.RawMessage    `json:"comments"`
	Parent     json.RawMessage    `json:"parent"`
	Other      json.RawMessage    `json:"other"`
}

// classFields is a parsed class or subclass request body.
type classFields struct {
	id, class         string // class: a subclass's class id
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
			src, err := optionSource("options["+strconv.Itoa(i)+"]", o.Value, o.Items)
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseOptionIn(kind, "options["+strconv.Itoa(i)+"]", o.Op, optionName(o.Space, o.Name), src, &p.late)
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
			src, err := st.source("statements[" + strconv.Itoa(i) + "]")
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseClassStatement(kind, "statements["+strconv.Itoa(i)+"]", src, &p.lateExprs)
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
	if post {
		id, err := createID(req.ID, model.KindClass)
		if err != nil {
			return classFields{}, err
		}
		p.id = id
	}
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"parent", req.Parent != nil}, {"other", req.Other != nil}, {"subclasses", req.Subclasses != nil},
		{"keyword", !post && req.Keyword != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if post && req.Keyword != nil {
		if !slices.Contains(classKeywords, *req.Keyword) {
			errs = append(errs, invalidValue("keyword", "keyword must be class, vendor-class or user-class"))
		} else {
			p.keyword = *req.Keyword
		}
	}
	if post || req.Name != nil {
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
	if post {
		id, err := createID(req.ID, model.KindSubclass)
		if err != nil {
			return classFields{}, err
		}
		p.id = id
		if req.Class == nil {
			return classFields{}, &draft.Refusal{Status: http.StatusBadRequest, Errors: validate.Errors{required("class")}}
		}
		var cid string
		if err := json.Unmarshal(req.Class, &cid); err != nil {
			return classFields{}, badRequest("class", "invalid_id", "class must be a class id: class=<lower-case uuid>")
		}
		if err := checkID("class", cid, model.KindClass); err != nil {
			return classFields{}, err
		}
		p.class = cid
	}
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"class", !post && req.Class != nil}, {"class_name", req.ClassName != nil},
		{"parent", req.Parent != nil}, {"other", req.Other != nil}, {"data", !post && req.Data != nil}} {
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
	sc := subclassScope("")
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

// classPost is the edit of POST /v1/classes, with the new class's id (the
// one sent, else a new one); an id an entity already has is a 409 id_taken.
func classPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseClass(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/classes", Summary: "add " + p.keyword + " " + p.name}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		if _, ok := findClassByName(m, p.name); ok {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a class with this name is already declared"}}}
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		c := &model.Class{ID: p.id, Keyword: p.keyword, Name: model.Text(p.name)}
		p.applyClass(c)
		placeClass(m.Global, c)
		return nil
	}, desc, p.id, nil
}

// editClassPatch is the edit of PATCH /v1/classes/{id}: whole-list
// replacement of the options and, or, the statements, in place. A name given
// renames the class, and its subclasses and "members of" permits follow.
func editClassPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseClass(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: classPath(id), Summary: "edit class " + id}
	if p.name != "" {
		desc.Summary = "rename class " + id + " to " + p.name
	}
	return func(m *model.Model) error {
		ca, err := findClassByID(m, id)
		if err != nil {
			return err
		}
		if old := string(ca.c.Name); p.name != "" && p.name != old {
			if _, ok := findClassByName(m, p.name); ok {
				return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a class with this name is already declared"}}}
			}
			renameClassRefs(m, old, p.name)
			ca.c.Name = model.Text(p.name)
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		p.applyClass(ca.c)
		return nil
	}, desc, nil
}

// editClassDelete is the edit of DELETE /v1/classes/{id}. A class that
// still has subclasses is a 409 naming them: a delete never cascades. A
// class that a pool's "allow members of" (or a subclass's or statement's
// reference) names is refused by L3 (S-ref-class) on the final state, so a
// batch deleting the users first succeeds.
func editClassDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: classPath(id), Summary: "delete class " + id}
	return func(m *model.Model) error {
		ca, err := findClassByID(m, id)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, ca.c); err != nil {
			return err
		}
		var subs []string
		for _, sa := range subclassesOf(m, string(ca.c.Name)) {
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

// subclassPost is the edit of POST /v1/subclasses, with the new subclass's
// id (the one sent, else a new one) and its class's id in the body. The
// class is resolved in the edit (so a batch may create it first): none with
// that id is a 422 unknown_class. The subclass is placed after the last
// subclass of its class in the class's region, else after the class.
func subclassPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseSubclass(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/subclasses", Summary: "add subclass " + p.data.Canonical() + " of class " + p.class}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		ca, err := findClassByID(m, p.class)
		if isNotFound(err) {
			return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "class", Code: "unknown_class", Message: "no class has this id"}}}
		}
		if err != nil {
			return err
		}
		class := string(ca.c.Name)
		if _, ok := subclassWithData(m, class, p.data); ok {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "data", Code: "exists", Message: "a subclass with this data is already declared"}}}
		}
		if err := p.resolve(m); err != nil {
			return err
		}
		sc := &model.Subclass{ID: p.id, Class: model.Text(class), Data: p.data}
		p.applySubclass(sc)
		// The class's region may have moved under late: look it up again.
		ca, err = findClassByID(m, p.class)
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
	}, desc, p.id, nil
}

// insertAt inserts it into the region Body body at index i.
func insertAt(body reflect.Value, i int, it any) {
	body.Set(reflect.Append(body, reflect.Zero(body.Type().Elem())))
	reflect.Copy(body.Slice(i+1, body.Len()), body.Slice(i, body.Len()-1))
	body.Index(i).Set(reflect.ValueOf(it))
}

// editSubclassPatch is the edit of PATCH /v1/subclasses/{id}.
func editSubclassPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseSubclass(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: subclassPath(id), Summary: "edit subclass " + id}
	return func(m *model.Model) error {
		sa, err := findSubclassByID(m, id)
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

// editSubclassDelete is the edit of DELETE /v1/subclasses/{id}.
func editSubclassDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: subclassPath(id), Summary: "delete subclass " + id}
	return func(m *model.Model) error {
		sa, err := findSubclassByID(m, id)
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
	for _, ca := range findClasses(mm) {
		v, err := classView(mm, defs, ca)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "name")
	list, page := pageNamed(r, pg, list, "name", "name")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"classes": list, "page": page})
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
	ca, err := findClassByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := classView(mm, defs, ca)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// handleSubclassList lists every subclass, or with ?class=<class id> those
// of that class (an unknown class has none); ?name= keeps the subclasses
// whose data text matches.
func (s *Server) handleSubclassList(w http.ResponseWriter, r *http.Request) {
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
	subs := findSubclasses(mm)
	if r.URL.Query().Has("class") {
		id := r.URL.Query().Get("class")
		if err := checkID("class", id, model.KindClass); err != nil {
			s.fail(w, r, err)
			return
		}
		subs = nil
		if ca, err := findClassByID(mm, id); err == nil {
			subs = subclassesOf(mm, string(ca.c.Name))
		}
	}
	list := []map[string]any{}
	for _, sa := range subs {
		v, err := subclassView(mm, defs, sa)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	list = filterByName(r, list, "data")
	list, page := pageNamed(r, pg, list, "data", "data", "class_name")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"subclasses": list, "page": page})
}

// handleSubclassGet answers one subclass by its id.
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
	sa, err := findSubclassByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := subclassView(mm, defs, sa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
