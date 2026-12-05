package leases

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// Parse parses dhcpd.leases text. A last top-level entry that is cut off is
// dropped and reported through File.Truncated; Parse returns an error only
// for input that is malformed before its last entry.
func Parse(src []byte) (*File, error) {
	text := string(src)
	cut := false
	toks, err := lexer.Lex(text)
	if err != nil {
		var pe *pos.Error
		if !errors.As(err, &pe) {
			return nil, err
		}
		// Unterminated string: the entry holding it is cut off. Parse what
		// precedes the string.
		cut = true
		text = text[:pe.Pos.Offset]
		if toks, err = lexer.Lex(text); err != nil {
			return nil, err
		}
	}
	p := &parser{src: text, f: &File{Leases: []Lease{}, Findings: []Finding{}}}
	for _, t := range toks {
		if !t.Kind.IsTrivia() {
			p.toks = append(p.toks, t)
		}
	}
	if err := p.top(); err != nil {
		return nil, err
	}
	if cut {
		p.f.Truncated = true
	}
	byAddr := map[netip.Addr]Lease{}
	for _, l := range p.all {
		byAddr[l.Address] = l
	}
	for _, l := range byAddr {
		p.f.Leases = append(p.f.Leases, l)
	}
	sort.Slice(p.f.Leases, func(i, j int) bool { return p.f.Leases[i].Address.Less(p.f.Leases[j].Address) })
	return p.f, nil
}

type parser struct {
	src  string
	toks []lexer.Token // non-trivia, last is EOF
	f    *File
	all  []Lease
}

func (p *parser) finding(code string, line int, format string, a ...any) {
	p.f.Findings = append(p.f.Findings, Finding{Code: code, Line: line, Message: fmt.Sprintf(format, a...)})
}

// stmtEnd returns the index just past the statement starting at i: through
// the ';' at brace depth 0, or through the '}' that closes the first block.
// A '}' at depth 0 (the end of the enclosing block) is not consumed. ok is
// false when EOF comes first.
func (p *parser) stmtEnd(i int) (end int, ok bool) {
	depth := 0
	for j := i; j < len(p.toks); j++ {
		switch p.toks[j].Kind {
		case lexer.EOF:
			return j, false
		case lexer.LBrace:
			depth++
		case lexer.RBrace:
			if depth == 0 {
				return j, true
			}
			depth--
			if depth == 0 {
				return j + 1, true
			}
		case lexer.Semi:
			if depth == 0 {
				return j + 1, true
			}
		}
	}
	return len(p.toks) - 1, false
}

func (p *parser) raw(i, end int) string {
	a := p.toks[i]
	b := p.toks[end-1]
	return p.src[a.Pos.Offset : b.Pos.Offset+len(b.Text)]
}

func (p *parser) top() error {
	i := 0
	for p.toks[i].Kind != lexer.EOF {
		t := p.toks[i]
		if t.Kind == lexer.RBrace {
			return fmt.Errorf("line %d: unexpected '}'", t.Pos.Line)
		}
		kw := strings.ToLower(t.Text)
		if t.Kind != lexer.Word {
			kw = ""
		}
		end, ok := p.stmtEnd(i)
		switch kw {
		case "lease":
			if !ok {
				p.f.Truncated = true
				return nil
			}
			p.lease(i, end)
		case "authoring-byte-order", "lease-id-format":
			if !ok {
				p.f.Truncated = true
				return nil
			}
			v := ""
			if end-i >= 3 {
				v = p.toks[i+1].Text
			}
			if kw == "lease-id-format" {
				p.f.LeaseIDFormat = v
			} else {
				p.f.AuthoringByteOrder = v
			}
		case "server-duid":
			if !ok {
				p.f.Truncated = true
				return nil
			}
			if end-i >= 3 {
				a := p.toks[i+1]
				switch a.Kind {
				case lexer.String:
					if b, ok := lexer.DecodeString(a.Text); ok {
						p.f.ServerDUID = hexBytes(b)
					} else {
						p.f.ServerDUID = strings.ToLower(a.Text)
					}
				case lexer.Word:
					p.f.ServerDUID = strings.ToLower(a.Text)
				}
			}
		case "host", "group", "class", "subclass", "failover",
			"ia-na", "ia_na", "ia-ta", "ia_ta", "ia-pd", "ia_pd":
			if !ok {
				p.f.Truncated = true
				return nil
			}
			p.unstored(kw, i, end)
		default:
			if !ok {
				p.f.Truncated = true
				return nil
			}
			p.finding("L-unknown", t.Pos.Line, "unknown top-level statement %q (line %d)", t.Text, t.Pos.Line)
		}
		if end == i { // stray '}' guard; cannot happen, avoid looping
			end++
		}
		i = end
	}
	return nil
}

