package catalogue

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Argument grammars. Each constructor returns a Grammar that must consume all
// the tokens it is given (the statement's significant tokens after the keyword,
// without ";"). Errors are fixed strings and never include token text, because
// an argument can be a secret. Source references are to ISC DHCP 4.4.3-P1.

var (
	errFlag     = errors.New("expected on, off, true, false or ignore")
	errLease    = errors.New("expected a lease time")
	errNumber   = errors.New("expected a number in range")
	errText     = errors.New("expected a string")
	errIPv4     = errors.New("expected an IPv4 address")
	errIPv4Host = errors.New("expected an IPv4 address or hostname")
	errIPv6     = errors.New("expected an IPv6 address")
	errEnum     = errors.New("expected one of the allowed values")
	errDomain   = errors.New("expected a domain name")
	errMAC      = errors.New("expected a hardware address")
	errHWType   = errors.New("expected a hardware type")
	errBase64   = errors.New("expected base64 data")
	errHex      = errors.New("expected a string or hexadecimal data")
	errIdent    = errors.New("expected an identifier")
	errKeyName  = errors.New("expected a key name")
	errLiteral  = errors.New("expected a keyword")
	errArgs     = errors.New("arguments do not match the expected form")
	errNoArgs   = errors.New("unexpected arguments")
	errList     = errors.New("expected a comma-separated list")
)

// one adapts a single-token check into a Grammar.
func one(err error, ok func(lexer.Token) bool) Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) != 1 || !ok(ts[0]) {
			return err
		}
		return nil
	}
}

func isWord(t lexer.Token) bool { return t.Kind == lexer.Word }

// parseNum mirrors convert_num (common/parse.c:805): optional '-', base
// from the prefix (0x hex, leading 0 octal, else decimal).
func parseNum(s string) (neg bool, v uint64, ok bool) {
	if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "0x"):
		base, s = 16, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, s = 8, s[1:]
	}
	if s == "" {
		return false, 0, false
	}
	v, err := strconv.ParseUint(s, base, 64)
	return neg, v, err == nil
}

// Flag mirrors format 'f' in parse_option_token (common/parse.c:5183-5210):
// one identifier, true/on/false/off/ignore, case-insensitive. (parse_boolean,
// common/parse.c:3460, lacks "ignore"; 'f' is what parameters use.)
func Flag() Grammar {
	return one(errFlag, func(t lexer.Token) bool {
		if !isWord(t) {
			return false
		}
		switch strings.ToLower(t.Text) {
		case "true", "on", "false", "off", "ignore":
			return true
		}
		return false
	})
}

// LeaseTime mirrors format 'T' in parse_option_token (common/parse.c:5136-5144):
// the keyword infinite, otherwise a number as for 'L'. Negative values are
// refused (the source, via convert_num, would wrap them). The declaration form
// parse_lease_time (common/parse.c:657) takes a plain number only.
func LeaseTime() Grammar {
	u := Uint(32)
	return func(ts []lexer.Token) error {
		if len(ts) == 1 && isWord(ts[0]) && strings.EqualFold(ts[0].Text, "infinite") {
			return nil
		}
		if u(ts) != nil {
			return errLease
		}
		return nil
	}
}

// ConvertNum reads s as convert_num with base 0 does (common/parse.c:805):
// optional '-', then 0x hex, leading-0 octal or decimal. It refuses the
// forms Go's base-0 parsing would add (0X, 0o, 0b, '_', '+').
func ConvertNum(s string) (int64, bool) {
	neg, v, ok := parseNum(s)
	return signed(neg, v, ok)
}

// AtoiNum reads s as dhcpd's lexer and atoi read a NUMBER token: optional
// '-', then decimal digits only; leading zeros stay decimal. "0x10" is a
// NUMBER_OR_NAME token (common/conflex.c:620), which the atoi sites refuse.
func AtoiNum(s string) (int64, bool) {
	neg, v, ok := parseDec(s)
	return signed(neg, v, ok)
}

