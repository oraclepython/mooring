package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterGlobal registers the global-scope routes.
func (s *Server) RegisterGlobal() {
	s.HandleFunc("GET /v1/global", s.handleGlobalGet)
	s.HandleFunc("PATCH /v1/global", s.handleGlobalPatch)
	s.HandleFunc("PUT /v1/global/options/{name}", s.handleGlobalOptionPut)
	s.HandleFunc("DELETE /v1/global/options/{name}", s.handleGlobalOptionDelete)
	s.HandleFunc("POST /v1/global/statements", s.handleGlobalStatementPost)
	s.HandleFunc("DELETE /v1/global/statements", s.handleGlobalStatementDelete)
}

// optionOps are the option keywords a request may use.
var optionOps = map[string]bool{"option": true, "supersede": true, "default": true, "prepend": true, "append": true}

// globalOption is an option of the top level as shown and as sent: Value is
// the canonical text after the name, "= expression" for the expression form.
type globalOption struct {
	Space string `json:"space,omitempty"`
	Name  string `json:"name"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// globalStatement is a statement of the top level as shown (Keyword and
// Text) and as sent (Text only).
type globalStatement struct {
	Keyword string `json:"keyword,omitempty"`
	Text    string `json:"text"`
}

// globalView is the global resource: options, statements and comments of
// the top level, secrets masked. Each item's text is its own rendering.
func globalView(m *model.Model) (map[string]any, error) {
	mm, err := m.Masked()
	if err != nil {
		return nil, err
	}
	var defs []model.GlobalItem
	for _, it := range mm.Global.Body {
		switch it.(type) {
		case *model.OptionDefinition, *model.OptionSpace:
			defs = append(defs, it)
		}
	}
	// text renders it after the option definitions and returns its line
	// without comments or ";".
	text := func(it model.GlobalItem) (string, error) {
		body := append(slices.Clone(defs), it)
		out, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: body}})
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return strings.TrimSuffix(strings.TrimSpace(lines[len(lines)-1]), ";"), nil
	}
	opts := []globalOption{}
	stmts := []globalStatement{}
	for _, it := range mm.Global.Body {
		switch n := it.(type) {
		case *model.Option:
			c := *n
			c.Comments = nil
			line, err := text(&c)
			if err != nil {
				return nil, err
			}
			prefix := string(n.Op) + " " + optionName(n.Space, n.Name)
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: strings.TrimSpace(strings.TrimPrefix(line, prefix))})
		case *model.Param:
			c := *n
			c.Comments = nil
			line, err := text(&c)
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, globalStatement{Keyword: n.Name, Text: line})
		case *model.Permit:
			c := *n
			c.Comments = nil
			line, err := text(&c)
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, globalStatement{Keyword: n.Keyword, Text: line})
		}
	}
	comments := []string{}
	for _, c := range mm.Global.Comments {
		comments = append(comments, c.Text)
	}
	return map[string]any{"options": opts, "statements": stmts, "comments": comments}, nil
}

// optionName is space.name, or name alone in the default (dhcp) space.
func optionName(space, name string) string {
	if space == "" || space == "dhcp" {
		return name
	}
	return space + "." + name
}

func (s *Server) handleGlobalGet(w http.ResponseWriter, r *http.Request) {
	id, _, err := s.readID(r)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	m, _, err := s.pipeline.Revision(r.Context(), id)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v, err := globalView(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", etag(id))
	writeJSON(w, http.StatusOK, v)
}

// writeResult answers an accepted write: 200 with the new ETag, the
// resource built by view from the new head, and the write's effects,
// warnings and pre-existing findings.
func (s *Server) writeResult(w http.ResponseWriter, r *http.Request, res draft.Result, view func(*model.Model) (map[string]any, error)) {
	m, _, err := s.pipeline.Revision(r.Context(), res.Draft.HeadID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	body, err := view(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ev := []effectView{}
	for _, e := range res.Effects {
		ev = append(ev, effectView{e.Subject, e.Key, e.Old, e.New, e.Conditional, string(e.Kind)})
	}
	s.logFindings(res.PreExisting, res.Warnings)
	body["etag"] = res.ETag
	body["effects"] = ev
	body["warnings"] = findingViews(res.Warnings)
	body["pre_existing"] = findingViews(res.PreExisting)
	w.Header().Set("ETag", res.ETag)
	writeJSON(w, http.StatusOK, body)
}

// apply runs one global write: it reads If-Match, builds the edit from the
// request with mk, applies it and answers.
func (s *Server) apply(w http.ResponseWriter, r *http.Request, mk func([]byte) (func(*model.Model) error, draft.ChangeDesc, error)) {
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	edit, desc, err := mk(b)
	if err != nil {
		// Run the refusal through the pipeline so If-Match is checked first
		// and L2 errors map to their status as an edit's would.
		edit = func(*model.Model) error { return err }
	}
	res, err := s.pipeline.Apply(r.Context(), tag, desc, edit)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	s.writeResult(w, r, res, globalView)
}

// badBody is the 400 for a request body that is not the expected JSON.
func badBody(path string) error {
	return validate.Errors{{Path: path, Code: "invalid_body", Message: "request body is not valid"}}
}

// decodeStrict decodes JSON into v, refusing unknown fields.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badBody("body")
	}
	return nil
}

// notFound is the refusal for an item the request names but the draft lacks.
func notFound() error { return &draft.Refusal{Status: http.StatusNotFound} }

// atPath sets the empty paths of err's field errors to path.
func atPath(err error, path string) error {
	var errs validate.Errors
	if !errors.As(err, &errs) {
		return err
	}
	out := make(validate.Errors, len(errs))
	copy(out, errs)
	for i := range out {
		if out[i].Path == "" {
			out[i].Path = path
		}
	}
	return out
}

// optionText is the statement text of an option request.
func optionText(op, name, value string) string { return op + " " + name + " " + value }

// parseGlobalOption builds the option of one request element through L2 and
// refuses a masked secret; path locates errors.
func parseGlobalOption(path, op, name, value string) (*model.Option, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	if !optionOps[op] {
		return nil, validate.Errors{{Path: path + ".op", Code: "invalid_op", Message: "op must be option, supersede, default, prepend or append"}}
	}
	if name == "" || strings.ContainsAny(name, " \t\n;") {
		return nil, validate.Errors{{Path: path + ".name", Code: "invalid_name", Message: "name is not an option name"}}
	}
	o, err := validate.ParseOption(validate.Global, optionText(op, name, value))
	if err != nil {
		return nil, atPath(err, path)
	}
	if string(o.Op) != op || optionName(o.Space, o.Name) != name {
		return nil, validate.Errors{{Path: path, Code: validate.CodeInvalidStatement, Message: "value must not change the option or its keyword"}}
	}
	if errs := validate.RefuseMasked(path, o); len(errs) > 0 {
		return nil, errs
	}
	return &o, nil
}

// parseGlobalStatement builds a Param or Permit from statement text through
// L2. Any other kind is refused with a fixed message naming where it
// belongs.
func parseGlobalStatement(path, text string) (model.GlobalItem, error) {
	it, err := validate.ParseStatement(validate.Global, text)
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
		msg = "options are managed through PUT /v1/global/options/{name}"
	case *model.OptionDefinition, *model.OptionSpace:
		msg = "option definitions are not managed through /v1/global/statements; they come with a later release"
	default:
		msg = "this statement is not managed through /v1/global/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// itemKey identifies a global item for matching old and new lists: options
// by space.name, parameters by name, permits by keyword and arguments.
func itemKey(it model.GlobalItem) string {
	switch n := it.(type) {
	case *model.Option:
		return "o:" + optionName(n.Space, n.Name)
	case *model.Param:
		return "p:" + n.Name
	case *model.Permit:
		k := "a:" + n.Keyword
		for _, a := range n.Args {
			k += " " + a.Canonical()
		}
		return k
	}
	return ""
}

// sameStatement reports whether a and b are the same statement: same kind,
// keyword and canonical arguments.
func sameStatement(a, b model.GlobalItem) bool {
	switch x := a.(type) {
	case *model.Param:
		y, ok := b.(*model.Param)
		return ok && x.Name == y.Name && sameArgs(x.Args, y.Args)
	case *model.Permit:
		y, ok := b.(*model.Permit)
		return ok && x.Keyword == y.Keyword && sameArgs(x.Args, y.Args)
	}
	return false
}

func sameArgs(a, b []model.Value) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

// insertAfterKind inserts it after the last item of g.Body for which same
// returns true; with none, after the last option definition or option space
// when after is set, else first.
func insertAfterKind(g *model.Global, it model.GlobalItem, same func(model.GlobalItem) bool, afterDefs bool) {
	at := -1
	for i, x := range g.Body {
		if same(x) {
			at = i
		}
	}
	if at < 0 && afterDefs {
		for i, x := range g.Body {
			switch x.(type) {
			case *model.OptionDefinition, *model.OptionSpace:
				at = i
			}
		}
	}
	g.Body = append(g.Body, nil)
	copy(g.Body[at+2:], g.Body[at+1:])
	g.Body[at+1] = it
}

func isOption(x model.GlobalItem) bool { _, ok := x.(*model.Option); return ok }
func isStatement(x model.GlobalItem) bool {
	switch x.(type) {
	case *model.Param, *model.Permit:
		return true
	}
	return false
}

// replaceAll edits g.Body in place so that its items of kind match items:
// the k-th old item with a key is replaced by the k-th new item with that
// key, at the same position and with a copy of the old item's comments; old
// items without a counterpart are deleted; new ones are inserted after the
// last item of their kind. Items of other kinds are not moved.
func replaceAll(g *model.Global, kind func(model.GlobalItem) bool, items []model.GlobalItem) {
	byKey := map[string][]int{}
	for i, it := range items {
		k := itemKey(it)
		byKey[k] = append(byKey[k], i)
	}
	used := make([]bool, len(items))
	seen := map[string]int{}
	var out []model.GlobalItem
	for _, x := range g.Body {
		if !kind(x) {
			out = append(out, x)
			continue
		}
		k := itemKey(x)
		n := seen[k]
		seen[k]++
		if n < len(byKey[k]) {
			i := byKey[k][n]
			used[i] = true
			setComments(items[i], slices.Clone(commentsOf(x)))
			out = append(out, items[i])
		}
	}
	g.Body = out
	for i, it := range items {
		if !used[i] {
			insertAfterKind(g, it, kindOf(it), isOption(it))
		}
	}
}

// kindOf is the same-kind test for placing it.
func kindOf(it model.GlobalItem) func(model.GlobalItem) bool {
	if isOption(it) {
		return isOption
	}
	return isStatement
}

// repeated lists the items of a request list that repeat an option identity
// or a parameter name (permits may repeat), as errors at their indexes.
func repeated(items []model.GlobalItem, list string) validate.Errors {
	var errs validate.Errors
	seen := map[string]bool{}
	for i, it := range items {
		if _, ok := it.(*model.Permit); ok {
			continue
		}
		k := itemKey(it)
		if seen[k] {
			errs = append(errs, validate.FieldError{Path: list + "[" + strconv.Itoa(i) + "]", Code: "duplicate", Message: "repeats an earlier item of the list"})
		}
		seen[k] = true
	}
	return errs
}

// ambiguous is the 409 for an option identity held by several items.
func ambiguous() error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "ambiguous", Message: "several items have this option identity; the request is ambiguous"}}}
}

// optionMatches returns the indexes of g.Body items named name.
func optionMatches(g *model.Global, name string) []int {
	var at []int
	for i, x := range g.Body {
		if n, ok := x.(*model.Option); ok && optionName(n.Space, n.Name) == name {
			at = append(at, i)
		}
	}
	return at
}

// editGlobalPatch is the edit of PATCH /v1/global: whole-list replacement of
// the options and, or, the statements. Task 9 batches reuse it.
func editGlobalPatch(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req struct {
		Options    *[]globalOption    `json:"options"`
		Statements *[]globalStatement `json:"statements"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var opts, stmts []model.GlobalItem
	var errs validate.Errors
	collect := func(err error) {
		var e validate.Errors
		if errors.As(err, &e) {
			errs = append(errs, e...)
		}
	}
	if req.Options != nil {
		for i, o := range *req.Options {
			path := "options[" + strconv.Itoa(i) + "]"
			it, err := parseGlobalOption(path, o.Op, optionName(o.Space, o.Name), o.Value)
			if err != nil {
				collect(err)
				continue
			}
			opts = append(opts, it)
		}
	}
	if req.Statements != nil {
		for i, st := range *req.Statements {
			it, err := parseGlobalStatement("statements["+strconv.Itoa(i)+"]", st.Text)
			if err != nil {
				collect(err)
				continue
			}
			stmts = append(stmts, it)
		}
	}
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, errs
	}
	if dups := repeated(opts, "options"); len(dups) > 0 {
		return nil, draft.ChangeDesc{}, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
	}
	if dups := repeated(stmts, "statements"); len(dups) > 0 {
		return nil, draft.ChangeDesc{}, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: "/v1/global", Summary: "replace global options and statements"}
	return func(m *model.Model) error {
		if req.Options != nil {
			replaceAll(m.Global, isOption, opts)
		}
		if req.Statements != nil {
			replaceAll(m.Global, isStatement, stmts)
		}
		return nil
	}, desc, nil
}

