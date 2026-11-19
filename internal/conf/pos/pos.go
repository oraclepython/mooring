// Package pos holds the source position and error types shared by the
// dhcpd.conf lexer, parser and CST.
package pos

import "fmt"

// Pos is a source position: Offset is 0-based, Line and Col are 1-based,
// and Col counts bytes.
type Pos struct{ Offset, Line, Col int }

// String formats the position as "line 3, column 7".
func (p Pos) String() string {
	return fmt.Sprintf("line %d, column %d", p.Line, p.Col)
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
