// Package parser groups lexer tokens into a concrete syntax tree.
package parser

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// MaxDepth is the deepest allowed block nesting.
const MaxDepth = 64

type parser struct {
	toks []lexer.Token
	i    int
}

// Parse parses src into a CST. The error is a *pos.Error whose message
// never contains source text.
func Parse(src string) (*cst.File, error) {
	toks, err := lexer.Lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	items, end, err := p.items(0, nil)
	if err != nil {
		return nil, err
	}
	return &cst.File{Items: items, End: end}, nil
}

func fail(at pos.Pos, msg string) error { return &pos.Error{Pos: at, Msg: msg} }

func (p *parser) peek() lexer.Token { return p.toks[p.i] }

// trivia consumes the run of trivia tokens.
func (p *parser) trivia() cst.Trivia {
	start := p.i
	for p.toks[p.i].Kind.IsTrivia() {
		p.i++
	}
	if p.i == start {
		return nil
	}
	return cst.Trivia(p.toks[start:p.i:p.i])
}

// tail consumes an optional Space then an optional Comment, never a Newline.
func (p *parser) tail() cst.Trivia {
	start := p.i
	if p.toks[p.i].Kind == lexer.Space {
		p.i++
	}
	if p.toks[p.i].Kind == lexer.Comment {
		p.i++
	}
	if p.i == start {
		return nil
	}
	return cst.Trivia(p.toks[start:p.i:p.i])
}

// items parses until "}" (depth > 0, left unconsumed) or EOF. open is the
// opening brace of the enclosing block. It returns the items and the trivia
// before the terminator.
func (p *parser) items(depth int, open *lexer.Token) ([]cst.Item, cst.Trivia, error) {
	var items []cst.Item
	for {
		run := p.trivia()
		if depth == 0 {
			var groups []cst.Item
			groups, run = splitGroups(run)
			items = append(items, groups...)
		}
		t := p.peek()
		switch t.Kind {
		case lexer.EOF:
			if depth > 0 {
				return nil, nil, fail(open.Pos, "missing } for block")
			}
			// At end of file a comment is free even without a blank line.
			for k := len(run) - 1; k >= 0; k-- {
				if run[k].Kind == lexer.Comment {
					items = append(items, &cst.CommentGroup{Trivia: run[: k+1 : k+1]})
					run = run[k+1:]
					break
				}
			}
			if len(run) == 0 {
				run = nil
			}
			return items, run, nil
		case lexer.RBrace:
			if depth == 0 {
				return nil, nil, fail(t.Pos, "unexpected }")
			}
			return items, run, nil
		case lexer.Semi:
			return nil, nil, fail(t.Pos, "empty statement")
		case lexer.LBrace:
			return nil, nil, fail(t.Pos, "block without a header")
		}
		it, err := p.item(run, depth)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, it)
	}
}

func (p *parser) item(leading cst.Trivia, depth int) (cst.Item, error) {
	start := p.i
	first := p.peek()
	for {
		t := p.peek()
		switch t.Kind {
		case lexer.EOF:
			return nil, fail(first.Pos, "unterminated statement")
		case lexer.RBrace:
			if end, ok := labelEnd(p.toks[start:p.i]); ok {
				p.i = start + end
				return &cst.Statement{Leading: leading, Tokens: p.toks[start:p.i:p.i], Tail: p.tail()}, nil
			}
			return nil, fail(t.Pos, "unexpected } inside a statement")
		case lexer.Semi:
			p.i++
			toks := p.toks[start:p.i:p.i]
			return &cst.Statement{Leading: leading, Tokens: toks, Tail: p.tail()}, nil
		case lexer.LBrace:
			if recordDef(p.toks[start:p.i]) {
				if err := p.record(); err != nil {
					return nil, err
				}
				continue
			}
			return p.block(leading, p.toks[start:p.i:p.i], depth)
		}
		p.i++
	}
}