func signed(neg bool, v uint64, ok bool) (int64, bool) {
	if !ok || v > 1<<63 || (!neg && v == 1<<63) {
		return 0, false
	}
	if neg {
		return -int64(v), true
	}
	return int64(v), true
}

// parseDec reads a NUMBER token as atoi does: optional '-', digits only.
func parseDec(s string) (neg bool, v uint64, ok bool) {
	if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	}
	if s == "" {
		return false, 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false, 0, false
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return neg, v, err == nil
}

func intGrammar(bits int, signed bool) Grammar {
	return numGrammar(bits, signed, parseNum)
}

func numGrammar(bits int, signed bool, parse func(string) (bool, uint64, bool)) Grammar {
	return one(errNumber, func(t lexer.Token) bool {
		if !isWord(t) {
			return false
		}
		neg, v, ok := parse(t.Text)
		if !ok {
			return false
		}
		half := uint64(1) << (bits - 1)
		if neg {
			return signed && v <= half
		}
		return v <= half+(half-1)
	})
}

// Uint mirrors formats 'L', 'S' and 'B' (bits 32, 16, 8) in parse_option_token
// (common/parse.c:5145-5182): a NUMBER token converted by convert_num
// (common/parse.c:805), decimal, 0x hex or leading-0 octal, within range.
// Negative numbers are refused.
func Uint(bits int) Grammar { return intGrammar(bits, false) }

// Int mirrors formats 'l', 's' and 'b' (signed 32, 16, 8 bits) in
// parse_option_token (common/parse.c:5145-5182) with convert_num's range
// check (common/parse.c:805): -2^(bits-1) up to 2^bits-1.
func Int(bits int) Grammar { return intGrammar(bits, true) }

// Decimal mirrors the sites that require a NUMBER token and read it with
// atoi (server/confpars.c:1024 port, :1057 idle limits and mclt, :1106
// split, :1143 load balance max seconds, :2541 lease limit; common/parse.c:973
// epoch): decimal digits only, leading zeros read as decimal, unsigned and
// within bits (atoi yields a C int, so at most 31).
func Decimal(bits int) Grammar { return numGrammar(bits, false, parseDec) }

func isIdentWord(s string) bool {
	if s == "" {
		return false
	}
	if _, _, ok := parseNum(s); ok {
		return false
	}
	c := s[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// Text mirrors format 't' in parse_option_token (common/parse.c:5042-5061): a
// quoted string or a bare identifier (a number is not accepted).
func Text() Grammar {
	return one(errText, func(t lexer.Token) bool {
		return t.Kind == lexer.String || (isWord(t) && isIdentWord(t.Text))
	})
}

// Identifier mirrors format 'U' in parse_option_token (common/parse.c:4960-4973):
// one identifier token.
func Identifier() Grammar {
	return one(errIdent, func(t lexer.Token) bool { return isWord(t) && isIdentWord(t.Text) })
}

// KeyName mirrors format 'k' in parse_option_token (common/parse.c:5062-5087):
// a quoted string, or a dotted host name.
func KeyName() Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) == 1 && ts[0].Kind == lexer.String {
			return nil
		}
		if len(ts) == 1 && isWord(ts[0]) && validHost(ts[0].Text, false) {
			return nil
		}
		return errKeyName
	}
}

// Hex mirrors format 'X' in parse_option_token (common/parse.c:4986-5011): a
// quoted string, or colon-separated hexadecimal octets as parse_cshl reads
// them (common/parse.c:2002, convert_num with base 16, 8 bits).
func Hex() Grammar {
	return one(errHex, func(t lexer.Token) bool {
		if t.Kind == lexer.String {
			return true
		}
		if !isWord(t) {
			return false
		}
		for _, o := range strings.Split(t.Text, ":") {
			if !hexOctet(o) {
				return false
			}
		}
		return true
	})
}

func hexOctet(o string) bool {
	if len(o) < 1 || len(o) > 2 {
		return false
	}
	_, err := strconv.ParseUint(o, 16, 8)
	return err == nil
}

func validIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
		if n, err := strconv.Atoi(p); err != nil || n > 255 {
			return false
		}
	}
	return true
}

