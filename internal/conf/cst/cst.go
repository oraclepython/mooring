// Package cst defines the concrete syntax tree of a dhcpd.conf file. The tree
// owns every token exactly once, so printing it reproduces the input.
package cst

import (
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Trivia is a run of Space, Newline and Comment tokens.
type Trivia []lexer.Token

// Item is a top-level or block-body element: *Statement, *Block or
// *CommentGroup.
type Item interface {
	// Pos returns the position of the item's first significant token (for a
	// CommentGroup, its first comment).
	Pos() pos.Pos
	item()
}

// File is a parsed configuration file.
type File struct {
	Items []Item
	End   Trivia
}

// Statement is a directive ending in ";".
type Statement struct {
	Leading Trivia
	// Tokens run from the first significant token through ";", interior
	// trivia included.
	Tokens []lexer.Token
	Tail   Trivia
}

// Block is a construct with a header and a braced body.
type Block struct {
	Leading Trivia
	// Header runs from the first significant token up to "{", including
	// trivia before "{".
	Header   []lexer.Token
	Open     lexer.Token
	OpenTail Trivia
	Body     []Item
	Closing  Trivia
	Close    lexer.Token
	Tail     Trivia
}

// CommentGroup is a run of free comments at top level, closed by a blank line.
// It starts with the leading whitespace and ends with its last Comment token.
type CommentGroup struct {
	Trivia Trivia
}

func (*Statement) item()    {}
func (*Block) item()        {}
func (*CommentGroup) item() {}

// Pos returns the position of the first token of the statement.
func (s *Statement) Pos() pos.Pos { return s.Tokens[0].Pos }

// Pos returns the position of the first token of the header.
func (b *Block) Pos() pos.Pos { return b.Header[0].Pos }

// Pos returns the position of the first comment in the group.
func (g *CommentGroup) Pos() pos.Pos {
	for _, t := range g.Trivia {
		if t.Kind == lexer.Comment {
			return t.Pos
		}
	}
	return g.Trivia[0].Pos
}

// Words returns the significant tokens of the statement without the ";".
func (s *Statement) Words() []lexer.Token {
	return words(s.Tokens, true)
}

// Keyword returns the text of the statement's first word.
func (s *Statement) Keyword() string { return keyword(s.Words()) }

// HeaderWords returns the significant tokens of the block header.
func (b *Block) HeaderWords() []lexer.Token {
	return words(b.Header, false)
}

// Keyword returns the text of the header's first word.
func (b *Block) Keyword() string { return keyword(b.HeaderWords()) }

func words(toks []lexer.Token, dropSemi bool) []lexer.Token {
	var out []lexer.Token
	for _, t := range toks {
		if t.Kind.IsTrivia() || (dropSemi && t.Kind == lexer.Semi) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func keyword(w []lexer.Token) string {
	if len(w) == 0 {
		return ""
	}
	return w[0].Text
}
