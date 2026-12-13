package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterOptionDefs registers the option space and option definition
// routes (rule R11): custom options are declared here and used through the
// options of the other resources.
func (s *Server) RegisterOptionDefs() {
	s.HandleFunc("GET /v1/option-spaces", s.handleSpaceList)
	s.HandleFunc("GET /v1/option-spaces/{id}", s.handleSpaceGet)
	s.HandleFunc("GET /v1/option-definitions", s.handleDefList)
	s.HandleFunc("GET /v1/option-definitions/{id}", s.handleDefGet)
	s.registerWrites("/v1/option-spaces")
	s.registerWrites("/v1/option-definitions")
}

func spacePath(id string) string { return "/v1/option-spaces/" + id }
func defPath(id string) string   { return "/v1/option-definitions/" + id }

// defKey is the key of a definition: "space.name", "dhcp.name" in the
// default space, lower-cased as dhcpd compares names.
func defKey(d *model.OptionDefinition) string {
	return strings.ToLower(cmpOr(d.Space, "dhcp") + "." + d.Name)
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// findSpaceByID is the index in the global body and the option space with
// the given id: a 400 for a malformed id or one of another kind, else a 404.
func findSpaceByID(m *model.Model, id string) (int, *model.OptionSpace, error) {
	it, err := entityByID(m, id, model.KindOptionSpace)
	if err != nil {
		return -1, nil, err
	}
	for i, g := range m.Global.Body {
		if g == model.GlobalItem(it.(*model.OptionSpace)) {
			return i, it.(*model.OptionSpace), nil
		}
	}
	return -1, nil, notFound()
}

// findDefByID is the index in the global body and the definition with the
// given id, as findSpaceByID.
func findDefByID(m *model.Model, id string) (int, *model.OptionDefinition, error) {
	it, err := entityByID(m, id, model.KindOptionDef)
	if err != nil {
		return -1, nil, err
	}
	for i, g := range m.Global.Body {
		if g == model.GlobalItem(it.(*model.OptionDefinition)) {
			return i, it.(*model.OptionDefinition), nil
		}
	}
	return -1, nil, notFound()
}

// findSpace is the index in the global body and the option space named
// name (case-insensitive), else a 404. Only for resolving a name inside
// the model: paths address a space by id.
func findSpace(m *model.Model, name string) (int, *model.OptionSpace, error) {
	for i, it := range m.Global.Body {
		if sp, ok := it.(*model.OptionSpace); ok && strings.EqualFold(sp.Name, name) {
			return i, sp, nil
		}
	}
	return -1, nil, notFound()
}

// findDef is the index in the global body and the definition with key
// ("space.name"), else a 404; see findSpace.
func findDef(m *model.Model, key string) (int, *model.OptionDefinition, error) {
	for i, it := range m.Global.Body {
		if d, ok := it.(*model.OptionDefinition); ok && defKey(d) == strings.ToLower(key) {
			return i, d, nil
		}
	}
	return -1, nil, notFound()
}

// optionUses lists the regions of m (key paths, "Global" for the top level)
// holding a use of the option named key ("space.name"), each with its count
// of uses (D4): an option statement, or the option named in an expression
// (option, exists, config-option), also in if, elsif and else branches.
func optionUses(m *model.Model, key string) []string {
	name := strings.TrimPrefix(strings.ToLower(key), "dhcp.")
	var order []string
	n := map[string]int{}
	if m != nil && m.Global != nil {
		eachUse(reflect.ValueOf(m.Global), "Global", name, func(region string) {
			if n[region] == 0 {
				order = append(order, region)
			}
			n[region]++
		})
	}
	out := make([]string, len(order))
	for i, p := range order {
		out[i] = p + " (" + strconv.Itoa(n[p]) + ")"
	}
	return out
}

// usesOption reports whether the top-level item it is, or holds, a use of
// the option named name (lower-case, "dhcp." dropped), as optionUses counts
// them.
func usesOption(it model.GlobalItem, name string) bool {
	found := false
	eachUse(reflect.ValueOf(&model.Global{Body: []model.GlobalItem{it}}), "Global", name, func(string) { found = true })
	return found
}

// regionFields are the fields that hold nested regions, walked as regions
// rather than searched for expressions.
var regionFields = map[string]bool{"Body": true, "Elsifs": true, "Else": true}

// eachUse calls use with the key path of the region (as
// model.CommentAnchors spells it) of each use of the option name in the
// region v (a pointer to a struct with a Body) and the regions it holds.
func eachUse(v reflect.Value, path, name string, use func(region string)) {
	v = reflect.Indirect(v)
	if f := v.FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
		seen := map[string]int{}
		for i := range f.Len() {
			it := f.Index(i).Elem()
			if it.Kind() != reflect.Pointer || it.IsNil() || it.Elem().Kind() != reflect.Struct {
				continue
			}
			// The item's own statement or expressions are uses in this region.
			if o, ok := it.Interface().(*model.Option); ok && strings.ToLower(optionName(o.Space, o.Name)) == name {
				use(path)
			}
			for range exprUses(it.Elem(), name, true) {
				use(path)
			}
			seg := model.Segment(it.Interface())
			k := seen[seg]
			seen[seg]++
			eachUse(it, fmt.Sprintf("%s/%s#%d", path, seg, k), name, use)
		}
	}
	if f := v.FieldByName("Elsifs"); f.IsValid() && f.Kind() == reflect.Slice {
		for i := range f.Len() {
			b := f.Index(i)
			if b.IsNil() {
				continue
			}
			bp := fmt.Sprintf("%s/Elsif#%d", path, i)
			for range exprUses(b.Elem(), name, true) {
				use(bp)
			}
			eachUse(b, bp, name, use)
		}
	}
	if f := v.FieldByName("Else"); f.IsValid() && f.Kind() == reflect.Pointer && !f.IsNil() {
		eachUse(f, path+"/Else", name, use)
	}
}

