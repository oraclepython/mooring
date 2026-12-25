package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterGlobal registers the global-scope routes.
func (s *Server) RegisterGlobal() {
	s.HandleFunc("GET /v1/global", s.handleGlobalGet)
	s.registerWrites("/v1/global")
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
	// Items is a list option's values one by one; sent, it replaces Value.
	Items []string `json:"items,omitempty"`
	// Expression is set when the value is a data expression; edit it as text.
	Expression bool `json:"expression,omitempty"`
	// LastChange is the provenance (design G10), set by GET /v1/global only.
	LastChange any `json:"last_change"`
}

// globalStatement is a statement of the top level as shown (Keyword and
// Text) and as sent (Text only).
type globalStatement struct {
	Keyword string `json:"keyword,omitempty"`
	Text    string `json:"text"`
	// Name and Value are Text split by the catalogue; sent, they replace Text.
	Name  string  `json:"name,omitempty"`
	Value *string `json:"value,omitempty"`
	// LastChange is the provenance (design G10), set by GET /v1/global only.
	LastChange any `json:"last_change"`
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
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: strings.TrimSpace(strings.TrimPrefix(line, prefix)), Items: optionItems(mm, n), Expression: n.Expr != nil})
		case *model.Param:
			c := *n
			c.Comments = nil
			line, err := text(&c)
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, newStatement(n.Name, line))
		case *model.Permit:
			c := *n
			c.Comments = nil
			line, err := text(&c)
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, newStatement(n.Keyword, line))
		}
	}
	other, err := globalOther(mm)
	if err != nil {
		return nil, err
	}
	comments := []string{}
	for _, c := range mm.Global.Comments {
		comments = append(comments, c.Text)
	}
	return map[string]any{"options": opts, "statements": stmts, "comments": comments, "other": other}, nil
}

// otherItem is a read-only item no endpoint manages, rendered in full.
type otherItem struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// kindName is the model type name of the item it points to.
func kindName(it any) string { return reflect.TypeOf(it).Elem().Name() }

// bareItem is a shallow copy of the model struct it points to, without its
// comments.
func bareItem(it any) any {
	v := reflect.ValueOf(it).Elem()
	c := reflect.New(v.Type())
	c.Elem().Set(v)
	if f := c.Elem().FieldByName("Comments"); f.IsValid() {
		f.SetZero()
	}
	return c.Interface()
}

// globalOther lists the top-level items of the masked model mm that neither
// the global endpoints nor another resource manage (verbatim statements,
// conditionals, option definitions and spaces, ...), each rendered in full
// after the option definitions declared before it, without comments.
func globalOther(mm *model.Model) ([]otherItem, error) {
	out := []otherItem{}
	var defs []model.GlobalItem
	for _, it := range mm.Global.Body {
		switch it.(type) {
		case *model.Option, *model.Param, *model.Permit, *model.FreeComment,
			*model.Subnet, *model.SharedNetwork, *model.Host, *model.Group, *model.Class,
			*model.Subclass, *model.Key, *model.Zone, *model.FailoverPeer:
			continue
		}
		prefix, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: defs}})
		if err != nil {
			return nil, err
		}
		full, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: append(slices.Clone(defs), bareItem(it).(model.GlobalItem))}})
		if err != nil {
			return nil, err
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(full), string(prefix)))
		out = append(out, otherItem{Kind: kindName(it), Text: strings.TrimSuffix(text, ";")})
		if isDefinition(it) {
			defs = append(defs, it)
		}
	}
	return out, nil
}

// readOnly is the 400 for a read-only field sent on a write.
// commentsReadOnly is Ruling R17's refusal of the comments field: embedded
// comments are read-only on every resource, so /v1/comments is the one
// write path for comments (leg-6b §3); views show them and edits keep them.
func commentsReadOnly() validate.FieldError {
	return validate.FieldError{Path: "comments", Code: "read_only",
		Message: "comments are read-only here; edit them through /v1/comments"}
}

func readOnly(path string) validate.FieldError {
	return validate.FieldError{Path: path, Code: "read_only", Message: path + " is read-only"}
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
	s.globalLastChanges(r.Context(), m, v)
	w.Header().Set("ETag", etag(id))
	writeJSON(w, http.StatusOK, v)
}

