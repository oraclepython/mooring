package catalogue

import (
	"errors"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Format-string compiler. A dhcpd option format string (the fourth column of
// the option tables, documented in the comment at the top of common/tables.c)
// is read by parse_option_data (common/parse.c:4774) one letter at a time, each
// letter handing the next tokens to parse_option_token (common/parse.c:4940).
// FormatGrammar turns the string into a Grammar over the value's tokens.

var (
	errFormat    = errors.New("unsupported option format")
	errFormatEnc = errors.New("unknown encapsulated option space")
)

// enumTables are the enumerations a 'N<name>.' format can name, from
// server/stables.c (the tables behind find_enumeration_value,
// common/parse.c:58); the values are those of the server parameters that use
// the same tables.
var enumTables = map[string][]string{
	"ddns-styles":         ddnsStyles,        // server/stables.c:363
	"syslog-facilities":   syslogFacilities,  // server/stables.c:448
	"prefix_length_modes": prefixLengthModes, // server/stables.c:378
	"ldap-methods":        ldapMethods,       // server/stables.c:306
	"ldap-ssl-usage":      ldapSSLUsage,      // server/stables.c:321
	"ldap-tls-reqcert":    ldapTLSReqcert,    // server/stables.c:335
	"ldap-tls-crlcheck":   ldapTLSCRLCheck,   // server/stables.c:347
}

// fmtElem is one element of a compiled format: a grammar over a contiguous run
// of tokens, and whether the value may be left out.
type fmtElem struct {
	g   Grammar
	opt bool
}

// FormatGrammar compiles a dhcpd option format string to a Grammar for the
// option's value tokens (without the keyword and ";"). spaces reports whether an
// option space exists; it is consulted for 'E<space>.'.
//
// Letters (each cites parse_option_token in common/parse.c):
//
//	U identifier (:4960)          E<space>. encapsulation, as X (:4977-5011)
//	X hex octets or string (:4986) D[c] list of quoted domain names (:5012)
//	d domain name (:5033)         t string or identifier (:5042)
//	k key name (:5062)            N<enum>. enumeration value (:5088)
//	I IPv4 or host name (:5114)   6 IPv6 address (:5127)
//	T lease time (:5136)          L, l unsigned, signed 32-bit (:5145)
//	S, s 16-bit (:5156)           B, b 8-bit (:5167)
//	f boolean (:5178)             Z zero-length, no value (:5212)
//
// The signed letters accept positive values up to the unsigned maximum, as
// convert_num does (common/parse.c:805-870, max computed per sign).
//
// Modifiers (parse_option_data, common/parse.c:4774-4860): 'a' repeats the
// element before it as a comma-separated list of at least one; 'A' does the same
// for the whole format before it; 'o' (or the letter after which it stands)
// makes the element optional. 'a' and 'A' are accepted only at the end of the
// format. Any other letter is an error.
func FormatGrammar(format string, spaces func(string) bool) (Grammar, error) {
	var elems []fmtElem
	arrayAll := false
	for i := 0; i < len(format); i++ {
		c := format[i]
		switch c {
		case 'a': // common/parse.c:4795-4797, 4850-4858
			if i != len(format)-1 || len(elems) == 0 {
				return nil, errFormat
			}
			last := &elems[len(elems)-1]
			last.g = List(last.g)
			continue
		case 'A': // common/parse.c:4793-4794, 4846-4849
			if i != len(format)-1 || len(elems) == 0 {
				return nil, errFormat
			}
			arrayAll = true
			continue
		case 'o': // common/parse.c:4806-4810, 4812-4826
			if len(elems) == 0 {
				return nil, errFormat
			}
			elems[len(elems)-1].opt = true
			continue
		}
		var g Grammar
		switch c {
		case 'U':
			g = Identifier()
		case 'E', 'N':
			// "E<space>." (common/parse.c:4977-4985): the space name runs to the
			// dot. dhcpd reads the value as X, so a config value is colon-hex
			// or a string; sub-options are set with their own statements.
			// "N<enum>." (common/parse.c:5088-5113).
			j := strings.IndexByte(format[i:], '.')
			if j < 0 {
				return nil, errFormat
			}
			name := format[i+1 : i+j]
			i += j
			if c == 'N' {
				vals, ok := enumTables[name]
				if !ok {
					return nil, errFormat
				}
				g = Enum(vals...)
			} else {
				if name != "" && !spaces(name) {
					return nil, errFormatEnc
				}
				g = Hex()
			}
		case 'X':
			g = Hex()
		case 'D':
			if i+1 < len(format) && format[i+1] == 'c' { // common/parse.c:5013-5020
				i++
			}
			g = domainList()
		case 'd':
			g = Domain()
		case 't':
			g = Text()
		case 'k':
			g = KeyName()
		case 'I':
			g = IPv4OrHost()
		case '6':
			g = IPv6()
		case 'T':
			g = LeaseTime()
		case 'L':
			g = Uint(32)
		case 'l':
			g = Int(32)
		case 'S':
			g = Uint(16)
		case 's':
			g = Int(16)
		case 'B':
			g = Uint(8)
		case 'b':
			g = Int(8)
		case 'f':
			g = Flag()
		case 'Z':
			g = None()
		default:
			return nil, errFormat
		}
		elems = append(elems, fmtElem{g: g})
	}
	gs := make([]Grammar, len(elems))
	for i, e := range elems {
		gs[i] = e.g
		if e.opt {
			gs[i] = Opt(e.g)
		}
	}
	seq := Seq(gs...)
	if len(gs) == 0 {
		seq = None()
	}
	if arrayAll {
		return List(seq), nil
	}
	return seq, nil
}

// domainList mirrors format 'D' (and 'Dc', which only changes the wire encoding)
// in parse_option_token via parse_domain_list (common/parse.c:5650): one or
// more quoted strings separated by commas, each an acceptable domain name for
// MRns_name_pton (non-empty labels of at most 63 bytes, at most 255 in total, an
// optional trailing dot).
func domainList() Grammar {
	return List(one(errDomain, func(t lexer.Token) bool {
		if t.Kind != lexer.String || len(t.Text) < 2 {
			return false
		}
		s := strings.TrimSuffix(t.Text[1:len(t.Text)-1], ".")
		if len(s) > 255 {
			return false
		}
		if s == "" {
			return true
		}
		for _, l := range strings.Split(s, ".") {
			if l == "" || len(l) > 63 {
				return false
			}
		}
		return true
	}))
}
