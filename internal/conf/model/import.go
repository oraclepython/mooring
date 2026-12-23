package model

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/parser"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// ImportReport says what an import accepted but flagged. It carries
// positions and check IDs only, never source text.
type ImportReport struct {
	// Verbatim are the positions of the statements kept as Verbatim items.
	Verbatim []pos.Pos
	// Findings are the checker findings import accepted (Check and Pos
	// only).
	Findings []catalogue.Finding
	// Semantic are the semantic findings of the imported model, in the
	// registered Analyzer's order (nil when there are none). FromFile
	// refuses with ErrNoSemantic when no Analyzer is registered.
	// Import accepted them: none is one dhcpd refuses.
	Semantic []SemanticFinding
	// IDs are the findings about mooring-id markers (W-id-*), in file order.
	IDs []IDFinding
	// Marked holds the ids taken from markers.
	Marked map[string]bool
}

// IDFinding is a finding about a mooring-id marker: the codes W-id-malformed,
// W-id-duplicate, W-id-missing and W-id-misplaced. ID is the entity's final
// id, "" for a dropped stray marker. It never carries comment text.
type IDFinding struct {
	Pos  pos.Pos
	Code string
	ID   string
}

// ErrNoSemantic refuses an import when no semantic Analyzer is registered
// (package semantic is not linked into the program).
var ErrNoSemantic = errors.New("import refused: semantic analysis not available")

// Fixed refusal messages; none carries source text or a secret.
const (
	msgRefused    = "import refused: "
	msgNotEval    = "import refused: unknown statement that dhcpd does not read as an expression"
	msgUnmodelled = "import refused: statement has no model item in this region"
	msgBadValue   = "import refused: value does not convert to the model"
)

// FromFile imports dhcpd.conf text src into a Model (leg-5a design §2).
//
// The import policy (controller ruling 1, leg 5a): Mooring never accepts into
// its model what its checker reports, so any finding refuses the import —
// whether dhcpd itself would reject the statement (placement, arguments,
// syntax, ...) or accept it with no effect or meaning (no-effect,
// no-meaning, unsupported, policy). The one exception is L2-unknown on a
// statement that dhcpd reads as an eval: a word dhcpd does not know as a
// statement starts parse_executable_statement's expression fallback
// (common/parse.c:2466, the leg-2 rule behind L2-unknown), so a statement
// that parses as one whole expression in the any context, such as ns10's
// `ddns-txt = "…";`, is accepted and ignored by dhcpd. Import keeps it as a
// Verbatim item at its place and lists it in the report; leg 6 decides
// whether it is dropped. An unknown statement that is not one expression,
// and an unknown block, refuse the import.
//
// A refusal is a *pos.Error with the statement's position and a fixed
// message naming the check; parse errors are the parser's *pos.Error.
// Comments are anchored as anchor.go describes; expressions are stored
// through PositionFree.
//
// The built model then goes through the registered semantic Analyzer
// (package semantic, leg 5b), and its findings go into the report's
// Semantic. Import does not refuse on them — leg 6 decides blocking
// relative to the baseline (R24) — except a finding of a check dhcpd itself
// refuses at parse time (Analyzer.DhcpdRefuses: undeclared references,
// subnet number/mask, a range outside its subnet, an exact duplicate host
// name, overlapping ranges): Mooring never accepts a file dhcpd rejects, so
// such findings refuse the import with a *SemanticError holding them all. With no
// Analyzer registered (package semantic not linked) import refuses with
// ErrNoSemantic: Mooring never skips its own checks (controller ruling 6).
func FromFile(src string) (*Model, *ImportReport, error) {
	if analyzer == nil {
		return nil, nil, ErrNoSemantic
	}
	m, rep, err := FromFileNoSemantic(src)
	if err != nil {
		return m, rep, err
	}
	fs, err := analyzer.Analyze(m)
	if err != nil {
		return nil, nil, err
	}
	var refused []SemanticFinding
	for _, f := range fs {
		if analyzer.DhcpdRefuses(f.Check) {
			refused = append(refused, SemanticFinding{Check: f.Check, Path: f.Path})
		}
	}
	if len(refused) > 0 {
		return nil, nil, &SemanticError{Findings: refused}
	}
	rep.Semantic = fs
	return m, rep, nil
}

// FromFileNoSemantic is FromFile without the semantic pass: the checker and
// the model build only. It is for tests and tooling only — the semantic
// checks themselves, which must see models dhcpd would refuse, and tests of
// the structural import; it never accepts a file for Mooring.
func FromFileNoSemantic(src string) (*Model, *ImportReport, error) {
	f, err := parser.Parse(src)
	if err != nil {
		return nil, nil, err
	}
	chk := catalogue.NewChecker()
	rep := &ImportReport{}
	unknown := map[int]pos.Pos{}
	for _, fd := range chk.Check(f) {
		if fd.Check != catalogue.CheckUnknown {
			return nil, nil, refuse(fd.Pos, msgRefused+string(fd.Check))
		}
		unknown[fd.Pos.Offset] = fd.Pos
		rep.Findings = append(rep.Findings, catalogue.Finding{Check: fd.Check, Pos: fd.Pos})
	}
	scan := findMarkers(f)
	im := &importer{reg: chk.Registry(), comments: indexComments(f, scan.skip), unknown: unknown, markers: scan.markers,
		skip: scan.skip, idAt: map[*cst.Block]*string{},
		heads: map[*Host][]Comment{}, cands: map[*Host]*FreeComment{}}
	g, err := im.global(f)
	if err != nil {
		return nil, nil, err
	}
	if len(im.unknown) > 0 {
		// An L2-unknown finding that no statement consumed: an unknown block.
		left := slices.SortedFunc(func(yield func(pos.Pos) bool) {
			for _, p := range im.unknown {
				if !yield(p) {
					return
				}
			}
		}, func(a, b pos.Pos) int { return a.Offset - b.Offset })
		return nil, nil, refuse(left[0], msgRefused+string(catalogue.CheckUnknown))
	}
	rep.Verbatim = im.verbatim
	m := &Model{Version: ModelVersion, Global: g}
	m.AssignIDs() // random, stable from here on (mooringid.go)
	rep.Marked = scan.marked
	for _, sf := range scan.findings {
		fd := IDFinding{Pos: sf.pos, Code: sf.code}
		if p := im.idAt[sf.blk]; p != nil {
			fd.ID = *p
		}
		rep.IDs = append(rep.IDs, fd)
	}
	return m, rep, nil
}

