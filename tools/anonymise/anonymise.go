package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// fakeSecret replaces every TSIG secret. It is valid base64 and says what it is.
const fakeSecret = "TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs"

// fakeDomain replaces the site domain.
const fakeDomain = "example.net"

// mapper hands out stable replacements: the same key always gets the same value.
type mapper struct {
	m      map[string]string
	n      int
	format func(n int) string
}

func newMapper(format func(n int) string) *mapper {
	return &mapper{m: map[string]string{}, format: format}
}

func (p *mapper) get(key string) string {
	if v, ok := p.m[key]; ok {
		return v
	}
	p.n++
	v := p.format(p.n)
	p.m[key] = v
	return v
}

type anonymiser struct {
	hosts, macs, ids, txts *mapper
	odd                    map[string]int // colon-hex client IDs that are not 6 octets
	comments               int
	siteDomain             string
	names                  []string // known host names, longest first
	optName                string   // option name of the current statement
}

func numbered(prefix string) func(int) string {
	return func(n int) string { return fmt.Sprintf("%s%03d", prefix, n) }
}

// Anonymise rewrites host names, MACs, client identifiers, ddns-txt values,
// TSIG secrets, the site domain and comment text in a dhcpd.conf, keeping
// every other byte. Only the text of Word, String and Comment tokens changes
// (a secret made of several tokens collapses into one Word).
func Anonymise(src, siteDomain string) (string, error) {
	toks, err := lexer.Lex(src)
	if err != nil {
		return "", err
	}
	a := &anonymiser{
		hosts: newMapper(numbered("host")),
		macs: newMapper(func(n int) string {
			return fmt.Sprintf("02:00:00:00:%02X:%02X", n>>8&0xff, n&0xff)
		}),
		ids:  newMapper(numbered("client-")),
		txts: newMapper(numbered("txt-")),
	}
	a.odd = map[string]int{}
	a.siteDomain = strings.ToLower(siteDomain)

	// First pass: number the host names in the order of their host headers,
	// then register host-name and ddns-hostname values not yet seen, so every
	// occurrence of a name maps the same way whatever its position.
	walk(toks, func(_ int, tok lexer.Token, keyword, prev string) {
		if keyword == "host" && prev == "host" && isValue(tok) {
			a.host(tok.Text)
		}
	})
	walk(toks, func(_ int, tok lexer.Token, keyword, prev string) {
		if isHostValue(keyword, prev) && isValue(tok) {
			a.host(tok.Text)
		}
	})

	var out strings.Builder
	inSecret, secretDone := false, false
	walk(toks, func(_ int, tok lexer.Token, keyword, prev string) {
		if tok.Kind == lexer.Semi || tok.Kind == lexer.LBrace || tok.Kind == lexer.RBrace {
			inSecret = false
		}
		if inSecret && !tok.Kind.IsTrivia() {
			if !secretDone {
				out.WriteString(fakeSecret)
				secretDone = true
			}
			return
		}
		switch {
		case tok.Kind == lexer.Semi || tok.Kind == lexer.LBrace || tok.Kind == lexer.RBrace:
			a.optName = ""
		case keyword == "option" && prev == "option" && tok.Kind == lexer.Word:
			a.optName = tok.Text
		}
		if keyword == "secret" && tok.Kind == lexer.Word && tok.Text == "secret" && prev == "" {
			inSecret, secretDone = true, false
		}
		out.WriteString(a.token(tok, keyword, prev))
	})
	return out.String(), nil
}

// walk calls fn for every token with the statement's first word and the
// previous word of the same statement ("" when there is none).
func walk(toks []lexer.Token, fn func(i int, tok lexer.Token, keyword, prev string)) {
	keyword, prev := "", ""
	for i, tok := range toks {
		switch tok.Kind {
		case lexer.Semi, lexer.LBrace, lexer.RBrace:
			fn(i, tok, keyword, prev)
			keyword, prev = "", ""
			continue
		case lexer.Word:
			if keyword == "" {
				keyword = tok.Text
			}
		}
		fn(i, tok, keyword, prev)
		if tok.Kind == lexer.Word {
			prev = tok.Text
		}
	}
}

