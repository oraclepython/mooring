package catalogue

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// CheckID names one L2 check.
type CheckID string

// The L2 checks.
const (
	CheckUnknown     CheckID = "L2-unknown"
	CheckPlacement   CheckID = "L2-placement"
	CheckNoEffect    CheckID = "L2-no-effect"
	CheckUnsupported CheckID = "L2-unsupported"
	CheckArgs        CheckID = "L2-args"
	CheckRepeat      CheckID = "L2-repeat"
)

// Finding is one L2 problem. It never carries source token text.
type Finding struct {
	Check   CheckID
	Pos     pos.Pos
	Keyword string // catalogue keyword; empty for L2-unknown
	Scope   Scope  // scope the statement appears in
	Allowed Scope  // L2-placement only: scopes the statement is allowed in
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

func (c *checker) add(check CheckID, p pos.Pos, kw string, sc Scope, msg string) {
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
		c.add(CheckUnknown, p, "", scope, "not a dhcpd statement")
		return nil
	}
	if block && e.Keyword == "failover peer" && len(texts) > 3 && strings.EqualFold(texts[3], "state") {
		c.add(CheckUnsupported, p, e.Keyword, scope, "failover peer state blocks belong to the lease file")
		return nil
	}
	switch {
	case e.Unsupported != "":
		c.add(CheckUnsupported, p, e.Keyword, scope, e.Unsupported)
	case e.NoEffect&scope != 0:
		c.add(CheckNoEffect, p, e.Keyword, scope, "no effect in this scope")
	case e.Allowed&scope == 0:
		c.out = append(c.out, Finding{Check: CheckPlacement, Pos: p, Keyword: e.Keyword, Scope: scope,
			Allowed: e.Allowed, Msg: "allowed in: " + e.Allowed.String()})
	case e.Kind == Deferred:
		// Arguments and bodies belong to the expression layer.
	default:
		if args := e.ArgsIn(scope); args != nil {
			if err := args(w[n:]); err != nil {
				c.add(CheckArgs, p, e.Keyword, scope, err.Error())
				return e
			}
		}
		if seen[e] && !e.Repeatable {
			c.add(CheckRepeat, p, e.Keyword, scope, "may appear only once per scope")
		}
		seen[e] = true
	}
	return e
}
