// Package lexer splits dhcpd.conf text into tokens that cover every input byte.
package lexer

import (
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/pos"
)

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

// Token is a lexical token; Text is the exact input bytes it covers.
type Token struct {
	Kind Kind
	Text string
	Pos  pos.Pos
}
