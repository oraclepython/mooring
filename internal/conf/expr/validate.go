package expr

import (
	"errors"
	"fmt"
)

// MaxDepth is the deepest nesting Validate accepts, the parser's limit.
// Validate counts one level per Not, Paren, call argument and right operand
// of a Binary; a left operand stays at its Binary's level, as a left
// associative chain does in the parser's loop. Every parsed tree is within it.
const MaxDepth = maxDepth

var errNilNode = errors.New("expr: missing operand")

// Validate reports whether n is a well formed tree: no nil or typed-nil
// node or operand anywhere, no unknown node type, and nesting within
// MaxDepth. Trees built by hand or decoded from JSON must pass it before
// they are formatted, compared or typed.
func Validate(n Node) error { return validate(n, 1) }

func validate(n Node, d int) error {
	if d > MaxDepth {
		return fmt.Errorf("expr: nested deeper than %d", MaxDepth)
	}
	switch x := n.(type) {
	case nil:
		return errNilNode
	case *Call:
		if x == nil {
			return errNilNode
		}
		for _, a := range x.Args {
			if err := validate(a, d+1); err != nil {
				return err
			}
		}
	case *Binary:
		if x == nil {
			return errNilNode
		}
		// Walk the left spine iteratively: a long left associative chain is
		// flat in the parser.
		for {
			if err := validate(x.R, d+1); err != nil {
				return err
			}
			l, ok := x.L.(*Binary)
			if !ok {
				return validate(x.L, d)
			}
			if l == nil {
				return errNilNode
			}
			x = l
		}
	case *Not:
		if x == nil {
			return errNilNode
		}
		return validate(x.X, d+1)
	case *Paren:
		if x == nil {
			return errNilNode
		}
		return validate(x.X, d+1)
	case *Literal:
		if x == nil {
			return errNilNode
		}
	case *OptionRef:
		if x == nil {
			return errNilNode
		}
	case *VarRef:
		if x == nil {
			return errNilNode
		}
	default:
		return fmt.Errorf("expr: unknown node type %T", n)
	}
	return nil
}
