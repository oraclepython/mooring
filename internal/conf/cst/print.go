package cst

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Print writes the file back as text, byte-identical to the parsed input.
func Print(f *File) string {
	var sb strings.Builder
	printItems(&sb, f.Items)
	writeToks(&sb, f.End)
	return sb.String()
}

func printItems(sb *strings.Builder, items []Item) {
	for _, it := range items {
		switch n := it.(type) {
		case *Statement:
			writeToks(sb, n.Leading)
			writeToks(sb, n.Tokens)
			writeToks(sb, n.Tail)
		case *Block:
			writeToks(sb, n.Leading)
			writeToks(sb, n.Header)
			sb.WriteString(n.Open.Text)
			writeToks(sb, n.OpenTail)
			printItems(sb, n.Body)
			writeToks(sb, n.Closing)
			sb.WriteString(n.Close.Text)
			writeToks(sb, n.Tail)
		case *CommentGroup:
			writeToks(sb, n.Trivia)
		}
	}
}

func writeToks(sb *strings.Builder, toks []lexer.Token) {
	for _, t := range toks {
		sb.WriteString(t.Text)
	}
}