func isValue(tok lexer.Token) bool {
	return tok.Kind == lexer.Word || tok.Kind == lexer.String
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// requote gives v the quoting of orig.
func requote(orig, v string) string {
	if strings.HasPrefix(orig, `"`) {
		return `"` + v + `"`
	}
	return v
}

func (a *anonymiser) token(tok lexer.Token, keyword, prev string) string {
	switch tok.Kind {
	case lexer.Comment:
		return a.comment(tok.Text)
	case lexer.Word, lexer.String:
	default:
		return tok.Text
	}
	text := tok.Text
	forceHosts := false
	switch {
	case keyword == "host" && prev == "host", isHostValue(keyword, prev):
		a.host(text)
		forceHosts = true
	case isAddressValued(keyword, prev, a.optName):
		forceHosts = true
	case keyword == "option" && prev == "dhcp-client-identifier":
		return a.clientID(text, tok.Kind)
	case keyword == "ddns-txt" && prev != "":
		return requote(text, a.txts.get(unquote(text)))
	}
	text = a.replaceMACs(text)
	// The domain becomes a placeholder first, so host names cannot match
	// inside it and cannot rewrite the fake domain either.
	if a.siteDomain != "" {
		text = replaceBounded(text, []string{a.siteDomain}, isLabelByte,
			func(string) string { return domainMark })
	}
	// Host names are replaced in strings, in dotted words and in host and
	// address-valued statements; never in other bare words, which may be
	// keywords.
	if forceHosts || tok.Kind == lexer.String || strings.Contains(tok.Text, ".") {
		text = replaceBounded(text, a.names, isAlnum, a.hosts.get)
	}
	return strings.ReplaceAll(text, domainMark, fakeDomain)
}

// domainMark stands for the site domain while host names are replaced. A
// NUL byte cannot occur in a lexer Word or String of a text config.
const domainMark = "\x00"

// isHostValue reports whether a value is a host-name or ddns-hostname value.
func isHostValue(keyword, prev string) bool {
	return keyword == "option" && prev == "host-name" ||
		keyword == "ddns-hostname" && prev == "ddns-hostname"
}

// addressKeywords lists statements whose values may be bare host names.
var addressKeywords = map[string]bool{
	"fixed-address": true, "next-server": true, "server-name": true,
	"ddns-domainname": true, "ddns-rev-domainname": true,
	"primary": true, "secondary": true, "address": true,
}

// isAddressValued reports whether a bare word, not the keyword itself, is a
// value of an address-valued statement or option (routers, *-servers).
func isAddressValued(keyword, prev, optName string) bool {
	switch {
	case prev == "":
		return false
	case keyword == "peer":
		return prev == "address"
	case keyword == "option":
		return prev != "option" && (optName == "routers" || strings.HasSuffix(optName, "-servers"))
	}
	return addressKeywords[keyword]
}

// host registers the first label of a host name value in the host map.
func (a *anonymiser) host(text string) {
	label, _, _ := strings.Cut(strings.ToLower(unquote(text)), ".")
	if label == "" {
		return
	}
	if _, ok := a.hosts.m[label]; ok {
		return
	}
	a.hosts.get(label)
	a.names = append(a.names, label)
	slices.SortStableFunc(a.names, func(x, y string) int { return len(y) - len(x) })
}

func isAlnum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

func isLabelByte(c byte) bool { return isAlnum(c) || c == '-' }

// replaceBounded replaces, case-insensitively and in one left-to-right
// scan, each occurrence of a needle (lower case, tried in order) that is
// not preceded or followed by a byte for which inner is true. The
// replacement is repl(needle).
func replaceBounded(text string, needles []string, inner func(byte) bool, repl func(string) string) string {
	if len(needles) == 0 {
		return text
	}
	lower := strings.ToLower(text)
	var b strings.Builder
	last := 0
	for i := 0; i < len(text); {
		if i > 0 && inner(text[i-1]) {
			i++
			continue
		}
		matched := false
		for _, n := range needles {
			end := i + len(n)
			if end <= len(text) && lower[i:end] == n && (end == len(text) || !inner(text[end])) {
				b.WriteString(text[last:i])
				b.WriteString(repl(n))
				i, last, matched = end, end, true
				break
			}
		}
		if !matched {
			i++
		}
	}
	b.WriteString(text[last:])
	return b.String()
}

var colonHex = regexp.MustCompile(`[0-9A-Fa-f]{1,2}(:[0-9A-Fa-f]{1,2})+`)

// replaceMACs maps every colon-hex run of 6 octets (a MAC) or 7 octets (a
// hardware type and a MAC) through the MAC map. Runs inside longer words
// are left alone.
func (a *anonymiser) replaceMACs(text string) string {
	isRunByte := func(c byte) bool { return isAlnum(c) || c == ':' }
	var b strings.Builder
	last := 0
	for _, loc := range colonHex.FindAllStringIndex(text, -1) {
		s, e := loc[0], loc[1]
		if s > 0 && isRunByte(text[s-1]) || e < len(text) && isRunByte(text[e]) {
			continue
		}
		parts := strings.Split(text[s:e], ":")
		prefix := ""
		if len(parts) == 7 {
			prefix, parts = parts[0]+":", parts[1:]
		}
		if len(parts) != 6 {
			continue
		}
		b.WriteString(text[last:s])
		b.WriteString(prefix + a.macs.get(macKey(parts)))
		last = e
	}
	b.WriteString(text[last:])
	return b.String()
}

// macKey normalises MAC octets to two lower-case hex digits each.
func macKey(parts []string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		if len(p) == 1 {
			p = "0" + p
		}
		out[i] = strings.ToLower(p)
	}
	return strings.Join(out, ":")
}

func (a *anonymiser) clientID(text string, kind lexer.Kind) string {
	if kind == lexer.String {
		return requote(text, a.ids.get(unquote(text)))
	}
	parts := strings.Split(text, ":")
	if len(parts) < 2 {
		return a.ids.get(text)
	}
	if len(parts) == 7 {
		return parts[0] + ":" + a.macs.get(macKey(parts[1:]))
	}
	rest := strings.ToLower(strings.Join(parts[1:], ":"))
	// Keep the first octet and the octet count; fill from a counter.
	n, ok := a.odd[rest]
	if !ok {
		n = len(a.odd) + 1
		a.odd[rest] = n
	}
	k := len(parts) - 1
	octets := make([]string, k)
	for i := range k {
		octets[k-1-i] = fmt.Sprintf("%02X", n>>(8*i)&0xff)
	}
	return parts[0] + ":" + strings.Join(octets, ":")
}

func (a *anonymiser) comment(text string) string {
	if strings.Trim(text, "# \t") == "" {
		return text
	}
	a.comments++
	return fmt.Sprintf("# comment %d", a.comments)
}
