package validate

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// Codes for the value parsers. Messages never quote the rejected input.
const (
	CodeInvalidMAC      = "invalid_mac"
	CodeInvalidHardware = "invalid_hardware"
	CodeInvalidIPv4     = "invalid_ipv4"
	CodeInvalidHostName = "invalid_host_name"
	CodeInvalidClientID = "invalid_client_id"
	CodeInvalidUint     = "invalid_uint"
	CodeOutOfRange      = "out_of_range"
)

// ParseMAC parses a 6-byte Ethernet address written as aa:bb:cc:dd:ee:ff,
// AA-BB-CC-DD-EE-FF or aabb.ccdd.eeff (one separator style, two hex digits
// per byte). It returns the ethernet MAC; its Canonical form is lower case
// with colons.
func ParseMAC(path, s string) (model.MAC, Errors) {
	bad := func() (model.MAC, Errors) {
		return model.MAC{}, fieldErr(path, CodeInvalidMAC,
			"hardware address must be six bytes as aa:bb:cc:dd:ee:ff, aa-bb-cc-dd-ee-ff or aabb.ccdd.eeff")
	}
	var digits string
	switch {
	case strings.Contains(s, "."):
		parts := strings.Split(s, ".")
		if len(parts) != 3 {
			return bad()
		}
		for _, p := range parts {
			if len(p) != 4 {
				return bad()
			}
		}
		digits = strings.Join(parts, "")
	default:
		sep := ":"
		if strings.Contains(s, "-") {
			sep = "-"
		}
		parts := strings.Split(s, sep)
		if len(parts) != 6 {
			return bad()
		}
		for _, p := range parts {
			if len(p) != 2 {
				return bad()
			}
		}
		digits = strings.Join(parts, "")
	}
	var addr model.HexData
	if len(digits) != 12 || addr.UnmarshalText([]byte(hexPairs(digits))) != nil {
		return bad()
	}
	return model.MAC{Type: "ethernet", Addr: addr}, nil
}

// hexPairs joins digit pairs with colons so HexData's own parser reads them.
func hexPairs(d string) string {
	var b strings.Builder
	for i := 0; i+1 < len(d); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(d[i : i+2])
	}
	return b.String()
}

// ParseIPv4 parses a dotted-quad IPv4 address. IPv6, IPv4-mapped forms,
// zones, prefixes and leading zeros are refused.
func ParseIPv4(path, s string) (model.Addr, Errors) {
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return model.Addr{}, fieldErr(path, CodeInvalidIPv4, "must be an IPv4 address in dotted-quad form")
	}
	return model.Addr{IP: a}, nil
}