func refuse(p pos.Pos, msg string) error { return &pos.Error{Pos: p, Msg: msg} }

// importer builds the model from one checked CST.
type importer struct {
	reg      *catalogue.Registry
	comments commentIndex
	unknown  map[int]pos.Pos // L2-unknown findings not yet kept as Verbatim, by offset
	verbatim []pos.Pos
	heads    map[*Host][]Comment    // section comments of top-level hosts
	cands    map[*Host]*FreeComment // free groups that may be a host's section group (D6)
	markers  map[*cst.Block]string  // the id marker read in first place of a block (marker.go)
	skip     map[int]bool           // offsets of the marker lines, dropped from comments
	idAt     map[*cst.Block]*string // the id field of the entity made from a block
}

// placed is a converted item and the position of its CST item.
type placed struct {
	it Item
	p  pos.Pos
}

// typed narrows converted items to region item type T; an item the region
// does not hold refuses the import.
func typed[T Item](ps []placed) ([]T, error) {
	if len(ps) == 0 {
		return nil, nil
	}
	out := make([]T, 0, len(ps))
	for _, p := range ps {
		t, ok := p.it.(T)
		if !ok {
			return nil, refuse(p.p, msgUnmodelled)
		}
		out = append(out, t)
	}
	return out, nil
}

func (im *importer) global(f *cst.File) (*Global, error) {
	ps, err := im.body(f.Items, catalogue.DeclContext(catalogue.Global), false)
	if err != nil {
		return nil, err
	}
	im.sectionGroups(ps)
	if lines := freeLines(f.End, im.skip); len(lines) > 0 {
		ps = append(ps, placed{it: &FreeComment{Lines: lines}})
	}
	body, err := typed[GlobalItem](ps)
	if err != nil {
		return nil, err
	}
	g := &Global{Body: body}
	anchorSections(g, im.heads, im.cands)
	return g, nil
}

// sectionGroups records each free comment group that may be the section
// group of the top-level host right after it: the group's first line is
// only "#" characters and the host has before comments but no section
// group of its own. That is the shape the renderer writes for a section
// heading a host that has before comments, a blank line closing the
// section group so the host's before group stays the host's (leg-1 §5
// grouping; leg-6b §3). anchorSections keeps a candidate as a section only
// where rendering puts it back (D6); the group stays in ps until then.
func (im *importer) sectionGroups(ps []placed) {
	for i, p := range ps {
		if fc, ok := p.it.(*FreeComment); ok && i+1 < len(ps) && cst.OnlyHashes(fc.Lines[0]) {
			if h, ok := ps[i+1].it.(*Host); ok && im.heads[h] == nil && HasKind(h.Comments, Before) {
				im.cands[h] = fc
			}
		}
	}
}

// body converts the items of one scope or executable body in ctx. In a
// switch body (sw) the case and default labels at the start of an item
// become Case and SwitchDefault items before it.
func (im *importer) body(items []cst.Item, ctx catalogue.Context, sw bool) ([]placed, error) {
	var out []placed
	var lastIf *If
	for _, it := range items {
		var w []lexer.Token
		var blk *cst.Block
		switch n := it.(type) {
		case *cst.CommentGroup:
			if lines := freeLines(n.Trivia, im.skip); len(lines) > 0 {
				out = append(out, placed{it: &FreeComment{Lines: lines}, p: n.Pos()})
			}
			continue
		case *cst.Statement:
			w = n.Words()
		case *cst.Block:
			w, blk = n.HeaderWords(), n
		}
		cs, sec := im.comments.of(it)
		start := len(out)
		if sw {
			for {
				label, rest, ok := catalogue.SplitLabel(w)
				if !ok {
					break
				}
				l, err := im.label(label, ctx)
				if err != nil {
					return nil, err
				}
				out = append(out, placed{it: l, p: label[0].Pos})
				w = rest
			}
			if len(w) == 0 {
				attach(out[start:], cs)
				lastIf = nil
				continue
			}
		}
		p := w[0].Pos
		if blk != nil && (kwIs(w[0], "elsif") || kwIs(w[0], "else")) {
			if err := im.branch(lastIf, blk, w, ctx, cs); err != nil {
				return nil, err
			}
			if len(out) > start { // labels before an else: not reached after the checker
				attach(out[start:], cs)
			}
			continue
		}
		var conv Item
		var err error
		if blk != nil {
			conv, err = im.block(blk, w, ctx)
		} else {
			conv, err = im.statement(w, ctx)
		}
		if err != nil {
			return nil, err
		}
		im.applyMarker(blk, conv)
		lastIf, _ = conv.(*If)
		out = append(out, placed{it: conv, p: p})
		attach(out[start:], cs)
		if h, ok := conv.(*Host); ok && len(sec) > 0 {
			im.heads[h] = sec
		}
	}
	return out, nil
}

