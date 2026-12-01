package validate

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// Codes for the L2 statement parsers.
const (
	// CodeInvalidStatement is text that is not exactly one statement: a parse
	// error, a smuggled ";", "{", "}", newline or comment, or several items.
	CodeInvalidStatement = "invalid_statement"
	// CodeNotAllowed is a statement the catalogue refuses in the scope; its
	// message names the scopes where it is allowed.
	CodeNotAllowed = "not_allowed"
	// CodeWrongKind is a statement of another kind than the one expected
	// (for example a parameter where an option is required).
	CodeWrongKind = "wrong_kind"
)

// Kind is the region a statement text is parsed into.
type Kind uint8

// The regions L2 parses statement text in.
const (
	// Global is the top level of dhcpd.conf.
	Global Kind = iota + 1
	// Host is the body of a host declaration.
	Host
	// Subnet is the body of a subnet declaration.
	Subnet
	// Pool is the body of a pool declaration in a subnet.
	Pool
	// Class is the body of a class declaration.
	Class
	// Subclass is the body of a subclass declaration.
	Subclass
	// FailoverPeer is the body of a failover peer declaration.
	FailoverPeer
)

// l2Host is the synthetic host that wraps host-scope statement text.
const l2Host = "mooring-l2"

// l2Subnet is the header of the synthetic subnet that wraps subnet-scope
// statement text (a documentation network, RFC 5737).
const l2Subnet = "subnet 192.0.2.0 netmask 255.255.255.0"

// ParseOption parses text as one option statement (option, supersede,
// default, prepend, append or send) in a region of scope, as ParseStatement
// does, and refuses any other statement kind.
func ParseOption(scope Kind, text string) (model.Option, error) {
	return ParseOptionAfter(scope, "", text)
}

// ParseOptionAfter is ParseOption with the option space and option
// definition statements prelude (trusted dhcpd.conf text, as rendered from
// a model) read first, so an option they define parses (D4).
func ParseOptionAfter(scope Kind, prelude, text string) (model.Option, error) {
	it, err := parseStatement(scope, prelude, text)
	if err != nil {
		return model.Option{}, err
	}
	o, ok := it.(*model.Option)
	if !ok {
		return model.Option{}, l2err(CodeWrongKind, "statement is not an option")
	}
	return *o, nil
}

// ParseStatement parses text as exactly one simple statement in a region of
// scope and returns it as a model.GlobalItem (Global), model.HostItem
// (Host) or model.SubnetItem (Subnet).
//
// The ";" rule: the client sends the statement without its terminating ";"
// and Mooring appends it. Text holding a ";", "{", "}", a newline or a
// comment outside quoted strings is refused before parsing, as is "include"
// in every scope (its file would bypass every check), so a value can
// never close the statement or the region, open a block or hide text. The
// text is then wrapped in a synthetic region (Global: the text alone; Host:
// a host block around it; Subnet: a subnet block around it), run through
// the lexer, parser, catalogue check and model import, and must yield
// exactly one item and nothing else. A
// statement the catalogue refuses in scope gives CodeNotAllowed naming the
// scopes where it is allowed. Errors are Errors with an empty Path for the
// caller to fill; messages never quote the text.
func ParseStatement(scope Kind, text string) (any, error) {
	return parseStatement(scope, "", text)
}

// ParseStatementAfter is ParseStatement with the option space and option
// definition statements prelude (trusted dhcpd.conf text, as rendered from
// a model) read first, so an expression naming an option they define
// parses (as ParseOptionAfter).
func ParseStatementAfter(scope Kind, prelude, text string) (any, error) {
	return parseStatement(scope, prelude, text)
}

// ParseExecStatementAfter parses text as exactly one statement of an
// executable body (an if branch, a switch arm) in a region of scope, after
// the option definitions prelude: as ParseStatementAfter, with the text
// wrapped in an if block inside the synthetic region, so the catalogue
// checks it in the body's context. A switch label is refused.
func ParseExecStatementAfter(scope Kind, prelude, text string) (model.ExecItem, error) {
	return ParseExecStatementIn(scope, prelude, ExecBody{}, text)
}