// editGlobalOptionPut is the edit of PUT /v1/global/options/{name}: replace
// the option in place, or add it after the last option. prevOp is the op of
// the existing option, if the caller knows it, for the change summary. Several
// items with the name are refused as ambiguous.
func editGlobalOptionPut(name string, body []byte, prevOp string) (func(*model.Model) error, draft.ChangeDesc, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	var req struct {
		Value string `json:"value"`
		Op    string `json:"op"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	if req.Op == "" {
		req.Op = "option"
	}
	o, err := parseGlobalOption("", req.Op, name, req.Value)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	sum := "set global option " + name
	if prevOp != "" && prevOp != req.Op {
		sum += ": op changed from " + prevOp + " to " + req.Op
	}
	desc := draft.ChangeDesc{Method: http.MethodPut, Path: "/v1/global/options/" + name, Summary: sum}
	return func(m *model.Model) error {
		g := m.Global
		at := optionMatches(g, name)
		switch {
		case len(at) > 1:
			return ambiguous()
		case len(at) == 1:
			o.Comments = slices.Clone(commentsOf(g.Body[at[0]]))
			g.Body[at[0]] = o
		default:
			insertAfterKind(g, o, isOption, true)
		}
		return nil
	}, desc, nil
}

// editGlobalOptionDelete is the edit of DELETE /v1/global/options/{name}:
// 404 when absent, 409 when several items have the name.
func editGlobalOptionDelete(name string) (func(*model.Model) error, draft.ChangeDesc, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: "/v1/global/options/" + name, Summary: "delete global option " + name}
	return func(m *model.Model) error {
		at := optionMatches(m.Global, name)
		switch len(at) {
		case 0:
			return notFound()
		case 1:
			m.Global.Body = slices.Delete(m.Global.Body, at[0], at[0]+1)
			return nil
		}
		return ambiguous()
	}, desc, nil
}

// editGlobalStatementPost is the edit of POST /v1/global/statements: add the
// statement after the last statement, or replace the named one in place.
func editGlobalStatementPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req struct {
		Statement string `json:"statement"`
		Replace   string `json:"replace"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	st, err := parseGlobalStatement("statement", req.Statement)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var old model.GlobalItem
	if req.Replace != "" {
		if old, err = parseGlobalStatement("replace", req.Replace); err != nil {
			return nil, draft.ChangeDesc{}, err
		}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/global/statements", Summary: "set global statement " + itemKey(st)[2:]}
	return func(m *model.Model) error {
		g := m.Global
		if old == nil {
			sp, isParam := st.(*model.Param)
			for _, x := range g.Body {
				if sameStatement(x, st) {
					return &draft.Refusal{Status: http.StatusConflict}
				}
				if p, ok := x.(*model.Param); ok && isParam && p.Name == sp.Name {
					return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "statement", Code: "exists", Message: "this parameter is already set; use replace to change it"}}}
				}
			}
			insertAfterKind(g, st, isStatement, false)
			return nil
		}
		for i, x := range g.Body {
			if sameStatement(x, old) {
				setComments(st, commentsOf(x))
				g.Body[i] = st
				return nil
			}
		}
		return notFound()
	}, desc, nil
}