// attach gives the comments of one CST item to the items made from it: the
// before comments to the first, the rest to the last.
func attach(ps []placed, cs []Comment) {
	if len(ps) == 0 {
		return
	}
	var before, rest []Comment
	for _, c := range cs {
		if c.Kind == Before {
			before = append(before, c)
		} else {
			rest = append(rest, c)
		}
	}
	addComments(ps[0].it, before)
	addComments(ps[len(ps)-1].it, rest)
}

func kwIs(t lexer.Token, k string) bool {
	return t.Kind == lexer.Word && strings.EqualFold(t.Text, k)
}

func texts(w []lexer.Token) []string {
	out := make([]string, len(w))
	for i, t := range w {
		out[i] = t.Text
	}
	return out
}

// label converts one switch label, as SplitLabel returns it.
func (im *importer) label(label []lexer.Token, ctx catalogue.Context) (Item, error) {
	if !kwIs(label[0], "case") {
		return &SwitchDefault{}, nil
	}
	ts := slices.Clone(label[1:])
	if n := len(ts); n > 0 && ts[n-1].Kind == lexer.Word {
		ts[n-1].Text = strings.TrimSuffix(ts[n-1].Text, ":")
		if ts[n-1].Text == "" {
			ts = ts[:n-1]
		}
	}
	n, tail, err := expr.ParseIn(ts, ctx.Switch)
	if err != nil || len(tail) > 0 {
		return nil, refuse(label[0].Pos, msgBadValue)
	}
	return &Case{Value: PositionFree(n)}, nil
}

// whole parses ts as one expression in context want.
func whole(ts []lexer.Token, want expr.Type, p pos.Pos) (expr.Node, error) {
	n, tail, err := expr.Parse(ts, want)
	if err != nil || len(tail) > 0 {
		return nil, refuse(p, msgBadValue)
	}
	return PositionFree(n), nil
}

// parenthesised parses "( expression )" as the whole of ts.
func parenthesised(ts []lexer.Token, want expr.Type, p pos.Pos) (expr.Node, error) {
	if len(ts) < 2 || ts[0].Kind != lexer.LParen {
		return nil, refuse(p, msgBadValue)
	}
	n, tail, err := expr.Parse(ts[1:], want)
	if err != nil || len(tail) != 1 || tail[0].Kind != lexer.RParen {
		return nil, refuse(p, msgBadValue)
	}
	return PositionFree(n), nil
}

// condition parses an if or elsif condition: a boolean expression, or one
// in parentheses that then end it (common/parse.c:3314-3346).
func condition(ts []lexer.Token, p pos.Pos) (expr.Node, error) {
	if len(ts) > 0 && ts[0].Kind == lexer.LParen {
		return parenthesised(ts, expr.Boolean, p)
	}
	return whole(ts, expr.Boolean, p)
}

// branch converts an elsif or else block and adds it to the if chain it
// continues (the checker has refused a stray one).
func (im *importer) branch(chain *If, b *cst.Block, w []lexer.Token, ctx catalogue.Context, cs []Comment) error {
	p := w[0].Pos
	if chain == nil || chain.Else != nil {
		return refuse(p, msgRefused+string(catalogue.CheckPairing))
	}
	body, err := im.execBody(b.Body, catalogue.BodyContext(ctx, w))
	if err != nil {
		return err
	}
	rest := w[1:]
	elsif := kwIs(w[0], "elsif")
	if !elsif && len(rest) > 0 && kwIs(rest[0], "if") {
		elsif, rest = true, rest[1:]
	}
	if !elsif {
		chain.Else = &Else{Comments: cs, Body: body}
		return nil
	}
	cond, err := condition(rest, p)
	if err != nil {
		return err
	}
	chain.Elsifs = append(chain.Elsifs, &Elsif{Cond: cond, Comments: cs, Body: body})
	return nil
}

func (im *importer) execBody(items []cst.Item, ctx catalogue.Context) ([]ExecItem, error) {
	ps, err := im.body(items, ctx, false)
	if err != nil {
		return nil, err
	}
	return typed[ExecItem](ps)
}

// declBody converts the body of declaration block b into region items T.
func declBody[T Item](im *importer, b *cst.Block, w []lexer.Token, ctx catalogue.Context) ([]T, error) {
	ps, err := im.body(b.Body, catalogue.BodyContext(ctx, w), false)
	if err != nil {
		return nil, err
	}
	return typed[T](ps)
}

// name returns the text of a name token: a quoted string decoded, or the
// word as written.
func name(t lexer.Token) (string, bool) {
	if t.Kind == lexer.String {
		n, _, err := expr.Parse([]lexer.Token{t}, expr.Data)
		if lit, ok := n.(*expr.Literal); err == nil && ok && lit.Kind == expr.LitString {
			return string(lit.Bytes), true
		}
		return "", false
	}
	return t.Text, t.Kind == lexer.Word
}

