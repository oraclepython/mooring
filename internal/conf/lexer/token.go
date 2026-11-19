// Package lexer splits dhcpd.conf text into tokens that cover every input byte.
package lexer

import "fmt"

// Kind identifies the lexical class of a Token.
type Kind uint8

// Token kinds.
const (
	EOF Kind = iota
	Space
	Newline
	Comment
	Word
	String
	LBrace
	RBrace
	Semi
	Comma
	LParen
	RParen
	Equals
	Op
)

var kindNames = [...]string{
	"EOF", "Space", "Newline", "Comment", "Word", "String", "LBrace",
	"RBrace", "Semi", "Comma", "LParen", "RParen", "Equals", "Op",
}

// String returns the constant name of the kind.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// IsTrivia reports whether the kind is Space, Newline or Comment.
func (k Kind) IsTrivia() bool {
	return k == Space || k == Newline || k == Comment
}

// Pos is a source position: Offset is 0-based, Line and Col are 1-based,
// and Col counts bytes.
type Pos struct{ Offset, Line, Col int }

// String formats the position as "line 3, column 7".
func (p Pos) String() string {
	return fmt.Sprintf("line %d, column %d", p.Line, p.Col)
}

// Token is a lexical token; Text is the exact input bytes it covers.
type Token struct {
	Kind Kind
	Text string
	Pos  Pos
}

// Error is a lexing or parsing error at a position. Msg never contains
// source text.
type Error struct {
	Pos Pos
	Msg string
}

// Error implements the error interface.
func (e *Error) Error() string {
	return e.Pos.String() + ": " + e.Msg
}
