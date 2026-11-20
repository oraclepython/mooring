package model

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Value is a typed argument of a statement: a parameter value, an option
// field, a permit argument. Values compare by meaning, not by source text:
// Canonical gives the one rendering used for comparison and display, and
// Equal is true when two values of the same type have the same meaning.
type Value interface {
	// Canonical returns the canonical dhcpd.conf text of the value. A
	// Secret's canonical text is Redacted; render it with Reveal.
	Canonical() string
	// Equal reports whether v has the same type and meaning.
	Equal(v Value) bool
}

// canonEqual is Equal for values whose meaning is their canonical text.
func canonEqual[T Value](a T, b Value) bool {
	o, ok := b.(T)
	return ok && a.Canonical() == o.Canonical()
}

// Flag is an on/off parameter or a boolean option field ('f'). dhcpd reads
// on, off, true and false; the canonical form is on or off.
type Flag bool

// Canonical returns "on" or "off".
func (f Flag) Canonical() string {
	if f {
		return "on"
	}
	return "off"
}

// Equal reports whether v is the same Flag.
func (f Flag) Equal(v Value) bool { return canonEqual(f, v) }

// Integer is a signed or unsigned number of up to 32 bits (the width is the
// catalogue's or the option format's business).
type Integer int64

// Canonical returns the decimal value.
func (n Integer) Canonical() string { return strconv.FormatInt(int64(n), 10) }

// Equal reports whether v is the same Integer.
func (n Integer) Equal(v Value) bool { return canonEqual(n, v) }

// LeaseTime is a number of seconds or "infinite". dhcpd reads infinite as
// 0xffffffff, so the two are the same value.
type LeaseTime struct {
	Seconds  uint32
	Infinite bool
}

// Canonical returns "infinite" or the decimal seconds.
func (l LeaseTime) Canonical() string {
	if l.Infinite || l.Seconds == 0xffffffff {
		return "infinite"
	}
	return strconv.FormatUint(uint64(l.Seconds), 10)
}

// Equal reports whether v is the same LeaseTime.
func (l LeaseTime) Equal(v Value) bool { return canonEqual(l, v) }

// Text is a quoted string, held as its decoded bytes (escapes resolved). It
// may hold any bytes; JSON keeps invalid UTF-8 losslessly (see MarshalJSON).
type Text string

// Canonical returns the string quoted the way dhcpd's lexer reads it back:
// '"' and '\' escaped, \n \r \t named, other control bytes as \ooo octal,
// everything else (including bytes >= 0x80) as is.
func (t Text) Canonical() string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(t) {
		switch c := t[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Equal reports whether v is the same Text, byte for byte.
func (t Text) Equal(v Value) bool { o, ok := v.(Text); return ok && t == o }

// MarshalJSON encodes valid UTF-8 as a JSON string and anything else as
// {"bytes": "<base64>"}, so no byte is lost.
func (t Text) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(t)) {
		return json.Marshal(string(t))
	}
	return json.Marshal(map[string]string{"bytes": base64.StdEncoding.EncodeToString([]byte(t))})
}

// UnmarshalJSON decodes either form of MarshalJSON.
func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = Text(s)
		return nil
	}
	var o map[string]json.RawMessage
	var enc string
	if json.Unmarshal(b, &o) != nil || len(o) != 1 || json.Unmarshal(o["bytes"], &enc) != nil {
		return errInvalid
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return errInvalid
	}
	*t = Text(raw)
	return nil
}

// Identifier is a bare word whose case matters or is not dhcpd's to fold:
// a key name, an option space name, a TSIG algorithm.
type Identifier string

// Canonical returns the word as is.
func (i Identifier) Canonical() string { return string(i) }

// Equal reports whether v is the same Identifier.
func (i Identifier) Equal(v Value) bool { return canonEqual(i, v) }

// Enum is one keyword of a fixed set (ddns-update-style, log-facility, an
// 'N' option field). dhcpd's find_enumeration_value matches with strcmp
// (common/parse.c:71), so case matters: the catalogue accepts only the
// exact spelling, and Enum keeps it. (The flag value "ignore", which dhcpd
// reads case-insensitively, is imported in lower case.)
type Enum string

// Canonical returns the keyword as stored.
func (e Enum) Canonical() string { return string(e) }

// Equal reports whether v is the same keyword, byte for byte.
func (e Enum) Equal(v Value) bool { return canonEqual(e, v) }

// Addr is an IP address (IPv4 for every DHCPv4 statement).
type Addr struct {
	IP netip.Addr
}

// Canonical returns the address in its standard form.
func (a Addr) Canonical() string { return a.IP.String() }

// Equal reports whether v is the same address.
func (a Addr) Equal(v Value) bool { o, ok := v.(Addr); return ok && a.IP == o.IP }

// MarshalText encodes the address in its standard form.
func (a Addr) MarshalText() ([]byte, error) { return a.IP.MarshalText() }

