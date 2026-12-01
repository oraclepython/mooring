package cst

import (
	"fmt"
	"sort"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// CommentKind classifies where a comment is held (dhcpres §5.8).
type CommentKind uint8

// Comment kinds.
const (
	Before CommentKind = iota
	Inline
	Trailing
	Free
	Section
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

// Attached is a comment together with its kind and owner. Owner is nil for
// Free comments, which belong to the file.
type Attached struct {
	Kind    CommentKind
	Comment lexer.Token
	Owner   Item
}

// String formats the comment as "<line>:<col> <kind> <owner> <text>", where
// owner is "file" or "<keyword>@<line>". The output contains the comment's
// source text and is meant for tests and golden files only, never for logs,
// errors or API output (comments may hold personal data).
func (a Attached) String() string {
	owner := "file"
	switch o := a.Owner.(type) {
	case *Statement:
		owner = fmt.Sprintf("%s@%d", o.Keyword(), o.Pos().Line)
	case *Block:
		owner = fmt.Sprintf("%s@%d", o.Keyword(), o.Pos().Line)
	}
	return fmt.Sprintf("%d:%d %s %s %s", a.Comment.Pos.Line, a.Comment.Pos.Col, a.Kind, owner, a.Comment.Text)
}

// Comments lists every comment of the file exactly once, with its kind and
// owner, in file order.
func Comments(f *File) []Attached {
	var out []Attached
	add := func(tr Trivia, kind CommentKind, owner Item) {
		for _, t := range tr {
			if t.Kind == lexer.Comment {
				out = append(out, Attached{Kind: kind, Comment: t, Owner: owner})
			}
		}
	}
	addToks := func(toks []lexer.Token, owner Item) {
		add(Trivia(toks), Interior, owner)
	}
	var walk func(items []Item, top bool)
	walk = func(items []Item, top bool) {
		for _, it := range items {
			switch n := it.(type) {
			case *CommentGroup:
				add(n.Trivia, Free, nil)
			case *Statement:
				add(n.Leading, Before, n)
				addToks(n.Tokens, n)
				add(n.Tail, Inline, n)
			case *Block:
				kind := Before
				if top && n.Keyword() == "host" && firstCommentOnlyHashes(n.Leading) {
					kind = Section
				}
				add(n.Leading, kind, n)
				addToks(n.Header, n)
				add(n.OpenTail, Inline, n)
				walk(n.Body, false)
				add(n.Closing, Trailing, n)
				if hasComment(n.OpenTail) {
					add(n.Tail, Trailing, n)
				} else {
					add(n.Tail, Inline, n)
				}
			}
		}
	}
	walk(f.Items, true)
	add(f.End, Free, nil)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Comment.Pos.Offset < out[j].Comment.Pos.Offset })
	return out
}

func hasComment(tr Trivia) bool {
	for _, t := range tr {
		if t.Kind == lexer.Comment {
			return true
		}
	}
	return false
}

// OnlyHashes reports whether comment text is only "#" characters, as the
// first line of a section group is.
func OnlyHashes(text string) bool {
	return strings.Trim(strings.TrimRight(text, " \t"), "#") == ""
}

func firstCommentOnlyHashes(tr Trivia) bool {
	for _, t := range tr {
		if t.Kind == lexer.Comment {
			return OnlyHashes(t.Text)
		}
	}
	return false
}