// editGlobalStatementDelete is the edit of DELETE /v1/global/statements.
func editGlobalStatementDelete(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req struct {
		Statement string `json:"statement"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	st, err := parseGlobalStatement("statement", req.Statement)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: "/v1/global/statements", Summary: "delete global statement " + itemKey(st)[2:]}
	return func(m *model.Model) error {
		for i, x := range m.Global.Body {
			if sameStatement(x, st) {
				m.Global.Body = append(m.Global.Body[:i:i], m.Global.Body[i+1:]...)
				return nil
			}
		}
		return notFound()
	}, desc, nil
}

func (s *Server) handleGlobalPatch(w http.ResponseWriter, r *http.Request) {
	s.apply(w, r, editGlobalPatch)
}

func (s *Server) handleGlobalOptionPut(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	prev := s.currentOp(r, name)
	s.apply(w, r, func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editGlobalOptionPut(name, b, prev)
	})
}

func (s *Server) handleGlobalOptionDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.apply(w, r, func([]byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editGlobalOptionDelete(name)
	})
}

func (s *Server) handleGlobalStatementPost(w http.ResponseWriter, r *http.Request) {
	s.apply(w, r, editGlobalStatementPost)
}

func (s *Server) handleGlobalStatementDelete(w http.ResponseWriter, r *http.Request) {
	s.apply(w, r, editGlobalStatementDelete)
}

// commentsOf returns the comments of a global item.
func commentsOf(it model.GlobalItem) []model.Comment {
	switch n := it.(type) {
	case *model.Option:
		return n.Comments
	case *model.Param:
		return n.Comments
	case *model.Permit:
		return n.Comments
	}
	return nil
}

// setComments sets the comments of a global item.
func setComments(it model.GlobalItem, c []model.Comment) {
	switch n := it.(type) {
	case *model.Option:
		n.Comments = c
	case *model.Param:
		n.Comments = c
	case *model.Permit:
		n.Comments = c
	}
}

// currentOp is the op of the single head option named name, or "" (none,
// several or unreadable); it only words the change summary.
func (s *Server) currentOp(r *http.Request, name string) string {
	d, err := s.store.Draft(r.Context())
	if err != nil {
		return ""
	}
	m, _, err := s.pipeline.Revision(r.Context(), d.HeadID)
	if err != nil {
		return ""
	}
	at := optionMatches(m.Global, strings.TrimPrefix(name, "dhcp."))
	if len(at) != 1 {
		return ""
	}
	return string(m.Global.Body[at[0]].(*model.Option).Op)
}