// globalLastChanges sets last_change on each option and statement of v (built
// by globalView from m): the newest "global" history entry with a change at the
// item's path or below it. Item paths follow semantic's evaluator:
// "Global/<segment>#<n>", n counting earlier siblings with the same segment.
func (s *Server) globalLastChanges(ctx context.Context, m *model.Model, v map[string]any) {
	opts, _ := v["options"].([]globalOption)
	stmts, _ := v["statements"].([]globalStatement)
	var es []store.HistoryEntry
	if s.store != nil {
		var err error
		es, err = s.store.ListHistory(ctx, store.HistoryQuery{Entity: "global", Limit: 1000})
		if err != nil {
			s.log.Warn("last change unavailable", "err_type", errType(err))
			es = nil
		}
	}
	find := func(path string) any {
		for _, e := range es {
			for _, c := range e.Changes {
				if c.Path == path || strings.HasPrefix(c.Path, path+"/") {
					return lastChangeView(e)
				}
			}
		}
		return nil
	}
	seen := map[string]int{}
	oi, si := 0, 0
	for _, it := range m.Global.Body {
		seg := model.Segment(it)
		path := "Global/" + seg + "#" + strconv.Itoa(seen[seg])
		seen[seg]++
		switch it.(type) {
		case *model.Option:
			if oi < len(opts) {
				opts[oi].LastChange = find(path)
			}
			oi++
		case *model.Param, *model.Permit:
			if si < len(stmts) {
				stmts[si].LastChange = find(path)
			}
			si++
		}
	}
}

// writeResult answers an accepted write: status with the new ETag (and
// location, when set, as Location), the resource built by view from the new
// head, and the write's effects, warnings and pre-existing findings.
func (s *Server) writeResult(w http.ResponseWriter, r *http.Request, res draft.Result, view func(*model.Model) (map[string]any, error), status int, location string) {
	m, _, err := s.pipeline.Revision(r.Context(), res.Draft.HeadID)
	var body map[string]any
	if err == nil {
		body, err = answerBody(res, m, view)
	}
	if err != nil {
		s.storedButUnread(w, r, res, err)
		return
	}
	s.logFindings(res.PreExisting, res.Warnings)
	w.Header().Set("ETag", res.ETag)
	if location != "" {
		w.Header().Set("Location", location)
	}
	writeJSON(w, status, body)
}

// answerBody is the body answering an accepted write: the resource view
// builds from the new head m, and the write's ETag, effects and findings.
func answerBody(res draft.Result, m *model.Model, view func(*model.Model) (map[string]any, error)) (map[string]any, error) {
	body, err := view(m)
	if err != nil {
		return nil, err
	}
	ev := []effectView{}
	for _, e := range res.Effects {
		ev = append(ev, newEffectView(e))
	}
	body["etag"] = res.ETag
	body["changed"] = !res.NoChange
	body["effects"] = ev
	body["warnings"] = findingViews(res.Warnings)
	body["pre_existing"] = findingViews(res.PreExisting)
	return body, nil
}

// storedButUnread answers a write whose change was committed but whose
// answer could not be built: the new ETag, and a 500 saying the change was
// stored, so the client does not resend it.
func (s *Server) storedButUnread(w http.ResponseWriter, r *http.Request, res draft.Result, err error) {
	s.log.Error("write stored, answer failed", "method", r.Method, "path", capPath(r.URL.Path), "err_type", errType(err))
	w.Header().Set("ETag", res.ETag)
	detail := "the change was stored as the new draft head; reading it back failed. Use the ETag; do not resend the change"
	if res.NoChange {
		detail = "nothing was stored (no change); reading the draft failed"
	}
	writeProblemDetail(w, http.StatusInternalServerError, detail)
}

