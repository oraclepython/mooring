// Package exprjson converts dhcp-eval(5) expression trees to and from their
// JSON form (docs/design/leg-07b-api-blocks.md §2):
//
//	{"call": name, "args": [...]}            keyword forms and user functions
//	{"op": "and", "left": …, "right": …}     binary operators
//	{"not": …}                               negation
//	{"string": "…"} {"number": n} {"hex": "01:02"}
//	{"option": "space.name"}                 the dhcp space is a bare name
//	{"var": name}                            variable reference
//
// Parentheses are not a node: the printer adds them where needed. Decode
// also accepts {"text": "…"} for the whole expression, parsed as dhcpd
// parses it.
package exprjson

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Defs is what Decode checks an expression against besides its context
// type. The zero value checks no option or user function names, with the
// flags of a declaration scope.
type Defs struct {
	// Options resolves option names, custom definitions included; nil
	// skips option name checks.
	Options expr.OptionResolver
	// Funcs maps each function declared with `define`, by lower-case
	// name, to its number of parameters; nil skips user function checks.
	Funcs map[string]int
	// Flags is the evaluation context (expr.Packet, expr.Lease, …); zero
	// means expr.Packet|expr.Lease.
	Flags expr.Context
}

// MaxNodes is the most nodes a JSON tree may have. The API's body limit
// bounds the bytes; this bounds the work Check and Format do on them.
const MaxNodes = 10000

// The error codes besides the expr.ProblemKind names (type-mismatch,
// no-meaning, unknown-function, unknown-option, unsupported,
// arity-mismatch, user-arity).
const (
	// CodeShape: the JSON is not a well formed expression tree.
	CodeShape = "shape"
	// CodeSyntax: the text form does not parse.
	CodeSyntax = "syntax"
	// CodeUnrenderable: the tree is well typed but no dhcpd text reads
	// back as it.
	CodeUnrenderable = "unrenderable"
)

// Error is one problem with an expression. Path is the JSON node path
// relative to the expression ("" the expression itself, "args[1].left"
// deeper down, "text" for the text form, whose Message then gives the
// line and column).
type Error struct {
	Path    string
	Code    string
	Message string
}

// Errors is the problems Decode found, in tree order.
type Errors []Error

// Error joins the problems as "path: message; …".
func (e Errors) Error() string {
	parts := make([]string, len(e))
	for i, x := range e {
		parts[i] = x.Message
		if x.Path != "" {
			parts[i] = x.Path + ": " + x.Message
		}
	}
	return strings.Join(parts, "; ")
}

func fail(path, code, format string, args ...any) Errors {
	return Errors{{Path: path, Code: code, Message: fmt.Sprintf(format, args...)}}
}

// Node JSON shapes, in the key order Encode writes.
type (
	callJSON struct {
		Call string `json:"call"`
		Args []any  `json:"args,omitempty"`
	}
	opJSON struct {
		Op    string `json:"op"`
		Left  any    `json:"left"`
		Right any    `json:"right"`
	}
	notJSON struct {
		Not any `json:"not"`
	}
	stringJSON struct {
		String string `json:"string"`
	}
	numberJSON struct {
		Number int64 `json:"number"`
	}
	hexJSON struct {
		Hex string `json:"hex"`
	}
	optionJSON struct {
		Option string `json:"option"`
	}
	varJSON struct {
		Var string `json:"var"`
	}
)

// Encode returns the JSON tree of n. Paren nodes are dropped, an option
// of the dhcp space is a bare name, and a string that is not UTF-8 becomes
// hex data (the same constant to dhcpd). n must pass expr.Validate.
func Encode(n expr.Node) (json.RawMessage, error) {
	if err := expr.Validate(n); err != nil {
		return nil, err
	}
	return json.Marshal(tree(n))
}

// tree is the JSON value of a validated n.
func tree(n expr.Node) any {
	switch x := n.(type) {
	case *expr.Paren:
		return tree(x.X)
	case *expr.Call:
		args := make([]any, len(x.Args))
		for i, a := range x.Args {
			args[i] = tree(a)
		}
		return callJSON{Call: x.Name, Args: args}
	case *expr.Binary:
		return opJSON{Op: x.Op, Left: tree(x.L), Right: tree(x.R)}
	case *expr.Not:
		return notJSON{Not: tree(x.X)}
	case *expr.Literal:
		switch {
		case x.Kind == expr.LitNumber:
			return numberJSON{Number: x.Num}
		case x.Kind == expr.LitString && utf8.Valid(x.Bytes):
			return stringJSON{String: string(x.Bytes)}
		}
		parts := make([]string, len(x.Bytes))
		for i, c := range x.Bytes {
			parts[i] = hex.EncodeToString([]byte{c})
		}
		return hexJSON{Hex: strings.Join(parts, ":")}
	case *expr.OptionRef:
		if x.Space == "" || strings.EqualFold(x.Space, "dhcp") {
			return optionJSON{Option: x.Name}
		}
		return optionJSON{Option: x.Space + "." + x.Name}
	case *expr.VarRef:
		return varJSON{Var: x.Name}
	}
	return nil // unreachable after Validate
}

