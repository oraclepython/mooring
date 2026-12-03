package lexer

import "strconv"

// DecodeString decodes a quoted String token the way dhcpd's read_string
// does (C:520-640): \t \r \n \b, \NNN octal with a first digit 0-3, \xHH,
// and any other escaped character is itself. tok includes the surrounding
// quotes; ok is false for a malformed escape or a trailing backslash.
func DecodeString(tok string) ([]byte, bool) {
	s := tok[1 : len(tok)-1]
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		i++
		if i >= len(s) {
			return nil, false
		}
		switch c = s[i]; c {
		case 't':
			out = append(out, '\t')
		case 'r':
			out = append(out, '\r')
		case 'n':
			out = append(out, '\n')
		case 'b':
			out = append(out, '\b')
		case '0', '1', '2', '3':
			if i+2 >= len(s) {
				return nil, false
			}
			v := int(c - '0')
			for _, d := range []byte{s[i+1], s[i+2]} {
				if d < '0' || d > '7' {
					return nil, false
				}
				v = v*8 + int(d-'0')
			}
			i += 2
			out = append(out, byte(v))
		case 'x':
			if i+2 >= len(s) {
				return nil, false
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil || !isHex(s[i+1]) || !isHex(s[i+2]) {
				return nil, false
			}
			i += 2
			out = append(out, byte(v))
		default:
			out = append(out, c)
		}
	}
	return out, true
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
