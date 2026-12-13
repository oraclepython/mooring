package catalogue

import (
	"errors"
	"regexp"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// Declarations, block substatements, allow/deny/ignore permits, deferred
// keywords and unsupported DHCPv6 declarations, with the placement dhcpd
// 4.4.3-P1 enforces in parse_statement (server/confpars.c:356) and the
// per-declaration parsers. Scope names map to the parser's group types:
// Global is ROOT_GROUP, Subclass shares CLASS_DECL with Class.
//
// Placement notes taken from the source, not from the documentation:
//   - parse_statement's default case hands key and zone to
//     parse_executable_statement with no placement check, so they are
//     accepted in every declaration scope (common/parse.c:2666, :2706).
//   - A pool consumes allow and deny itself through get_permit
//     (server/confpars.c:1829, :1835), so a parameter permit such as
//     "allow bootp" is rejected there ("expecting permit type"), while
//     ignore, which a pool does not intercept, reaches
//     parse_executable_statement.
//   - range is also accepted inside a pool (server/confpars.c:1824).

const (
	reasonV6Decl = "DHCPv6 is not supported (architecture non-goal)"

	noClassScopes = Global | SharedNetwork | Subnet | Pool | Group | Host
	noHostScopes  = Global | SharedNetwork | Subnet | Pool | Group

	// parseAllowDeny is the case table behind allow, deny and ignore.
	parseAllowDeny = "server/confpars.c:4676 (parse_allow_deny); common/parse.c:2214 (ALLOW), :2217 (DENY), :2220 (IGNORE)"
)

var (
	errQuoted   = errors.New("expected a quoted string")
	errHostName = errors.New("expected a host name")
	errAny      = errors.New("expected arguments")
	errDate     = errors.New("expected a date: never, epoch N, or W YYYY/MM/DD HH:MM:SS")
)

// quoted accepts exactly one quoted string (a STRING token in dhcpd, with
// no bare-identifier fallback).
func quoted() Grammar {
	return one(errQuoted, func(t lexer.Token) bool { return t.Kind == lexer.String })
}

// hostName mirrors parse_host_name (common/parse.c:196): one dotted name, with
// the trailing dot of a zone name allowed.
func hostName() Grammar {
	return one(errHostName, func(t lexer.Token) bool { return isWord(t) && validHost(t.Text, true) })
}

// splitArg mirrors split (server/confpars.c:1106-1109): a decimal NUMBER
// read with atoi; dhcpd warns, and so refuses the file, above 256.
func splitArg() Grammar {
	d := Decimal(16)
	return func(ts []lexer.Token) error {
		if err := d(ts); err != nil {
			return err
		}
		if n, _ := AtoiNum(ts[0].Text); n > 256 {
			return errNumber
		}
		return nil
	}
}

// anyArgs accepts any non-empty argument list. It stands in for
// expression grammars (match, spawn with, host-identifier option), which are
// parsed by the expression layer, not the catalogue.
func anyArgs() Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) == 0 {
			return errAny
		}
		return nil
	}
}

// TSIGAlgorithms are the key algorithm names dhcpd can sign DNS updates
// with (omapip/isclib.c isclib_make_dst_key: hmac-md5, hmac-sha1,
// hmac-sha224, hmac-sha256, hmac-sha384, hmac-sha512). The parser takes any
// host name (common/parse.c parse_key ALGORITHM), so another name passes
// dhcpd -t and fails only at update time; the API offers these alone.
var TSIGAlgorithms = []string{"hmac-md5", "hmac-sha1", "hmac-sha224", "hmac-sha256", "hmac-sha384", "hmac-sha512"}

var dateTail = regexp.MustCompile(`^[0-9]+/[0-9]+/[0-9]+[0-9]+:[0-9]+:[0-9]+$`)