// applyAs runs one write: it reads If-Match, builds the edit from the
// request body with mk, applies it and answers status with the resource
// view builds and, when location is set, the Location header it returns.
func (s *Server) applyAs(w http.ResponseWriter, r *http.Request, mk func([]byte) (func(*model.Model) error, draft.ChangeDesc, error), view func(*model.Model) (map[string]any, error), status int, location func() string) {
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
	if masked := refuseMaskedJSON(b, ""); len(masked) > 0 {
		err = masked
	}
	if err == nil && desc.Body == nil {
		desc.Body, err = effectiveBody(b, "")
	}
	if err != nil {
		// Run the refusal through the pipeline so If-Match is checked first
		// and L2 errors map to their status as an edit's would.
		edit = func(*model.Model) error { return err }
		desc.Prepare = nil
	}
	var warn *model.SemanticFinding
	if err == nil {
		warn, err = s.driftGate(r.Context(), []batchOp{{Method: r.Method, Path: r.URL.Path, Body: b}}, true)
		if err != nil {
			// Through the pipeline, so If-Match is checked first.
			gateErr := err
			edit = func(*model.Model) error { return gateErr }
			desc.Prepare = nil
		}
	}
	res, err := s.pipeline.Apply(r.Context(), tag, desc, edit)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if warn != nil {
		res.Warnings = append(res.Warnings, *warn)
	}
	loc := ""
	if location != nil {
		loc = location()
	}
	s.writeResult(w, r, res, view, status, loc)
}

// refuseMaskedJSON reports every string of the JSON body equal to
// model.Redacted once surrounding double quotes are trimmed (Ruling R15), at
// its JSON path below prefix ("options[0].value"). A body that is not JSON
// gives none; decoding refuses it.
func refuseMaskedJSON(body []byte, prefix string) validate.Errors {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return nil
	}
	var errs validate.Errors
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case string:
			if strings.Trim(x, `"`) == model.Redacted {
				errs = append(errs, validate.FieldError{Path: path, Code: validate.CodeMaskedSecret,
					Message: "the masked placeholder is not a value; send the real value or omit the field"})
			}
		case []any:
			for i, e := range x {
				walk(path+"["+strconv.Itoa(i)+"]", e)
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				sub := k
				if path != "" {
					sub = path + "." + k
				}
				walk(sub, x[k])
			}
		}
	}
	walk(prefix, v)
	return errs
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
// refuses a masked secret; path locates errors. An option the built-in
// catalogue does not know is added to late (when not nil) to be parsed when
// the edit runs.
func parseGlobalOption(path, op, name, value string, late *lateOptions) (*model.Option, error) {
	return parseOptionIn(validate.Global, path, op, name, value, late)
}

// parseOptionIn is parseGlobalOption for the region scope. An option the
// built-in catalogue does not know (a custom option, D4) that the built-in
// catalogue cannot parse is, with late not nil, a placeholder of its op and
// name: late.resolve parses it against the draft's definitions.
func parseOptionIn(scope validate.Kind, path, op, name, value string, late *lateOptions) (*model.Option, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	if !optionOps[op] {
		return nil, validate.Errors{{Path: path + ".op", Code: "invalid_op", Message: "op must be option, supersede, default, prepend or append"}}
	}
	if name == "" || strings.ContainsAny(name, " \t\n;") {
		return nil, validate.Errors{{Path: path + ".name", Code: "invalid_name", Message: "name is not an option name"}}
	}
	o, err := parseOptionText(scope, "", path, op, name, value)
	if err == nil || late == nil {
		return o, err
	}
	space, nm, ok := strings.Cut(name, ".")
	if !ok {
		space, nm = "dhcp", name
	}
	if _, builtin := catalogue.BuiltinOption(space, nm); builtin {
		return nil, err
	}
	o = &model.Option{Op: model.OptionOp(op), Space: space, Name: nm}
	*late = append(*late, lateOption{at: o, scope: scope, path: path, op: op, name: name, value: value})
	return o, nil
}