// ExecBody is the executable body a statement is parsed in.
type ExecBody struct {
	// Header is the header of the block the body belongs to, without
	// its brace: "on commit or expiry" or "define fn(px)" (an on body
	// checks expressions against its events, a define body allows
	// return); "" is an if, whose body inherits the region's context.
	Header string
	// Funcs are the functions the model defines with define, by name,
	// with their arity: a call of one parses.
	Funcs map[string]int
}

// ParseExecStatementIn is ParseExecStatementAfter with the text wrapped in
// the block of body, and the functions of body declared (after the
// region, so that they never shadow it).
func ParseExecStatementIn(scope Kind, prelude string, body ExecBody, text string) (model.ExecItem, error) {
	it, err := parse(scope, prelude, text, &body)
	if err != nil {
		return nil, err
	}
	x, ok := it.(model.ExecItem)
	if !ok {
		return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
	}
	return x, nil
}

// execCond is the condition of the if block that wraps an executable
// statement.
const execCond = "if exists host-name {\n"

// funcStubs is the text declaring each function of funcs with an empty
// body, in name order.
func funcStubs(funcs map[string]int) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(funcs)) {
		ps := make([]string, funcs[name])
		for i := range ps {
			ps[i] = "arg" + strconv.Itoa(i)
		}
		b.WriteString("define " + name + "(" + strings.Join(ps, ", ") + ") {\n}\n")
	}
	return b.String()
}

// parseStatement is ParseStatement after prelude: its items (option spaces
// and definitions) are dropped from the result.
func parseStatement(scope Kind, prelude, text string) (any, error) {
	return parse(scope, prelude, text, nil)
}