// dateArg mirrors parse_date_core (common/parse.c:943): "never", "epoch N",
// or "weekday year/month/day hour:minute:second".
func dateArg() Grammar {
	return func(ts []lexer.Token) error {
		if len(ts) == 1 && isWord(ts[0]) && strings.EqualFold(ts[0].Text, "never") {
			return nil
		}
		if len(ts) == 2 && isWord(ts[0]) && strings.EqualFold(ts[0].Text, "epoch") && Decimal(31)(ts[1:]) == nil {
			return nil
		}
		var b strings.Builder
		for _, t := range ts {
			if t.Kind == lexer.String || t.Kind == lexer.Comma {
				return errDate
			}
			b.WriteString(t.Text)
		}
		if len(ts) >= 3 && dateTail.MatchString(b.String()) {
			return nil
		}
		return errDate
	}
}

// repeatableStatements lists Statement-form declarations that dhcpd accepts
// more than once in a scope: include, range, subclass and failover peer
// add entries, and the global formats are plain last-wins assignments with
// no "already" check in server/confpars.c.
var repeatableStatements = map[string]bool{
	"include": true, "range": true, "subclass": true, "failover peer": true,
	"server-identifier": true, "lease-id-format": true, "db-time-format": true,
	"parse-vendor-option": true,
}

// decl builds a declaration-like entry. Block declarations are repeatable;
// statements only when listed in repeatableStatements.
func decl(kw string, form Form, kind Kind, allowed Scope, args Grammar, sample, meaning, source string) *Entry {
	return &Entry{Keyword: kw, Form: form, Kind: kind, Allowed: allowed, Args: args,
		Sample: sample, Repeatable: kind == Declaration && (form == Block || repeatableStatements[kw]), Meaning: meaning, Source: source}
}

// sub builds a block substatement entry.
func sub(kw string, allowed Scope, args Grammar, sample, meaning, source string) *Entry {
	return decl(kw, Statement, Substatement, allowed, args, sample, meaning, source)
}

// zoneOrPeer gives e no arguments in a failover peer, keeping Args for a
// zone.
func zoneOrPeer(e *Entry) *Entry {
	e.ScopeArgs = map[Scope]Grammar{FailoverPeer: None()}
	return e
}

// v6 marks e as refused everywhere with the DHCPv6 reason.
func v6(e *Entry) *Entry {
	e.Unsupported = reasonV6Decl
	return e
}

// deferred builds a Deferred entry: parsed by the expression layer, so the
// catalogue carries no grammar and the checker skips it.
func deferred(kw string, form Form, source string) *Entry {
	return &Entry{Keyword: kw, Form: form, Kind: Deferred, Allowed: AllDeclScopes,
		Meaning: "statement or expression grammar, parsed by the expression layer", Source: source}
}

// executable builds an Executable entry, accepted in every declaration
// scope (parse_statement hands it to parse_executable_statement); the
// Checker parses its arguments (exprstmt.go), and args, when set, is the
// grammar of a statement that carries no expression.
func executable(kw string, form Form, args Grammar, meaning, source string) *Entry {
	return &Entry{Keyword: kw, Form: form, Kind: Executable, Allowed: AllDeclScopes, Args: args,
		Repeatable: true, Meaning: meaning, Source: source}
}

// optionStmt builds an OptionStatement entry, accepted in every declaration
// scope (parse_statement hands it to parse_option_statement or
// parse_executable_statement); key, zone and failover peer bodies have their
// own parsers and refuse it.
func optionStmt(kw, meaning, source string) *Entry {
	return &Entry{Keyword: kw, Form: Statement, Kind: OptionStatement, Allowed: AllDeclScopes,
		Repeatable: true, Meaning: meaning, Source: source}
}

// switchOnly builds the deferred case/default statement entry: dhcpd accepts
// it only as a label inside a switch body, which the checker splits off
// before the lookup (SplitLabel), so as a statement it is allowed nowhere.
func switchOnly(kw, source string) *Entry {
	e := deferred(kw, Statement, source)
	e.Allowed = 0
	return e
}