func (p *parser) unstored(kw string, i, end int) {
	t := p.toks[i]
	arg := ""
	j := i + 1
	if kw == "failover" && j < end && strings.EqualFold(p.toks[j].Text, "peer") {
		kw = "failover peer"
		j++
	}
	if j < end {
		switch a := p.toks[j]; a.Kind {
		case lexer.String:
			if b, ok := lexer.DecodeString(a.Text); ok {
				arg = display(b)
			} else {
				arg = a.Text
			}
		case lexer.Word:
			arg = a.Text
		}
	}
	prefix := ""
	if kw == "host" || kw == "group" || kw == "class" {
		depth := 0
		for k := i; k < end; k++ {
			switch p.toks[k].Kind {
			case lexer.LBrace:
				depth++
			case lexer.RBrace:
				depth--
			case lexer.Word:
				if depth == 1 && strings.EqualFold(p.toks[k].Text, "deleted") && k+1 < end && p.toks[k+1].Kind == lexer.Semi {
					prefix = "deleted "
				}
			}
		}
	}
	name := kw
	if arg != "" {
		name += " " + arg
	}
	p.finding("L-unstored", t.Pos.Line, "%s%s is not stored (line %d)", prefix, name, t.Pos.Line)
}

// lease handles `lease <addr> { ... }` spanning toks[i:end].
func (p *parser) lease(i, end int) {
	t := p.toks[i]
	if i+2 >= end || p.toks[i+1].Kind != lexer.Word || p.toks[i+2].Kind != lexer.LBrace {
		p.finding("L-unknown", t.Pos.Line, "malformed lease entry (line %d)", t.Pos.Line)
		return
	}
	addr, err := netip.ParseAddr(p.toks[i+1].Text)
	if err != nil || !addr.Is4() {
		p.finding("L-unknown", t.Pos.Line, "lease address %s is not an IPv4 address (line %d)", p.toks[i+1].Text, t.Pos.Line)
		return
	}
	l := Lease{Address: addr, Line: t.Pos.Line, Statements: []Statement{}}
	j := i + 3
	body := end - 1 // the closing '}'
	for j < body {
		e, _ := p.stmtEnd(j)
		if e > body {
			e = body
		}
		if e == j { // cannot happen inside the body
			break
		}
		st, ok := p.statement(j, e)
		if !ok {
			p.finding("L-unknown", p.toks[j].Pos.Line, "unknown statement %s in lease %s", p.toks[j].Text, addr)
		}
		l.Statements = append(l.Statements, st)
		j = e
	}
	p.all = append(p.all, l)
}

var states = map[string]bool{"free": true, "active": true, "expired": true, "released": true,
	"abandoned": true, "reset": true, "backup": true, "reserved": true, "bootp": true}