// block converts a block whose header words are w (after any switch label).
func (im *importer) block(b *cst.Block, w []lexer.Token, ctx catalogue.Context) (Item, error) {
	p := w[0].Pos
	e, n, ok := catalogue.Lookup(texts(w), true)
	if !ok {
		return nil, refuse(p, msgRefused+string(catalogue.CheckUnknown))
	}
	rest := w[n:]
	bad := refuse(p, msgBadValue)
	one := func() (string, error) {
		if len(rest) == 0 {
			return "", bad
		}
		s, ok := name(rest[0])
		if !ok {
			return "", bad
		}
		return s, nil
	}
	var err error
	switch e.Keyword {
	case "shared-network":
		r := &SharedNetwork{}
		if r.Name, err = one(); err == nil {
			r.Body, err = declBody[SharedNetworkItem](im, b, w, ctx)
		}
		return r, err
	case "subnet":
		if len(rest) != 3 {
			return nil, bad
		}
		r := &Subnet{}
		r.Network, err = netip.ParseAddr(rest[0].Text)
		if err != nil {
			return nil, bad
		}
		if r.Netmask, err = netip.ParseAddr(rest[2].Text); err != nil {
			return nil, bad
		}
		r.Body, err = declBody[SubnetItem](im, b, w, ctx)
		return r, err
	case "pool":
		r := &Pool{}
		r.Body, err = declBody[PoolItem](im, b, w, ctx)
		return r, err
	case "group":
		r := &Group{}
		if len(rest) > 0 {
			if r.Name, err = one(); err != nil {
				return nil, err
			}
		}
		r.Body, err = declBody[GroupItem](im, b, w, ctx)
		return r, err
	case "host":
		r := &Host{}
		if r.Name, err = one(); err == nil {
			r.Body, err = declBody[HostItem](im, b, w, ctx)
		}
		return r, err
	case "class", "vendor-class", "user-class":
		r := &Class{Keyword: e.Keyword}
		s, err := one()
		if err != nil {
			return nil, err
		}
		r.Name = Text(s)
		r.Body, err = declBody[ClassItem](im, b, w, ctx)
		return r, err
	case "subclass":
		r, err := subclass(rest, p)
		if err != nil {
			return nil, err
		}
		r.Body, err = declBody[SubclassItem](im, b, w, ctx)
		return r, err
	case "key":
		r := &Key{}
		if r.Name, err = one(); err == nil {
			r.Body, err = declBody[KeyItem](im, b, w, ctx)
		}
		return r, err
	case "zone":
		r := &Zone{}
		if r.Name, err = one(); err == nil {
			r.Body, err = declBody[ZoneItem](im, b, w, ctx)
		}
		return r, err
	case "failover peer":
		r := &FailoverPeer{}
		s, err := one()
		if err != nil {
			return nil, err
		}
		r.Name = Text(s)
		r.Body, err = declBody[FailoverPeerItem](im, b, w, ctx)
		return r, err
	case "if":
		r := &If{}
		if r.Cond, err = condition(rest, p); err == nil {
			r.Body, err = im.execBody(b.Body, catalogue.BodyContext(ctx, w))
		}
		return r, err
	case "switch":
		r := &Switch{}
		if r.Expr, err = parenthesised(rest, expr.DataOrNumeric, p); err != nil {
			return nil, err
		}
		ps, err := im.body(b.Body, catalogue.BodyContext(ctx, w), true)
		if err != nil {
			return nil, err
		}
		r.Body, err = typed[SwitchItem](ps)
		return r, err
	case "on":
		r := &On{}
		for i, t := range rest {
			if i%2 == 0 {
				r.Events = append(r.Events, strings.ToLower(t.Text))
			}
		}
		r.Body, err = im.execBody(b.Body, catalogue.BodyContext(ctx, w))
		return r, err
	case "define":
		if len(rest) < 3 || rest[1].Kind != lexer.LParen {
			return nil, bad
		}
		r := &Define{Name: strings.ToLower(rest[0].Text)}
		for i, t := range rest[2 : len(rest)-1] {
			if i%2 == 0 {
				r.Params = append(r.Params, t.Text)
			}
		}
		r.Body, err = im.execBody(b.Body, catalogue.BodyContext(ctx, w))
		return r, err
	}
	return nil, refuse(p, msgUnmodelled)
}

// subclass reads the class name and data of a subclass declaration.
func subclass(rest []lexer.Token, p pos.Pos) (*Subclass, error) {
	if len(rest) != 2 {
		return nil, refuse(p, msgBadValue)
	}
	c, ok := name(rest[0])
	d, err := hexOrText(rest[1])
	if !ok || err != nil {
		return nil, refuse(p, msgBadValue)
	}
	return &Subclass{Class: Text(c), Data: d}, nil
}

// classExprTypes are the parse contexts of the class expression statements
// (catalogue classExpr).
var classExprTypes = map[string]expr.Type{"match if": expr.Boolean, "match": expr.Data, "spawn with": expr.Data}