// paramPermit builds the allow/deny/ignore entry for one parse_allow_deny
// key. allowed and noEffect are those of the server option it stores. A pool
// intercepts allow and deny (get_permit), so those verbs lose Pool unless the
// key is also a pool permit.
func paramPermit(verb, key string, allowed, noEffect Scope, alsoPool bool, row, sites string) *Entry {
	if verb != "ignore" && !alsoPool {
		allowed &^= Pool
		noEffect &^= Pool
	}
	meaning := verb + " " + key + ": sets the server option stored by parse_allow_deny"
	if alsoPool {
		meaning += "; in a pool it is a pool permit"
	}
	src := row + "; " + parseAllowDeny + "; " + sites
	if alsoPool {
		src += "; server/confpars.c:1578 (get_permit UNKNOWN_CLIENTS), :1657 (need_clients)"
	}
	return &Entry{Keyword: verb + " " + key, Form: Statement, Kind: Permit, Allowed: allowed,
		NoEffect: noEffect, Args: None(), Value: ValueType{Kind: KindNone}, Repeatable: true, Meaning: meaning, Source: src, ServerOption: permitOption[key]}
}

// permitOption maps a parse_allow_deny key to the server option it stores
// (server/stables.c rows named at each paramPermit call).
var permitOption = map[string]string{
	"bootp": "allow-bootp", "booting": "allow-booting", "dynamic-bootp": "dynamic-bootp",
	"unknown-clients": "boot-unknown-clients", "duplicates": "duplicates", "declines": "declines",
	"client-updates": "client-updates", "leasequery": "leasequery",
}

// poolPermit builds an allow/deny entry accepted only by get_permit.
func poolPermit(verb, key string, args Grammar, v ValueType, sample, meaning string, line int) *Entry {
	return &Entry{Keyword: verb + " " + key, Form: Statement, Kind: Permit, Allowed: Pool,
		Args: args, Value: v, Sample: sample, Repeatable: true,
		Meaning: meaning,
		Source:  "server/confpars.c:" + itoa(line) + " (get_permit); server/confpars.c:" + itoa(map[string]int{"allow": 1829, "deny": 1835}[verb]) + " (parse_pool_statement)"}
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}