// Decode reads the expression raw, a JSON tree or {"text": "…"}, where a
// value of type ctx is required (ctx is also dhcpd's parse context: a
// digit string is a number only in a numeric one), and checks it with the
// expression catalogue against defs. Every problem is an Error in the
// returned Errors naming the node path; a tree that passes is well formed
// (expr.Validate) and formats in ctx (expr.Format). Positions in the
// returned tree are synthetic for a JSON tree and text offsets for text.
func Decode(raw json.RawMessage, ctx expr.Type, defs Defs) (expr.Node, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fail("", CodeShape, "invalid JSON: %v", err)
	}
	if dec.More() {
		return nil, fail("", CodeShape, "invalid JSON: data after the expression")
	}
	if defs.Flags == 0 {
		defs.Flags = expr.Packet | expr.Lease
	}
	if m, ok := v.(map[string]any); ok {
		if t, ok := m["text"]; ok {
			if len(m) != 1 {
				return nil, fail("", CodeShape, `"text" cannot be combined with other keys`)
			}
			s, ok := t.(string)
			if !ok {
				return nil, fail("text", CodeShape, "must be a string")
			}
			return decodeText(s, ctx, defs)
		}
	}
	d := &decoder{}
	n, err := d.node(v, "", 1)
	if err != nil {
		return nil, err
	}
	if err := expr.Validate(n); err != nil { // the decoder's own guards make this unreachable
		return nil, fail("", CodeShape, "%v", err)
	}
	if es := problems(n, ctx, defs, func(p pos.Pos) (string, string) { return d.paths[p.Offset], "" }); es != nil {
		return nil, es
	}
	if _, err := expr.Format(n, ctx); err != nil {
		return nil, fail("", CodeUnrenderable, "no dhcpd text reads back as this tree in a %s context", ctx)
	}
	return n, nil
}

// decodeText lexes and parses s in ctx, as dhcpd does, and checks it.
func decodeText(s string, ctx expr.Type, defs Defs) (expr.Node, error) {
	all, err := lexer.Lex(s)
	if err != nil {
		return nil, textError(err)
	}
	var toks []lexer.Token
	for _, t := range all {
		if !t.Kind.IsTrivia() && t.Kind != lexer.EOF {
			toks = append(toks, t)
		}
	}
	if len(toks) == 0 {
		return nil, fail("text", CodeSyntax, "expression expected")
	}
	n, tail, err := expr.ParseIn(toks, ctx)
	if err != nil {
		return nil, textError(err)
	}
	if len(tail) > 0 {
		return nil, fail("text", CodeSyntax, "%s: unexpected text after the expression", tail[0].Pos)
	}
	defaultSpace(n)
	if es := problems(n, ctx, defs, func(p pos.Pos) (string, string) { return "text", p.String() + ": " }); es != nil {
		return nil, es
	}
	return n, nil
}

// textError is the Errors of a lexer or parser error.
func textError(err error) Errors {
	var pe *pos.Error
	if errors.As(err, &pe) {
		return fail("text", CodeSyntax, "%s: %s", pe.Pos, pe.Msg)
	}
	return fail("text", CodeSyntax, "%v", err)
}

// defaultSpace clears the dhcp space of option references in n: the
// default space is the bare name.
func defaultSpace(n expr.Node) {
	switch x := n.(type) {
	case *expr.OptionRef:
		if strings.EqualFold(x.Space, "dhcp") {
			x.Space = ""
		}
	case *expr.Call:
		for _, a := range x.Args {
			defaultSpace(a)
		}
	case *expr.Binary:
		defaultSpace(x.L)
		defaultSpace(x.R)
	case *expr.Not:
		defaultSpace(x.X)
	case *expr.Paren:
		defaultSpace(x.X)
	}
}

// messages describes each expr.ProblemKind.
var messages = map[expr.ProblemKind]string{
	expr.TypeMismatch:    "expression of the wrong type here",
	expr.NoMeaning:       "yields no value in this context",
	expr.UnknownFunction: "unknown function",
	expr.UnknownOption:   "unknown option",
	expr.Unsupported:     "function not supported by Mooring",
	expr.ArityMismatch:   "wrong number of arguments",
	expr.UserArity:       "wrong number of arguments for the defined function",
}