// UnmarshalText decodes an address. The error does not repeat the input.
func (a *Addr) UnmarshalText(b []byte) error {
	if a.IP.UnmarshalText(b) != nil {
		return errInvalid
	}
	return nil
}

// HostName is a DNS name where dhcpd accepts an address or a host name
// (fixed-address, next-server, zone primary). DNS names compare
// case-insensitively; the canonical form is lower case. Render the stored
// spelling to keep the operator's case.
type HostName string

// Canonical returns the name in lower case.
func (h HostName) Canonical() string { return strings.ToLower(string(h)) }

// Equal reports whether v is the same name, ignoring case.
func (h HostName) Equal(v Value) bool { return canonEqual(h, v) }

// HexData is colon-separated hexadecimal data (uid, hba, 'X' fields,
// subclass data).
type HexData []byte

// Canonical returns two lower-case digits per byte, joined by colons.
func (h HexData) Canonical() string { return hexColon(h) }

// Equal reports whether v is the same bytes.
func (h HexData) Equal(v Value) bool { return canonEqual(h, v) }

// MarshalText encodes the canonical form.
func (h HexData) MarshalText() ([]byte, error) { return []byte(hexColon(h)), nil }

// UnmarshalText decodes colon-separated hex with one or two digits per
// byte. Empty data decodes as nil, the one form of no bytes.
func (h *HexData) UnmarshalText(b []byte) error {
	raw, err := parseHexColon(string(b))
	*h = raw
	return err
}

// MAC is a hardware type and address, as in "hardware ethernet 00:1a:...".
// It is the field of a Hardware item, never an argument in a list, so it
// has no JSON kind.
type MAC struct {
	Type string // ethernet, token-ring, fddi or infiniband; compared case-insensitively
	Addr HexData
}

// Canonical returns "<type> <hex address>" with the type in lower case.
func (m MAC) Canonical() string { return strings.ToLower(m.Type) + " " + hexColon(m.Addr) }

// Equal reports whether v is the same type and address.
func (m MAC) Equal(v Value) bool { return canonEqual(m, v) }

// DomainList is a list of domain names (option format 'D').
type DomainList []string

// Canonical returns the quoted names, as stored, joined by ", ". dhcpd
// stores the spelling it reads (the encoded labels keep their case), so
// Mooring keeps it too.
func (d DomainList) Canonical() string {
	q := make([]string, len(d))
	for i, s := range d {
		q[i] = Text(s).Canonical()
	}
	return strings.Join(q, ", ")
}

// Equal reports whether v is the same names in the same order, byte for byte.
func (d DomainList) Equal(v Value) bool { return canonEqual(d, v) }

// Date is a pool permit date ("allow after"): never, "epoch N", or
// "W YYYY/MM/DD HH:MM:SS" in UTC (dhcpd ignores W, the weekday).
type Date struct {
	Never bool
	Epoch bool  // written as "epoch N"
	Unix  int64 // seconds since 1970-01-01 UTC
}

// Canonical returns the date as written: never, epoch N, or the weekday
// form computed from Unix.
func (d Date) Canonical() string {
	switch {
	case d.Never:
		return "never"
	case d.Epoch:
		return "epoch " + strconv.FormatInt(d.Unix, 10)
	}
	t := time.Unix(d.Unix, 0).UTC()
	return strconv.Itoa(int(t.Weekday())) + " " + t.Format("2006/01/02 15:04:05")
}

// Equal reports whether v is the same instant (the spelling does not count).
func (d Date) Equal(v Value) bool {
	o, ok := v.(Date)
	return ok && d.Never == o.Never && (d.Never || d.Unix == o.Unix)
}

// Redacted replaces a secret wherever it is shown.
const Redacted = "[REDACTED]"

// Secret is a base64 TSIG secret. It is stored as is (the model JSON is the
// storage format) but never shown: String, GoString and Canonical return
// Redacted, and Model.Masked and MarshalItemMasked replace it. Only the renderer calls Reveal.
type Secret string

// Canonical returns Redacted; comparison uses Equal, rendering uses Reveal.
func (s Secret) Canonical() string { return Redacted }

// Equal reports whether v is the same secret.
func (s Secret) Equal(v Value) bool { o, ok := v.(Secret); return ok && s == o }

// Reveal returns the secret text for rendering dhcpd.conf.
func (s Secret) Reveal() string { return string(s) }

// String returns Redacted.
func (s Secret) String() string { return Redacted }

// GoString returns Redacted.
func (s Secret) GoString() string { return Redacted }

var errInvalid = errors.New("invalid value")

func hexColon(b []byte) string {
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = hex.EncodeToString([]byte{c})
	}
	return strings.Join(parts, ":")
}

func parseHexColon(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ":")
	out := make([]byte, len(parts))
	for i, p := range parts {
		if len(p) == 0 || len(p) > 2 {
			return nil, errInvalid
		}
		n, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return nil, errInvalid
		}
		out[i] = byte(n)
	}
	return out, nil
}