// exprUses counts the expression nodes naming the option name found in v,
// skipping the nested region fields of v itself when top is set.
func exprUses(v reflect.Value, name string, top bool) int {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return 0
		}
		if v.CanInterface() {
			if r, ok := v.Interface().(*expr.OptionRef); ok {
				if strings.ToLower(optionName(cmpOr(r.Space, "dhcp"), r.Name)) == name {
					return 1
				}
				return 0
			}
		}
		return exprUses(v.Elem(), name, top)
	case reflect.Struct:
		n := 0
		for i := range v.NumField() {
			if !v.Type().Field(i).IsExported() || top && regionFields[v.Type().Field(i).Name] {
				continue
			}
			n += exprUses(v.Field(i), name, false)
		}
		return n
	case reflect.Slice, reflect.Array:
		n := 0
		for i := range v.Len() {
			n += exprUses(v.Index(i), name, false)
		}
		return n
	}
	return 0
}

// placeDefinition inserts d before the first top-level item that uses it
// (a definition must precede its first use), but after its space's
// declaration; with no use, after the last definition or space, else first.
func placeDefinition(g *model.Global, d *model.OptionDefinition) {
	name := strings.TrimPrefix(defKey(d), "dhcp.")
	at := slices.IndexFunc(g.Body, func(it model.GlobalItem) bool { return usesOption(it, name) })
	if at < 0 {
		g.Body = insertAfter(g.Body, model.GlobalItem(d), isDefinition, nil, false)
		return
	}
	if sp := slices.IndexFunc(g.Body, func(it model.GlobalItem) bool {
		s, ok := it.(*model.OptionSpace)
		return ok && strings.EqualFold(s.Name, d.Space)
	}); sp >= at {
		at = sp + 1
	}
	g.Body = slices.Insert(g.Body, at, model.GlobalItem(d))
}

// placeSpace inserts sp before the first definition in it, else after the
// last space, else first.
func placeSpace(g *model.Global, sp *model.OptionSpace) {
	at := slices.IndexFunc(g.Body, func(it model.GlobalItem) bool {
		d, ok := it.(*model.OptionDefinition)
		return ok && strings.EqualFold(d.Space, sp.Name)
	})
	if at < 0 {
		g.Body = insertAfter(g.Body, model.GlobalItem(sp), func(it model.GlobalItem) bool { _, ok := it.(*model.OptionSpace); return ok }, nil, false)
		return
	}
	g.Body = slices.Insert(g.Body, at, model.GlobalItem(sp))
}

func comments(cs []model.Comment) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Text)
	}
	return out
}

// spaceView is the option space resource; a width or size of 0 was not given.
func spaceView(sp *model.OptionSpace) map[string]any {
	return map[string]any{"id": sp.ID, "name": sp.Name, "code_width": sp.CodeWidth, "length_width": sp.LengthWidth,
		"hash_size": sp.HashSize, "comments": comments(sp.Comments)}
}