func (p *parser) statement(i, end int) (Statement, bool) {
	first := p.toks[i]
	st := Statement{Raw: p.raw(i, end), Line: first.Pos.Line}
	unknown := func() (Statement, bool) {
		st = Statement{Kind: "unknown", Keyword: first.Text, Raw: st.Raw, Line: st.Line}
		return st, false
	}
	// operands: tokens between the keyword(s) and the terminator.
	term := end
	if p.toks[end-1].Kind == lexer.Semi {
		term = end - 1
	} else if p.toks[end-1].Kind != lexer.RBrace {
		return unknown() // statement lacks its ';'
	}
	kw := strings.ToLower(first.Text)
	if first.Kind != lexer.Word {
		return unknown()
	}
	args := func(from int) []lexer.Token { return p.toks[from:term] }
	switch kw {
	case "starts", "ends", "tstp", "tsfp", "atsfp", "cltt", "timestamp":
		st.Kind, st.Keyword = "time", kw
		a := args(i + 1)
		switch {
		case len(a) == 1 && strings.EqualFold(a[0].Text, "never"):
			st.Never = true
		case len(a) == 2 && strings.EqualFold(a[0].Text, "epoch"):
			n, err := strconv.ParseInt(a[1].Text, 10, 64)
			if err != nil {
				return unknown()
			}
			t := time.Unix(n, 0).UTC()
			st.Time = &t
		case len(a) == 3:
			if _, err := strconv.Atoi(a[0].Text); err != nil {
				return unknown()
			}
			t, err := time.Parse("2006/01/02 15:04:05", a[1].Text+" "+a[2].Text)
			if err != nil {
				return unknown()
			}
			t = t.UTC()
			st.Time = &t
		default:
			return unknown()
		}
	case "binding", "next", "rewind":
		a := args(i + 1)
		prefix := ""
		if kw != "binding" {
			prefix = kw + " "
			if len(a) == 0 || !strings.EqualFold(a[0].Text, "binding") {
				return unknown()
			}
			a = a[1:]
		}
		if len(a) != 2 || !strings.EqualFold(a[0].Text, "state") || !states[strings.ToLower(a[1].Text)] {
			return unknown()
		}
		st.Kind = "state"
		st.Keyword = prefix + "binding state"
		st.Value = strings.ToLower(a[1].Text)
	case "uid":
		a := args(i + 1)
		v, ok := uidValue(a)
		if !ok {
			return unknown()
		}
		st.Kind, st.Keyword, st.Value = "uid", kw, v
	case "hardware":
		a := args(i + 1)
		if len(a) != 2 {
			return unknown()
		}
		mac, ok := normHex(a[1].Text)
		if !ok {
			return unknown()
		}
		st.Kind, st.Keyword, st.Name, st.Value = "hardware", kw, strings.ToLower(a[0].Text), mac
	case "client-hostname":
		a := args(i + 1)
		if len(a) != 1 || a[0].Kind != lexer.String {
			return unknown()
		}
		b, ok := lexer.DecodeString(a[0].Text)
		if !ok {
			return unknown()
		}
		st.Kind, st.Keyword, st.Value = "client-hostname", kw, string(b)
	case "ddns-fwd-name", "ddns-rev-name":
		st.Kind, st.Keyword, st.Value = "ddns-name", kw, valueText(args(i+1))
	case "reserved", "dynamic-bootp", "abandoned":
		if term != i+1 {
			return unknown()
		}
		st.Kind, st.Keyword = "flag", kw
	case "class":
		a := args(i + 1)
		if len(a) != 1 {
			return unknown()
		}
		st.Kind, st.Keyword, st.Name = "class", kw, valueText(a)
	case "billing":
		a := args(i + 1)
		if len(a) >= 2 && strings.EqualFold(a[0].Text, "class") && len(a) == 2 {
			st.Kind, st.Keyword, st.Name = "class", "billing class", valueText(a[1:2])
		} else if len(a) >= 2 && strings.EqualFold(a[0].Text, "subclass") {
			st.Kind, st.Keyword, st.Name = "class", "billing subclass", valueText(a[1:2])
			st.Value = valueText(a[2:])
		} else {
			return unknown()
		}
	case "set":
		a := args(i + 1)
		if len(a) < 3 || a[1].Kind != lexer.Equals {
			return unknown()
		}
		st.Kind, st.Keyword, st.Name, st.Value = "set", kw, a[0].Text, valueText(a[2:])
	case "option", "supersede":
		a := args(i + 1)
		if len(a) < 1 {
			return unknown()
		}
		st.Kind, st.Keyword, st.Name, st.Value = "option", kw, a[0].Text, valueText(a[1:])
	case "on":
		k := i + 1
		for k < end && p.toks[k].Kind == lexer.Word {
			if p.toks[k].Text != "|" {
				ev := strings.ToLower(p.toks[k].Text)
				if ev != "expiry" && ev != "release" && ev != "commit" {
					return unknown()
				}
				st.Events = append(st.Events, ev)
			}
			k++
		}
		if k >= end || p.toks[k].Kind != lexer.LBrace || p.toks[end-1].Kind != lexer.RBrace || len(st.Events) == 0 {
			return unknown()
		}
		st.Kind, st.Keyword = "on", kw
	default:
		return unknown()
	}
	return st, true
}

// valueText renders operand tokens: a single quoted string is decoded,
// anything else is the token texts joined by single spaces.
func valueText(a []lexer.Token) string {
	if len(a) == 1 && a[0].Kind == lexer.String {
		if b, ok := lexer.DecodeString(a[0].Text); ok {
			return string(b)
		}
	}
	parts := make([]string, len(a))
	for i, t := range a {
		parts[i] = t.Text
	}
	return strings.Join(parts, " ")
}

// normHex lowercases a colon-separated hex string to 2-digit octets.
func normHex(s string) (string, bool) {
	parts := strings.Split(s, ":")
	for i, h := range parts {
		if len(h) < 1 || len(h) > 2 {
			return "", false
		}
		if _, err := strconv.ParseUint(h, 16, 8); err != nil {
			return "", false
		}
		if len(h) == 1 {
			h = "0" + h
		}
		parts[i] = strings.ToLower(h)
	}
	return strings.Join(parts, ":"), true
}

func uidValue(a []lexer.Token) (string, bool) {
	if len(a) != 1 {
		return "", false
	}
	if a[0].Kind == lexer.String {
		b, ok := lexer.DecodeString(a[0].Text)
		if !ok || len(b) == 0 {
			return "", false
		}
		parts := make([]string, len(b))
		for i, c := range b {
			parts[i] = fmt.Sprintf("%02x", c)
		}
		return strings.Join(parts, ":"), true
	}
	return normHex(a[0].Text)
}

// hexBytes renders b as lower-case colon-separated hex.
func hexBytes(b []byte) string {
	var sb strings.Builder
	for i, c := range b {
		if i > 0 {
			sb.WriteByte(':')
		}
		fmt.Fprintf(&sb, "%02x", c)
	}
	return sb.String()
}

// display shows b as text when it is valid UTF-8 with only printable
// characters, otherwise as colon-separated hex.
func display(b []byte) string {
	if utf8.Valid(b) {
		ok := true
		for _, r := range string(b) {
			if !unicode.IsPrint(r) {
				ok = false
				break
			}
		}
		if ok {
			return string(b)
		}
	}
	return hexBytes(b)
}