// labelEnd reports whether toks, the statement so far when a "}" is met,
// is a switch label with no statement after it ("case VALUE:" or
// "default:"), and returns the length up to its last significant token.
// dhcpd parses a label as a statement of its own (parse_case_statement,
// common/parse.c:3254-3289, reads no ";"), so a label may end a switch body;
// the label then becomes a Statement without ";" and the trivia before "}"
// stays with the body.
func labelEnd(toks []lexer.Token) (int, bool) {
	var first, last lexer.Token
	end := 0
	for i, t := range toks {
		if t.Kind.IsTrivia() {
			continue
		}
		if end == 0 {
			first = t
		}
		last, end = t, i+1
	}
	if end == 0 || first.Kind != lexer.Word || last.Kind != lexer.Word || !strings.HasSuffix(last.Text, ":") {
		return 0, false
	}
	f := strings.ToLower(first.Text)
	return end, f == "case" || f == "default" || f == "default:"
}

// recordDef reports whether toks, the statement so far, is the head of an
// option definition whose type is a record: "option NAME code N =", optionally
// followed by "array of". dhcpd reads the record's braces as part of the
// definition (parse_option_code_definition, common/parse.c:1574-1589), not as
// a block.
func recordDef(toks []lexer.Token) bool {
	var w []lexer.Token
	for _, t := range toks {
		if !t.Kind.IsTrivia() {
			w = append(w, t)
		}
	}
	isKw := func(t lexer.Token, k string) bool { return t.Kind == lexer.Word && strings.EqualFold(t.Text, k) }
	if len(w) != 5 && !(len(w) == 7 && isKw(w[5], "array") && isKw(w[6], "of")) {
		return false
	}
	return isKw(w[0], "option") && w[1].Kind == lexer.Word && isKw(w[2], "code") &&
		w[3].Kind == lexer.Word && w[4].Kind == lexer.Equals
}

// record consumes an option record type, from "{" through the matching "}",
// as statement tokens. dhcpd allows no nested braces and no ";" inside it.
func (p *parser) record() error {
	open := p.peek()
	p.i++
	for {
		t := p.peek()
		switch t.Kind {
		case lexer.EOF:
			return fail(open.Pos, "unterminated option record")
		case lexer.LBrace, lexer.Semi:
			return fail(t.Pos, "unexpected token inside an option record")
		case lexer.RBrace:
			p.i++
			return nil
		}
		p.i++
	}
}

func (p *parser) block(leading cst.Trivia, header []lexer.Token, depth int) (cst.Item, error) {
	open := p.peek()
	if depth+1 > MaxDepth {
		return nil, fail(open.Pos, "blocks nested too deeply")
	}
	p.i++
	b := &cst.Block{Leading: leading, Header: header, Open: open, OpenTail: p.tail()}
	body, closing, err := p.items(depth+1, &open)
	if err != nil {
		return nil, err
	}
	b.Body, b.Closing = body, closing
	b.Close = p.peek()
	p.i++
	b.Tail = p.tail()
	return b, nil
}

// splitGroups closes a CommentGroup after every comment followed by a blank
// line. It returns the groups and the remaining trivia.
func splitGroups(run cst.Trivia) ([]cst.Item, cst.Trivia) {
	var groups []cst.Item
	start := 0
	for k, t := range run {
		if t.Kind != lexer.Comment || !blankLineAfter(run, k+1) {
			continue
		}
		groups = append(groups, &cst.CommentGroup{Trivia: run[start : k+1 : k+1]})
		start = k + 1
	}
	rest := run[start:]
	if len(rest) == 0 {
		rest = nil
	}
	return groups, rest
}

// blankLineAfter reports whether run[k:] starts with Newline, optional Space,
// Newline.
func blankLineAfter(run cst.Trivia, k int) bool {
	if k >= len(run) || run[k].Kind != lexer.Newline {
		return false
	}
	k++
	if k < len(run) && run[k].Kind == lexer.Space {
		k++
	}
	return k < len(run) && run[k].Kind == lexer.Newline
}