// defView is the option definition resource of d in m: format is the type
// as dhcpd.conf writes it ("array of ip-address").
func defView(m *model.Model, d *model.OptionDefinition) (map[string]any, error) {
	out, err := render.Render(&model.Model{Version: m.Version, Global: &model.Global{Body: []model.GlobalItem{&model.OptionDefinition{
		Space: d.Space, Name: d.Name, Code: d.Code, Format: d.Format}}}})
	if err != nil {
		return nil, err
	}
	_, ts, _ := strings.Cut(strings.TrimSpace(string(out)), " = ")
	var spaceID any
	if d.Space != "" {
		if _, sp, err := findSpace(m, d.Space); err == nil && sp.ID != "" {
			spaceID = sp.ID
		}
	}
	return map[string]any{"id": d.ID, "key": defKey(d), "space": cmpOr(d.Space, "dhcp"), "space_id": spaceID, "name": d.Name, "code": d.Code,
		"format": strings.TrimSuffix(ts, ";"), "comments": comments(d.Comments)}, nil
}

func spaceResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		_, sp, err := findSpaceByID(m, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return spaceView(sp), nil
	}
}

func defResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		_, d, err := findDefByID(m, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return defView(m, d)
	}
}

// spaceRequest is the body of POST and PATCH /v1/option-spaces; name is the
// identity, read-only on PATCH.
type spaceRequest struct {
	ID          json.RawMessage `json:"id"`
	Name        *string         `json:"name"`
	CodeWidth   *int            `json:"code_width"`
	LengthWidth *int            `json:"length_width"`
	HashSize    *int            `json:"hash_size"`
	Comments    json.RawMessage `json:"comments"`
}

// defRequest is the body of POST and PATCH /v1/option-definitions; space and
// name are the identity, read-only on PATCH (space defaults to dhcp on POST).
type defRequest struct {
	ID       json.RawMessage `json:"id"`
	Space    *string         `json:"space"`
	Name     *string         `json:"name"`
	Code     *int            `json:"code"`
	Format   *string         `json:"format"`
	Key      json.RawMessage `json:"key"`
	Comments json.RawMessage `json:"comments"`
}

func required(path string) validate.FieldError {
	return validate.FieldError{Path: path, Code: "required", Message: path + " is required"}
}

func negative(path string, n *int) []validate.FieldError {
	if n != nil && *n < 0 {
		return []validate.FieldError{{Path: path, Code: "invalid_value", Message: path + " must not be negative"}}
	}
	return nil
}

// optionWords lexes text, refusing ";", a newline or a comment, and returns
// its tokens without spaces: the words the catalogue parsers take.
func optionWords(text string) ([]lexer.Token, error) {
	toks, err := lexer.Lex(text)
	if err != nil {
		return nil, validate.Errors{{Code: validate.CodeInvalidStatement, Message: "text has an unterminated string"}}
	}
	var out []lexer.Token
	for _, t := range toks {
		switch t.Kind {
		case lexer.Semi, lexer.Newline, lexer.Comment:
			return nil, validate.Errors{{Code: validate.CodeInvalidStatement, Message: "text must not contain \";\", a newline or a comment"}}
		case lexer.Space, lexer.EOF:
		default:
			out = append(out, t)
		}
	}
	return out, nil
}

func invalid(path, msg string) error {
	return validate.Errors{{Path: path, Code: validate.CodeInvalidStatement, Message: msg}}
}

// buildSpace is the option space of the request through the catalogue's
// parser (widths 1, 2, 4 and 1, 2; the name a single word).
func buildSpace(name string, cw, lw, hs *int) (*model.OptionSpace, error) {
	text := "space " + name
	for _, w := range []struct {
		kw string
		n  *int
	}{{"code width ", cw}, {"length width ", lw}, {"hash size ", hs}} {
		if w.n != nil {
			text += " " + w.kw + strconv.Itoa(*w.n)
		}
	}
	words, err := optionWords(text)
	if err != nil {
		return nil, atPath(err, "name")
	}
	s, err := catalogue.ParseOptionSpace(words)
	if err != nil {
		return nil, invalid("", err.Error())
	}
	if !strings.EqualFold(s.Name, name) {
		return nil, invalid("name", "name is not an option space name")
	}
	// Widths not given are 1, as an imported space has them (SelfCheck compares).
	sp := &model.OptionSpace{Name: strings.ToLower(name), CodeWidth: 1, LengthWidth: 1}
	if cw != nil {
		sp.CodeWidth = *cw
	}
	if lw != nil {
		sp.LengthWidth = *lw
	}
	if hs != nil {
		sp.HashSize = *hs
	}
	return sp, nil
}

