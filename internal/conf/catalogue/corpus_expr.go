package catalogue

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
)

// The expression families (leg 4): "expr:" valid uses of each function and
// operator, "type:" type errors, "body:" statements inside executable
// bodies, "pair:" if / elsif / else pairing and "case:" switch / case
// typing. All are at global scope; hostnames are never resolved (only
// documentation addresses appear).

// numExpr is a numeric expression with no context needs.
const numExpr = "extract-int(option host-name, 8)"

// exprForm is one function or operator written out: tmpl has a %s per
// argument, args are good argument texts, bad (parallel to args, "" =
// derived from the argument type) are texts dhcpd refuses there, ctx
// chooses the statement (see exprStatement; "" = by result type) and pre
// is text placed before the statement.
type exprForm struct {
	fn, tag, tmpl string
	args, bad     []string
	ctx, pre      string
}

// exprForms lists one valid use per catalogue entry except the constants,
// which constantFixtures covers.
var exprForms = []exprForm{
	{fn: "check", tmpl: "check %s", args: []string{`"default"`}, bad: []string{"1"}},
	{fn: "exists", tmpl: "exists %s", args: []string{"host-name"}, bad: []string{`"x"`}},
	{fn: "defined", tmpl: "defined(%s)", args: []string{"v"}, bad: []string{`"x"`}},
	{fn: "known", tmpl: "known"},
	{fn: "static", tmpl: "static"},
	{fn: "not", tmpl: "not %s", args: []string{"exists host-name"}},
	{fn: "=", tag: "eq", tmpl: "%s = %s", args: []string{"option host-name", `"x"`}},
	{fn: "!=", tag: "ne", tmpl: "%s != %s", args: []string{"option host-name", `"x"`}},
	{fn: "~=", tag: "regex", tmpl: "%s ~= %s", args: []string{"option host-name", `"^x"`}},
	{fn: "~~", tag: "iregex", tmpl: "%s ~~ %s", args: []string{"option host-name", `"^x"`}},
	{fn: "and", tmpl: "%s and %s", args: []string{"known", "static"}},
	{fn: "or", tmpl: "%s or %s", args: []string{"known", "static"}},

	{fn: "substring", tmpl: "substring(%s, %s, %s)", args: []string{"option host-name", "0", "3"}},
	{fn: "suffix", tmpl: "suffix(%s, %s)", args: []string{"option host-name", "2"}},
	{fn: "lcase", tmpl: "lcase(%s)", args: []string{"option host-name"}},
	{fn: "ucase", tmpl: "ucase(%s)", args: []string{"option host-name"}},
	{fn: "concat", tmpl: "concat(%s, %s)", args: []string{`"a"`, `"b"`}},
	{fn: "binary-to-ascii", tmpl: "binary-to-ascii(%s, %s, %s, %s)", args: []string{"16", "8", `":"`, "hardware"}},
	{fn: "reverse", tmpl: "reverse(%s, %s)", args: []string{"1", "hardware"}},
	{fn: "pick-first-value", tmpl: "pick-first-value(%s, %s)", args: []string{"option host-name", `"x"`}},
	{fn: "option", tmpl: "option %s", args: []string{"host-name"}, bad: []string{`"x"`}, ctx: "class"},
	{fn: "config-option", tmpl: "config-option %s", args: []string{"host-name"}, bad: []string{`"x"`}},
	{fn: "hardware", tmpl: "hardware", ctx: "class"},
	{fn: "leased-address", tmpl: "leased-address", ctx: "on"},
	{fn: "filename", tmpl: "filename", ctx: "class"},
	{fn: "server-name", tmpl: "server-name", ctx: "class"},
	{fn: "null", tmpl: "null"},
	{fn: "host-decl-name", tmpl: "host-decl-name", ctx: "on"},
	{fn: "packet", tmpl: "packet(%s, %s)", args: []string{"0", "4"}, ctx: "class"},
	{fn: "encode-int", tmpl: "encode-int(%s, %s)", args: []string{"1", "32"}, bad: []string{"", `"x"`}},
	{fn: "gethostname", tmpl: "gethostname()"},
	{fn: "gethostbyname", tmpl: "gethostbyname(%s)", args: []string{`"192.0.2.1"`}, bad: []string{"option host-name"}},
	{fn: "v6relay", tmpl: "v6relay(%s, %s)", args: []string{"1", "option host-name"}},
	{fn: "<string>", tag: "string", tmpl: `"x"`},
	{fn: "<hex>", tag: "hex", tmpl: "01:02:03"},

	{fn: "extract-int", tmpl: "extract-int(%s, %s)", args: []string{"option host-name", "8"}, bad: []string{"", `"x"`}},
	{fn: "lease-time", tmpl: "lease-time", ctx: "on"},
	{fn: "client-state", tmpl: "client-state"},
	{fn: "<number>", tag: "number", tmpl: numExpr + " = 1", ctx: "if"},
	{fn: "+", tag: "add", tmpl: "%s + %s", args: []string{numExpr, "1"}},
	{fn: "-", tag: "sub", tmpl: "%s - %s", args: []string{numExpr, "1"}},
	{fn: "*", tag: "mul", tmpl: "%s * %s", args: []string{numExpr, "2"}},
	{fn: "/", tag: "div", tmpl: "%s / %s", args: []string{numExpr, "2"}},
	{fn: "%", tag: "mod", tmpl: "%s %% %s", args: []string{numExpr, "2"}},
	{fn: "&", tag: "band", tmpl: "%s & %s", args: []string{numExpr, "1"}},
	{fn: "|", tag: "bor", tmpl: "%s | %s", args: []string{numExpr, "1"}},
	{fn: "^", tag: "bxor", tmpl: "%s ^ %s", args: []string{numExpr, "1"}},

	{fn: "<variable>", tag: "variable", tmpl: "word", pre: "set word = \"x\";\n"},
	{fn: "<funcall>", tag: "funcall", tmpl: `fn("x")`, pre: "define fn(px) {\nreturn px;\n}\n"},
	{fn: "<arg>", tag: "arg", tmpl: `fn("x", "y")`, pre: "define fn(px, py) {\nreturn concat(px, py);\n}\n", ctx: "define"},

	{fn: "execute", tmpl: `execute("/bin/true")`, ctx: "statement"},
	{fn: "ns-update", tmpl: "ns-update()", ctx: "on"},
	{fn: "update", tmpl: `update("IN", "A", "x", 1)`, ctx: "on"},
	{fn: "delete", tmpl: `delete("IN", "A", "x", 1)`, ctx: "on"},
}