// ParseHostName parses an RFC 1123 host name: dot-separated labels of 1 to 63
// letters, digits and hyphens, not starting or ending with a hyphen, 253
// bytes at most. The spelling is kept; Canonical lower-cases it.
func ParseHostName(path, s string) (model.HostName, Errors) {
	ok := s != "" && len(s) <= 253
	if ok {
		for _, l := range strings.Split(s, ".") {
			if !validLabel(l) {
				ok = false
				break
			}
		}
	}
	if ok {
		labels := strings.Split(s, ".")
		if last := labels[len(labels)-1]; strings.Trim(last, "0123456789") == "" {
			return "", fieldErr(path, CodeInvalidHostName,
				"a name whose last label is all digits is not a host name; use the address field for an IP address")
		}
	}
	if !ok {
		return "", fieldErr(path, CodeInvalidHostName,
			"must be an RFC 1123 host name: dot-separated labels of letters, digits and hyphens")
	}
	return model.HostName(s), nil
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := range len(l) {
		c := l[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// IsPlainName reports whether s is a plain client name: non-empty, every
// byte printable ASCII 0x21-0x7e except '"' and '\\', and no ':'.
func IsPlainName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if c := s[i]; c < 0x21 || c > 0x7e || c == '"' || c == '\\' || c == ':' {
			return false
		}
	}
	return true
}

// ParseClientID parses a DHCP client identifier: double-quoted text, which
// returns model.Text, a plain name (Mooring adds the leading NUL, so myphone
// is the text "\000myphone"), or colon-separated hex octets such as 01:aa:bb, which
// returns model.HexData. These are the forms import produces for
// dhcp-client-identifier, so the identifier compares equal by raw bytes.
// Quoted text takes dhcpd's escapes (\000, \xHH, \", \\, \t ...), so the
// form Text.Canonical shows writes back unchanged, and must decode to
// something non-empty.
func ParseClientID(path, s string) (model.Value, Errors) {
	bad := func() (model.Value, Errors) {
		return nil, fieldErr(path, CodeInvalidClientID,
			`must be a plain name such as myphone, "quoted text" or hex octets such as 01:aa:bb:cc`)
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if !quotedWellFormed(s[1 : len(s)-1]) {
			return bad()
		}
		b, ok := lexer.DecodeString(s)
		if !ok || len(b) == 0 {
			return bad()
		}
		return model.Text(b), nil
	}
	if IsPlainName(s) {
		return model.Text("\x00" + s), nil
	}
	var h model.HexData
	if s == "" || h.UnmarshalText([]byte(s)) != nil || len(h) == 0 {
		return bad()
	}
	return h, nil
}

// quotedWellFormed reports whether inner, the text between the quotes, is
// one dhcpd string: no raw control character, and no unescaped quote (the
// lexer would end the string there). A backslash escapes the next byte.
func quotedWellFormed(inner string) bool {
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		switch {
		case c < 0x20 || c == 0x7f:
			return false
		case c == '"':
			return false
		case c == '\\':
			i++
			if i < len(inner) && (inner[i] < 0x20 || inner[i] == 0x7f) {
				return false
			}
		}
	}
	return true
}

// ParseUint parses a plain decimal number (digits only) and checks
// min <= n <= max.
func ParseUint(path, s string, minV, maxV uint64) (uint64, Errors) {
	if minV > maxV {
		return 0, fieldErr(path, CodeOutOfRange, "invalid range: minimum exceeds maximum")
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, fieldErr(path, CodeInvalidUint, "must be a non-negative decimal number")
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fieldErr(path, CodeInvalidUint, "must be a non-negative decimal number")
	}
	if n < minV || n > maxV {
		return 0, fieldErr(path, CodeOutOfRange,
			"must be between "+strconv.FormatUint(minV, 10)+" and "+strconv.FormatUint(maxV, 10))
	}
	return n, nil
}

// ParseHardware validates a hardware type and address the way import does,
// through the catalogue's grammars: the type is ethernet, token-ring, fddi
// or infiniband (any case; the unknown-<n> form import also reads is not
// offered), the address is 1 to 16 colon-separated hex octets. Errors are at
// path+".type" and path+".address". The result carries the type in lower
// case.
func ParseHardware(path, typ, addr string) (model.MAC, Errors) {
	tok := func(s string) []lexer.Token { return []lexer.Token{{Kind: lexer.Word, Text: s}} }
	var errs Errors
	lt := strings.ToLower(typ)
	if catalogue.HardwareType()(tok(lt)) != nil || strings.HasPrefix(lt, "unknown-") {
		errs = append(errs, fieldErr(path+".type", CodeInvalidHardware,
			"hardware type must be ethernet, token-ring, fddi or infiniband")...)
	}
	var data model.HexData
	if catalogue.MAC()(tok(addr)) != nil || data.UnmarshalText([]byte(addr)) != nil {
		errs = append(errs, fieldErr(path+".address", CodeInvalidMAC,
			"hardware address must be 1 to 16 hex octets separated by colons")...)
	}
	if len(errs) > 0 {
		return model.MAC{}, errs
	}
	return model.MAC{Type: lt, Addr: data}, nil
}
