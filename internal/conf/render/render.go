// Package render writes a model.Model as dhcpd.conf text in ns10's house
// style (leg-5a design §2). It is the only place a TSIG secret is written
// out.
//
// House style, read from ns10's dhcpd.conf:
//
//   - one statement per line, indented with one tab per nesting level;
//   - a block's header on its own line, "{" alone on the next line at the
//     header's indent, the body one tab deeper, "}" alone at the header's
//     indent (Allman);
//   - at the top level, a blank line before and after every block and every
//     free comment group; consecutive top-level statements have none;
//     nothing inside a block is separated by blank lines;
//   - the file ends with one newline.
//
// Comments go back to their anchors so that importing the output gives the
// same anchors again:
//
//   - before: own lines above the item, at its indent;
//   - inline: after a statement on its line; a block's inline comments go
//     on the header line (the first) and on own lines between the header
//     and "{", one tab deeper (the rest); both are inline on import;
//   - trailing: own lines inside the block, just before "}" (never after
//     "}");
//   - free: a FreeComment group at its place among Global's items, closed by
//     a blank line;
//   - section: own lines above the first top-level host, in model order,
//     with a fixed address in the subnet holding them (above the host
//     itself when a host holds them; above the subnet as before comments
//     when no such host exists), closed by a blank line when that host has
//     before comments, so they stay the host's;
//   - interior: inside the statement, which is split after its first word,
//     the comments and the rest of the statement one tab deeper.
//
// Values are written in their canonical form, except that a HostName keeps
// its stored spelling, a name or Identifier is quoted only when it is not a
// plain word, and a Secret is written with Reveal.
package render

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// Render returns the dhcpd.conf text of m. The same model always gives the
// same bytes. An error (no source text, no secret in it) means some part of
// the model has no text that reads back as it, such as an expression of
// the wrong type for its position; no partial text is returned then.
func Render(m *model.Model) ([]byte, error) {
	if m == nil || m.Global == nil {
		return nil, errors.New("render: empty model")
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	r := &renderer{formats: map[string]string{}, sections: map[*model.Host][]model.Comment{},
		placed: map[*model.Subnet]bool{}}
	r.prepare(m.Global)
	r.global(m.Global)
	if r.err != nil {
		return nil, r.err
	}
	return []byte(r.b.String()), nil
}

// renderer accumulates the output and the first error.
type renderer struct {
	b        strings.Builder
	err      error
	formats  map[string]string               // option formats defined in the model, by space\x00name
	sections map[*model.Host][]model.Comment // section comments to write above a top-level host
	placed   map[*model.Subnet]bool          // subnets whose section comments sit above a host
	swType   expr.Type                       // case value type of the switch being rendered
}

func (r *renderer) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// prepare reads the model's option definitions and places the subnets'
// section comments.
func (r *renderer) prepare(g *model.Global) {
	var tops []*model.Host
	for _, it := range g.Body {
		switch it := it.(type) {
		case *model.OptionDefinition:
			r.formats[it.Space+"\x00"+it.Name] = it.Format
		case *model.Host:
			tops = append(tops, it)
		}
	}
	var subnets []*model.Subnet
	collectSubnets(g.Body, &subnets)
	for _, s := range subnets {
		var sec []model.Comment
		for _, c := range s.Comments {
			if c.Kind == model.Section {
				sec = append(sec, c)
			}
		}
		if len(sec) == 0 {
			continue
		}
		for _, h := range tops {
			if hostIn(h, s) {
				r.sections[h] = append(r.sections[h], sec...)
				r.placed[s] = true
				break
			}
		}
	}
}

// collectSubnets appends every Subnet in items and the regions nested in
// them, in model order.
func collectSubnets[T model.Item](items []T, out *[]*model.Subnet) {
	for _, it := range items {
		switch n := any(it).(type) {
		case *model.Subnet:
			*out = append(*out, n)
			collectSubnets(n.Body, out)
		case *model.SharedNetwork:
			collectSubnets(n.Body, out)
		case *model.Pool:
			collectSubnets(n.Body, out)
		case *model.Group:
			collectSubnets(n.Body, out)
		}
	}
}

// hostIn reports whether h has a fixed address in s's network.
func hostIn(h *model.Host, s *model.Subnet) bool {
	for _, it := range h.Body {
		fa, ok := it.(*model.FixedAddress)
		if !ok {
			continue
		}
		for _, v := range fa.Addrs {
			if a, ok := v.(model.Addr); ok && contains(s.Network, s.Netmask, a.IP) {
				return true
			}
		}
	}
	return false
}

func contains(network, mask, a netip.Addr) bool {
	if !network.Is4() || !mask.Is4() || !a.Is4() {
		return false
	}
	n, m, x := network.As4(), mask.As4(), a.As4()
	for i := range 4 {
		if n[i]&m[i] != x[i]&m[i] {
			return false
		}
	}
	return true
}

// global writes the top level: blank lines around blocks and free comment
// groups.
func (r *renderer) global(g *model.Global) {
	const (
		none = iota
		statement
		separate
	)
	prev := none
	if len(g.Comments) > 0 {
		for _, c := range g.Comments {
			r.line(0, c.Text)
		}
		prev = separate
	}
	for _, it := range g.Body {
		cur := statement
		if _, ok := it.(*model.FreeComment); ok || isBlock(it) {
			cur = separate
		}
		if prev != none && (cur == separate || prev == separate) {
			r.b.WriteByte('\n')
		}
		r.item(0, it)
		prev = cur
	}
}

// isBlock reports whether it is written as a block.
func isBlock(it model.Item) bool {
	switch it := it.(type) {
	case *model.SharedNetwork, *model.Subnet, *model.Pool, *model.Group, *model.Host, *model.Class,
		*model.Key, *model.Zone, *model.FailoverPeer, *model.If, *model.Switch, *model.On, *model.Define:
		return true
	case *model.Subclass:
		return subclassBlock(it)
	}
	return false
}

// subclassBlock: a subclass is a block when it has a body or comments that
// only a body can hold.
func subclassBlock(s *model.Subclass) bool {
	if len(s.Body) > 0 {
		return true
	}
	for _, c := range s.Comments {
		if c.Kind == model.Trailing {
			return true
		}
	}
	return false
}

// line writes one line at indent ind.
func (r *renderer) line(ind int, s string) {
	for range ind {
		r.b.WriteByte('\t')
	}
	r.b.WriteString(s)
	r.b.WriteByte('\n')
}

func (r *renderer) lines(ind int, cs []model.Comment) {
	for _, c := range cs {
		r.line(ind, c.Text)
	}
}

// stmt writes a statement (text includes its terminator) with comments cs;
// interior comments split it after its first word.
func (r *renderer) stmt(ind int, text string, cs []model.Comment) {
	kw, _, _ := strings.Cut(text, " ")
	r.stmtK(ind, strings.TrimRight(kw, ";:"), text, cs)
}

// stmtK is stmt for a statement whose keyword kw (a prefix of text) may be
// several words: interior comments split it after kw.
func (r *renderer) stmtK(ind int, kw, text string, cs []model.Comment) {
	var before, inline, interior []model.Comment
	for _, c := range cs {
		switch c.Kind {
		case model.Inline, model.Trailing:
			if len(inline) == 0 {
				inline = append(inline, c)
			} else {
				interior = append(interior, c) // one comment fits after ";"
			}
		case model.Interior:
			interior = append(interior, c)
		default:
			before = append(before, c)
		}
	}
	r.lines(ind, before)
	if len(interior) > 0 {
		cut := len(kw)
		r.line(ind, text[:cut])
		ind++
		r.lines(ind, interior)
		text = strings.TrimLeft(text[cut:], " ")
	}
	if len(inline) > 0 {
		text += " " + inline[0].Text
	}
	r.line(ind, text)
}

// block writes a block with header and comments cs; body writes the body at
// the indent it is given. A non-empty id is written as the marker comment,
// the first line inside the braces. Section comments are written by the caller.
func (r *renderer) block(ind int, header, id string, cs []model.Comment, body func(ind int)) {
	var before, inline, trailing []model.Comment
	for _, c := range cs {
		switch c.Kind {
		case model.Inline, model.Interior:
			inline = append(inline, c)
		case model.Trailing:
			trailing = append(trailing, c)
		case model.Section:
		default:
			before = append(before, c)
		}
	}
	r.lines(ind, before)
	if len(inline) > 0 {
		header += " " + inline[0].Text
		inline = inline[1:]
	}
	r.line(ind, header)
	r.lines(ind+1, inline)
	r.line(ind, "{")
	if id != "" {
		r.line(ind+1, model.MarkerLine(id))
	}
	body(ind + 1)
	r.lines(ind+1, trailing)
	r.line(ind, "}")
}

// sectionOf returns the Section comments of cs.
func sectionOf(cs []model.Comment) []model.Comment {
	var out []model.Comment
	for _, c := range cs {
		if c.Kind == model.Section {
			out = append(out, c)
		}
	}
	return out
}

// items returns a body writer for body.
func items[T model.Item](r *renderer, body []T) func(int) {
	return func(ind int) {
		for _, it := range body {
			r.item(ind, it)
		}
	}
}

// format renders an expression for a position read in context ctx.
func (r *renderer) format(n expr.Node, ctx expr.Type, it any) string {
	if n == nil {
		r.fail(fmt.Errorf("render: %T has no expression", it))
		return ""
	}
	s, err := expr.Format(n, ctx)
	if err != nil {
		r.fail(fmt.Errorf("render: %T: expression has no text in a %s context", it, ctx))
		return ""
	}
	return s
}

// condition writes an if or elsif condition. One that starts with "(" is
// wrapped whole in parentheses: dhcpd ends the condition at the ")" that
// closes a leading "(" (common/parse.c:3314-3346).
func (r *renderer) condition(n expr.Node, it any) string {
	s := r.format(n, expr.Boolean, it)
	if strings.HasPrefix(s, "(") {
		s = "(" + s + ")"
	}
	return s
}

// item writes one item at indent ind.
func (r *renderer) item(ind int, it model.Item) {
	switch n := it.(type) {
	case *model.FreeComment:
		for _, l := range n.Lines {
			r.line(ind, l)
		}
	case *model.Param:
		if n.Expr != nil {
			r.stmtK(ind, n.Name, n.Name+" = "+r.format(n.Expr, expr.Data, n)+";", n.Comments)
			break
		}
		shape, _ := model.ParamShape(n.Name)
		r.stmtK(ind, n.Name, words(n.Name, r.args(n.Args, shape == model.ShapeAddrOrHostList))+";", n.Comments)
	case *model.Permit:
		r.stmtK(ind, n.Keyword, words(n.Keyword, r.args(n.Args, false))+";", n.Comments)
	case *model.Verbatim:
		r.stmt(ind, strings.Join(n.Words, " ")+";", n.Comments)
	case *model.Option:
		text := string(n.Op) + " " + optName(n.Space, n.Name)
		switch {
		case n.Expr != nil:
			text += " = " + r.format(n.Expr, expr.Data, n)
		case len(n.Values) > 0:
			text += " " + r.optionValues(n.Space, n.Name, n.Values)
		}
		r.stmt(ind, text+";", n.Comments)
	case *model.OptionDefinition:
		ts, err := typeSpec(n.Format)
		if err != nil {
			r.fail(err)
		}
		r.stmt(ind, "option "+optName(n.Space, n.Name)+" code "+strconv.Itoa(n.Code)+" = "+ts+";", n.Comments)
	case *model.OptionSpace:
		text := "option space " + n.Name
		if n.CodeWidth != 0 {
			text += " code width " + strconv.Itoa(n.CodeWidth)
		}
		if n.LengthWidth != 0 {
			text += " length width " + strconv.Itoa(n.LengthWidth)
		}
		if n.HashSize != 0 {
			text += " hash size " + strconv.Itoa(n.HashSize)
		}
		r.stmt(ind, text+";", n.Comments)
	case *model.Range:
		text := "range"
		if n.DynamicBootp {
			text += " dynamic-bootp"
		}
		text += " " + n.Low.String()
		if n.High.IsValid() {
			text += " " + n.High.String()
		}
		r.stmt(ind, text+";", n.Comments)
	case *model.Hardware:
		r.stmt(ind, "hardware "+n.MAC.Canonical()+";", n.Comments)
	case *model.FixedAddress:
		r.stmt(ind, words("fixed-address", r.args(n.Addrs, true))+";", n.Comments)
	case *model.HostIdentifier:
		r.stmtK(ind, "host-identifier option", words("host-identifier option "+optName(n.Space, n.Name), r.optionValues(n.Space, n.Name, n.Values))+";", n.Comments)
	case *model.ClassExpr:
		ctx := expr.Data
		if n.Keyword == "match if" {
			ctx = expr.Boolean
		}
		r.stmtK(ind, n.Keyword, n.Keyword+" "+r.format(n.Expr, ctx, n)+";", n.Comments)
	case *model.Set:
		kw := "set"
		if n.Define {
			kw = "define"
		}
		r.stmt(ind, kw+" "+n.Name+" = "+r.format(n.Expr, expr.Any, n)+";", n.Comments)
	case *model.Unset:
		r.stmt(ind, "unset "+n.Name+";", n.Comments)
	case *model.Eval:
		r.stmt(ind, "eval "+r.format(n.Expr, expr.Any, n)+";", n.Comments)
	case *model.Return:
		r.stmt(ind, "return "+r.format(n.Expr, expr.Any, n)+";", n.Comments)
	case *model.Log:
		pr := ""
		if n.Priority != "" {
			pr = n.Priority + ", "
		}
		r.stmt(ind, "log("+pr+r.format(n.Expr, expr.Data, n)+");", n.Comments)
	case *model.Break:
		r.stmt(ind, "break;", n.Comments)
	case *model.Add:
		r.stmt(ind, "add "+n.Class.Canonical()+";", n.Comments)
	case *model.Case:
		r.stmt(ind, "case "+r.format(n.Value, r.swType, n)+":", n.Comments)
	case *model.SwitchDefault:
		r.stmt(ind, "default:", n.Comments)
	case *model.Subclass:
		header := "subclass " + n.Class.Canonical() + " " + r.value(n.Data)
		if subclassBlock(n) {
			r.block(ind, header, n.ID, n.Comments, items(r, n.Body))
		} else {
			r.stmt(ind, header+";", n.Comments)
		}
	case *model.SharedNetwork:
		r.block(ind, "shared-network "+keyName(n.Name), n.ID, n.Comments, items(r, n.Body))
	case *model.Subnet:
		cs := n.Comments
		if r.placed[n] {
			cs = withoutSections(cs)
		}
		r.lines(ind, sectionOf(cs))
		r.block(ind, "subnet "+n.Network.String()+" netmask "+n.Netmask.String(), n.ID, cs, items(r, n.Body))
	case *model.Pool:
		r.block(ind, "pool", n.ID, n.Comments, items(r, n.Body))
	case *model.Group:
		header := "group"
		if n.Name != "" {
			header += " " + textName(n.Name)
		}
		r.block(ind, header, n.ID, n.Comments, items(r, n.Body))
	case *model.Host:
		sec := append(slices.Clone(r.sections[n]), sectionOf(n.Comments)...)
		r.lines(ind, sec)
		if len(sec) > 0 && model.HasKind(n.Comments, model.Before) {
			// A blank line closes the section group, so the host's before
			// group re-reads as the host's (leg-1 §5, leg-6b §3).
			r.b.WriteByte('\n')
		}
		r.block(ind, "host "+r.hostName("host", n.Name, true), n.ID, n.Comments, items(r, n.Body))
	case *model.Class:
		r.block(ind, n.Keyword+" "+n.Name.Canonical(), n.ID, n.Comments, items(r, n.Body))
	case *model.Key:
		r.block(ind, "key "+keyName(n.Name), n.ID, n.Comments, items(r, n.Body))
	case *model.Zone:
		r.block(ind, "zone "+r.hostName("zone", n.Name, true), n.ID, n.Comments, items(r, n.Body))
	case *model.FailoverPeer:
		r.block(ind, "failover peer "+n.Name.Canonical(), n.ID, n.Comments, items(r, n.Body))
	case *model.If:
		r.block(ind, "if "+r.condition(n.Cond, n), n.ID, n.Comments, items(r, n.Body))
		for _, e := range n.Elsifs {
			r.block(ind, "elsif "+r.condition(e.Cond, e), "", e.Comments, items(r, e.Body))
		}
		if n.Else != nil {
			r.block(ind, "else", "", n.Else.Comments, items(r, n.Else.Body))
		}
	case *model.Switch:
		header := "switch (" + r.format(n.Expr, expr.DataOrNumeric, n) + ")"
		saved := r.swType
		r.swType = expr.Numeric
		if n.Expr != nil && n.Expr.Type() == expr.Data {
			r.swType = expr.Data
		}
		r.checkLabelComments(n.Body)
		r.block(ind, header, n.ID, n.Comments, items(r, n.Body))
		r.swType = saved
	case *model.On:
		r.block(ind, "on "+strings.Join(n.Events, " or "), n.ID, n.Comments, items(r, n.Body))
	case *model.Define:
		r.block(ind, "define "+n.Name+"("+strings.Join(n.Params, ", ")+")", n.ID, n.Comments, items(r, n.Body))
	default:
		r.fail(fmt.Errorf("render: unsupported item %T", it))
	}
}

// checkLabelComments fails when a comment in a switch body would not come
// back where it is. A label and the statement it heads are one statement in
// the source, so only a before comment on the first label of a run keeps
// its anchor: any other comment on a Case or SwitchDefault, a before
// comment on a label after another label, and a before comment on the
// statement right after a label all re-import elsewhere.
func (r *renderer) checkLabelComments(body []model.SwitchItem) {
	afterLabel := false
	for _, it := range body {
		var cs []model.Comment
		label := true
		switch n := it.(type) {
		case *model.Case:
			cs = n.Comments
		case *model.SwitchDefault:
			cs = n.Comments
		default:
			label = false
		}
		if label {
			for _, c := range cs {
				if c.Kind != model.Before || afterLabel {
					r.fail(fmt.Errorf("render: %T cannot hold a %s comment there", it, c.Kind))
					return
				}
			}
		} else if afterLabel && hasBefore(it) {
			r.fail(fmt.Errorf("render: %T after a label cannot hold a before comment", it))
			return
		}
		afterLabel = label
	}
}

// hasBefore reports whether item it holds a before comment.
func hasBefore(it model.Item) bool {
	v := reflect.ValueOf(it)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return false
	}
	f := v.Elem().FieldByName("Comments")
	if !f.IsValid() {
		return false
	}
	cs, _ := f.Interface().([]model.Comment)
	for _, c := range cs {
		if c.Kind == model.Before {
			return true
		}
	}
	return false
}