// noValueForms are uses of context-needing functions where none of their
// contexts can be present (expression context map): a class match has no
// lease, on expiry no packet, and dhcpd.conf never has a client state. dhcpd
// accepts them; Mooring refuses them as CheckNoMeaning with the function's
// cite.
var noValueForms = []exprForm{
	{fn: "known", tmpl: "known", ctx: "expiry"},
	{fn: "option", tmpl: "option host-name", ctx: "expiry"},
	{fn: "config-option", tmpl: "config-option host-name", ctx: "expiry"},
	{fn: "filename", tmpl: "filename", ctx: "expiry"},
	{fn: "server-name", tmpl: "server-name", ctx: "expiry"},
	{fn: "packet", tmpl: "packet(0, 4)", ctx: "expiry"},
	{fn: "leased-address", tmpl: "leased-address", ctx: "class"},
	{fn: "host-decl-name", tmpl: "host-decl-name", ctx: "class"},
	{fn: "lease-time", tmpl: "encode-int(lease-time, 32)", ctx: "class"},
}

// exprStatement places expression x, whose result type is t, in a fitting
// statement for context ctx, and returns the text and the keyword findings
// about it carry.
func exprStatement(x string, t expr.Type, ctx string) (string, string) {
	switch ctx {
	case "if":
		return "if " + x + " {\n}\n", "if"
	case "class":
		if t == expr.Boolean {
			return "class \"c\" {\nmatch if " + x + ";\n}\n", "match if"
		}
		return "class \"c\" {\nmatch " + x + ";\n}\n", "match"
	case "on":
		return "on commit {\nset v = " + x + ";\n}\n", "set"
	case "expiry":
		return "on expiry {\nset v = " + x + ";\n}\n", "set"
	case "statement":
		return "on commit {\n" + x + ";\n}\n", strings.SplitN(x, "(", 2)[0]
	case "define":
		return "set v = " + x + ";\n", "set"
	}
	switch t {
	case expr.Boolean:
		return "if " + x + " {\n}\n", "if"
	case expr.Data:
		return "option domain-name = " + x + ";\n", "option domain-name"
	}
	return "set v = " + x + ";\n", "set"
}

