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
		o := &Option{Space: r.space, Name: r.name, Code: r.code, Format: r.format, Source: r.source}
		if n, ok := optionNotes[r.space+"\x00"+r.name]; ok {
			o.Meaning, o.NoEffect = n.meaning, n.noEffect
			o.Source += "; " + n.source
		}
		add(o)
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

// optionNote annotates a generated option row with what the server does to a
// configured value: its Meaning, the scopes where it has no effect, and the
// ISC DHCP 4.4.3-P1 code sites that prove it (appended to the row's Source).
type optionNote struct {
	meaning  string
	noEffect Scope
	source   string
}

// optionNotes holds the no-effect analysis of the options that server/dhcp.c,
// server/bootp.c or server/dhcpleasequery.c set, delete or overwrite.
//
// The rule: a configured value has no effect when dhcpd replaces or deletes
// it in every reply it sends to a DHCP client, which are ack_lease (DHCPOFFER
// and DHCPACK), dhcpinform (DHCPACK) and nak_lease (DHCPNAK, which starts
// from an empty option state, server/dhcp.c:1796, so no configured option
// reaches it). save_option replaces an existing value
// (save_hashed_option, common/options.c:2792-2843). A value dhcpd only fills in when it is
// absent, or keeps when it passes a check, has effect.
//
// BOOTP replies (bootp() runs only for a packet without option 53,
// common/options.c:4065-4069) go through ack_lease with offer 0
// (server/bootp.c:147), which skips the overwrite block at
// server/dhcp.c:3325, or through server/bootp.c:256. Both send every
// configured option (no request list, common/options.c:730-790). That
// residue does not count as effect for the DHCP-protocol options 51 and 53:
// a BOOTP client has no lease and no DHCP message type.
var optionNotes = map[string]optionNote{
	"dhcp\x00dhcp-message-type": {
		meaning: "DHCP message type; dhcpd always sets it itself: DHCPOFFER/DHCPACK " +
			"(ack_lease), DHCPACK (dhcpinform), DHCPNAK (nak_lease), leasequery replies. " +
			"A configured value reaches only BOOTP replies, where it does not belong",
		noEffect: AllDeclScopes,
		source: "server/dhcp.c:3326 (ack_lease); server/dhcp.c:1527 (dhcpinform); " +
			"server/dhcp.c:1814 (nak_lease); server/dhcpleasequery.c:599",
	},
	"dhcp\x00dhcp-lease-time": {
		meaning: "lease time; dhcpd always sets it from default-lease-time / max-lease-time " +
			"/ min-lease-time in DHCPOFFER/DHCPACK and deletes it from DHCPINFORM replies. " +
			"A configured value reaches only BOOTP replies and leasequery " +
			"DHCPLEASEUNKNOWN replies to relays",
		noEffect: AllDeclScopes,
		source:   "server/dhcp.c:3349 (ack_lease); server/dhcp.c:1635 (dhcpinform); server/dhcpleasequery.c:488",
	},
	"dhcp\x00dhcp-renewal-time": {
		meaning: "renewal (T1) time; sent in DHCPOFFER/DHCPACK when below the rebinding " +
			"and lease times, dropped otherwise; deleted from DHCPINFORM replies",
		source: "server/dhcp.c:3386-3392 (ack_lease); server/dhcp.c:1636 (dhcpinform)",
	},
	"dhcp\x00dhcp-rebinding-time": {
		meaning: "rebinding (T2) time; sent in DHCPOFFER/DHCPACK when below the lease " +
			"time, dropped otherwise; deleted from DHCPINFORM replies",
		source: "server/dhcp.c:3369-3378 (ack_lease); server/dhcp.c:1637 (dhcpinform)",
	},
	"dhcp\x00subnet-mask": {
		meaning: "subnet mask; dhcpd fills it in from the subnet declaration only when none is configured",
		source:  "server/dhcp.c:3426 (ack_lease); server/dhcp.c:1544 (dhcpinform); server/bootp.c:228",
	},
	"dhcp\x00routers": {
		meaning: "default routers; with use-lease-addr-for-default-route dhcpd fills in " +
			"the leased address only when none is configured",
		source: "server/dhcp.c:3497-3500 (ack_lease)",
	},
	"dhcp\x00host-name": {
		meaning: "client host name; dhcpd fills it in (use-host-decl-name, get-lease-hostnames) " +
			"only when none is configured",
		source: "server/dhcp.c:5683 (use_host_decl_name); server/dhcp.c:3454-3457 (ack_lease)",
	},
	"dhcp\x00dhcp-server-identifier": {
		meaning: "server identifier; a configured value is used as the server address " +
			"and sent; dhcpd falls back to the interface address only when none is configured",
		source: "server/dhcp.c:5447-5490 (get_server_source_address)",
	},
	"dhcp\x00dhcp-parameter-request-list": {
		meaning: "parameter request list; a configured value replaces the client's list " +
			"for choosing and ordering the options sent (DHCPOFFER/DHCPACK, DHCPINFORM, " +
			"leasequery); BOOTP replies from server/bootp.c ignore it",
		source: "server/dhcp.c:3549-3553 (ack_lease); server/dhcp.c:1594-1602 (dhcpinform); " +
			"server/dhcpleasequery.c:624; server/bootp.c:256",
	},
	"dhcp\x00dhcp-client-identifier": {
		meaning: "client identifier; in a host declaration it is the host's match key " +
			"(host lookup by client identifier, not conditional); elsewhere it is sent " +
			"when requested; with echo-client-id dhcpd replaces it with the client's own",
		source: "server/mdb.c:123-140 (find_uid_statement); server/dhcp.c:2027-2075 (echo_client_id)",
	},
	"dhcp\x00dhcp-max-message-size": {
		meaning: "maximum reply size; a configured value is used when the client sends none",
		source:  "server/dhcp.c:3285-3297 (ack_lease)",
	},
	"dhcp\x00dhcp-message": {
		meaning: "server message text; never overwritten in DHCPOFFER/DHCPACK/DHCPINFORM, " +
			"so a configured value is sent; DHCPNAK carries dhcpd's own text",
		source: "common/options.c:668 (priority list); server/dhcp.c:1838 (nak_lease)",
	},
	"dhcp\x00dhcp-requested-address": {
		meaning: "client's requested address (a client option); dhcpd never overwrites " +
			"or deletes a configured value, so it is sent in replies",
		source: "common/options.c:669 (priority list)",
	},
	"dhcp\x00dhcp-option-overload": {
		meaning: "option overload flag; dhcpd writes its own after the stored options " +
			"when it overloads, and does not remove a configured value, which is then " +
			"sent as well",
		source: "common/options.c:815-837 (cons_options)",
	},
}
