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
	{Name: "vsio", CodeWidth: 4, LengthWidth: 0, Unsupported: reasonV6Space, Source: "common/tables.c:1412"},
	{Name: "dhcp6", CodeWidth: 2, LengthWidth: 2, Unsupported: reasonV6Space, Source: "common/tables.c:1371"},
	{Name: "isc6", CodeWidth: 4, LengthWidth: 0, Unsupported: reasonV6Space, Source: "common/tables.c:1453"},
}

var (
	optionsOnce  sync.Once
	optionsBy    map[string][]*Option // space -> options in code order
	optionByName map[string]*Option   // "space\x00name", name lower-cased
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
		optionByName[o.Space+"\x00"+strings.ToLower(o.Name)] = o
		optionByCode[spaceCode{o.Space, o.Code}] = o
	}
	for _, r := range tableRows {
		o := &Option{Space: r.space, Name: r.name, Code: r.code, Format: r.format, Source: r.source}
		n, ok := optionNotes[r.space+"\x00"+r.name]
		if !ok {
			n, ok = spaceNotes[r.space]
		}
		if ok {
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
		o := &Option{
			Space: "server", Name: e.Keyword, Code: row.code, Format: row.format,
			Meaning: e.Meaning, Source: src, Unsupported: e.Unsupported,
		}
		if n, ok := optionNotes["server\x00"+e.Keyword]; ok {
			o.Meaning, o.NoEffect = n.meaning, n.noEffect
			o.Source += "; " + n.source
		}
		add(o)
	}
	for _, os := range optionsBy {
		sort.Slice(os, func(i, j int) bool { return os[i].Code < os[j].Code })
	}
}

// BuiltinSpaces returns the built-in option spaces: dhcp, agent, server, nwip,
// fqdn, vendor-class, vendor and isc, and vsio, dhcp6 and isc6, which are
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

