package lexer

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Lex splits src into tokens. Every byte of src belongs to exactly one
// token, so concatenating the token texts reproduces src. The last token is
// always EOF. The only possible error is an unterminated string, returned
// as *pos.Error.
func Lex(src string) ([]Token, error) {
	var toks []Token
	cur := pos.Pos{Offset: 0, Line: 1, Col: 1}
	i := 0
	for i < len(src) {
		start := cur
		kind, n, err := scan(src[i:])
		if err {
			return nil, &pos.Error{Pos: start, Msg: "unterminated string"}
		}
		text := src[i : i+n]
		toks = append(toks, Token{Kind: kind, Text: text, Pos: start})
		i += n
		cur.Offset = i
		if nl := strings.Count(text, "\n"); nl > 0 {
			cur.Line += nl
			cur.Col = len(text) - strings.LastIndexByte(text, '\n')
		} else {
			cur.Col += n
		}
	}
	toks = append(toks, Token{Kind: EOF, Pos: cur})
	return toks, nil
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v'
}

func punct(c byte) (Kind, bool) {
	switch c {
	case '{':
		return LBrace, true
	case '}':
		return RBrace, true
	case ';':
		return Semi, true
	case ',':
		return Comma, true
	case '(':
		return LParen, true
	case ')':
		return RParen, true
	case '=':
		return Equals, true
	}
	return 0, false
}

// isOp reports whether s starts with !=, ~= or ~~.
func isOp(s string) bool {
	return len(s) >= 2 && (s[0] == '!' && s[1] == '=' || s[0] == '~' && (s[1] == '=' || s[1] == '~'))
}

// scan returns the kind and byte length of the token at the start of s
// (which is non-empty). unterminated is true for an unterminated string.
func scan(s string) (kind Kind, n int, unterminated bool) {
	c := s[0]
	switch {
	case c == '\n':
		return Newline, 1, false
	case isSpace(c):
		for n < len(s) && isSpace(s[n]) {
			n++
		}
		return Space, n, false
	case c == '#':
		n = strings.IndexByte(s, '\n')
		if n < 0 {
			n = len(s)
		} else if n > 0 && s[n-1] == '\r' {
			n--
		}
		return Comment, n, false
	case c == '"':
		for n = 1; n < len(s); n++ {
			switch s[n] {
			case '\\':
				n++
			case '"':
				return String, n + 1, false
			}
		}
		return 0, 0, true
	}
	if k, ok := punct(c); ok {
		return k, 1, false
	}
	if isOp(s) {
		return Op, 2, false
	}
	for n = 1; n < len(s); n++ {
		d := s[n]
		if _, ok := punct(d); ok || isSpace(d) || d == '\n' || d == '"' || d == '#' || isOp(s[n:]) {
			break
		}
	}
	return Word, n, false
}