// problems runs expr.Check on n and turns its problems into Errors; at
// maps a problem position to its path and a message prefix.
func problems(n expr.Node, ctx expr.Type, defs Defs, at func(pos.Pos) (path, prefix string)) Errors {
	var out Errors
	for _, p := range expr.Check(n, ctx, defs.Flags, defs.Options, defs.Funcs) {
		if defs.Funcs == nil && (p.Kind == expr.UnknownFunction || p.Kind == expr.UserArity) {
			continue
		}
		path, prefix := at(p.Pos)
		out = append(out, Error{Path: path, Code: p.Kind.String(), Message: prefix + messages[p.Kind]})
	}
	return out
}

// binaryOps are the operators a tree may use. "-" is refused: dhcpd
// 4.4.3-P1 never lexes it as an operator, so no text has it.
var binaryOps = map[string]bool{
	"and": true, "or": true, "=": true, "!=": true, "~=": true, "~~": true,
	"+": true, "*": true, "/": true, "%": true, "&": true, "|": true, "^": true,
}

// nodeKeys maps each node kind key to the other keys it allows.
var nodeKeys = map[string][]string{
	"call": {"args"}, "op": {"left", "right"}, "not": nil, "string": nil,
	"number": nil, "hex": nil, "option": nil, "var": nil,
}

// decoder builds a tree from decoded JSON, giving every node a synthetic
// position whose Offset indexes paths.
type decoder struct {
	paths []string
}

func (d *decoder) pos(path string) pos.Pos {
	d.paths = append(d.paths, path)
	i := len(d.paths) - 1
	return pos.Pos{Offset: i, Line: 1, Col: i + 1}
}