// statement converts one statement with words w.
func (im *importer) statement(w []lexer.Token, ctx catalogue.Context) (Item, error) {
	p := w[0].Pos
	e, n, ok := catalogue.Lookup(texts(w), false)
	if !ok {
		return im.keepVerbatim(w, p)
	}
	rest := w[n:]
	bad := refuse(p, msgBadValue)
	switch {
	case e.Kind == catalogue.OptionStatement || e.Keyword == "send":
		return im.option(OptionOp(e.Keyword), rest, p)
	case e.Kind == catalogue.Permit:
		shape, ok := PermitShape(e.Keyword)
		if !ok {
			return nil, refuse(p, msgUnmodelled)
		}
		args, err := shapeArgs(shape, rest, p)
		return &Permit{Keyword: e.Keyword, Args: args}, err
	}
	if want, ok := classExprTypes[e.Keyword]; ok {
		x, err := whole(rest, want, p)
		return &ClassExpr{Keyword: e.Keyword, Expr: x}, err
	}
	switch e.Keyword {
	case "range":
		r := &Range{}
		if len(rest) > 0 && kwIs(rest[0], "dynamic-bootp") {
			r.DynamicBootp, rest = true, rest[1:]
		}
		if len(rest) < 1 || len(rest) > 2 {
			return nil, bad
		}
		var err error
		if r.Low, err = netip.ParseAddr(rest[0].Text); err != nil {
			return nil, bad
		}
		if len(rest) == 2 {
			if r.High, err = netip.ParseAddr(rest[1].Text); err != nil {
				return nil, bad
			}
		}
		return r, nil
	case "hardware":
		if len(rest) != 2 {
			return nil, bad
		}
		b, err := parseHexColon(rest[1].Text)
		if err != nil {
			return nil, bad
		}
		return &Hardware{MAC: MAC{Type: rest[0].Text, Addr: b}}, nil
	case "fixed-address":
		vs, err := shapeArgs(ShapeAddrOrHostList, rest, p)
		return &FixedAddress{Addrs: vs}, err
	case "host-identifier option":
		if len(rest) < 1 {
			return nil, bad
		}
		space, nm := optionName(rest[0].Text)
		vs, err := im.optionValues(space, nm, rest[1:], p)
		return &HostIdentifier{Space: space, Name: nm, Values: vs}, err
	case "set", "define":
		if len(rest) < 2 || rest[1].Kind != lexer.Equals {
			return nil, bad
		}
		x, err := whole(rest[2:], expr.Any, p)
		return &Set{Name: rest[0].Text, Define: e.Keyword == "define", Expr: x}, err
	case "unset":
		if len(rest) != 1 {
			return nil, bad
		}
		return &Unset{Name: rest[0].Text}, nil
	case "eval":
		x, err := whole(rest, expr.Any, p)
		return &Eval{Expr: x}, err
	case "return":
		x, err := whole(rest, expr.Any, p)
		return &Return{Expr: x}, err
	case "log":
		return logStatement(rest, p)
	case "break":
		return &Break{}, nil
	case "add":
		if len(rest) != 1 {
			return nil, bad
		}
		c, ok := name(rest[0])
		if !ok {
			return nil, bad
		}
		return &Add{Class: Text(c)}, nil
	case "subclass":
		return subclass(rest, p)
	}
	if shape, ok := ParamShape(e.Keyword); ok {
		if len(rest) > 0 && rest[0].Kind == lexer.Equals {
			x, err := whole(rest[1:], expr.Data, p)
			return &Param{Name: e.Keyword, Expr: x}, err
		}
		args, err := shapeArgs(shape, rest, p)
		if err == nil && e.Keyword == "split" && len(args) == 1 && args[0].(Integer) > 256 {
			// server/confpars.c:1107: dhcpd warns, and refuses the file.
			return nil, refuse(p, msgBadValue)
		}
		return &Param{Name: e.Keyword, Args: args}, err
	}
	return nil, refuse(p, msgUnmodelled)
}

// logStatement reads "( [PRIORITY ,] data-expression )" (common/parse.c:2583).
func logStatement(rest []lexer.Token, p pos.Pos) (Item, error) {
	if len(rest) < 2 || rest[0].Kind != lexer.LParen {
		return nil, refuse(p, msgBadValue)
	}
	l := &Log{}
	ts := rest
	if len(rest) > 3 && rest[1].Kind == lexer.Word && rest[2].Kind == lexer.Comma {
		switch pr := strings.ToLower(rest[1].Text); pr {
		case "fatal", "error", "info", "debug":
			l.Priority = pr
			ts = append([]lexer.Token{rest[0]}, rest[3:]...)
		}
	}
	x, err := parenthesised(ts, expr.Data, p)
	l.Expr = x
	return l, err
}

// keepVerbatim keeps an unknown statement that dhcpd reads as an eval, and
// refuses any other.
func (im *importer) keepVerbatim(w []lexer.Token, p pos.Pos) (Item, error) {
	if _, ok := im.unknown[p.Offset]; !ok {
		return nil, refuse(p, msgNotEval)
	}
	if _, tail, err := expr.Parse(w, expr.Any); err != nil || len(tail) > 0 {
		return nil, refuse(p, msgNotEval)
	}
	delete(im.unknown, p.Offset)
	im.verbatim = append(im.verbatim, p)
	return &Verbatim{Words: texts(w)}, nil
}

// optionName splits "[space.]name" as the checker does: lower case, a bare
// name in the dhcp space.
func optionName(s string) (space, name string) {
	s = strings.ToLower(s)
	sp, n, dotted := strings.Cut(s, ".")
	if !dotted {
		return "dhcp", s
	}
	return sp, n
}

// option converts an option, supersede, default, prepend, append or send
// statement, an option definition or an option space declaration; rest
// are the words after the keyword.
func (im *importer) option(op OptionOp, rest []lexer.Token, p pos.Pos) (Item, error) {
	bad := refuse(p, msgBadValue)
	if len(rest) == 0 {
		return nil, bad
	}
	if op == OpOption && kwIs(rest[0], "space") {
		s, err := catalogue.ParseOptionSpace(rest)
		if err != nil {
			return nil, bad
		}
		os := &OptionSpace{Name: strings.ToLower(s.Name), CodeWidth: s.CodeWidth, LengthWidth: s.LengthWidth}
		for i := 2; i+2 < len(rest); i++ {
			if kwIs(rest[i], "hash") && kwIs(rest[i+1], "size") {
				if os.HashSize, err = strconv.Atoi(rest[i+2].Text); err != nil {
					return nil, bad
				}
			}
		}
		return os, nil
	}
	if op == OpOption && len(rest) > 1 && kwIs(rest[1], "code") {
		space, nm, code, format, err := catalogue.ParseOptionDefinition(rest)
		if err != nil {
			return nil, bad
		}
		if space == "" {
			space = "dhcp"
		}
		return &OptionDefinition{Space: strings.ToLower(space), Name: strings.ToLower(nm), Code: code, Format: format}, nil
	}
	space, nm := optionName(rest[0].Text)
	o := &Option{Op: op, Space: space, Name: nm}
	value := rest[1:]
	if len(value) > 0 && value[0].Kind == lexer.Equals {
		x, err := whole(value[1:], expr.Data, p)
		o.Expr = x
		return o, err
	}
	vs, err := im.optionValues(space, nm, value, p)
	o.Values = vs
	return o, err
}