// formTag is the fixture-name part of f.
func formTag(f exprForm) string {
	if f.tag != "" {
		return f.tag
	}
	return f.fn
}

// render writes f with args.
func (f exprForm) render(args []string) string {
	as := make([]any, len(args))
	for i, a := range args {
		as[i] = a
	}
	return fmt.Sprintf(f.tmpl, as...)
}

// ctxTag is the context part of a fixture name.
func ctxTag(ctx string, t expr.Type) string {
	if ctx != "" && ctx != "statement" {
		return ctx
	}
	if ctx == "statement" {
		return "on"
	}
	switch t {
	case expr.Boolean:
		return "if"
	case expr.Data:
		return "option"
	}
	return "set"
}

// badArg is a text of another type than t that dhcpd refuses where t is
// parsed: a numeric expression for data, a string for boolean and numeric,
// a boolean for data-or-numeric.
func badArg(t expr.Type) string {
	switch t {
	case expr.Data:
		return numExpr
	case expr.DataOrNumeric:
		return "known"
	}
	return `"x"`
}

// formItem builds one fixture of form f with args under name.
func formItem(name string, f exprForm, args []string) corpusItem {
	fn, _ := expr.Lookup(f.fn)
	var t expr.Type
	if fn != nil {
		t = fn.Result
	}
	text, kw := exprStatement(f.render(args), t, f.ctx)
	sc := Global
	if f.ctx == "class" {
		sc = Class
	}
	return corpusItem{Fixture: Fixture{name, f.pre + text}, scope: sc, kw: kw, fn: f.fn}
}

// exprCorpus builds the expression families (leg 4).
func exprCorpus() []corpusItem {
	var out []corpusItem
	for _, f := range exprForms {
		fn, _ := expr.Lookup(f.fn)
		out = append(out, formItem("expr:"+formTag(f)+"@"+ctxTag(f.ctx, fn.Result), f, f.args))
	}
	for _, f := range noValueForms {
		out = append(out, formItem("expr:"+formTag(f)+"@"+f.ctx, f, nil))
	}
	out = append(out, constantFixtures()...)
	out = append(out, typeCorpus()...)
	out = append(out, bodyCorpus()...)
	out = append(out, pairCorpus()...)
	return append(out, caseCorpus()...)
}

// constantFixtures compares a number with each keyword constant.
func constantFixtures() []corpusItem {
	var out []corpusItem
	for _, c := range expr.Constants() {
		f := exprForm{fn: c, tmpl: numExpr + " = " + c, ctx: "if"}
		out = append(out, formItem("expr:"+c+"@if", f, nil))
	}
	return out
}