// parseOptionText parses the option text after prelude (option space and
// definition statements) and checks it kept its op and name and holds no
// masked secret.
func parseOptionText(scope validate.Kind, prelude, path, op, name, value string) (*model.Option, error) {
	o, err := validate.ParseOptionAfter(scope, prelude, optionText(op, name, value))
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

// lateOption is a request option parsed when its edit runs, against the
// option definitions in the draft at that moment, so one defined earlier in
// the same batch parses (D4). at is its placeholder in the request's items.
// The placeholder is shared with the edit's items, so an edit that holds late
// options must run at most once (Pipeline.Apply and the batch run each edit once).
type lateOption struct {
	at                    *model.Option
	scope                 validate.Kind
	path, op, name, value string
}

// lateOptions are the late options of one request.
type lateOptions []lateOption

// resolve parses each late option against the definitions of m into its
// placeholder; the errors are those the option would give on its own.
func (l lateOptions) resolve(m *model.Model) error {
	if len(l) == 0 {
		return nil
	}
	prelude, err := definitionsText(m)
	if err != nil {
		return err
	}
	var errs validate.Errors
	for _, lo := range l {
		o, err := parseOptionText(lo.scope, prelude, lo.path, lo.op, lo.name, lo.value)
		var e validate.Errors
		switch {
		case errors.As(err, &e):
			errs = append(errs, e...)
		case err != nil:
			return err
		default:
			o.Comments = lo.at.Comments
			*lo.at = *o
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// definitionsText is the option space and option definition statements of
// m, without comments, as dhcpd.conf text.
func definitionsText(m *model.Model) (string, error) {
	g := &model.Global{}
	for _, it := range m.Global.Body {
		switch x := it.(type) {
		case *model.OptionSpace:
			c := *x
			c.Comments = nil
			g.Body = append(g.Body, &c)
		case *model.OptionDefinition:
			c := *x
			c.Comments = nil
			g.Body = append(g.Body, &c)
		}
	}
	if len(g.Body) == 0 {
		return "", nil
	}
	out, err := render.Render(&model.Model{Version: model.ModelVersion, Global: g})
	return string(out), err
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
func itemKey(it any) string {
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
	case *model.ClassExpr:
		return "m:" + n.Keyword
	}
	return ""
}

// sameStatement reports whether a and b are the same statement: same kind,
// keyword and canonical arguments.
func sameStatement(a, b any) bool {
	switch x := a.(type) {
	case *model.Param:
		y, ok := b.(*model.Param)
		return ok && x.Name == y.Name && sameArgs(x.Args, y.Args) && sameExpr(x.Expr, y.Expr)
	case *model.Permit:
		y, ok := b.(*model.Permit)
		return ok && x.Keyword == y.Keyword && sameArgs(x.Args, y.Args)
	case *model.ClassExpr:
		y, ok := b.(*model.ClassExpr)
		return ok && x.Keyword == y.Keyword && classExprText(x) != "" && classExprText(x) == classExprText(y)
	}
	return false
}

// sameExpr reports whether two "= expression" values are the same: both
// absent, or both present and written alike.
func sameExpr(a, b expr.Node) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	x, errX := expr.Format(a, expr.Data)
	y, errY := expr.Format(b, expr.Data)
	return errX == nil && errY == nil && x == y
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

// insertAfter returns body with it inserted after the last item for which
// same returns true; with none, after the last item for which fallback (when
// set) returns true; with none again, at the end when atEnd is set, else
// first.
func insertAfter[T any](body []T, it T, same, fallback func(T) bool, atEnd bool) []T {
	last := func(f func(T) bool) int {
		at := -1
		for i, x := range body {
			if f(x) {
				at = i
			}
		}
		return at
	}
	at := last(same)
	if at < 0 && fallback != nil {
		at = last(fallback)
	}
	if at < 0 && atEnd {
		at = len(body) - 1
	}
	return slices.Insert(body, at+1, it)
}

func isDefinition(x model.GlobalItem) bool {
	switch x.(type) {
	case *model.OptionDefinition, *model.OptionSpace:
		return true
	}
	return false
}

func isOption[T any](x T) bool { _, ok := any(x).(*model.Option); return ok }
func isStatement[T any](x T) bool {
	switch any(x).(type) {
	case *model.Param, *model.Permit, *model.ClassExpr:
		return true
	}
	return false
}

// replaceAll edits g.Body in place so that its items of kind match items:
// the k-th old item with a key is replaced by the k-th new item with that
// key, at the same position and with a copy of the old item's comments; old
// items without a counterpart are deleted; new ones are inserted after the
// last item of their kind (an option also after its definition,
// insGlobalOption). Items of other kinds are not moved.
func replaceAll(g *model.Global, kind func(model.GlobalItem) bool, items []model.GlobalItem) {
	g.Body = replaceItems(g.Body, kind, items, func(body []model.GlobalItem, it model.GlobalItem) []model.GlobalItem {
		if isOption(it) {
			return insGlobalOption(body, it)
		}
		return insertAfter(body, it, kindOf(it), nil, false)
	})
}

// replaceItems is replaceAll on any body: insert places each new item.
func replaceItems[T any](body []T, kind func(T) bool, items []T, insert func([]T, T) []T) []T {
	byKey := map[string][]int{}
	for i, it := range items {
		k := itemKey(it)
		byKey[k] = append(byKey[k], i)
	}
	used := make([]bool, len(items))
	seen := map[string]int{}
	var out []T
	for _, x := range body {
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
	for i, it := range items {
		if !used[i] {
			out = insert(out, it)
		}
	}
	return out
}

// kindOf is the same-kind test for placing it.
func kindOf[T any](it T) func(T) bool {
	if isOption(it) {
		return isOption[T]
	}
	return isStatement[T]
}

// repeated lists the items of a request list that repeat an option identity
// or a parameter name (permits may repeat), as errors at their indexes.
func repeated[T any](items []T, list string) validate.Errors {
	var errs validate.Errors
	seen := map[string]bool{}
	for i, it := range items {
		if _, ok := any(it).(*model.Permit); ok {
			continue
		}
		k := itemKey(it)
		if c, ok := any(it).(*model.ClassExpr); ok {
			k = "m:" + exprSlot(c.Keyword)
		}
		if seen[k] {
			errs = append(errs, validate.FieldError{Path: list + "[" + strconv.Itoa(i) + "]", Code: "duplicate", Message: "repeats an earlier item of the list"})
		}
		seen[k] = true
	}
	return errs
}

// repeatedPermits lists the permits of a request list that repeat an earlier
// one's canonical text, as errors at their indexes. Only pools use it:
// elsewhere permits may repeat.
func repeatedPermits[T any](items []T, list string) validate.Errors {
	var errs validate.Errors
	seen := map[string]bool{}
	for i, it := range items {
		k := itemKey(it)
		if seen[k] {
			errs = append(errs, validate.FieldError{Path: list + "[" + strconv.Itoa(i) + "]", Code: "duplicate", Message: "repeats an earlier permit of the list"})
		}
		seen[k] = true
	}
	return errs
}

// ambiguous is the 409 for an option identity held by several items.
func ambiguous() error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "ambiguous", Message: "several items have this option identity; the request is ambiguous"}}}
}

// optionMatches returns the indexes of the body's options named name.
func optionMatches[T any](body []T, name string) []int {
	var at []int
	for i, x := range body {
		if n, ok := any(x).(*model.Option); ok && optionName(n.Space, n.Name) == name {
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
		Other      json.RawMessage    `json:"other"`
		Comments   json.RawMessage    `json:"comments"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var ro validate.Errors
	if req.Other != nil {
		ro = append(ro, readOnly("other"))
	}
	if req.Comments != nil {
		ro = append(ro, commentsReadOnly())
	}
	if len(ro) > 0 {
		return nil, draft.ChangeDesc{}, ro
	}
	var opts, stmts []model.GlobalItem
	var late lateOptions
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
			src, err := optionSource("options["+strconv.Itoa(i)+"]", o.Value, o.Items)
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseGlobalOption(path, o.Op, optionName(o.Space, o.Name), src, &late)
			if err != nil {
				collect(err)
				continue
			}
			opts = append(opts, it)
		}
	}
	if req.Statements != nil {
		for i, st := range *req.Statements {
			src, err := st.source("statements[" + strconv.Itoa(i) + "]")
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseGlobalStatement("statements["+strconv.Itoa(i)+"]", src)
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
		if err := late.resolve(m); err != nil {
			return err
		}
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
	return globalScope.optionPut(name, body, prevOp)
}

// putOption replaces the one option of body named name by o, in place and
// with its comments, or inserts o with ins when there is none; several are
// ambiguous.
func putOption[T any](body []T, name string, o *model.Option, ins func([]T, T) []T) ([]T, error) {
	at := optionMatches(body, name)
	switch {
	case len(at) > 1:
		return body, ambiguous()
	case len(at) == 1:
		o.Comments = slices.Clone(commentsOf(body[at[0]]))
		body[at[0]] = any(o).(T)
		return body, nil
	}
	return ins(body, any(o).(T)), nil
}

// deleteOption removes the one option of body named name: 404 when absent,
// 409 when several have the name.
func deleteOption[T any](body []T, name string) ([]T, error) {
	at := optionMatches(body, name)
	switch len(at) {
	case 0:
		return body, notFound()
	case 1:
		return slices.Delete(body, at[0], at[0]+1), nil
	}
	return body, ambiguous()
}

// editGlobalOptionDelete is the edit of DELETE /v1/global/options/{name}:
// 404 when absent, 409 when several items have the name.
func editGlobalOptionDelete(name string) (func(*model.Model) error, draft.ChangeDesc, error) {
	return globalScope.optionDelete(name)
}

// editGlobalStatementPost is the edit of POST /v1/global/statements: add the
// statement after the last statement, or replace the named one in place.
func editGlobalStatementPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	return globalScope.statementPost(body)
}

// postStatement adds st to body with ins, or, when old is not nil, replaces
// the statement equal to old in place with its comments. Adding a statement
// already present, or a parameter already set, is a 409.
func postStatement[T any](body []T, st, old any, ins func([]T, T) []T) ([]T, error) {
	if old == nil {
		sp, isParam := st.(*model.Param)
		for _, x := range body {
			if sameStatement(x, st) {
				return body, &draft.Refusal{Status: http.StatusConflict}
			}
			if p, ok := any(x).(*model.Param); ok && isParam && p.Name == sp.Name {
				return body, &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "statement", Code: "exists", Message: "this parameter is already set; use replace to change it"}}}
			}
			if c, ok := any(x).(*model.ClassExpr); ok && isClassExpr(st) && exprSlot(c.Keyword) == exprSlot(st.(*model.ClassExpr).Keyword) {
				return body, exprExists()
			}
		}
		return ins(body, st.(T)), nil
	}
	for i, x := range body {
		if sameStatement(x, old) {
			if ce, ok := st.(*model.ClassExpr); ok {
				for j, y := range body {
					if c, ok := any(y).(*model.ClassExpr); ok && j != i && exprSlot(c.Keyword) == exprSlot(ce.Keyword) {
						return body, exprExists()
					}
				}
			}
			setComments(st, commentsOf(x))
			body[i] = st.(T)
			return body, nil
		}
	}
	return body, notFound()
}

// exprExists is the 409 for a class expression whose slot (exprSlot) the
// class already fills: dhcpd keeps one "match if" and one "match" or
// "spawn with" per class.
func exprExists() error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "statement", Code: "exists",
		Message: "the class already has this kind of expression (one match if, and one match or spawn with); use replace to change it"}}}
}

// deleteStatement removes the first statement of body equal to st, or is a
// 404.
func deleteStatement[T any](body []T, st any) ([]T, error) {
	for i, x := range body {
		if sameStatement(x, st) {
			return slices.Delete(body, i, i+1), nil
		}
	}
	return body, notFound()
}

// editGlobalStatementDelete is the edit of DELETE /v1/global/statements.
func editGlobalStatementDelete(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	return globalScope.statementDelete(body)
}

// commentsOf returns the comments of a global item.
func commentsOf(it any) []model.Comment {
	switch n := it.(type) {
	case *model.Option:
		return n.Comments
	case *model.Param:
		return n.Comments
	case *model.Permit:
		return n.Comments
	case *model.ClassExpr:
		return n.Comments
	}
	return nil
}

// setComments sets the comments of a global item.
func setComments(it any, c []model.Comment) {
	switch n := it.(type) {
	case *model.Option:
		n.Comments = c
	case *model.Param:
		n.Comments = c
	case *model.Permit:
		n.Comments = c
	case *model.ClassExpr:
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
	at := optionMatches(m.Global.Body, strings.TrimPrefix(name, "dhcp."))
	if len(at) != 1 {
		return ""
	}
	return string(m.Global.Body[at[0]].(*model.Option).Op)
}