// optionValues converts the value tokens of option space.name with the
// option's format.
func (im *importer) optionValues(space, nm string, ts []lexer.Token, p pos.Pos) ([]Value, error) {
	o, ok := im.reg.Option(space, nm)
	if !ok {
		return nil, refuse(p, msgBadValue)
	}
	vs, ok := im.formatValues(o.Format, ts)
	if !ok {
		return nil, refuse(p, msgBadValue)
	}
	return vs, nil
}

// fmtElem is one element of an option format string.
type fmtElem struct {
	src  string // the element's own format string, for catalogue.FormatGrammar
	c    byte
	opt  bool // 'o': may be left out
	list bool // 'a': a comma-separated list of it
}

// splitFormat splits a format string as catalogue.FormatGrammar reads it;
// all is the trailing 'A'.
func splitFormat(format string) (elems []fmtElem, all bool, ok bool) {
	for i := 0; i < len(format); i++ {
		c := format[i]
		switch c {
		case 'a', 'o':
			if len(elems) == 0 {
				return nil, false, false
			}
			if c == 'a' {
				elems[len(elems)-1].list = true
			} else {
				elems[len(elems)-1].opt = true
			}
			continue
		case 'A':
			all = true
			continue
		}
		e := fmtElem{src: string(c), c: c}
		switch c {
		case 'E', 'N':
			j := strings.IndexByte(format[i:], '.')
			if j < 0 {
				return nil, false, false
			}
			e.src = format[i : i+j+1]
			i += j
		case 'D':
			if i+1 < len(format) && format[i+1] == 'c' {
				i++
			}
		}
		elems = append(elems, e)
	}
	return elems, all, true
}

// formatValues converts option value tokens with format: one Value per
// format element (per list member for 'a', per repetition for 'A').
func (im *importer) formatValues(format string, ts []lexer.Token) ([]Value, bool) {
	elems, all, ok := splitFormat(format)
	if !ok {
		return nil, false
	}
	if !all {
		return im.matchSeq(elems, ts)
	}
	var out []Value
	for _, g := range splitCommas(ts) {
		vs, ok := im.matchSeq(elems, g)
		if !ok {
			return nil, false
		}
		out = append(out, vs...)
	}
	return out, true
}

// splitCommas splits ts at its commas.
func splitCommas(ts []lexer.Token) [][]lexer.Token {
	var out [][]lexer.Token
	start := 0
	for i := 0; i <= len(ts); i++ {
		if i == len(ts) || ts[i].Kind == lexer.Comma {
			out = append(out, ts[start:i])
			start = i + 1
		}
	}
	return out
}

// matchSeq matches ts against elems as catalogue.Seq does and converts each
// element's run of tokens.
func (im *importer) matchSeq(elems []fmtElem, ts []lexer.Token) ([]Value, bool) {
	if len(elems) == 0 {
		return nil, len(ts) == 0
	}
	e := elems[0]
	g, err := catalogue.FormatGrammar(e.src, func(s string) bool { _, ok := im.reg.Space(s); return ok })
	if err != nil {
		return nil, false
	}
	if e.list {
		g = catalogue.List(g)
	}
	for i := 0; i <= len(ts); i++ {
		run := ts[:i]
		if !(i == 0 && e.opt) && g(run) != nil {
			continue
		}
		rest, ok := im.matchSeq(elems[1:], ts[i:])
		if !ok {
			continue
		}
		var vs []Value
		if i > 0 {
			groups := [][]lexer.Token{run}
			if e.list {
				groups = splitCommas(run)
			}
			for _, grp := range groups {
				v, err := elemValue(e.c, grp)
				if err != nil {
					return nil, false
				}
				if v != nil {
					vs = append(vs, v)
				}
			}
		}
		return append(vs, rest...), true
	}
	return nil, false
}

// elemValue converts the tokens of one format element with letter c.
func elemValue(c byte, ts []lexer.Token) (Value, error) {
	if c == 'Z' {
		return nil, nil
	}
	if c == 'D' {
		var d DomainList
		for _, t := range ts {
			if t.Kind == lexer.Comma {
				continue
			}
			s, ok := name(t)
			if !ok {
				return nil, errValue
			}
			d = append(d, s)
		}
		return d, nil
	}
	if c == '6' {
		var b strings.Builder
		for _, t := range ts {
			b.WriteString(t.Text)
		}
		a, err := netip.ParseAddr(b.String())
		if err != nil {
			return nil, errValue
		}
		return Addr{IP: a}, nil
	}
	if len(ts) != 1 {
		return nil, errValue
	}
	t := ts[0]
	switch c {
	case 'U':
		return Identifier(t.Text), nil
	case 'E', 'X':
		return hexOrText(t)
	case 'd':
		return HostName(t.Text), nil
	case 't':
		return textValue(t)
	case 'k':
		if t.Kind == lexer.String {
			return textValue(t)
		}
		return HostName(t.Text), nil
	case 'N':
		return Enum(t.Text), nil
	case 'I':
		return addrOrHost(t), nil
	case 'T':
		return leaseTime(t)
	case 'L', 'l', 'S', 's', 'B', 'b':
		return integer(t)
	case 'f':
		return flag(t)
	}
	return nil, errValue
}

var errValue = fmt.Errorf("model: value does not convert")