// typeForms are the statement forms' type errors: an expression of the
// wrong type where a statement parses a typed one.
var typeForms = []struct{ tag, kw, text string }{
	{"if-data", "if", "if \"x\" {\n}\n"},
	{"if-numeric", "if", "if " + numExpr + " {\n}\n"},
	{"elsif-data", "elsif", "if known {\n} elsif \"x\" {\n}\n"},
	{"else-if-data", "else", "if known {\n} else if \"x\" {\n}\n"},
	{"option-boolean", "option domain-name", "option domain-name = known;\n"},
	{"option-numeric", "option domain-name", "option domain-name = " + numExpr + ";\n"},
	{"log-boolean", "log", "log (info, known);\n"},
	{"log-numeric", "log", "log (" + numExpr + ");\n"},
	{"match-if-data", "match if", "class \"c\" {\nmatch if \"x\";\n}\n"},
	{"match-boolean", "match", "class \"c\" {\nmatch known;\n}\n"},
	{"spawn-with-boolean", "spawn with", "class \"c\" {\nmatch if exists user-class;\nspawn with known;\n}\n"},
	{"eq-mixed", "if", "if option host-name = " + numExpr + " {\n}\n"},
	{"ne-mixed", "if", "if option host-name != " + numExpr + " {\n}\n"},
	{"funcall-arity", "set", "define fn(px) {\nreturn px;\n}\nset v = fn(\"x\", \"y\");\n"},
	// A define's parameter and the reads of it: dhcpd accepts a name that
	// lexes as a hex-like word (qa) as a parameter but refuses to read it, and
	// refuses an all-digit parameter (probe 2026-12-01, the pinned 4.4.3-P1).
	{"define-param-number", "define", "define fn(12) {\nreturn \"s\";\n}\n"},
	{"define-param-hexlike", "define", "define fn(qa) {\nreturn \"s\";\n}\n"},
	{"define-read-hexlike", "define", "define fn(qa) {\nreturn qa;\n}\n"},
	{"define-read-unbound", "define", "define fn(py) {\nreturn px;\n}\n"},
	{"define-name-case", "define", "define Fn(px) {\nreturn px;\n}\nset v = fn(\"x\");\n"},
	{"funcall-unknown", "set", "set v = nosuchfunction(\"x\");\n"},
	{"concat-one", "option domain-name", "option domain-name = concat(\"a\");\n"},
	{"extract-int-width", "set", "set v = extract-int(option host-name, 12);\n"},
	{"encode-int-width", "option domain-name", "option domain-name = encode-int(1, 12);\n"},
	{"check-collection", "if", "if check \"nosuchcollection\" {\n}\n"},
}

// typeCorpus builds "type:<case>@global": for each function argument, the
// form with that argument replaced by one of another type; then typeForms.
func typeCorpus() []corpusItem {
	var out []corpusItem
	for _, f := range exprForms {
		fn, _ := expr.Lookup(f.fn)
		if fn.Unsupported != "" {
			continue
		}
		for i := range f.args {
			bad := ""
			if i < len(f.bad) {
				bad = f.bad[i]
			}
			if bad == "" {
				t := fn.Args[min(i, len(fn.Args)-1)]
				if t == expr.Any {
					continue
				}
				bad = badArg(t)
			}
			args := append([]string(nil), f.args...)
			args[i] = bad
			name := fmt.Sprintf("type:%s-arg%d@global", formTag(f), i+1)
			out = append(out, formItem(name, f, args))
		}
	}
	for _, tf := range typeForms {
		out = append(out, corpusItem{Fixture: Fixture{"type:" + tf.tag + "@global", tf.text}, scope: Global, kw: tf.kw})
	}
	return out
}