// buildDefinition is the definition of the request through the catalogue's
// parser (name, code range of a built-in space, and the type grammar);
// the code width of a declared space and clashes are refused by the
// pipeline's re-import (422).
func buildDefinition(space, name string, code int, format string) (*model.OptionDefinition, error) {
	words, err := optionWords(space + "." + name + " code " + strconv.Itoa(code) + " = " + format)
	if err != nil {
		return nil, atPath(err, "format")
	}
	sp, nm, cd, f, err := catalogue.ParseOptionDefinition(words)
	if err != nil {
		return nil, invalid("", err.Error())
	}
	if !strings.EqualFold(sp, space) || !strings.EqualFold(nm, name) || cd != code {
		return nil, invalid("name", "space and name must each be one word")
	}
	return &model.OptionDefinition{Space: strings.ToLower(space), Name: strings.ToLower(name), Code: code, Format: f}, nil
}

// collectErrs gathers readOnly, comments and negative-number errors.
func requestErrs(id, comments json.RawMessage, ro map[string]bool, nums map[string]*int) validate.Errors {
	var errs validate.Errors
	if id != nil {
		errs = append(errs, readOnly("id"))
	}
	for _, k := range []string{"space", "name", "key"} {
		if ro[k] {
			errs = append(errs, readOnly(k))
		}
	}
	if comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	for _, k := range []string{"code", "code_width", "length_width", "hash_size"} {
		errs = append(errs, negative(k, nums[k])...)
	}
	return errs
}

// spacePost is the edit of POST /v1/option-spaces, with the new space's name.
func spacePost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	var req spaceRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	id, err := createID(req.ID, model.KindOptionSpace)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	errs := requestErrs(nil, req.Comments, nil, map[string]*int{"code_width": req.CodeWidth, "length_width": req.LengthWidth, "hash_size": req.HashSize})
	if req.Name == nil {
		errs = append(errs, required("name"))
	}
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, "", errs
	}
	sp, err := buildSpace(*req.Name, req.CodeWidth, req.LengthWidth, req.HashSize)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/option-spaces", Summary: "add option space " + id}
	return func(m *model.Model) error {
		if model.IDTaken(m, id) {
			return idTaken()
		}
		if _, _, err := findSpace(m, sp.Name); err == nil {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "an option space with this name is already declared"}}}
		}
		c := *sp
		c.ID = id
		placeSpace(m.Global, &c)
		return nil
	}, desc, id, nil
}

// editSpacePatch is the edit of PATCH /v1/option-spaces/{id}: the widths
// and hash size given are set.
func editSpacePatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req spaceRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	errs := requestErrs(req.ID, req.Comments, map[string]bool{"name": req.Name != nil}, map[string]*int{"code_width": req.CodeWidth, "length_width": req.LengthWidth, "hash_size": req.HashSize})
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, errs
	}
	if _, err := buildSpace("x", req.CodeWidth, req.LengthWidth, req.HashSize); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: spacePath(id), Summary: "edit option space " + id}
	return func(m *model.Model) error {
		_, sp, err := findSpaceByID(m, id)
		if err != nil {
			return err
		}
		if req.CodeWidth != nil {
			sp.CodeWidth = *req.CodeWidth
		}
		if req.LengthWidth != nil {
			sp.LengthWidth = *req.LengthWidth
		}
		if req.HashSize != nil {
			sp.HashSize = *req.HashSize
		}
		return nil
	}, desc, nil
}

// editSpaceDelete is the edit of DELETE /v1/option-spaces/{id}: a space
// that still has definitions is a 409 naming them (a batch deleting them
// first succeeds).
func editSpaceDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: spacePath(id), Summary: "delete option space " + id}
	return func(m *model.Model) error {
		i, sp, err := findSpaceByID(m, id)
		if err != nil {
			return err
		}
		var defs []string
		for _, it := range m.Global.Body {
			if d, ok := it.(*model.OptionDefinition); ok && strings.EqualFold(d.Space, sp.Name) {
				defs = append(defs, defKey(d))
			}
		}
		if len(defs) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "definitions", Code: "not_empty",
				Message: "the option space still has definitions: " + listNames(defs)}}}
		}
		m.Global.Body = slices.Delete(m.Global.Body, i, i+1)
		return nil
	}, desc
}

