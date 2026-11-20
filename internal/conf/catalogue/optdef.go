package catalogue

import (
	"errors"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Fixed errors for option and option-space definitions; none carries input text.
var (
	errDefName       = errors.New("expecting an option name, optionally space.name")
	errDefCode       = errors.New("expecting \"code\" and an option code number")
	errDefCodeRange  = errors.New("option code is outside the range of the option space's code width")
	errDefEquals     = errors.New("expecting \"=\" after the option code")
	errDefOf         = errors.New("expecting \"of\" after \"array\"")
	errDefNestArray  = errors.New("arrays may not be nested")
	errDefInRecArray = errors.New("only a uniform array is allowed inside a record")
	errDefNumber     = errors.New("expecting a bit width number")
	errDefPrecision  = errors.New("bit precision is not supported; use 8, 16 or 32")
	errDefInteger    = errors.New("expecting the \"integer\" keyword")
	errDefTextArray  = errors.New("arrays of this type are not supported")
	errDefZeroArray  = errors.New("an array is incompatible with zerolen")
	errDefEncapName  = errors.New("expecting an option space name after \"encapsulate\"")
	errDefEncapLast  = errors.New("encapsulate must always be the last item")
	errDefEncapArray = errors.New("arrays of encapsulations are not supported")
	errDefType       = errors.New("unknown option data type")
	errDefLast       = errors.New("text, string, domain-name and domain-list must be at the end of a record")
	errDefBrace      = errors.New("expecting \",\" or \"}\" in the record")
	errDefTrailing   = errors.New("unexpected tokens after the option definition")
	errDefEnd        = errors.New("option definition ends early")

	errSpaceName   = errors.New("expecting \"space\" and an option space name")
	errSpaceWidth  = errors.New("expecting \"width\" and a number after \"code\" or \"length\"")
	errSpaceCode   = errors.New("invalid code width; expecting 1, 2 or 4")
	errSpaceLength = errors.New("invalid length width; expecting 1 or 2")
	errSpaceHash   = errors.New("expecting \"size\" and a hash size from 0 to 2147483647")
	errSpaceToken  = errors.New("unexpected token in the option space declaration")
)

// isDefWord reports whether t can be a dhcpd identifier: a Word that is not a
// plain decimal number (is_identifier in includes/dhctoken.h:383 excludes NUMBER).
func isDefWord(t lexer.Token) bool {
	if t.Kind != lexer.Word || t.Text == "" {
		return false
	}
	_, err := strconv.ParseUint(t.Text, 10, 64)
	return err != nil
}

// kw reports whether t is the keyword k; dhcpd keywords are case-insensitive.
func kw(t lexer.Token, k string) bool {
	return t.Kind == lexer.Word && strings.EqualFold(t.Text, k)
}

// defParser walks the tokens of a definition.
type defParser struct {
	ts []lexer.Token
	i  int
}

func (p *defParser) next() (lexer.Token, bool) {
	if p.i >= len(p.ts) {
		return lexer.Token{}, false
	}
	t := p.ts[p.i]
	p.i++
	return t, true
}

// codeMax returns the largest option code a space with the given code width can
// hold (tag_size 1, 2 or 4 bytes: getUChar, getUShort, getULong).
func codeMax(width int) int {
	switch width {
	case 1:
		return 0xFF
	case 2:
		return 0xFFFF
	}
	return 0xFFFFFFFF
}

// ParseOptionDefinition parses the tokens after "option" of
// "[space.]name code N = TYPE" (no ";"). It returns the space ("dhcp" when the
// name has no prefix), the name, the code and the dhcpd format string that TYPE
// compiles to, following parse_option_code_definition (common/parse.c:1537-1739)
// and the name split of parse_option_name (:1173-1218).
//
// dhcpd itself does not range-check the code (it uses atoi at :1558); Mooring
// rejects a code beyond the code width of the space (:1332-1346 and tag_size
// get_tag/store_tag at :1458-1470), when the space is a built-in one.
// Registry.Define checks the width for every space.
func ParseOptionDefinition(words []lexer.Token) (space, name string, code int, format string, err error) {
	p := &defParser{ts: words}
	t, ok := p.next()
	if !ok || !isDefWord(t) {
		return "", "", 0, "", errDefName
	}
	space, name = "dhcp", t.Text
	if s, n, dotted := strings.Cut(t.Text, "."); dotted {
		if s == "" || n == "" || strings.Contains(n, ".") {
			return "", "", 0, "", errDefName
		}
		space, name = s, n
	}
	if t, ok = p.next(); !ok || !kw(t, "code") {
		return "", "", 0, "", errDefCode
	}
	if t, ok = p.next(); !ok || t.Kind != lexer.Word {
		return "", "", 0, "", errDefCode
	}
	n, perr := strconv.ParseUint(t.Text, 10, 32)
	if perr != nil {
		return "", "", 0, "", errDefCode
	}
	code = int(n)
	for _, s := range builtinSpaces {
		if s.Name == space && code > codeMax(s.CodeWidth) {
			return "", "", 0, "", errDefCodeRange
		}
	}
	if t, ok = p.next(); !ok || t.Kind != lexer.Equals {
		return "", "", 0, "", errDefEquals
	}
	format, err = p.typeSpec()
	if err != nil {
		return "", "", 0, "", err
	}
	if p.i != len(p.ts) {
		return "", "", 0, "", errDefTrailing
	}
	return space, name, code, format, nil
}

// typeSpec compiles the TYPE part to a format string, mirroring the loop at
// common/parse.c:1572-1739. arrayp keeps dhcpd's meaning: 0 none, 1 an array of
// the whole definition (or of a record), recordp+1 an array inside a record.
func (p *defParser) typeSpec() (string, error) {
	var buf []byte
	arrayp, recordp := 0, 0
	t, ok := p.next()
	if !ok {
		return "", errDefEnd
	}
	if kw(t, "array") { // :1574-1584
		if t, ok = p.next(); !ok || !kw(t, "of") {
			return "", errDefOf
		}
		arrayp = 1
		if t, ok = p.next(); !ok {
			return "", errDefEnd
		}
	}
	if t.Kind == lexer.LBrace { // :1586-1589
		recordp = 1
		if t, ok = p.next(); !ok {
			return "", errDefEnd
		}
	}
	encap := false
	for {
		if encap { // :1594-1599
			return "", errDefEncapLast
		}
		if kw(t, "array") { // :1601-1620
			if arrayp != 0 {
				return "", errDefNestArray
			}
			if t, ok = p.next(); !ok || !kw(t, "of") {
				return "", errDefOf
			}
			arrayp = recordp + 1
			if t, ok = p.next(); !ok {
				return "", errDefEnd
			}
			if recordp != 0 && t.Kind == lexer.LBrace {
				return "", errDefInRecArray
			}
			continue
		}
		var typ byte
		last := false // no_more_in_record, :1621-1707
		switch {
		case kw(t, "boolean"):
			typ = 'f'
		case kw(t, "integer"), kw(t, "signed"), kw(t, "unsigned"):
			signed := !kw(t, "unsigned")
			if !kw(t, "integer") { // signed/unsigned integer (:1648-1659)
				if t, ok = p.next(); !ok || !kw(t, "integer") {
					return "", errDefInteger
				}
			}
			if t, ok = p.next(); !ok || t.Kind != lexer.Word {
				return "", errDefNumber
			}
			bits, perr := strconv.Atoi(t.Text)
			if perr != nil {
				return "", errDefNumber
			}
			switch {
			case bits == 8 && signed:
				typ = 'b'
			case bits == 8:
				typ = 'B'
			case bits == 16 && signed:
				typ = 's'
			case bits == 16:
				typ = 'S'
			case bits == 32 && signed:
				typ = 'l'
			case bits == 32:
				typ = 'L'
			default:
				return "", errDefPrecision
			}
		case kw(t, "ip-address"):
			typ = 'I'
		case kw(t, "ip6-address"):
			typ = '6'
		case kw(t, "domain-name"):
			typ, last = 'd', true
		case kw(t, "domain-list"): // :1668-1678
			typ, last = 'D', true
			if n, more := p.peek(); more && kw(n, "compressed") {
				p.i++
				buf = append(buf, 'D')
				typ = 'c'
			}
		case kw(t, "text"):
			typ, last = 't', true
		case kw(t, "string"):
			typ, last = 'X', true
		case kw(t, "encapsulate"): // :1686-1706
			if t, ok = p.next(); !ok || !isDefWord(t) {
				return "", errDefEncapName
			}
			buf = append(buf, 'E')
			buf = append(buf, t.Text...)
			typ, encap = '.', true
		case kw(t, "zerolen"):
			typ, last = 'Z', true
			if arrayp != 0 {
				return "", errDefZeroArray
			}
		default:
			return "", errDefType
		}
		if last && arrayp != 0 && typ != 'Z' { // :1679-1689 no_arrays
			return "", errDefTextArray
		}
		buf = append(buf, typ)
		if recordp == 0 {
			break
		}
		t, ok = p.next()
		if !ok {
			return "", errDefEnd
		}
		if arrayp > recordp { // :1735-1744
			arrayp = 0
			buf = append(buf, 'a')
		}
		if t.Kind == lexer.Comma {
			if last {
				return "", errDefLast
			}
			if t, ok = p.next(); !ok {
				return "", errDefEnd
			}
			continue
		}
		if t.Kind != lexer.RBrace {
			return "", errDefBrace
		}
		break
	}
	if encap && arrayp != 0 {
		return "", errDefEncapArray
	}
	if arrayp != 0 { // :1768-1770
		if arrayp > recordp {
			buf = append(buf, 'a')
		} else {
			buf = append(buf, 'A')
		}
	}
	return string(buf), nil
}

func (p *defParser) peek() (lexer.Token, bool) {
	if p.i >= len(p.ts) {
		return lexer.Token{}, false
	}
	return p.ts[p.i], true
}

// ParseOptionSpace parses the tokens after "option" of
// "space NAME [code width N] [length width N] [hash size N]" (no ";"), as
// parse_option_space_decl does (common/parse.c:1314-1427). Widths default to 1;
// the code width must be 1, 2 or 4 (:1347-1362) and the length width 1 or 2
// (:1380-1384). dhcpd only warns on an unexpected token (:1408) and still
// creates the space; Mooring rejects it. The hash size is checked (:1397) but
// not kept. Source is left empty: the space is user-defined.
func ParseOptionSpace(words []lexer.Token) (*OptionSpace, error) {
	if len(words) < 2 || !kw(words[0], "space") || !isDefWord(words[1]) {
		return nil, errSpaceName
	}
	s := &OptionSpace{Name: words[1].Text, CodeWidth: 1, LengthWidth: 1}
	num := func(i int) (int, bool) {
		if i >= len(words) || words[i].Kind != lexer.Word {
			return 0, false
		}
		n, err := strconv.ParseUint(words[i].Text, 10, 32)
		return int(n), err == nil
	}
	for i := 2; i < len(words); {
		switch {
		case kw(words[i], "code") || kw(words[i], "length"):
			isCode := kw(words[i], "code")
			if i+1 >= len(words) || !kw(words[i+1], "width") {
				return nil, errSpaceWidth
			}
			n, ok := num(i + 2)
			if !ok {
				return nil, errSpaceWidth
			}
			if isCode {
				if n != 1 && n != 2 && n != 4 {
					return nil, errSpaceCode
				}
				s.CodeWidth = n
			} else {
				if n != 1 && n != 2 {
					return nil, errSpaceLength
				}
				s.LengthWidth = n
			}
			i += 3
		case kw(words[i], "hash"):
			if i+1 >= len(words) || !kw(words[i+1], "size") {
				return nil, errSpaceHash
			}
			if n, ok := num(i + 2); !ok || n > 0x7FFFFFFF {
				return nil, errSpaceHash
			}
			i += 3
		default:
			return nil, errSpaceToken
		}
	}
	return s, nil
}