// bodyStmts are the executable and option statements written inside a body,
// with the keyword findings carry and any global text they need first.
var bodyStmts = []struct{ tag, kw, pre, text string }{
	{"set", "set", "", "set v = \"x\";\n"},
	{"unset", "unset", "", "unset v;\n"},
	{"eval", "eval", "", "eval \"x\";\n"},
	{"log", "log", "", "log (info, \"x\");\n"},
	{"log-fatal", "log", "", "log (fatal, \"x\");\n"},
	{"return", "return", "", "return \"x\";\n"},
	{"break", "break", "", "break;\n"},
	{"add", "add", "class \"clients\" {\n}\n", "add \"clients\";\n"},
	{"define", "define", "", "define v = \"x\";\n"},
	{"define_block", "define", "", "define fn(px) {\nreturn px;\n}\n"},
	{"if", "if", "", "if known {\n}\n"},
	{"elsif", "elsif", "", "if known {\n} elsif static {\n}\n"},
	{"else", "else", "", "if known {\n} else {\n}\n"},
	{"switch", "switch", "", "switch (option host-name) {\ncase \"x\":\nbreak;\n}\n"},
	{"on", "on", "", "on release {\n}\n"},
	{"execute", "execute", "", "execute(\"/bin/true\");\n"},
	{"option", "option domain-name", "", "option domain-name \"example.net\";\n"},
	{"option-expr", "option domain-name", "", "option domain-name = concat(\"a\", \"b\");\n"},
	{"supersede", "supersede domain-name", "", "supersede domain-name \"example.net\";\n"},
	{"default", "default domain-name", "", "default domain-name \"example.net\";\n"},
	{"prepend", "prepend domain-name", "", "prepend domain-name \"example.net\";\n"},
	{"append", "append domain-name", "", "append domain-name \"example.net\";\n"},
	{"send", "send", "", "send domain-name \"example.net\";\n"},
	{"case", "case", "", "case \"x\":\nbreak;\n"},
	{"default-label", "default", "", "default:\nbreak;\n"},
	{"option-space", "option", "", "option space mooring;\n"},
	{"option-definition", "option", "", "option mooring-test code 240 = text;\n"},
}

// bodyOpens are the bodies of the body family: an if and an on.
var bodyOpens = []struct{ tag, open string }{
	{"if", "if exists user-class {\n"},
	{"on", "on commit {\n"},
}

// bodyCorpus builds "body:<keyword>@<if|on>": every statement-family entry
// and every bodyStmts statement inside an if and an on body at global scope.
func bodyCorpus() []corpusItem {
	es := Entries()
	forms := map[string]int{}
	for _, e := range es {
		forms[e.Keyword]++
	}
	var out []corpusItem
	for _, b := range bodyOpens {
		for _, e := range es {
			if e.Kind == Deferred || e.Kind == OptionStatement || e.Kind == Executable {
				continue
			}
			name := strings.ReplaceAll(e.Keyword, " ", "_")
			if e.Form == Block && forms[e.Keyword] > 1 {
				name += "_block"
			}
			k := regKey{e.Keyword, e.Form}
			text := preludes[k] + b.open + entryText(e) + "}\n" + postludes[k]
			out = append(out, corpusItem{Fixture: Fixture{"body:" + name + "@" + b.tag, text}, entry: e, scope: Global})
		}
		for _, s := range bodyStmts {
			text := s.pre + b.open + s.text + "}\n"
			out = append(out, corpusItem{Fixture: Fixture{"body:" + s.tag + "@" + b.tag, text}, scope: Global, kw: s.kw})
		}
	}
	return out
}

// pairCases are if / elsif / else uses, valid and not, with the keyword
// findings carry.
var pairCases = []struct{ tag, kw, text string }{
	{"else-alone", "else", "else {\n}\n"},
	{"elsif-alone", "elsif", "elsif known {\n}\n"},
	{"else-if-alone", "else", "else if known {\n}\n"},
	{"if-else", "if", "if known {\n} else {\n}\n"},
	{"if-elsif-else", "if", "if known {\n} elsif static {\n} elsif exists host-name {\n} else {\n}\n"},
	{"else-if-chain", "if", "if known {\n} else if static {\n} else {\n}\n"},
	{"else-if-then-elsif", "if", "if known {\n} else if static {\n} elsif exists host-name {\n}\n"},
	{"else-else", "else", "if known {\n} else {\n} else {\n}\n"},
	{"elsif-after-else", "elsif", "if known {\n} else {\n} elsif static {\n}\n"},
	{"else-after-statement", "else", "if known {\n}\nset v = \"x\";\nelse {\n}\n"},
	{"else-after-block", "else", "group {\n}\nelse {\n}\n"},
	{"else-first-in-body", "else", "if known {\nelse {\n}\n}\n"},
	{"nested-else", "if", "if known {\nif static {\n} else {\n}\n} else {\n}\n"},
	{"else-statement", "else", "if known {\n} else;\n"},
	{"if-statement", "if", "if known;\n"},
	{"paren-condition", "if", "if (known) {\n} elsif (static) {\n}\n"},
	{"else-junk", "else", "if known {\n} else static {\n}\n"},
	{"if-in-subnet-else", "else", subnetOpen + "if known {\n}\n}\nelse {\n}\n"},
}

