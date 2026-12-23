package api

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/api/exprjson"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/validate"
)

// Block request bodies.
type (
	// blockRequest is the body of POST and PATCH of a block.
	blockRequest struct {
		ID     json.RawMessage `json:"id"`
		Kind   *string         `json:"kind"`
		Branch *string         `json:"branch"`
		// BranchText is the expr_text or value_text the branch was read
		// with: another text at that position refuses the create.
		BranchText *string         `json:"branch_text"`
		Expr       json.RawMessage `json:"expr"`
		Body       *[]bodyEntry    `json:"body"`
		Elsifs     *[]elsifEntry   `json:"elsifs"`
		Else       json.RawMessage `json:"else"`
		Cases      *[]caseEntry    `json:"cases"`
		Default    json.RawMessage `json:"default"`
		DefaultAt  *int            `json:"default_at"`
		Events     *[]string       `json:"events"`
		Name       *string         `json:"name"`
		Params     *[]string       `json:"params"`
		ExprText   json.RawMessage `json:"expr_text"`
		Parent     json.RawMessage `json:"parent"`
		Comments   json.RawMessage `json:"comments"`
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
// allows id and kind, nested allows branch and branch_text.
func parseBlock(body []byte, post, nested bool) (blockRequest, *branchEntry, *branchEntry, error) {
	var req blockRequest
	if err := decodeStrict(body, &req); err != nil {
		return req, nil, nil, err
	}
	var errs validate.Errors
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"expr_text", req.ExprText != nil}, {"parent", req.Parent != nil}, {"branch", !nested && req.Branch != nil},
		{"branch_text", !nested && req.BranchText != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if nested && req.BranchText != nil && (req.Branch == nil ||
		!strings.HasPrefix(*req.Branch, "elsif/") && !strings.HasPrefix(*req.Branch, "cases/")) {
		errs = append(errs, invalidValue("branch_text", `branch_text belongs to a branch "elsif/N" or "cases/N"`))
	}
	kind := ""
	if req.Kind != nil {
		kind = *req.Kind
	}
	if post {
		switch kind {
		case "if", "switch":
			if req.Expr == nil || isNull(req.Expr) {
				errs = append(errs, validate.FieldError{Path: "expr", Code: "required", Message: "expr is required"})
			}
		case "on":
			if req.Events == nil {
				errs = append(errs, validate.FieldError{Path: "events", Code: "required", Message: "events is required"})
			}
		case "define":
			if req.Name == nil {
				errs = append(errs, validate.FieldError{Path: "name", Code: "required", Message: "name is required"})
			}
		default:
			errs = append(errs, invalidValue("kind", `kind must be "if", "switch", "on" or "define"`))
		}
		if req.ID != nil {
			var id string
			if json.Unmarshal(req.ID, &id) != nil || !model.ValidBlockID(id) {
				errs = append(errs, invalidValue("id", "id must be an if, switch, on or define id: <kind>=<lower-case uuid>"))
			} else if k, _ := model.ParseID(id); string(k) != kind && (kind == "if" || kind == "switch" || kind == "on" || kind == "define") {
				errs = append(errs, invalidValue("id", "id must be an "+kind+" id: "+kind+"=<lower-case uuid>"))
			}
		}
	} else if req.Kind != nil {
		errs = append(errs, readOnly("kind"))
	}
	if req.Expr != nil && isNull(req.Expr) && !post {
		errs = append(errs, invalidValue("expr", "expr cannot be null"))
	}
	errs = append(errs, headerErrors(req)...)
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
	if post && kind == "switch" && req.Body != nil {
		errs = append(errs, switchBodyError())
	}
	// repeat refuses a second reference to the same kept branch.
	repeat := func(p string, n *int, seen map[int]bool) {
		if n == nil {
			return
		}
		if seen[*n] {
			errs = append(errs, invalidValue(p, "branch "+strconv.Itoa(*n)+" is kept twice"))
		}
		seen[*n] = true
	}
	if req.Elsifs != nil {
		seen := map[int]bool{}
		for i, e := range *req.Elsifs {
			p := "elsifs[" + strconv.Itoa(i) + "]"
			repeat(p+".elsif", e.Elsif, seen)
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
		seen := map[int]bool{}
		for i, e := range *req.Cases {
			p := "cases[" + strconv.Itoa(i) + "]"
			repeat(p+".case", e.Case, seen)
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
	if post {
		errs = append(errs, foreignFields(kind, req)...)
	}
	if len(errs) > 0 {
		return req, nil, nil, errs
	}
	return req, els, def, nil
}

// switchBodyError refuses a switch body: the statements before a switch's
// first label never run in dhcpd, so a switch has no body.
func switchBodyError() validate.FieldError {
	return validate.FieldError{Path: "body", Code: "no_meaning",
		Message: "a switch has no body: dhcpd never runs statements before the first case or default"}
}

// blockFields are the fields of each block kind besides body.
var blockFields = map[string][]string{
	"if":     {"expr", "elsifs", "else"},
	"switch": {"expr", "cases", "default", "default_at"},
	"on":     {"events"},
	"define": {"name", "params"},
}

// foreignFields refuses each field req sends that a block of kind has
// not.
func foreignFields(kind string, req blockRequest) validate.Errors {
	sent := map[string]bool{"expr": req.Expr != nil, "elsifs": req.Elsifs != nil, "else": req.Else != nil,
		"cases": req.Cases != nil, "default": req.Default != nil, "default_at": req.DefaultAt != nil,
		"events": req.Events != nil, "name": req.Name != nil, "params": req.Params != nil}
	var errs validate.Errors
	for _, f := range []string{"expr", "elsifs", "else", "cases", "default", "default_at", "events", "name", "params"} {
		if sent[f] && !slices.Contains(blockFields[kind], f) {
			art := "a "
			if kind == "if" || kind == "on" {
				art = "an "
			}
			errs = append(errs, invalidValue(f, art+kind+" block has no "+f))
		}
	}
	return errs
}

// lowerAll is ss in lower case.
func lowerAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, x := range ss {
		out[i] = strings.ToLower(x)
	}
	return out
}

// headerErrors checks the events of an on and the name and parameters of
// a define: L1, as dhcpd's parser would refuse them (P:3106-3145,
// P:2316-2387) or let a repeat pass silently.
func headerErrors(req blockRequest) validate.Errors {
	var errs validate.Errors
	if req.Events != nil {
		evs := lowerAll(*req.Events)
		if len(evs) == 0 {
			errs = append(errs, invalidValue("events", "events must name at least one of commit, release and expiry"))
		}
		for i, e := range evs {
			p := "events[" + strconv.Itoa(i) + "]"
			switch {
			case e != "commit" && e != "release" && e != "expiry":
				errs = append(errs, invalidValue(p, "an event is commit, release or expiry"))
			case slices.Index(evs, e) < i:
				errs = append(errs, invalidValue(p, "event "+e+" is named twice"))
			}
		}
	}
	if req.Name != nil && (!expr.IsVariableName(*req.Name) || !readable(map[string]any{"call": *req.Name, "args": []any{map[string]any{"string": "x"}}})) {
		errs = append(errs, invalidValue("name", "name must be a dhcpd name that is not a keyword and that a call can spell"))
	}
	if req.Params != nil {
		for i, x := range *req.Params {
			p := "params[" + strconv.Itoa(i) + "]"
			switch {
			case !expr.IsVariableName(x) || !readable(map[string]any{"var": x}):
				errs = append(errs, invalidValue(p, "a parameter must be a dhcpd name that is not a keyword and that an expression can read (dhcpd lexes some names as numbers)"))
			case slices.Index(lowerAll(*req.Params), strings.ToLower(x)) < i:
				errs = append(errs, invalidValue(p, "parameter "+x+" is named twice"))
			}
		}
	}
	return errs
}

// readable reports whether the expression tree t has a dhcpd text: a
// name dhcpd lexes as a number ("qa", "ab") cannot be read as a variable or
// called as a function.
func readable(t map[string]any) bool {
	raw, err := json.Marshal(t)
	if err != nil {
		return false
	}
	_, err = exprjson.Decode(raw, expr.Data, exprjson.Defs{})
	return err == nil
}
