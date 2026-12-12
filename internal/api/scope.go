package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
)

// scope locates the body of options and statements one endpoint family
// edits (the top level, a host, a subnet) and holds that family's parsers,
// placements and wording, so the option and statement edits are written
// once for every scope. T is the body's item type.
type scope[T any] struct {
	// path is the scope's URL path ("/v1/global", "/v1/subnets/…").
	path string
	// sum words a change summary from its verb and object ("set",
	// "option routers").
	sum func(verb, what string) string
	// on runs f on the scope's body in m and stores its result; a missing
	// scope is a 404, and on may check the scope after f.
	on func(m *model.Model, f func([]T) ([]T, error)) error
	// parseOption and parseStatement run L2 on request text; path locates
	// errors.
	// parseOption adds an option it defers to late (parseOptionIn).
	parseOption    func(path, op, name, value string, late *lateOptions) (*model.Option, error)
	parseStatement func(path, text string) (any, error)
	// parseStatementLate, when set, is parseStatement that may defer a
	// statement to late (a class expression naming a custom option);
	// statementPost and statementDelete use it and resolve late at edit
	// time.
	parseStatementLate func(path, text string, late *lateExprs) (any, error)
	// insOption and insStatement place a new option or statement.
	insOption, insStatement func([]T, T) []T
}

// optionRequest is the body of PUT …/options/{name}.
type optionRequest struct {
	Value string   `json:"value"`
	Items []string `json:"items"`
	Op    string   `json:"op"`
}

// optionPut is the edit of PUT …/options/{name}: replace the option in
// place, or add it with insOption. prevOp is the op of the existing option,
// if the caller knows it, for the change summary. Several items with the
// name are refused as ambiguous.
func (sc scope[T]) optionPut(name string, body []byte, prevOp string) (func(*model.Model) error, draft.ChangeDesc, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	var req optionRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	if req.Op == "" {
		req.Op = "option"
	}
	var late lateOptions
	val, err := optionSource("value", req.Value, req.Items)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	o, err := sc.parseOption("", req.Op, name, val, &late)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	sum := sc.sum("set", "option "+name)
	if prevOp != "" && prevOp != req.Op {
		sum += ": op changed from " + prevOp + " to " + req.Op
	}
	desc := draft.ChangeDesc{Method: http.MethodPut, Path: sc.path + "/options/" + name, Summary: sum}
	return func(m *model.Model) error {
		if err := late.resolve(m); err != nil {
			return err
		}
		return sc.on(m, func(b []T) ([]T, error) { return putOption(b, name, o, sc.insOption) })
	}, desc, nil
}

// optionDelete is the edit of DELETE …/options/{name}: 404 when absent,
// 409 when several items have the name.
func (sc scope[T]) optionDelete(name string) (func(*model.Model) error, draft.ChangeDesc, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: sc.path + "/options/" + name, Summary: sc.sum("delete", "option "+name)}
	return func(m *model.Model) error {
		return sc.on(m, func(b []T) ([]T, error) { return deleteOption(b, name) })
	}, desc, nil
}

// statementPost is the edit of POST …/statements: add the statement with
// insStatement, or replace the named one in place.
func (sc scope[T]) statementPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req statementRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	text, err := statementSource("statement", req.Statement, req.Name, req.Value)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var late lateExprs
	st, err := sc.parseLate("statement", text, &late)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var old any
	if req.Replace != "" {
		if old, err = sc.parseLate("replace", req.Replace, &late); err != nil {
			return nil, draft.ChangeDesc{}, err
		}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: sc.path + "/statements", Summary: sc.sum("set", "statement "+itemKey(st)[2:])}
	return func(m *model.Model) error {
		if err := late.resolve(m); err != nil {
			return err
		}
		return sc.on(m, func(b []T) ([]T, error) { return postStatement(b, st, old, sc.insStatement) })
	}, desc, nil
}

// statementDelete is the edit of DELETE …/statements.
func (sc scope[T]) statementDelete(body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req statementDeleteRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	text, err := statementSource("statement", req.Statement, req.Name, req.Value)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var late lateExprs
	st, err := sc.parseLate("statement", text, &late)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: sc.path + "/statements", Summary: sc.sum("delete", "statement "+itemKey(st)[2:])}
	return func(m *model.Model) error {
		if err := late.resolve(m); err != nil {
			return err
		}
		return sc.on(m, func(b []T) ([]T, error) { return deleteStatement(b, st) })
	}, desc, nil
}

// parseLate is parseStatementLate when the scope has it, else
// parseStatement.
func (sc scope[T]) parseLate(path, text string, late *lateExprs) (any, error) {
	if sc.parseStatementLate != nil {
		return sc.parseStatementLate(path, text, late)
	}
	return sc.parseStatement(path, text)
}

// statementAny is the parser statementTarget takes.
func (sc scope[T]) statementAny(t string) (any, error) { return sc.parseStatement("", t) }

// globalScope is the top level.
var globalScope = scope[model.GlobalItem]{
	path: "/v1/global",
	sum:  func(verb, what string) string { return verb + " global " + what },
	on: func(m *model.Model, f func([]model.GlobalItem) ([]model.GlobalItem, error)) (err error) {
		m.Global.Body, err = f(m.Global.Body)
		return err
	},
	parseOption:    parseGlobalOption,
	parseStatement: func(path, text string) (any, error) { return parseGlobalStatement(path, text) },
	insOption:      insGlobalOption,
	insStatement: func(b []model.GlobalItem, it model.GlobalItem) []model.GlobalItem {
		return insertAfter(b, it, isStatement, nil, false)
	},
}

// insGlobalOption inserts the top-level option it after the last top-level
// option, else after the last definition, else first; and in any case after
// the definition it uses, so a custom option never precedes its definition.
func insGlobalOption(b []model.GlobalItem, it model.GlobalItem) []model.GlobalItem {
	o, ok := it.(*model.Option)
	if !ok {
		return insertAfter(b, it, isOption, isDefinition, false)
	}
	name := strings.ToLower(cmpOr(o.Space, "dhcp") + "." + o.Name)
	def := slices.IndexFunc(b, func(x model.GlobalItem) bool {
		d, ok := x.(*model.OptionDefinition)
		return ok && defKey(d) == name
	})
	opt := -1
	for i, x := range b {
		if isOption(x) {
			opt = i
		}
	}
	if def < 0 || opt > def {
		return insertAfter(b, it, isOption, isDefinition, false)
	}
	return slices.Insert(b, def+1, it)
}

// hostScope is the host with id host, wherever it is declared.
func hostScope(host string) scope[model.HostItem] {
	return scope[model.HostItem]{
		path:           hostPath(host),
		sum:            func(verb, what string) string { return verb + " " + what + " of reservation " + host },
		on:             onHost(host),
		parseOption:    parseHostOption,
		parseStatement: func(path, text string) (any, error) { return parseHostStatement(path, text) },
		insOption:      atEndAfter(isHostOption),
		insStatement:   atEndAfter(isStatement[model.HostItem]),
	}
}