func withoutSections(cs []model.Comment) []model.Comment {
	var out []model.Comment
	for _, c := range cs {
		if c.Kind != model.Section {
			out = append(out, c)
		}
	}
	return out
}

// words joins a keyword and its argument text.
func words(kw, args string) string {
	if args == "" {
		return kw
	}
	return kw + " " + args
}

// args writes statement arguments separated by spaces, or by ", " for an
// address list.
func (r *renderer) args(vs []model.Value, list bool) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = r.value(v)
	}
	if list {
		return strings.Join(parts, ", ")
	}
	return strings.Join(parts, " ")
}

var (
	plainWord = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	base64    = regexp.MustCompile(`^[A-Za-z0-9+/=]+$`)
)

var bareText = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// hostName writes the name of a host or zone declaration, which dhcpd
// reads only as a bare host name (parse_host_name, common/parse.c:196; the
// catalogue's hostName grammar). A name that cannot be written bare is a
// render error: quoting it would not read back.
func (r *renderer) hostName(region, s string, fqdn bool) string {
	if catalogue.ValidHost(s, fqdn) {
		return s
	}
	r.fail(fmt.Errorf("render: a %s name must be a bare host name (letters, digits, inner hyphens, dots)", region))
	return ""
}

// keyName writes a key or shared-network name (format 'k',
// common/parse.c:5062): bare when it is a host name, else quoted.
func keyName(s string) string {
	if catalogue.ValidHost(s, false) {
		return s
	}
	return model.Text(s).Canonical()
}