func textValue(t lexer.Token) (Value, error) {
	s, ok := name(t)
	if !ok {
		return nil, errValue
	}
	return Text(s), nil
}

// hexOrText converts format 'X': a quoted string, or colon-hex octets; a
// word that is not hex (an identifier argument) is kept as an Identifier.
func hexOrText(t lexer.Token) (Value, error) {
	if t.Kind == lexer.String {
		return textValue(t)
	}
	if b, err := parseHexColon(t.Text); err == nil {
		return HexData(b), nil
	}
	return Identifier(t.Text), nil
}

func addrOrHost(t lexer.Token) Value {
	if a, err := netip.ParseAddr(t.Text); err == nil && a.Is4() {
		return Addr{IP: a}
	}
	return HostName(t.Text)
}

func leaseTime(t lexer.Token) (Value, error) {
	if strings.EqualFold(t.Text, "infinite") {
		return LeaseTime{Infinite: true}, nil
	}
	n, ok := catalogue.ConvertNum(t.Text)
	if !ok || n < 0 || n > math.MaxUint32 {
		return nil, errValue
	}
	return LeaseTime{Seconds: uint32(n)}, nil
}

// integer reads a number as convert_num with base 0 does (option formats).
func integer(t lexer.Token) (Value, error) {
	n, ok := catalogue.ConvertNum(t.Text)
	if !ok {
		return nil, errValue
	}
	return Integer(n), nil
}

// decimal reads a NUMBER token as dhcpd's atoi sites do: decimal only.
func decimal(t lexer.Token) (Value, error) {
	n, ok := catalogue.AtoiNum(t.Text)
	if !ok {
		return nil, errValue
	}
	return Integer(n), nil
}

// flag converts format 'f'; "ignore" is kept as an Enum, since Flag holds
// only true and false.
func flag(t lexer.Token) (Value, error) {
	switch strings.ToLower(t.Text) {
	case "true", "on":
		return Flag(true), nil
	case "false", "off":
		return Flag(false), nil
	case "ignore":
		return Enum("ignore"), nil
	}
	return nil, errValue
}

// shapeArgs converts the arguments of a Param or Permit with shape.
func shapeArgs(shape Shape, ts []lexer.Token, p pos.Pos) ([]Value, error) {
	bad := refuse(p, msgBadValue)
	single := func(f func(lexer.Token) (Value, error)) ([]Value, error) {
		if len(ts) != 1 {
			return nil, bad
		}
		v, err := f(ts[0])
		if err != nil {
			return nil, bad
		}
		return []Value{v}, nil
	}
	switch shape {
	case ShapeNone:
		if len(ts) != 0 {
			return nil, bad
		}
		return nil, nil
	case ShapeFlag:
		return single(flag)
	case ShapeInteger:
		return single(integer)
	case ShapeDecimal:
		return single(decimal)
	case ShapeLeaseTime:
		return single(leaseTime)
	case ShapeText:
		return single(textValue)
	case ShapeIdentifier:
		return single(func(t lexer.Token) (Value, error) {
			s, ok := name(t)
			if !ok {
				return nil, errValue
			}
			return Identifier(s), nil
		})
	case ShapeEnum:
		return single(func(t lexer.Token) (Value, error) { return Enum(t.Text), nil })
	case ShapeHex:
		return single(hexOrText)
	case ShapeAddrOrHost:
		return single(func(t lexer.Token) (Value, error) { return addrOrHost(t), nil })
	case ShapeAddrOrHostList:
		var out []Value
		for _, g := range splitCommas(ts) {
			if len(g) == 0 && len(ts) == 0 {
				break
			}
			if len(g) != 1 {
				return nil, bad
			}
			out = append(out, addrOrHost(g[0]))
		}
		return out, nil
	case ShapeSecret:
		if len(ts) == 1 && ts[0].Kind == lexer.String {
			s, ok := name(ts[0])
			if !ok {
				return nil, bad
			}
			return []Value{Secret(s)}, nil
		}
		var b strings.Builder
		for _, t := range ts {
			b.WriteString(t.Text)
		}
		if b.Len() == 0 {
			return nil, bad
		}
		return []Value{Secret(b.String())}, nil
	case ShapeDate:
		d, err := date(ts)
		if err != nil {
			return nil, bad
		}
		return []Value{d}, nil
	}
	return nil, bad
}

// date reads "never", "epoch N" or "W YYYY/MM/DD HH:MM:SS" in UTC
// (parse_date_core, common/parse.c:943; a year below 1900 counts from
// 1900, as there).
func date(ts []lexer.Token) (Date, error) {
	switch {
	case len(ts) == 1 && strings.EqualFold(ts[0].Text, "never"):
		return Date{Never: true}, nil
	case len(ts) == 2 && strings.EqualFold(ts[0].Text, "epoch"):
		n, ok := catalogue.AtoiNum(ts[1].Text)
		if !ok {
			return Date{}, errValue
		}
		return Date{Epoch: true, Unix: n}, nil
	case len(ts) < 3:
		return Date{}, errValue
	}
	var b strings.Builder
	for i, t := range ts[1:] {
		if i > 0 && ts[i].Pos.Offset+len(ts[i].Text) != t.Pos.Offset {
			b.WriteByte(' ')
		}
		b.WriteString(t.Text)
	}
	var y, mo, d, h, mi, s int
	if _, err := fmt.Sscanf(b.String(), "%d/%d/%d %d:%d:%d", &y, &mo, &d, &h, &mi, &s); err != nil {
		return Date{}, errValue
	}
	if y < 1900 {
		y += 1900
	}
	return Date{Unix: time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC).Unix()}, nil
}

