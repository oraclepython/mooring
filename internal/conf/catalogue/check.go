package catalogue

import (
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Finding is one L2 problem. It never carries source token text.
type Finding struct {
	Check   string // L2-unknown, L2-placement, L2-no-effect, L2-unsupported, L2-args or L2-repeat
	Pos     pos.Pos
	Keyword string // catalogue keyword; empty for L2-unknown
	Scope   Scope  // scope the statement appears in
	Msg     string
}

// String renders "<line>:<col> <check> <keyword> in <scope>: <msg>". For
// L2-unknown the empty keyword is omitted: "<line>:<col> L2-unknown in <scope>: <msg>".
func (f Finding) String() string {
	kw := ""
	if f.Keyword != "" {
		kw = f.Keyword + " "
	}
	return fmt.Sprintf("%d:%d %s %sin %s: %s", f.Pos.Line, f.Pos.Col, f.Check, kw, f.Scope, f.Msg)
}

// Check applies the catalogue to a parsed file and returns findings in file
// order. Conditional blocks and everything inside them are skipped.
func Check(f *cst.File) []Finding {
	c := &checker{}
	c.walk(f.Items, Global)
	return c.out
}

type checker struct{ out []Finding }

func (c *checker) add(check string, p pos.Pos, kw string, sc Scope, msg string) {
	c.out = append(c.out, Finding{Check: check, Pos: p, Keyword: kw, Scope: sc, Msg: msg})
}

// walk checks the items of one scope instance.
func (c *checker) walk(items []cst.Item, scope Scope) {
	seen := map[*Entry]bool{}
	for _, it := range items {
		switch n := it.(type) {
		case *cst.Statement:
			c.item(n.Words(), false, n.Pos(), scope, seen)
		case *cst.Block:
			e := c.item(n.HeaderWords(), true, n.Pos(), scope, seen)
			if e == nil || e.Unsupported != "" || e.Kind == Deferred {
				continue
			}
			if bs, deferred, ok := BlockScope(n); ok && !deferred {
				c.walk(n.Body, bs)
			}
		}
	}
}

// item checks one statement or block header and returns its entry, or nil
// when it was not found.
func (c *checker) item(w []lexer.Token, block bool, p pos.Pos, scope Scope, seen map[*Entry]bool) *Entry {
	texts := make([]string, len(w))
	for i, t := range w {
		texts[i] = t.Text
	}
	e, n, ok := Lookup(texts, block)
	if !ok {
		c.add("L2-unknown", p, "", scope, "not a dhcpd statement")
		return nil
	}
	switch {
	case e.Unsupported != "":
		c.add("L2-unsupported", p, e.Keyword, scope, e.Unsupported)
	case e.Kind == Deferred:
	case e.NoEffect&scope != 0:
		c.add("L2-no-effect", p, e.Keyword, scope, "no effect in this scope")
	case e.Allowed&scope == 0:
		c.add("L2-placement", p, e.Keyword, scope, "allowed in: "+e.Allowed.String())
	default:
		if args := e.ArgsIn(scope); args != nil {
			if err := args(w[n:]); err != nil {
				c.add("L2-args", p, e.Keyword, scope, err.Error())
				return e
			}
		}
		if seen[e] && !e.Repeatable {
			c.add("L2-repeat", p, e.Keyword, scope, "may appear only once per scope")
		}
		seen[e] = true
	}
	return e
}