// IPv4 mirrors parse_ip_addr (common/parse.c:336): exactly four decimal
// numbers 0-255 separated by dots (parse_numeric_aggregate, common/parse.c:701,
// separator DOT, base 10, 8 bits).
func IPv4() Grammar {
	return one(errIPv4, func(t lexer.Token) bool { return isWord(t) && validIPv4(t.Text) })
}

// IPv6 mirrors format '6' in parse_option_token (common/parse.c:5127-5135) via
// parse_ip6_addr (common/parse.c:372): the gathered text must satisfy
// inet_pton(AF_INET6). Used only for completeness; IPv6 statements are
// Unsupported entries.
func IPv6() Grammar {
	return func(ts []lexer.Token) error {
		var b strings.Builder
		for _, t := range ts {
			if t.Kind != lexer.Word && t.Kind != lexer.Op {
				return errIPv6
			}
			b.WriteString(t.Text)
		}
		if a, err := netip.ParseAddr(b.String()); err != nil || !a.Is6() || a.Zone() != "" {
			return errIPv6
		}
		return nil
	}
}

// validHost reports whether s is a dotted host name as parse_host_name reads it
// (common/parse.c:196): non-empty labels separated by dots (one trailing dot
// allowed when fqdn is true) of letters, digits and hyphens, a label neither
// starting nor ending with a hyphen, at most 63 bytes, at most 253 in total.
// Names are never resolved.
// ValidHost reports whether s is a host name parse_host_name reads from
// bare words (common/parse.c:196) as the catalogue checks it: dot-separated
// labels of letters, digits and inner hyphens; fqdn allows a trailing dot.
func ValidHost(s string, fqdn bool) bool { return validHost(s, fqdn) }

func validHost(s string, fqdn bool) bool {
	if fqdn {
		s = strings.TrimSuffix(s, ".")
	}
	if s == "" || len(s) > 253 {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// IPv4OrHost mirrors format 'I' in parse_option_token (common/parse.c:5114-5126)
// via parse_ip_addr_or_hostname (common/parse.c:268): a dotted-quad address, or
// a host name. As in the source, text starting NUMBER DOT NUMBER is committed
// to being an address (so "192.0.2" is an error, not a host name). The host
// name is checked syntactically and never resolved.
func IPv4OrHost() Grammar {
	return one(errIPv4Host, func(t lexer.Token) bool {
		if !isWord(t) {
			return false
		}
		if numDotNum(t.Text) {
			return validIPv4(t.Text)
		}
		return validHost(t.Text, false)
	})
}

func numDotNum(s string) bool {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) || s[i] != '.' {
		return false
	}
	return i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9'
}

// Enum mirrors format 'N' in parse_option_token (common/parse.c:5088-5113): one
// identifier that find_enumeration_value (common/parse.c:58-71) matches with
// strcmp, so the match is case-sensitive.
func Enum(values ...string) Grammar {
	return one(errEnum, func(t lexer.Token) bool {
		if !isWord(t) {
			return false
		}
		for _, v := range values {
			if t.Text == v {
				return true
			}
		}
		return false
	})
}

// Domain mirrors format 'd' in parse_option_token (common/parse.c:5033-5041)
// via parse_domain_name (common/parse.c:5731): a dotted host name
// (parse_host_name, common/parse.c:196) that MRns_name_pton accepts; a trailing
// dot (fully qualified) is allowed.
func Domain() Grammar {
	return one(errDomain, func(t lexer.Token) bool { return isWord(t) && validHost(t.Text, true) })
}

// MAC mirrors the address part of parse_hardware_param (common/parse.c:582,
// lines 625-640): parse_numeric_aggregate with COLON, base 16, 8 bits, so 1 to
// 16 octets of one or two hex digits (the buffer holds the type byte plus at
// most 16).
func MAC() Grammar {
	return one(errMAC, func(t lexer.Token) bool {
		if !isWord(t) {
			return false
		}
		os := strings.Split(t.Text, ":")
		if len(os) > 16 {
			return false
		}
		for _, o := range os {
			if !hexOctet(o) {
				return false
			}
		}
		return true
	})
}

// HardwareType mirrors the type switch of parse_hardware_param
// (common/parse.c:593-612): ethernet, token-ring, fddi, infiniband, or
// unknown-<n> (the default branch accepts a name starting "unknown-").
func HardwareType() Grammar {
	return one(errHWType, func(t lexer.Token) bool {
		if !isWord(t) {
			return false
		}
		s := strings.ToLower(t.Text)
		switch s {
		case "ethernet", "token-ring", "fddi", "infiniband":
			return true
		}
		n, ok := strings.CutPrefix(s, "unknown-")
		if !ok || n == "" {
			return false
		}
		for _, c := range n {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	})
}

func b64Char(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/'
}

// Base64 mirrors parse_base64 (common/parse.c:1861): the data may arrive as
// several tokens ("+" and "/" split it), which are joined; characters must be
// from the base64 alphabet and '=' only as trailing padding
// (common/parse.c:1925-1945). Tokens are joined only when adjacent in the
// source (no trivia between). A single quoted string is also accepted, as the
// source takes any token's text. No length multiple is required.
func Base64() Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) == 0 {
			return errBase64
		}
		var b strings.Builder
		if len(ts) == 1 && ts[0].Kind == lexer.String {
			s := ts[0].Text
			if len(s) < 2 {
				return errBase64
			}
			b.WriteString(s[1 : len(s)-1])
		} else {
			for i, t := range ts {
				if t.Kind == lexer.String || t.Kind == lexer.Comma || t.Kind.IsTrivia() {
					return errBase64
				}
				if i > 0 && ts[i-1].Pos.Offset+len(ts[i-1].Text) != t.Pos.Offset {
					return errBase64
				}
				b.WriteString(t.Text)
			}
		}
		s := b.String()
		core := strings.TrimRight(s, "=")
		if core == "" {
			return errBase64
		}
		for i := 0; i < len(core); i++ {
			if !b64Char(core[i]) {
				return errBase64
			}
		}
		return nil
	}
}

