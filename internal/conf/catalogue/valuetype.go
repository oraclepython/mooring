package catalogue

import "strings"

// Value type kinds.
const (
	KindNone       = "none"
	KindFlag       = "flag"
	KindUint       = "uint"
	KindInt        = "int"
	KindText       = "text"
	KindIdentifier = "identifier"
	KindKeyName    = "key-name"
	KindHex        = "hex"
	KindIPv4       = "ipv4"
	KindIPv6       = "ipv6"
	KindIPv4OrHost = "ipv4-or-host"
	KindDomain     = "domain"
	KindDomainList = "domain-list"
	KindDuration   = "duration"
	KindEnum       = "enum"
	KindList       = "list"
	KindRecord     = "record"
)

// ValueType describes the value a parameter or option takes, for building
// typed inputs. Kind is one of the Kind* constants.
type ValueType struct {
	Kind     string     `json:"kind"`
	Bits     int        `json:"bits,omitempty"`     // uint, int
	Enum     []string   `json:"enum,omitempty"`     // enum
	Infinite bool       `json:"infinite,omitempty"` // duration: the word infinite is accepted
	Of       *ValueType `json:"of,omitempty"`       // list: the element type
	Format   string     `json:"format,omitempty"`   // record: the dhcpd format string, or "date"
}

// typedArg pairs an argument grammar with its value type.
type typedArg struct {
	g Grammar
	v ValueType
}

func tFlag() typedArg { return typedArg{Flag(), ValueType{Kind: KindFlag}} }
func tLeaseTime() typedArg {
	return typedArg{LeaseTime(), ValueType{Kind: KindDuration, Infinite: true}}
}

// tLeaseTimeAs is the lease-time grammar with another value type, for a
// parameter that reads like a duration but is not one.
func tLeaseTimeAs(v ValueType) typedArg { return typedArg{LeaseTime(), v} }
func tText() typedArg                   { return typedArg{Text(), ValueType{Kind: KindText}} }
func tUint(bits int) typedArg {
	return typedArg{Uint(bits), ValueType{Kind: KindUint, Bits: bits}}
}
func tEnum(vals ...string) typedArg {
	return typedArg{Enum(vals...), ValueType{Kind: KindEnum, Enum: append([]string(nil), vals...)}}
}
func tIdentifier() typedArg { return typedArg{Identifier(), ValueType{Kind: KindIdentifier}} }
func tKeyName() typedArg    { return typedArg{KeyName(), ValueType{Kind: KindKeyName}} }
func tIPv4OrHost() typedArg { return typedArg{IPv4OrHost(), ValueType{Kind: KindIPv4OrHost}} }
func tIPv6() typedArg       { return typedArg{IPv6(), ValueType{Kind: KindIPv6}} }

// OptionType maps a dhcpd option format string (Option.Format) to its value
// type.
func OptionType(format string) ValueType {
	if v, ok := elementType(format); ok {
		return v
	}
	if strings.HasPrefix(format, "N") && strings.HasSuffix(format, ".") && len(format) > 2 {
		var vals []string
		switch format[1 : len(format)-1] {
		case "ddns-styles":
			vals = ddnsStyles
		case "syslog-facilities":
			vals = syslogFacilities
		}
		if vals != nil {
			return ValueType{Kind: KindEnum, Enum: append([]string(nil), vals...)}
		}
	}
	if len(format) == 2 && (format[1] == 'A' || format[1] == 'a') {
		if el, ok := elementType(format[:1]); ok && el.Kind != KindRecord && el.Kind != KindList {
			return ValueType{Kind: KindList, Of: &el}
		}
	}
	return ValueType{Kind: KindRecord, Format: format}
}

// elementType maps a single format code, or the two-letter "Dc", to a type.
func elementType(f string) (ValueType, bool) {
	switch f {
	case "", "Z":
		return ValueType{Kind: KindNone}, true
	case "f":
		return ValueType{Kind: KindFlag}, true
	case "t":
		return ValueType{Kind: KindText}, true
	case "d":
		return ValueType{Kind: KindDomain}, true
	case "D", "Dc":
		return ValueType{Kind: KindDomainList}, true
	case "X":
		return ValueType{Kind: KindHex}, true
	case "I":
		return ValueType{Kind: KindIPv4}, true
	case "T":
		return ValueType{Kind: KindDuration, Infinite: true}, true
	case "k":
		return ValueType{Kind: KindKeyName}, true
	case "U":
		return ValueType{Kind: KindIdentifier}, true
	case "B":
		return ValueType{Kind: KindUint, Bits: 8}, true
	case "S":
		return ValueType{Kind: KindUint, Bits: 16}, true
	case "L":
		return ValueType{Kind: KindUint, Bits: 32}, true
	case "b":
		return ValueType{Kind: KindInt, Bits: 8}, true
	case "s":
		return ValueType{Kind: KindInt, Bits: 16}, true
	case "l":
		return ValueType{Kind: KindInt, Bits: 32}, true
	}
	return ValueType{}, false
}