// defPost is the edit of POST /v1/option-definitions, with the new id.
func defPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	var req defRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	id, err := createID(req.ID, model.KindOptionDef)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	errs := requestErrs(nil, req.Comments, map[string]bool{"key": req.Key != nil}, map[string]*int{"code": req.Code})
	for _, r := range []struct {
		name string
		nil  bool
	}{{"name", req.Name == nil}, {"code", req.Code == nil}, {"format", req.Format == nil}} {
		if r.nil {
			errs = append(errs, required(r.name))
		}
	}
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, "", errs
	}
	d, err := buildDefinition(cmpOr(deref(req.Space), "dhcp"), *req.Name, *req.Code, *req.Format)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	key := defKey(d)
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/option-definitions", Summary: "add option definition " + id}
	return func(m *model.Model) error {
		if model.IDTaken(m, id) {
			return idTaken()
		}
		if _, _, err := findDef(m, key); err == nil {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "an option definition with this space and name is already declared"}}}
		}
		c := *d
		c.ID = id
		placeDefinition(m.Global, &c)
		return nil
	}, desc, id, nil
}

// editDefPatch is the edit of PATCH /v1/option-definitions/{id}: the code
// and, or, format given are set; every existing use must still parse,
// else the pipeline's re-import refuses the result (422).
func editDefPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req defRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	errs := requestErrs(req.ID, req.Comments, map[string]bool{"space": req.Space != nil, "name": req.Name != nil, "key": req.Key != nil}, map[string]*int{"code": req.Code})
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, errs
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: defPath(id), Summary: "edit option definition " + id}
	return func(m *model.Model) error {
		_, d, err := findDefByID(m, id)
		if err != nil {
			return err
		}
		code := d.Code
		if req.Code != nil {
			code = *req.Code
		}
		if req.Format != nil {
			nd, err := buildDefinition(cmpOr(d.Space, "dhcp"), d.Name, code, *req.Format)
			if err != nil {
				return err
			}
			d.Format = nd.Format
		}
		d.Code = code
		return nil
	}, desc, nil
}

// editDefDelete is the edit of DELETE /v1/option-definitions/{id}: a
// definition an option still uses is a 409 naming the regions that use it
// (a batch removing the uses first succeeds).
func editDefDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: defPath(id), Summary: "delete option definition " + id}
	return func(m *model.Model) error {
		i, d, err := findDefByID(m, id)
		if err != nil {
			return err
		}
		if uses := optionUses(m, defKey(d)); len(uses) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "options", Code: "in_use",
				Message: "options still use the definition: " + listNames(uses)}}}
		}
		m.Global.Body = slices.Delete(m.Global.Body, i, i+1)
		return nil
	}, desc
}

// entityTarget is the batch target of a PATCH of entity with fields.
func entityTarget(entity string, fields ...string) opTarget {
	return opTarget{entity: entity, fields: fields}
}

func (s *Server) handleSpaceList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	list := []map[string]any{}
	for _, it := range m.Global.Body {
		if sp, ok := it.(*model.OptionSpace); ok {
			list = append(list, spaceView(sp))
		}
	}
	list = filterByName(r, list, "name")
	list, page := pageNamed(r, pg, list, "name", "name")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"option_spaces": list, "page": page})
}

func (s *Server) handleSpaceGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	_, sp, err := findSpaceByID(m, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	v := spaceView(sp)
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	writeJSON(w, http.StatusOK, v)
}

// handleDefList lists the option definitions, or with ?space=<option space id>
// those of that space (an unknown space has none).
func (s *Server) handleDefList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	spaceID, bySpace := "", r.URL.Query().Has("space")
	if bySpace {
		spaceID = r.URL.Query().Get("space")
		if err := checkID("space", spaceID, model.KindOptionSpace); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	list := []map[string]any{}
	for _, it := range m.Global.Body {
		if d, ok := it.(*model.OptionDefinition); ok {
			v, err := defView(m, d)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if bySpace && v["space_id"] != spaceID {
				continue
			}
			list = append(list, v)
		}
	}
	list = filterByName(r, list, "key")
	list, page := pageNamed(r, pg, list, "key", "key")
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"option_definitions": list, "page": page})
}

func (s *Server) handleDefGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	_, d, err := findDefByID(m, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := defView(m, d)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