// Seq matches its grammars one after another, each taking a contiguous run of
// tokens (an Opt may take none). All tokens must be consumed. There is no
// parse.c counterpart; declarations are hand-written in the source.
func Seq(gs ...Grammar) Grammar {
	return func(ts []lexer.Token) error {
		if seqMatch(gs, ts) {
			return nil
		}
		return errArgs
	}
}

func seqMatch(gs []Grammar, ts []lexer.Token) bool {
	if len(gs) == 0 {
		return len(ts) == 0
	}
	for i := 0; i <= len(ts); i++ {
		if gs[0](ts[:i]) == nil && seqMatch(gs[1:], ts[i:]) {
			return true
		}
	}
	return false
}

// Opt matches g or no tokens at all, as the bracketed parts of declaration
// grammars (e.g. the optional second address of "range").
func Opt(g Grammar) Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) == 0 {
			return nil
		}
		return g(ts)
	}
}

// List matches one or more g separated by commas, like the comma lists of
// "fixed-address" and of option values (parse_option_token is called per element,
// common/parse.c:4835). A leading, trailing or doubled comma is an error.
func List(g Grammar) Grammar {
	return func(ts []lexer.Token) error {
		start := 0
		for i := 0; i <= len(ts); i++ {
			if i == len(ts) || ts[i].Kind == lexer.Comma {
				if g(ts[start:i]) != nil {
					return errList
				}
				start = i + 1
			}
		}
		return nil
	}
}

// Literal matches exactly the given keywords in order, case-insensitively
// (dhcpd keywords are interned lower-case; no counterpart function).
func Literal(words ...string) Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) != len(words) {
			return errLiteral
		}
		for i, w := range words {
			if !isWord(ts[i]) || !strings.EqualFold(ts[i].Text, w) {
				return errLiteral
			}
		}
		return nil
	}
}

// None matches an empty argument list, as for statements like "authoritative"
// (and format 'Z', common/parse.c:5212, which requires the semicolon next).
func None() Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) != 0 {
			return errNoArgs
		}
		return nil
	}
}