func init() {
	failoverSrc := "server/confpars.c:888 (parse_failover_peer)"
	fo := func(kw, sample, meaning string, args Grammar, line int) *Entry {
		return sub(kw, FailoverPeer, args, sample, meaning, failoverSrc+"; server/confpars.c:"+itoa(line))
	}
	idle := func(kw, meaning string, line int) *Entry {
		return fo(kw, "30", meaning, Decimal(31), line)
	}
	const (
		sites = "server/dhcp.c:2255 (ack_lease: subnet scope), server/dhcp.c:2262 (pool), server/dhcp.c:2271 (classes), server/dhcp.c:2478 (host)"
	)

	register(
		// Declarations.
		// The sample names a file that exists in the dhcpd image, so the corpus
		// tests placement rather than a missing file.
		decl("include", Statement, Declaration, AllDeclScopes, quoted(), `"/dev/null"`,
			"read another configuration file at this point", "server/confpars.c:379"),
		decl("host", Block, Declaration, noHostScopes, hostName(), "printer",
			"fixed host declaration; dhcpd makes host names global whatever the scope",
			"server/confpars.c:393 (parse_statement HOST); server/confpars.c:1951 (parse_host_declaration)"),
		decl("group", Block, Declaration, noHostScopes, Opt(Text()), "",
			"group of declarations sharing parameters",
			"server/confpars.c:412 (parse_statement GROUP); server/confpars.c:2969 (parse_group_declaration)"),
		decl("shared-network", Block, Declaration, Global|Pool|Group, KeyName(), "office",
			"shared network; rejected in a shared-network, subnet, host or class",
			"server/confpars.c:423 (parse_statement SHARED_NETWORK); server/confpars.c:2598 (parse_shared_net_declaration)"),
		decl("subnet", Block, Declaration, Global|SharedNetwork|Pool|Group,
			Seq(IPv4(), Literal("netmask"), IPv4()), "192.0.2.0 netmask 255.255.255.0",
			"subnet declaration; rejected in a host, subnet or class",
			"server/confpars.c:438 (parse_statement SUBNET); server/confpars.c:2755 (parse_subnet_declaration)"),
		decl("pool", Block, Declaration, Subnet|SharedNetwork, None(), "",
			"address pool inside a subnet or shared network; rejected within a pool or elsewhere",
			"server/confpars.c:607 (parse_statement POOL); server/confpars.c:1724 (parse_pool_statement)"),
		decl("class", Block, Declaration, noClassScopes, quoted(), `"clients"`,
			"client class; rejected inside a class or subclass",
			"server/confpars.c:543 (parse_statement CLASS); server/confpars.c:2218 (parse_class_declaration)"),
		decl("vendor-class", Block, Declaration, noClassScopes, quoted(), `"MSFT 5.0"`,
			"old-style vendor class, a subclass of implicit-vendor-class",
			"server/confpars.c:521 (parse_statement VENDOR_CLASS); server/confpars.c:2218 (parse_class_declaration)"),
		decl("user-class", Block, Declaration, noClassScopes, quoted(), `"lab"`,
			"old-style user class, a subclass of implicit-user-class",
			"server/confpars.c:532 (parse_statement USER_CLASS); server/confpars.c:2218 (parse_class_declaration)"),
		decl("subclass", Block, Declaration, noClassScopes, Seq(quoted(), Hex()), `"clients" "lab"`,
			"subclass with its own body; the parent class must already exist",
			"server/confpars.c:554 (parse_statement SUBCLASS); server/confpars.c:2218 (parse_class_declaration); server/confpars.c:2296 (data string or hex list)"),
		decl("subclass", Statement, Declaration, noClassScopes, Seq(quoted(), Hex()), `"clients" 1:aa:bb`,
			"subclass without a body (a semicolon after the data)",
			"server/confpars.c:554 (parse_statement SUBCLASS); server/confpars.c:2404 (SEMI after the data, class->superclass set)"),
		decl("failover peer", Block, Declaration, Global|SharedNetwork, Seq(Text(), Opt(Literal("state"))), `"dhcp-failover"`,
			"failover peer definition; the \"state\" form is a state declaration; rejected elsewhere",
			"server/confpars.c:790 (parse_statement FAILOVER); server/confpars.c:888 (parse_failover_peer); server/confpars.c:948 (state declaration)"),
		decl("failover peer", Statement, Declaration, SharedNetwork|Pool, Text(), `"dhcp-failover"`,
			"reference an already declared peer: in a shared-network (a peer reference is rejected anywhere else in parse_failover_peer) or in a pool",
			"server/confpars.c:930 (parse_failover_peer SEMI, warning unless SHARED_NET_DECL); server/confpars.c:1795 (parse_pool_statement FAILOVER)"),
		decl("key", Block, Declaration, AllDeclScopes, KeyName(), "rndc-key",
			"TSIG key declaration; accepted in every scope (no placement check)",
			"common/parse.c:2706 (KEY case); common/parse.c:2958 (parse_key); server/confpars.c:818 (default case, context_any)"),
		decl("zone", Block, Declaration, AllDeclScopes, hostName(), "example.com.",
			"DNS update zone declaration; accepted in every scope (no placement check)",
			"common/parse.c:2666 (ZONE case); common/parse.c:2778 (parse_zone); server/confpars.c:818 (default case, context_any)"),
		decl("range", Statement, Declaration, Subnet|Pool, Seq(Opt(Literal("dynamic-bootp")), IPv4(), Opt(IPv4())), "192.0.2.10 192.0.2.50",
			"dynamic address range; in a subnet or, by the pool parser, in a pool",
			"server/confpars.c:620 (parse_statement RANGE, SUBNET_DECL only); server/confpars.c:1824 (pool RANGE); server/confpars.c:3779 (parse_address_range)"),
		decl("hardware", Statement, Declaration, Host, Seq(HardwareType(), MAC()), "ethernet 00:11:22:33:44:55",
			"client hardware address of a host declaration; elsewhere \"not allowed here\"",
			"server/confpars.c:566 (parse_statement HARDWARE)"),
		decl("fixed-address", Statement, Declaration, Host, List(IPv4OrHost()), "192.0.2.5",
			"fixed address of a host declaration; one per host, elsewhere \"not allowed here\"",
			"server/confpars.c:584 (parse_statement FIXED_ADDR)"),
		decl("server-identifier", Statement, Declaration, AllDeclScopes, IPv4OrHost(), "192.0.2.1",
			"alias for option dhcp-server-identifier",
			"server/confpars.c:706 (parse_statement SERVER_IDENTIFIER)"),
		decl("lease-id-format", Statement, Declaration, AllDeclScopes, Enum("octal", "hex"), "hex",
			"how client identifiers are written in the lease file; a parse-time global setting",
			"server/confpars.c:813 (parse_statement LEASE_ID_FORMAT); server/confpars.c:1486 (parse_lease_id_format)"),
		decl("db-time-format", Statement, Declaration, AllDeclScopes, Enum("default", "local"), "local",
			"time format of the lease file; a parse-time global setting",
			"common/parse.c:2119 (DB_TIME_FORMAT case)"),
		decl("parse-vendor-option", Statement, Declaration, AllDeclScopes, None(), "",
			"parse the vendor-encapsulated-options of the packet when executed",
			"common/parse.c:2647 (PARSE_VENDOR_OPT case)"),
		&Entry{Keyword: "not authoritative", Form: Statement, Kind: Declaration, Args: None(),
			Repeatable: true, // confpars.c:682-700 has no repeat check
			Allowed:    Global | SharedNetwork | Subnet | Group,
			NoEffect:   Pool | Class | Subclass,
			Inherited:  true,
			Meaning:    "withdraw authority for the network; rejected in a host (\"authority makes no sense here\"), no effect in pool, class, subclass",
			Source:     "server/confpars.c:682 (TOKEN_NOT case, sets group->authoritative = 0 and joins the AUTHORITATIVE path at :699); server/dhcp.c:724; server/dhcp.c:742; server/dhcp.c:1236; common/memory.c:144"},

		// DHCPv6 declarations (non-goal).
		v6(decl("subnet6", Block, Declaration, Global|SharedNetwork|Pool|Group, anyArgs(), "", reasonV6Decl, "server/confpars.c:439 (parse_statement SUBNET6)")),
		v6(decl("pool6", Block, Declaration, Subnet, anyArgs(), "", reasonV6Decl, "server/confpars.c:667 (parse_statement POOL6)")),
		v6(decl("range6", Statement, Declaration, Subnet, anyArgs(), "", reasonV6Decl, "server/confpars.c:633 (parse_statement RANGE6)")),
		v6(decl("prefix6", Statement, Declaration, Subnet, anyArgs(), "", reasonV6Decl, "server/confpars.c:644 (parse_statement PREFIX6)")),
		v6(decl("fixed-address6", Statement, Declaration, Host, anyArgs(), "", reasonV6Decl, "server/confpars.c:585 (parse_statement FIXED_ADDR6)")),
		v6(decl("fixed-prefix6", Statement, Declaration, Host, anyArgs(), "", reasonV6Decl, "server/confpars.c:655 (parse_statement FIXED_PREFIX6)")),
		v6(decl("server-duid", Statement, Declaration, AllDeclScopes, anyArgs(), "", reasonV6Decl, "server/confpars.c:808 (parse_statement SERVER_DUID)")),

		// Substatements: key.
		sub("algorithm", Key, hostName(), "hmac-sha256", "TSIG algorithm of a key declaration", "common/parse.c:2998 (parse_key ALGORITHM)"),
		sub("secret", Key, Base64(), "c2VjcmV0c2VjcmV0", "base64 TSIG secret of a key declaration; may arrive split at + and /", "common/parse.c:3044 (parse_key SECRET); common/parse.c:1861 (parse_base64)"),
		// Zone and failover peer share primary and secondary.
		// A zone needs at least one address (common/parse.c:2820, the
		// address loop fails on ";"); a failover peer takes none
		// (server/confpars.c:989-993 set i_am only). Corpus:
		// primary@failover-peer, secondary@failover-peer.
		zoneOrPeer(sub("primary", Zone|FailoverPeer, List(IPv4OrHost()), "192.0.2.53",
			"zone: primary DNS server addresses; failover peer: this server is the primary",
			"common/parse.c:2795 (parse_zone PRIMARY), :2820 (address list); server/confpars.c:989 (parse_failover_peer PRIMARY)")),
		zoneOrPeer(sub("secondary", Zone|FailoverPeer, List(IPv4OrHost()), "192.0.2.54",
			"zone: secondary DNS server addresses; failover peer: this server is the secondary",
			"common/parse.c:2807 (parse_zone SECONDARY), :2820 (address list); server/confpars.c:993 (parse_failover_peer SECONDARY)")),
		v6(sub("primary6", Zone, anyArgs(), "", reasonV6Decl, "common/parse.c:2853 (parse_zone PRIMARY6)")),
		v6(sub("secondary6", Zone, anyArgs(), "", reasonV6Decl, "common/parse.c:2864 (parse_zone SECONDARY6)")),
		sub("key", Zone, KeyName(), "rndc-key", "key used to sign updates to the zone; it must already be declared", "common/parse.c:2908 (parse_zone KEY)"),

		// Substatements: failover peer.
		fo("address", "192.0.2.1", "address this server listens on for the peer", IPv4OrHost(), 1005),
		fo("port", "519", "port this server listens on for the peer", Decimal(31), 1018),
		fo("peer address", "192.0.2.2", "address of the partner server", IPv4OrHost(), 1001),
		fo("peer port", "519", "port of the partner server", Decimal(31), 1001),
		idle("max-lease-misbalance", "lease misbalance percentage", 1027),
		idle("max-lease-ownership", "lease ownership percentage", 1031),
		idle("max-balance", "seconds before a misbalance is acted on", 1035),
		idle("min-balance", "seconds before a misbalance is acted on", 1039),
		idle("auto-partner-down", "seconds before the partner is presumed down", 1043),
		idle("max-response-delay", "seconds without a partner response before it is down", 1047),
		idle("max-unacked-updates", "binding updates in flight", 1060),
		idle("mclt", "maximum client lead time, seconds (primary only)", 1064),
		fo("hba", "ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:ff:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00:00", "hash bucket array, 32 octets (primary only)", Hex(), 1068),
		fo("split", "128", "number of the 256 buckets the primary serves (primary only)", splitArg(), 1094),
		fo("load balance max seconds", "3", "seconds a client may wait before the other peer answers (primary only)", Decimal(31), 1120),

		// Substatements: class.
		sub("match if", Class, anyArgs(), "option vendor-class-identifier = \"x\"", "boolean expression selecting class members; one per class; invalid in a subclass",
			"server/confpars.c:2449 (MATCH, IF)"),
		sub("match", Class, anyArgs(), "option vendor-class-identifier", "data expression whose value selects the subclass; invalid in a subclass",
			"server/confpars.c:2449 (MATCH, submatch label)"),
		sub("spawn with", Class, anyArgs(), "option agent.circuit-id", "spawn a subclass per distinct value of the expression; invalid in a subclass",
			"server/confpars.c:2484 (SPAWN, WITH)"),
		sub("lease limit", Class|Subclass, Decimal(31), "10", "maximum number of leases for the class",
			"server/confpars.c:2525 (LEASE, LIMIT)"),

		// Substatements: bodies of several declarations.
		// NOTE: in a group the source reads these flags and then falls
		// through to parse_statement on the next token
		// (server/confpars.c:3012-3027), so dhcpd rejects a flag that ends
		// the group body. Mooring refuses them in a group. Corpus:
		// dynamic@group, deleted@group, static@group.
		sub("dynamic", Host|Class|Subclass, None(), "", "marks the declaration dynamic (lease-file style flag)",
			"server/confpars.c:2003 (host); server/confpars.c:2437 (class); server/confpars.c:3016 (group, see NOTE)"),
		sub("deleted", Host|Class|Subclass, None(), "", "marks the declaration deleted (lease-file style flag)",
			"server/confpars.c:2012 (host); server/confpars.c:2443 (class); server/confpars.c:3012 (group, see NOTE)"),
		func() *Entry {
			e := sub("static", Group, None(), "", "marks the group static (lease-file style flag)", "server/confpars.c:3020 (group, see NOTE)")
			e.Unsupported = "dhcpd 4.4.3-P1 rejects \"static;\" at the end of a group and it only matters in the lease file"
			return e
		}(),
		sub("interface", SharedNetwork|Subnet, Text(), "eth0", "interface the network is on",
			"server/confpars.c:2665 (shared-network); server/confpars.c:2708 (common_subnet_parsing)"),
		sub("group", Host, Text(), "lab", "attach the host to a named group", "server/confpars.c:2020 (parse_host_declaration GROUP)"),
		sub("uid", Host, Hex(), "01:aa:bb", "client identifier of the host", "server/confpars.c:2048 (parse_host_declaration UID)"),
		sub("host-identifier option", Host, anyArgs(), "agent.circuit-id \"port1\"", "match the host by an option value", "server/confpars.c:2102 (parse_host_declaration HOST_IDENTIFIER)"),

		// Pool statements.
		// NOTE: the source and the manual allow it in a pool, but dhcpd
		// 4.4.3-P1 rejects it: the TOKEN_NO case reads "no failover peer"
		// and leaves the ";" to parse_statement (server/confpars.c:1777-1797).
		// Corpus: no_failover_peer@pool.
		func() *Entry {
			e := sub("no failover peer", Pool, None(), "", "detach the pool from any failover peer", "server/confpars.c:1777 (parse_pool_statement TOKEN_NO)")
			e.Unsupported = "dhcpd 4.4.3-P1 rejects \"no failover peer;\" (the pool parser leaves its semicolon unread)"
			return e
		}(),

		// Option and executable statements.
		optionStmt("option", "an option for the client, a definition (code) or an option space declaration (space)",
			"server/confpars.c:715 (OPTION case); common/parse.c:4881 (parse_option_statement)"),
		executable("set", Statement, nil, "set a variable to the value of an expression", "common/parse.c:2311 (TOKEN_SET case)"),
		executable("unset", Statement, nil, "remove a variable", "common/parse.c:2437 (UNSET case)"),
		executable("eval", Statement, nil, "evaluate an expression for its side effects", "common/parse.c:2462 (EVAL case)"),
		executable("log", Statement, nil, "log a data expression at a priority (fatal, error, info, debug)", "common/parse.c:2583 (LOG case)"),
		executable("execute", Statement, nil, "run a program on the DHCP server; refused by Mooring", "common/parse.c:2486 (EXECUTE case)"),
		executable("return", Statement, nil, "return a value from a define body", "common/parse.c:2557 (RETURN case)"),
		optionStmt("supersede", "set an option, replacing any value from an outer scope or the client", "common/parse.c:2200 (SUPERSEDE case); common/parse.c:4881 (parse_option_statement)"),
		optionStmt("prepend", "set an option, placed before the value the client sent", "common/parse.c:2249 (PREPEND case); common/parse.c:4881 (parse_option_statement)"),
		optionStmt("append", "set an option, placed after the value the client sent", "common/parse.c:2262 (APPEND case); common/parse.c:4881 (parse_option_statement)"),
		deferred("send", Statement, "common/parse.c:2187 (SEND case)"),
		executable("add", Statement, quoted(), "add the client to the named class", "common/parse.c:2148 (TOKEN_ADD case)"),
		executable("break", Statement, None(), "leave the enclosing switch", "common/parse.c:2176 (BREAK case)"),
		executable("define", Statement, nil, "define a variable (define NAME = expression)", "common/parse.c:2310 (DEFINE case)"),
		executable("define", Block, nil, "define a function (define NAME (PARAMS) { statements })", "common/parse.c:2335 (DEFINE case, function form)"),
		switchOnly("case", "common/parse.c:2285 (case statement in inappropriate scope; valid only in a switch body)"),
		// "default NAME VALUE" is an option statement; "default;" and the switch
		// default ("default:") are valid only in a switch body (:2295), which
		// the Checker reports as placement with no allowed scope.
		optionStmt("default", "set an option unless the client sent one",
			"common/parse.c:2233 (DEFAULT case; the switch default at :2295); common/parse.c:4881 (parse_option_statement)"),
		// Executable blocks.
		executable("if", Block, nil, "run the body when a boolean expression is true", "common/parse.c:2144 (IF case); common/parse.c:3300 (parse_if_statement)"),
		executable("elsif", Block, nil, "alternative condition of an if", "common/parse.c:3409 (parse_if_statement ELSIF)"),
		executable("else", Block, nil, "body run when no condition of the if holds; \"else if\" nests an if", "common/parse.c:3372 (parse_if_statement ELSE)"),
		executable("switch", Block, nil, "select the case matching a data or numeric expression", "common/parse.c:2279 (SWITCH case); common/parse.c:3186 (parse_switch_statement)"),
		executable("on", Block, onEvents(), "statements run on lease events", "common/parse.c:2275 (ON case); common/parse.c:3106 (parse_on_statement)"),
	)

	// Pool permits, shared across allow and deny.
	for _, verb := range []string{"allow", "deny"} {
		register(
			poolPermit(verb, "known-clients", None(), ValueType{Kind: KindNone}, "", "clients with a host declaration", 1573),
			poolPermit(verb, "known clients", None(), ValueType{Kind: KindNone}, "", "clients with a host declaration", 1583),
			poolPermit(verb, "unknown clients", None(), ValueType{Kind: KindNone}, "", "clients without a host declaration", 1569),
			poolPermit(verb, "authenticated clients", None(), ValueType{Kind: KindNone}, "", "clients that passed authentication", 1587),
			poolPermit(verb, "unauthenticated clients", None(), ValueType{Kind: KindNone}, "", "clients that did not authenticate", 1591),
			poolPermit(verb, "all clients", None(), ValueType{Kind: KindNone}, "", "every client", 1595),
			poolPermit(verb, "dynamic bootp clients", None(), ValueType{Kind: KindNone}, "", "BOOTP clients served dynamically", 1599),
			poolPermit(verb, "members of", quoted(), ValueType{Kind: KindText}, `"clients"`, "members of the named class", 1609),
			poolPermit(verb, "after", dateArg(), ValueType{Kind: KindRecord, Format: "date"}, "2 2030/01/01 00:00:00", "pool is "+map[string]string{"allow": "open from", "deny": "closed from"}[verb]+" this date", 1630),
		)
	}

	// Permits that are also server options. allow and deny lose Pool unless
	// the key is a pool permit too (unknown-clients).
	const (
		noHostOpt = AllDeclScopes &^ Host
		noPoolHst = AllDeclScopes &^ (Pool | Host)
	)
	for _, verb := range []string{"allow", "deny", "ignore"} {
		register(
			paramPermit(verb, "bootp", AllDeclScopes, 0, false, "server/stables.c:185",
				"server/dhcp.c:2508; server/bootp.c:179; "+sites+"; server/bootp.c:156-172 (static BOOTP: subnet, classes, host)"),
			paramPermit(verb, "booting", AllDeclScopes, 0, false, "server/stables.c:186",
				"server/dhcp.c:2525; server/bootp.c:190; "+sites+"; server/bootp.c:156-172"),
			paramPermit(verb, "dynamic-bootp", 0, AllDeclScopes, false, "server/stables.c:184",
				"server/confpars.c:4703 (stored only; no lookup in server/ or common/)"),
			paramPermit(verb, "unknown-clients", noHostOpt, Host, true, "server/stables.c:183",
				"server/dhcp.c:2490 (guarded by !host); "+sites),
			paramPermit(verb, "duplicates", noHostOpt, Host, false, "server/stables.c:206",
				"server/dhcp.c:2344; "+sites),
			paramPermit(verb, "declines", noPoolHst, Pool|Host, false, "server/stables.c:207",
				"server/dhcp.c:1025 (dhcpdecline); server/dhcp.c:1010 (subnet scope), server/dhcp.c:1018 (classes)"),
			paramPermit(verb, "client-updates", AllDeclScopes, 0, false, "server/stables.c:218",
				"server/ddns.c:194 (ddns_updates, called at server/dhcp.c:3186); "+sites),
			paramPermit(verb, "leasequery", noPoolHst, Pool|Host, false, "server/stables.c:228",
				"server/dhcpleasequery.c:234 (dhcpleasequery); server/dhcpleasequery.c:214 (relay subnet scope or root group), :219 (classes)"),
		)
	}
}
