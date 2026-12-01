package model

import (
	"fmt"
	"reflect"
)

// CommentKind says how a comment is anchored (dhcpres §5.8, leg-1 §5). It
// mirrors cst.CommentKind; the model keeps its own type so the JSON names
// are part of the storage format, not of the parser.
type CommentKind uint8

// Comment kinds.
const (
	// Before: on the lines directly above its item or region.
	Before CommentKind = iota
	// Inline: after the statement or block header on the same line; a
	// comment between an Allman-style header and its "{" is inline too
	// (leg-1 §9).
	Inline
	// Trailing: imported from after the closing "}" of a region on the same
	// line; rendered inside the block, on its own line before the "}" (so
	// it stays with its region; what follows a "}" on the line belongs to
	// the next statement in dhcpd's reading).
	Trailing
	// Free: a top-level comment group closed by a blank line. The model
	// keeps free comments as FreeComment items in Global's body, at their
	// position among the items, so they never appear in a Comments field.
	Free
	// Section: a heading comment above a run of hosts; held by the Subnet
	// that contains the lowest-address host it preceded, or by that host
	// when no subnet contains it (dhcpres §5.8).
	Section
	// Interior: inside a region's braces, not attached to any statement; the
	// enclosing region or item holds it.
	Interior
)

var commentKindNames = [...]string{"before", "inline", "trailing", "free", "section", "interior"}

// String returns the lower-case name of the kind.
func (k CommentKind) String() string {
	if int(k) < len(commentKindNames) {
		return commentKindNames[k]
	}
	return fmt.Sprintf("CommentKind(%d)", uint8(k))
}

// MarshalText encodes the kind by name.
func (k CommentKind) MarshalText() ([]byte, error) {
	if int(k) >= len(commentKindNames) {
		return nil, fmt.Errorf("model: invalid comment kind %d", uint8(k))
	}
	return []byte(commentKindNames[k]), nil
}

// UnmarshalText decodes a kind name. The error does not repeat the input.
func (k *CommentKind) UnmarshalText(b []byte) error {
	for i, n := range commentKindNames {
		if n == string(b) {
			*k = CommentKind(i)
			return nil
		}
	}
	return fmt.Errorf("model: unknown comment kind")
}

// Comment is one source comment line held by a region or item. Text is the
// comment as written, from "#" to the end of the line.
type Comment struct {
	Text string
	Kind CommentKind
}

// HasKind reports whether cs holds a comment of kind k.
func HasKind(cs []Comment, k CommentKind) bool {
	for _, c := range cs {
		if c.Kind == k {
			return true
		}
	}
	return false
}

// FreeComment is a Global item: one group of free comments (consecutive
// top-level comment lines closed by a blank line), kept at its position
// among Global's items. Lines are the comments as written, from "#".
type FreeComment struct {
	Lines []string
}

var commentType = reflect.TypeFor[Comment]()

// walkComments calls f for every Comment held anywhere in m (not for
// FreeComment lines).
func walkComments(m *Model, f func(Comment)) {
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Struct:
			if v.Type() == commentType {
				f(v.Interface().(Comment))
				return
			}
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		}
	}
	walk(reflect.ValueOf(m))
}