// textName writes a group name (format 't', common/parse.c:5042): bare
// only when it is an identifier (never a number), else quoted.
func textName(s string) string {
	if bareText.MatchString(s) {
		return s
	}
	return model.Text(s).Canonical()
}

// name writes a declaration name: bare when it is a plain word, else
// quoted.
func name(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return model.Text(s).Canonical()
}

// value writes one value.
func (r *renderer) value(v model.Value) string {
	switch v := v.(type) {
	case model.Secret:
		if s := v.Reveal(); base64.MatchString(s) {
			return s
		}
		return model.Text(v.Reveal()).Canonical()
	case model.HostName:
		return string(v)
	case model.Identifier:
		return name(string(v))
	case nil:
		r.fail(errors.New("render: missing value"))
		return ""
	}
	return v.Canonical()
}

// optName writes "[space.]name", leaving out the dhcp space.
func optName(space, nm string) string {
	if space == "" || space == "dhcp" {
		return nm
	}
	return space + "." + nm
}

// fmtElem is one element of an option format string.
type fmtElem struct {
	c    byte
	enc  string // 'E': the encapsulated space
	opt  bool   // 'o': may be left out
	list bool   // 'a': a comma-separated list of it
}

var errFormat = errors.New("render: option format not understood")

// splitFormat splits a dhcpd option format string into its elements; all
// is the trailing 'A' (the whole record repeats).
func splitFormat(format string) (elems []fmtElem, all bool, err error) {
	for i := 0; i < len(format); i++ {
		c := format[i]
		switch c {
		case 'a', 'o':
			if len(elems) == 0 {
				return nil, false, errFormat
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
		e := fmtElem{c: c}
		switch c {
		case 'E', 'N':
			j := strings.IndexByte(format[i:], '.')
			if j < 0 {
				return nil, false, errFormat
			}
			e.enc = format[i+1 : i+j]
			i += j
		case 'D':
			if i+1 < len(format) && format[i+1] == 'c' {
				e.c = 'c'
				i++
			}
		}
		elems = append(elems, e)
	}
	return elems, all, nil
}

// optionValues writes the values of option space.name by its format:
// elements of a record separated by spaces, list members and repeated
// records by ", ".
func (r *renderer) optionValues(space, nm string, vs []model.Value) string {
	format, ok := r.formats[space+"\x00"+nm]
	if !ok {
		o, found := catalogue.BuiltinOption(space, nm)
		if !found {
			r.fail(errors.New("render: option has no known format"))
			return ""
		}
		format = o.Format
	}
	elems, all, err := splitFormat(format)
	if err != nil {
		r.fail(err)
		return ""
	}
	if !all {
		s, ok := r.record(elems, vs)
		if !ok {
			r.fail(errors.New("render: option values do not match the option format"))
		}
		return s
	}
	k := 0
	for _, e := range elems {
		if e.c != 'Z' {
			k++
		}
	}
	if k == 0 || len(vs)%k != 0 {
		r.fail(errors.New("render: option values do not match the option format"))
		return ""
	}
	var groups []string
	for i := 0; i < len(vs); i += k {
		s, ok := r.record(elems, vs[i:i+k])
		if !ok {
			r.fail(errors.New("render: option values do not match the option format"))
		}
		groups = append(groups, s)
	}
	return strings.Join(groups, ", ")
}

// record writes vs as one record of elems.
func (r *renderer) record(elems []fmtElem, vs []model.Value) (string, bool) {
	need := func(rest []fmtElem) int {
		n := 0
		for _, e := range rest {
			if e.c != 'Z' && !e.opt {
				n++
			}
		}
		return n
	}
	var parts []string
	i := 0
	for j, e := range elems {
		left := len(vs) - i - need(elems[j+1:])
		switch {
		case e.c == 'Z':
			continue
		case e.list:
			if left < 0 {
				return "", false
			}
			ms := make([]string, left)
			for k := range left {
				ms[k] = r.value(vs[i+k])
			}
			i += left
			if left > 0 {
				parts = append(parts, strings.Join(ms, ", "))
			}
		case e.opt && left <= 0:
			continue
		default:
			if left <= 0 {
				return "", false
			}
			parts = append(parts, r.value(vs[i]))
			i++
		}
	}
	return strings.Join(parts, " "), i == len(vs)
}

// typeNames are the option definition type names of the format letters.
var typeNames = map[byte]string{
	'f': "boolean", 'b': "signed integer 8", 'B': "unsigned integer 8",
	's': "signed integer 16", 'S': "unsigned integer 16",
	'l': "signed integer 32", 'L': "unsigned integer 32",
	'I': "ip-address", '6': "ip6-address", 'd': "domain-name", 'D': "domain-list",
	'c': "domain-list compressed", 't': "text", 'X': "string", 'Z': "zerolen",
}

// typeSpec writes the TYPE of "option NAME code N = TYPE" that compiles to
// format (the inverse of catalogue.ParseOptionDefinition).
func typeSpec(format string) (string, error) {
	elems, all, err := splitFormat(format)
	if err != nil || len(elems) == 0 {
		return "", errFormat
	}
	parts := make([]string, len(elems))
	for i, e := range elems {
		t, ok := typeNames[e.c]
		if e.c == 'E' {
			t, ok = "encapsulate "+e.enc, e.enc != ""
		}
		if !ok || e.opt {
			return "", errFormat
		}
		if e.list {
			t = "array of " + t
		}
		parts[i] = t
	}
	if len(parts) == 1 && !all {
		return parts[0], nil
	}
	s := "{ " + strings.Join(parts, ", ") + " }"
	if all {
		s = "array of " + s
	}
	return s, nil
}

// StripMarkers removes every mooring-id marker line from b.
func StripMarkers(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line = b[:i+1]
		}
		b = b[len(line):]
		if _, ok := model.MarkerID(strings.TrimSpace(string(line))); !ok {
			out = append(out, line...)
		}
	}
	return out
}