// pairCorpus builds "pair:<case>".
func pairCorpus() []corpusItem {
	out := make([]corpusItem, len(pairCases))
	for i, p := range pairCases {
		out[i] = corpusItem{Fixture: Fixture{"pair:" + p.tag, p.text}, scope: Global, kw: p.kw}
	}
	return out
}

// switchOf is a switch on x with body.
func switchOf(x, body string) string { return "switch (" + x + ") {\n" + body + "}\n" }

// caseCases are switch / case uses, valid and not, with the keyword
// findings carry.
var caseCases = []struct{ tag, kw, text string }{
	{"data", "case", switchOf("option host-name", "case \"a\":\nset v = \"1\";\nbreak;\ncase \"b\":\nset v = \"2\";\nbreak;\ndefault:\nset v = \"3\";\n")},
	{"numeric", "case", switchOf(numExpr, "case 1:\nset v = \"1\";\nbreak;\ndefault:\nbreak;\n")},
	{"numeric-expr-value", "case", switchOf(numExpr, "case 1 + 1:\nbreak;\n")},
	{"variable-value", "case", "set word = \"a\";\n" + switchOf("option host-name", "case word:\nbreak;\n")},
	{"data-numeric-value", "case", switchOf("option host-name", "case "+numExpr+":\nbreak;\n")},
	{"numeric-string-value", "case", switchOf(numExpr, "case \"a\":\nbreak;\n")},
	{"boolean-switch", "switch", switchOf("known", "default:\nbreak;\n")},
	{"before-first", "set", switchOf(numExpr, "set v = \"x\";\ncase 1:\nbreak;\n")},
	{"duplicate", "case", switchOf(numExpr, "case 1:\nbreak;\ncase 1:\nbreak;\n")},
	{"duplicate-default", "default", switchOf(numExpr, "default:\nbreak;\ndefault:\nbreak;\n")},
	{"hex-data-value", "case", switchOf("option host-name", "case 01:02:\nbreak;\n")},
	{"no-colon", "case", switchOf(numExpr, "case 1 break;\n")},
	{"label-at-end", "case", switchOf(numExpr, "case 1:\n")},
	{"default-space-colon", "default", switchOf(numExpr, "default :\nbreak;\n")},
	{"two-labels", "case", switchOf(numExpr, "case 1:\ncase 2:\nset v = \"x\";\nbreak;\n")},
	{"label-then-if", "case", switchOf(numExpr, "case 1:\nif known {\n}\nbreak;\n")},
	{"label-with-block", "case", switchOf(numExpr, "case 1: if known {\n}\n")},
	{"nested-switch", "case", switchOf(numExpr, "case 1:\n"+switchOf("option host-name", "case \"a\":\nbreak;\n"))},
	{"case-outside", "case", "case 1:\nbreak;\n"},
	{"default-outside", "default", "default:\nbreak;\n"},
	{"empty", "switch", switchOf(numExpr, "")},
	{"no-paren", "switch", "switch " + numExpr + " {\n}\n"},
	{"in-on", "case", "on commit {\n" + switchOf("leased-address", "case 01:02:03:04:\nbreak;\n") + "}\n"},
	{"in-on-string", "case", "on commit {\n" + switchOf("leased-address", "case \"x\":\nbreak;\n") + "}\n"},
}

// caseCorpus builds "case:<case>".
func caseCorpus() []corpusItem {
	out := make([]corpusItem, len(caseCases))
	for i, c := range caseCases {
		out[i] = corpusItem{Fixture: Fixture{"case:" + c.tag, c.text}, scope: Global, kw: c.kw}
	}
	return out
}