func child(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// node decodes v at path; depth counts as expr.Validate does.
func (d *decoder) node(v any, path string, depth int) (expr.Node, error) {
	if depth > expr.MaxDepth {
		return nil, fail(path, CodeShape, "nested deeper than %d", expr.MaxDepth)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fail(path, CodeShape, "expression object expected")
	}
	if _, ok := m["text"]; ok {
		return nil, fail(path, CodeShape, `"text" is allowed only for a whole expression`)
	}
	kind := ""
	for k := range m {
		if _, ok := nodeKeys[k]; ok {
			if kind != "" {
				return nil, fail(path, CodeShape, "more than one node kind (%q and %q)", min(kind, k), max(kind, k))
			}
			kind = k
		}
	}
	if kind == "" {
		return nil, fail(path, CodeShape, "expression expected: one of call, op, not, string, number, hex, option, var or text")
	}
	for k := range m {
		if k != kind && !slices.Contains(nodeKeys[kind], k) {
			return nil, fail(path, CodeShape, "unknown key %q in a %s node", k, kind)
		}
	}
	if len(d.paths) >= MaxNodes {
		return nil, fail(path, CodeShape, "more than %d nodes", MaxNodes)
	}
	p := d.pos(path)
	switch kind {
	case "call":
		return d.call(m, path, p, depth)
	case "op":
		return d.binary(m, path, p, depth)
	case "not":
		x, err := d.node(m["not"], child(path, "not"), depth+1)
		if err != nil {
			return nil, err
		}
		return &expr.Not{P: p, X: x}, nil
	case "string":
		s, ok := m["string"].(string)
		if !ok {
			return nil, fail(path, CodeShape, "string must be a JSON string")
		}
		return &expr.Literal{P: p, Kind: expr.LitString, Bytes: []byte(s)}, nil
	case "number":
		num, ok := m["number"].(json.Number)
		if !ok {
			return nil, fail(path, CodeShape, "number must be a JSON number")
		}
		v, err := strconv.ParseInt(num.String(), 10, 64)
		if err != nil || v < 0 {
			return nil, fail(path, CodeShape, "number must be an integer from 0 to %d", int64(1<<63-1))
		}
		return &expr.Literal{P: p, Kind: expr.LitNumber, Num: v}, nil
	case "hex":
		b, ok := hexBytes(m["hex"])
		if !ok {
			return nil, fail(path, CodeShape, `hex must be colon-separated hex bytes, such as "01:0a:ff"`)
		}
		return &expr.Literal{P: p, Kind: expr.LitHex, Bytes: b}, nil
	case "option":
		s, _ := m["option"].(string)
		space, name, dotted := strings.Cut(s, ".")
		if !dotted {
			space, name = "", s
		}
		if !optionWord(name) || dotted && !optionWord(space) || s == "" || !isAlpha(s[0]) {
			return nil, fail(path, CodeShape, `option must be "name" or "space.name" (letters, digits, "-" and "_", starting with a letter)`)
		}
		if strings.EqualFold(space, "dhcp") {
			space = ""
		}
		return &expr.OptionRef{P: p, Space: space, Name: name}, nil
	default: // var
		s, _ := m["var"].(string)
		if s == "" {
			return nil, fail(path, CodeShape, "var must be a non-empty name")
		}
		return &expr.VarRef{P: p, Name: s}, nil
	}
}

// binary decodes an op node.
func (d *decoder) binary(m map[string]any, path string, p pos.Pos, depth int) (expr.Node, error) {
	op, _ := m["op"].(string)
	if !binaryOps[op] {
		return nil, fail(path, CodeShape, "op must be one of and, or, =, !=, ~=, ~~, +, *, /, %%, &, |, ^")
	}
	lv, lok := m["left"]
	rv, rok := m["right"]
	if !lok || !rok {
		return nil, fail(path, CodeShape, "op needs left and right")
	}
	l, err := d.node(lv, child(path, "left"), depth)
	if err != nil {
		return nil, err
	}
	r, err := d.node(rv, child(path, "right"), depth+1)
	if err != nil {
		return nil, err
	}
	return &expr.Binary{P: p, Op: op, L: l, R: r}, nil
}

// call decodes a call node. A catalogue name is lower-cased (with
// dhcpd's alias pick for pick-first-value) and gets its catalogue result
// type; any other name is a user function, of type Any.
func (d *decoder) call(m map[string]any, path string, p pos.Pos, depth int) (expr.Node, error) {
	name, _ := m["call"].(string)
	if name == "" {
		return nil, fail(path, CodeShape, "call must be a function name")
	}
	var raw []any
	if a, ok := m["args"]; ok {
		if raw, ok = a.([]any); !ok {
			return nil, fail(child(path, "args"), CodeShape, "args must be an array")
		}
	}
	c := &expr.Call{P: p, Name: name, T: expr.Any}
	l := strings.ToLower(name)
	if l == "pick" {
		l = "pick-first-value"
	}
	if f, ok := expr.Lookup(l); ok {
		switch {
		case l == "not" || l == "option" || l == "and" || l == "or" || !isAlpha(l[0]):
			return nil, fail(path, CodeShape, "%q is not a call: use the %s node", name, nodeFor(l))
		}
		c.Name, c.T = l, f.Result
	} else if len(raw) == 0 {
		return nil, fail(path, CodeShape, "a call of a defined function needs at least one argument")
	}
	for i, a := range raw {
		x, err := d.node(a, fmt.Sprintf("%s[%d]", child(path, "args"), i), depth+1)
		if err != nil {
			return nil, err
		}
		c.Args = append(c.Args, x)
	}
	return c, argShape(c, path)
}

// nodeFor names the node kind that replaces a non-call catalogue name.
func nodeFor(name string) string {
	switch {
	case name == "not" || name == "option":
		return name
	case name[0] == '<':
		return "string, number, hex, var or call"
	}
	return "op"
}

// argShape checks the arguments of the keyword forms whose arguments are
// not plain expressions (P:3573, 3640, 3955, 4064, 4134, 4304, 4346).
// The argument count is left to expr.Check.
func argShape(c *expr.Call, path string) error {
	at := func(i int) string { return fmt.Sprintf("%s[%d]", child(path, "args"), i) }
	switch c.Name {
	case "exists", "config-option":
		if len(c.Args) > 0 {
			if _, ok := c.Args[0].(*expr.OptionRef); !ok {
				return fail(at(0), CodeShape, "%s takes an option node", c.Name)
			}
		}
	case "defined":
		if len(c.Args) > 0 {
			if _, ok := c.Args[0].(*expr.VarRef); !ok {
				return fail(at(0), CodeShape, "defined takes a var node")
			}
		}
	case "check", "gethostbyname":
		if len(c.Args) > 0 {
			l, ok := c.Args[0].(*expr.Literal)
			if !ok || l.Kind != expr.LitString {
				return fail(at(0), CodeShape, "%s takes a string node", c.Name)
			}
			if c.Name == "check" && string(l.Bytes) != "default" {
				return fail(at(0), CodeShape, `the only collection is "default"`)
			}
		}
	case "extract-int", "encode-int":
		if len(c.Args) > 1 {
			l, ok := c.Args[1].(*expr.Literal)
			if !ok || l.Kind != expr.LitNumber || l.Num != 8 && l.Num != 16 && l.Num != 32 {
				return fail(at(1), CodeShape, "width must be the number 8, 16 or 32")
			}
		}
	}
	return nil
}

// hexBytes parses colon-separated hex bytes of one or two digits each.
func hexBytes(v any) ([]byte, bool) {
	s, ok := v.(string)
	if !ok || s == "" {
		return nil, false
	}
	var out []byte
	for part := range strings.SplitSeq(s, ":") {
		if len(part) == 0 || len(part) > 2 {
			return nil, false
		}
		x, err := strconv.ParseUint(part, 16, 8)
		if err != nil {
			return nil, false
		}
		out = append(out, byte(x))
	}
	return out, true
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// optionWord reports whether w is a non-empty run of letters, digits,
// "-" and "_".
func optionWord(w string) bool {
	if w == "" {
		return false
	}
	for i := 0; i < len(w); i++ {
		c := w[i]
		if !isAlpha(c) && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}