// firstComment returns the first comment token of the trivia runs in order,
// when it comes before any significant token (the runs are consecutive).
func firstComment(runs ...cst.Trivia) (lexer.Token, bool) {
	for _, tr := range runs {
		for _, t := range tr {
			if t.Kind == lexer.Comment {
				return t, true
			}
		}
	}
	return lexer.Token{}, false
}

// scanFinding is an id finding before its entity has its final id.
type scanFinding struct {
	pos  pos.Pos
	code string
	blk  *cst.Block // the carrier it is about; nil for a stray marker
	key  int        // sort key: file order
}

// markerScan is what findMarkers reads from a file.
type markerScan struct {
	markers  map[*cst.Block]string
	skip     map[int]bool // every marker line: none is a model comment
	marked   map[string]bool
	findings []scanFinding
}

// findMarkers reads the id markers of f. A marker line is a comment that
// MarkerID reads. The one valid place is the first comment after a
// carrier's "{", when nothing significant comes before it; a valid id of
// the block's kind not yet taken is its id. Every other marker line is
// dropped with a finding (W-id-malformed, -duplicate, -misplaced), and a
// carrier without a valid marker gets W-id-missing, except in a file
// without any marker line (a first import).
func findMarkers(f *cst.File) markerScan {
	sc := markerScan{markers: map[*cst.Block]string{}, skip: map[int]bool{}, marked: map[string]bool{}}
	lines := map[int]lexer.Token{}
	for _, a := range cst.Comments(f) {
		if _, ok := MarkerID(a.Comment.Text); ok {
			lines[a.Comment.Pos.Offset] = a.Comment
			sc.skip[a.Comment.Pos.Offset] = true
		}
	}
	taken := map[string]bool{}
	handled := map[int]bool{}
	add := func(p pos.Pos, code string, b *cst.Block, key int) {
		sc.findings = append(sc.findings, scanFinding{pos: p, code: code, blk: b, key: key})
	}
	var walk func(items []cst.Item)
	walk = func(items []cst.Item) {
		for _, it := range items {
			b, ok := it.(*cst.Block)
			if !ok {
				continue
			}
			kw := entityWord(b)
			if _, carrier := markerKinds[strings.ToLower(kw.Text)]; carrier {
				runs := []cst.Trivia{b.OpenTail}
				key := b.Close.Pos.Offset
				if len(b.Body) == 0 {
					runs = append(runs, b.Closing)
				} else {
					key = b.Body[0].Pos().Offset
					switch n := b.Body[0].(type) {
					case *cst.Statement:
						runs = append(runs, n.Leading)
					case *cst.Block:
						runs = append(runs, n.Leading)
					}
				}
				good := false
				if t, ok := firstComment(runs...); ok {
					if id, isMarker := MarkerID(t.Text); isMarker {
						handled[t.Pos.Offset] = true
						if code := markerFits(b, id, taken); code == "" {
							sc.markers[b] = id
							sc.marked[id] = true
							good = true
						} else {
							add(t.Pos, code, b, t.Pos.Offset)
						}
					}
				}
				if !good && len(lines) > 0 {
					add(kw.Pos, "W-id-missing", b, key)
				}
			}
			walk(b.Body)
		}
	}
	walk(f.Items)
	for off, t := range lines {
		if !handled[off] {
			add(t.Pos, "W-id-misplaced", nil, off)
		}
	}
	slices.SortStableFunc(sc.findings, func(a, b scanFinding) int { return a.key - b.key })
	return sc
}

// entityWord returns the header word that says what block b makes: its first
// word after any case and default labels, which the parser keeps in the
// header of the block they head ("case 1: if known {"). It is the zero Token
// when there is none.
func entityWord(b *cst.Block) lexer.Token {
	w := b.HeaderWords()
	for {
		_, rest, ok := catalogue.SplitLabel(w)
		if !ok {
			break
		}
		w = rest
	}
	if len(w) == 0 {
		return lexer.Token{}
	}
	return w[0]
}

// markerKinds maps a block keyword to the kind of entity it makes; elsif
// and else are not entities.
var markerKinds = map[string]Kind{
	"host": KindHost, "subnet": KindSubnet, "pool": KindPool, "shared-network": KindSharedNetwork,
	"group": KindGroup, "class": KindClass, "vendor-class": KindClass, "user-class": KindClass,
	"subclass": KindSubclass, "key": KindKey, "zone": KindZone, "failover": KindFailoverPeer,
	"if": KindIf, "switch": KindSwitch, "on": KindOn, "define": KindDefine,
}

// markerFits checks marker id for carrier block b: "" when it is a valid id
// of the kind b makes and its uuid is not in taken (the first block with an
// id keeps it; the uuid is then recorded in taken), else the finding code.
func markerFits(b *cst.Block, id string, taken map[string]bool) string {
	want := markerKinds[strings.ToLower(entityWord(b).Text)]
	k, valid := ParseID(id)
	switch {
	case !valid || k != want:
		return "W-id-malformed"
	case taken[uuidPart(id)]:
		return "W-id-duplicate"
	}
	taken[uuidPart(id)] = true
	return ""
}

// applyMarker gives conv, made from block blk, the id read from blk's marker,
// and remembers its id field for the findings.
func (im *importer) applyMarker(blk *cst.Block, conv Item) {
	if blk == nil {
		return
	}
	p, _ := entityID(conv)
	if p == nil {
		return
	}
	im.idAt[blk] = p
	if id, ok := im.markers[blk]; ok {
		if k, isEntity := KindOf(conv); isEntity {
			if pk, _ := ParseID(id); pk == k {
				*p = id
			}
		}
	}
}