// parse is parseStatement; a non-nil exec wraps the text in its block (an
// if when it has no header) and returns the one item of its body.
func parse(scope Kind, prelude, text string, exec *ExecBody) (any, error) {
	toks, err := lexer.Lex(text)
	if err != nil {
		return nil, l2err(CodeInvalidStatement, "statement has an unterminated string")
	}
	var words []string
	for _, t := range toks {
		switch t.Kind {
		case lexer.Semi, lexer.LBrace, lexer.RBrace, lexer.Newline, lexer.Comment:
			return nil, l2err(CodeInvalidStatement, "statement must not contain \";\", braces, a newline or a comment")
		case lexer.Word:
			if len(words) < 4 {
				words = append(words, strings.ToLower(t.Text))
			}
		}
	}
	if len(words) == 0 {
		return nil, l2err(CodeInvalidStatement, "statement is empty")
	}
	if words[0] == "include" {
		return nil, l2err(CodeNotAllowed, "statement \"include\" is not allowed through the API")
	}
	stmt := text + ";\n"
	stubs := 0
	if exec != nil {
		if scope == FailoverPeer {
			return nil, l2err(CodeInvalidStatement, "unknown statement scope")
		}
		head := execCond
		if exec.Header != "" {
			head = exec.Header + " {\n"
		}
		stmt = head + stmt + "}\n"
		stubs = len(exec.Funcs)
	}
	var src string
	switch scope {
	case Global:
		src = stmt
	case Host:
		src = "host " + l2Host + " {\n" + stmt + "}\n"
	case Subnet:
		src = l2Subnet + " {\n" + stmt + "}\n"
	case Pool:
		src = l2Subnet + " {\npool {\n" + stmt + "}\n}\n"
	case Class:
		src = "class \"" + l2Host + "\" {\n" + stmt + "}\n"
	case Subclass:
		src = "subclass \"" + l2Host + "\" \"x\" {\n" + stmt + "}\n"
	case FailoverPeer:
		src = "failover peer \"" + l2Host + "\" {\n" + stmt + "}\n"
	default:
		return nil, l2err(CodeInvalidStatement, "unknown statement scope")
	}
	if exec != nil {
		src += funcStubs(exec.Funcs)
	}
	m, _, err := model.FromFileNoSemantic(prelude + src)
	if err != nil {
		return nil, refusal(words, scope)
	}
	if stubs > len(m.Global.Body) {
		return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
	}
	m.Global.Body = m.Global.Body[:len(m.Global.Body)-stubs]
	if prelude != "" {
		m.Global.Body = slices.DeleteFunc(m.Global.Body, func(it model.GlobalItem) bool {
			switch it.(type) {
			case *model.OptionSpace, *model.OptionDefinition:
				return true
			}
			return false
		})
	}
	if len(model.CommentAnchors(m)) != 0 {
		return nil, l2err(CodeInvalidStatement, "statement must not contain a comment")
	}
	var items []model.Item
	switch scope {
	case Global:
		for _, it := range m.Global.Body {
			items = append(items, it)
		}
	case Host:
		if len(m.Global.Body) != 1 {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		h, ok := m.Global.Body[0].(*model.Host)
		if !ok || h.Name != l2Host {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		for _, it := range h.Body {
			items = append(items, it)
		}
	case Subnet:
		if len(m.Global.Body) != 1 {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		sn, ok := m.Global.Body[0].(*model.Subnet)
		if !ok {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		for _, it := range sn.Body {
			items = append(items, it)
		}
	case Pool:
		if len(m.Global.Body) != 1 {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		sn, ok := m.Global.Body[0].(*model.Subnet)
		if !ok || len(sn.Body) != 1 {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		p, ok := sn.Body[0].(*model.Pool)
		if !ok {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		for _, it := range p.Body {
			items = append(items, it)
		}
	case FailoverPeer:
		if len(m.Global.Body) != 1 {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		fp, ok := m.Global.Body[0].(*model.FailoverPeer)
		if !ok {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		for _, it := range fp.Body {
			items = append(items, it)
		}
	case Class, Subclass:
		if len(m.Global.Body) != 1 {
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		switch c := m.Global.Body[0].(type) {
		case *model.Class:
			for _, it := range c.Body {
				items = append(items, it)
			}
		case *model.Subclass:
			for _, it := range c.Body {
				items = append(items, it)
			}
		default:
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
	}
	if exec != nil && len(items) == 1 {
		var body []model.ExecItem
		switch b := items[0].(type) {
		case *model.If:
			if len(b.Elsifs) > 0 || b.Else != nil {
				return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
			}
			body = b.Body
		case *model.On:
			body = b.Body
		case *model.Define:
			body = b.Body
		default:
			return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
		}
		items = items[:0]
		for _, it := range body {
			items = append(items, it)
		}
	}
	if len(items) != 1 {
		return nil, l2err(CodeInvalidStatement, "statement must be exactly one statement")
	}
	switch items[0].(type) {
	case *model.Verbatim, *model.FreeComment:
		return nil, refusal(words, scope)
	}
	return items[0], nil
}

// refusal explains why the statement starting with words was refused in
// scope: where the catalogue allows it, or that it is not one valid
// statement.
func refusal(words []string, scope Kind) Errors {
	e, _, ok := catalogue.Lookup(words, false)
	if !ok || e.Unsupported != "" {
		return l2err(CodeInvalidStatement, "statement is not one valid dhcpd.conf statement")
	}
	sc := map[Kind]catalogue.Scope{Global: catalogue.Global, Host: catalogue.Host, Subnet: catalogue.Subnet, Pool: catalogue.Pool, Class: catalogue.Class, Subclass: catalogue.Subclass, FailoverPeer: catalogue.FailoverPeer}[scope]
	if e.Allowed&sc == 0 {
		where := e.Allowed.String()
		if where == "" {
			where = "no scope"
		}
		return l2err(CodeNotAllowed, "statement \""+e.Keyword+"\" is not allowed here; it is allowed in: "+where)
	}
	return l2err(CodeInvalidStatement, "statement \""+e.Keyword+"\" has invalid arguments")
}

// l2err is a one-field L2 error with an empty path.
func l2err(code, msg string) Errors {
	return Errors{{Code: code, Message: msg}}
}