// BuiltinOption returns the built-in option called name in space. Names
// match case-insensitively, as dhcpd's option hash does (do_case_hash,
// common/tables.c:35-38), so "agent.docsis-device-class" finds
// DOCSIS-device-class (corpus fixture option:agent.DOCSIS-device-class@global).
func BuiltinOption(space, name string) (*Option, bool) {
	optionsOnce.Do(loadOptions)
	o, ok := optionByName[strings.ToLower(space)+"\x00"+strings.ToLower(name)]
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
// server/bootp.c or server/dhcpleasequery.c set, delete or overwrite, and of
// server options whose value dhcpd never reads.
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
			"A configured value reaches only BOOTP replies (ack_lease with offer 0 from " +
			"server/bootp.c:147 skips the overwrite; server/bootp.c:256 sends all " +
			"configured options), which go only to non-DHCP clients",
		noEffect: AllDeclScopes,
		source: "server/dhcp.c:3326 (ack_lease); server/dhcp.c:1527 (dhcpinform); " +
			"server/dhcp.c:1814 (nak_lease); server/dhcpleasequery.c:599",
	},
	"dhcp\x00dhcp-lease-time": {
		meaning: "lease time; dhcpd always sets it from default-lease-time / max-lease-time " +
			"/ min-lease-time in DHCPOFFER/DHCPACK and deletes it from DHCPINFORM replies. " +
			"A configured value reaches only BOOTP replies (server/bootp.c:147 via " +
			"ack_lease with offer 0, and server/bootp.c:256), which go only to non-DHCP " +
			"clients, and leasequery DHCPLEASEUNKNOWN replies to relays (the reply keeps " +
			"the relay's configured scope; a found lease gets dhcpd's own value, " +
			"server/dhcpleasequery.c:488)",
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
			"or deletes a configured value, so it is sent in every DHCP reply, where it " +
			"is meaningless (accepted here; leg 5 decides a separate rule)",
		source: "common/options.c:669 (priority list)",
	},
	"dhcp\x00dhcp-option-overload": {
		meaning: "option overload flag; dhcpd writes its own after the stored options " +
			"when it overloads, and does not remove a configured value, which is then " +
			"sent as well and can mislead the client (harmful; accepted here, leg 5 " +
			"decides a separate rule)",
		source: "common/options.c:815-837 (cons_options)",
	},
	"dhcp\x00subnet-selection": {
		meaning: "subnet selection (a client/relay option); dhcpd replaces a configured " +
			"value with the client's when the client sends one, and otherwise sends the " +
			"configured value when the request list or BOOTP selects it",
		source: "server/dhcp.c:3302-3320 (ack_lease)",
	},
	"dhcp\x00client-last-transaction-time": {
		meaning: "leasequery transaction time; dhcpd sets it in DHCPLEASEACTIVE replies " +
			"(fresh option state), while a configured value is sent in DHCP replies " +
			"when requested",
		source: "server/dhcpleasequery.c:561",
	},
	"dhcp\x00associated-ip": {
		meaning: "leasequery associated addresses; dhcpd sets it in DHCPLEASEACTIVE " +
			"replies, while a configured value is in the protocol header of every DHCP " +
			"reply, so it is always sent",
		source: "server/dhcpleasequery.c:577; common/options.c:670 (priority list)",
	},
	"dhcp\x00vendor-class-identifier": {
		meaning: "vendor class; dhcpd reads the client's for classing and sends a " +
			"configured value (an implicit vendor class adds one itself)",
		source: "server/confpars.c:2370-2389; server/dhcp.c:3073-3080",
	},
	"dhcp\x00user-class": {
		meaning: "user class; a configured value is sent (an implicit user class adds " +
			"one itself)",
		source: "server/confpars.c:2370-2389",
	},
	// The option form of a parameter normally stores the value the server
	// looks up; authoritative is the exception (corpus fixtures
	// option:server.authoritative@*).
	"server\x00authoritative": {
		meaning: "authoritative flag in option form; dhcpd reads only the group flag that " +
			"the plain \"authoritative;\" / \"not authoritative;\" statement sets, and never " +
			"looks up the server option (SV_AUTHORITATIVE is referenced by no .c file), so " +
			"\"option server.authoritative\" has no effect in any scope",
		noEffect: AllDeclScopes,
		source: "server/confpars.c:682-697 (group->authoritative); server/dhcp.c:724, :742, :1236 " +
			"(group->authoritative read); includes/dhcpd.h:724 (SV_AUTHORITATIVE, unused)",
	},
	"dhcp\x00fqdn": {
		meaning: "client FQDN (encapsulates the fqdn space); sent when the client sent " +
			"one or the request list asks for it; see the fqdn space for which " +
			"sub-options dhcpd replaces",
		source: "common/options.c:704-713, :740 (priority list); server/ddns.c:636-775",
	},
}

// spaceNotes annotates every option of a space that has no entry in
// optionNotes.
var spaceNotes = map[string]optionNote{
	"agent": {
		meaning: "relay agent information sub-option; dhcpd puts the request's option " +
			"82 into the reply options before running the configuration, and a " +
			"configured value replaces the relay's sub-option of the same code (or " +
			"creates option 82 when there is none); cons_options sends the result as " +
			"option 82, to the relay or straight to an unrelayed client",
		source: "server/dhcp.c:2232, :1262 (maybe_return_agent_options, :5635-5664); " +
			"common/options.c:622-635 (cons_options); common/options.c:3822 (save_linked_option)",
	},
	"fqdn": {
		meaning: "client FQDN sub-option; the DDNS code fills sub-options 1-5 and 8 only " +
			"in DHCPACK when the client sent an FQDN option and fqdn-reply is not off; " +
			"otherwise (DHCPOFFER, no DDNS, fqdn-reply off) and for hostname and " +
			"domainname always, a configured value is sent when option 81 goes out",
		source: "server/dhcp.c:3177-3186 (ddns_updates call); server/ddns.c:636-775; " +
			"common/options.c:704-713, :740",
	},
}
