package catalogue

import (
	"sort"
	"strings"
	"sync"
)

// OptionSpace is one dhcpd option space (a "universe" in ISC's source): the
// widths of its option code and length fields on the wire, and where ISC
// defines it.
type OptionSpace struct {
	Name        string
	CodeWidth   int    // tag_size: bytes in an option code
	LengthWidth int    // length_size: bytes in an option length
	Unsupported string // non-empty: refused, with this reason
	Source      string // file:line of the space's setup in ISC DHCP 4.4.3-P1
}

// Option is one built-in option of a space. Format is the dhcpd format string
// verbatim (for example "IA" for a list of addresses).
type Option struct {
	Space, Name string
	Code        int
	Format      string
	Meaning     string
	Source      string // file:line of the row in ISC DHCP 4.4.3-P1
	NoEffect    Scope  // scopes where dhcpd accepts the option but ignores it
	Unsupported string // non-empty: refused, with this reason
}

const reasonV6Space = "DHCPv6 option space; Mooring manages DHCPv4 only"

// builtinSpaces lists the option spaces dhcpd sets up at startup
// (initialize_common_option_spaces in common/tables.c and
// initialize_server_option_spaces in server/stables.c). The widths are the
// tag_size and length_size assignments of each space.
var builtinSpaces = []*OptionSpace{
	{Name: "dhcp", CodeWidth: 1, LengthWidth: 1, Source: "common/tables.c:1096"},
	{Name: "agent", CodeWidth: 1, LengthWidth: 1, Source: "server/stables.c:460"},
	{Name: "server", CodeWidth: 4, LengthWidth: 1, Source: "server/stables.c:504"},
	{Name: "nwip", CodeWidth: 1, LengthWidth: 1, Source: "common/tables.c:1137"},
	{Name: "fqdn", CodeWidth: 1, LengthWidth: 1, Source: "common/tables.c:1183"},
	{Name: "vendor-class", CodeWidth: 4, LengthWidth: 1, Source: "common/tables.c:1231"},
	{Name: "vendor", CodeWidth: 4, LengthWidth: 1, Source: "common/tables.c:1278"},
	{Name: "isc", CodeWidth: 2, LengthWidth: 2, Source: "common/tables.c:1325"},
	{Name: "vsio", CodeWidth: 4, LengthWidth: 0, Source: "common/tables.c:1412"},
	{Name: "dhcp6", CodeWidth: 2, LengthWidth: 2, Unsupported: reasonV6Space, Source: "common/tables.c:1371"},
	{Name: "isc6", CodeWidth: 4, LengthWidth: 0, Unsupported: reasonV6Space, Source: "common/tables.c:1453"},
}

var (
	optionsOnce  sync.Once
	optionsBy    map[string][]*Option // space -> options in code order
	optionByName map[string]*Option   // "space\x00name"
	optionByCode map[spaceCode]*Option
)

type spaceCode struct {
	space string
	code  int
}

// loadOptions builds the option tables on first use: the ISC rows from
// tableRows, and the server space from the parameter entries registered in
// parameters.go (names and source rows) plus serverRows (codes and formats),
// so the two cannot drift.
func loadOptions() {
	optionsBy = map[string][]*Option{}
	optionByName = map[string]*Option{}
	optionByCode = map[spaceCode]*Option{}
	add := func(o *Option) {
		optionsBy[o.Space] = append(optionsBy[o.Space], o)
		optionByName[o.Space+"\x00"+o.Name] = o
		optionByCode[spaceCode{o.Space, o.Code}] = o
	}
	for _, r := range tableRows {
		add(&Option{Space: r.space, Name: r.name, Code: r.code, Format: r.format, Source: r.source})
	}
	for _, e := range Entries() {
		if e.Kind != Parameter {
			continue
		}
		row, ok := serverRows[e.Keyword]
		if !ok {
			panic("catalogue: parameter " + e.Keyword + " has no server option row")
		}
		src, _, _ := strings.Cut(e.Source, ";")
		add(&Option{
			Space: "server", Name: e.Keyword, Code: row.code, Format: row.format,
			Meaning: e.Meaning, Source: src, Unsupported: e.Unsupported,
		})
	}
	for _, os := range optionsBy {
		sort.Slice(os, func(i, j int) bool { return os[i].Code < os[j].Code })
	}
}

// BuiltinSpaces returns the built-in option spaces: dhcp, agent, server, nwip,
// fqdn, vendor-class, vendor, isc and vsio, and dhcp6 and isc6, which are
// marked Unsupported.
func BuiltinSpaces() []*OptionSpace {
	return append([]*OptionSpace(nil), builtinSpaces...)
}

// BuiltinOptions returns the built-in options of space in code order, or nil
// for an unknown or unsupported space.
func BuiltinOptions(space string) []*Option {
	optionsOnce.Do(loadOptions)
	return append([]*Option(nil), optionsBy[space]...)
}

// BuiltinOption returns the built-in option called name in space.
func BuiltinOption(space, name string) (*Option, bool) {
	optionsOnce.Do(loadOptions)
	o, ok := optionByName[space+"\x00"+name]
	return o, ok
}

// BuiltinOptionByCode returns the built-in option with the given code in space.
func BuiltinOptionByCode(space string, code int) (*Option, bool) {
	optionsOnce.Do(loadOptions)
	o, ok := optionByCode[spaceCode{space, code}]
	return o, ok
}
