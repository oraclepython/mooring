package catalogue

import "strconv"

// The server option space: the 103 rows of server_options[] in
// server/stables.c (ISC DHCP 4.4.3-P1). dhcpd parses any of them in any scope
// (common/parse.c parse_executable_statement, fallback to config_universe), so
// placement is never rejected, except for authoritative, which has its own
// parse_statement case. Whether a placement has effect depends on where dhcpd
// looks the option up; each entry's Source cites its row and every lookup site.
//
// Classes used below:
//   - startup-only: read once in postconf_initialization (server/dhcpd.c:1087)
//     from an option state built from root_group alone. Allowed: Global only.
//   - per-lease: read from the lease or packet option state, which dhcpd builds
//     by executing the subnet, pool, class and host scopes, each with its
//     enclosing groups up to the global scope. Allowed in every declaration
//     scope except those the reading code never executes, which are NoEffect.
//   - unused: never looked up. NoEffect everywhere.
//   - unsupported: DHCPv6-only or LDAP rows, outside Mooring's scope.

const (
	// ackLease is the scope chain of ack_lease: subnet (with shared-network
	// and enclosing groups), pool, classes, then the host scope.
	ackLease = "server/dhcp.c:2255 (ack_lease: subnet scope), server/dhcp.c:2262 (pool), server/dhcp.c:2271 (classes), server/dhcp.c:2478 (host)"
	// beforeHost explains a lookup made in ack_lease before the host scope runs.
	beforeHost = "looked up in ack_lease before the host scope is executed at server/dhcp.c:2478, so a host value is never seen"
	// postconf is the root-group-only option state read at startup.
	postconf = "server/dhcpd.c:1087 (postconf_initialization: root_group only)"
	// conflictMask is the only caller of get_conflict_mask.
	conflictMask = "server/dhcpd.c:1307 (get_conflict_mask called once from postconf_initialization)"

	reasonV6   = "DHCPv6-only parameter; Mooring manages DHCPv4 only"
	reasonLDAP = "LDAP configuration parameter; Mooring manages dhcpd.conf only"
)

const (
	enumNote = "enumeration values from server/stables.c"
)

var (
	ddnsStyles       = []string{"none", "ad-hoc", "interim", "standard"}
	syslogFacilities = []string{
		"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news",
		"uucp", "cron", "authpriv", "ftp", "local0", "local1", "local2",
		"local3", "local4", "local5", "local6", "local7",
	}
	prefixLengthModes = []string{"ignore", "prefer", "exact", "minimum", "maximum"}
	ldapMethods       = []string{"static", "dynamic"}
	ldapSSLUsage      = []string{"off", "on", "ldaps", "start_tls"}
	ldapTLSReqcert    = []string{"never", "hard", "demand", "allow", "try"}
	ldapTLSCRLCheck   = []string{"none", "peer", "all"}
)

// param builds a parameter entry for the server_options row at the given
// stables.c line.
//
// The entry is Expr: besides its plain arguments it takes "= <data-expression>".
// Its keyword has no case of its own in parse_statement (server/confpars.c:
// 379-823) or parse_executable_statement (common/parse.c:2119-2712), so the
// default case finds it in config_universe, the server option space, and
// calls parse_option_statement (common/parse.c:2714-2727). That reads "="
// followed by a data expression, whatever the option's format
// (common/parse.c:4903-4918). This holds for the numeric formats too:
// "default-lease-time = encode-int(600, 32);" passes dhcpd -t and
// "default-lease-time = 600;" fails, because a number is not a data expression
// (corpus fixtures pexpr:default-lease-time and pexpr:numeric-expression).
// The Checker checks the expression's syntax and type only, not the width or
// value it computes.
// authoritative, the only row with its own parse_statement case
// (server/confpars.c:695-702), is built without param and is not Expr.
func param(row int, kw string, a typedArg, sample, meaning string) *Entry {
	e := &Entry{
		Keyword: kw, Form: Statement, Kind: Parameter, Args: a.g, Value: a.v, Expr: true,
		Sample: sample, Meaning: meaning, Source: "server/stables.c:" + strconv.Itoa(row),
	}
	if line, ok := startupChecked[kw]; ok {
		e.ExprUnsupported = "set by an expression: dhcpd -t computes it at startup and exits when it has the wrong length or is invalid (server/dhcpd.c:" + strconv.Itoa(line) + ")"
	}
	return e
}

// startupChecked maps each parameter whose value postconf_initialization
// (server/dhcpd.c:1087) evaluates at startup, in a way that can fail, to the
// line of its log_fatal: a wrong data length, an unknown OMAPI key (:1201),
// ddns-update-style ad-hoc (:1266). dhcpd -t runs that code, so a computed
// value that fails makes it refuse the file. Mooring does not evaluate
// expressions, so it refuses "= expression" for these parameters (Controller
// Ruling F1; corpus fixtures pexpr:<keyword> and pexpr:<keyword>:bad-value).
// The set was probed with a 3-byte value on every Expr parameter. Other
// startup lookups only take the value (file names, flags) or ignore a wrong
// length (ddns-local-address4 and -6, :1271-1290); local-address6 (:1159)
// is evaluated only in DHCPv6 mode.
var startupChecked = map[string]int{
	"omapi-key":                 1201,
	"omapi-port":                1184,
	"local-port":                1212,
	"remote-port":               1223,
	"limited-broadcast-address": 1235,
	"local-address":             1246,
	"ddns-update-style":         1257,
	"log-facility":              1341,
	"delayed-ack":               1354,
	"max-ack-delay":             1377,
	"prefix-length-mode":        1411,
	"abandon-lease-time":        1426,
}

// startup marks e as read once from the global scope at the given sites.
func startup(e *Entry, sites string) *Entry {
	e.Allowed = Global
	e.NoEffect = AllDeclScopes &^ Global
	e.Source += "; " + sites + "; " + postconf
	e.Meaning += "; startup-only, read from the global scope"
	return e
}

// perLease marks e as evaluated per lease or packet at the given sites, with
// noEffect naming the declaration scopes those sites never execute and why.
func perLease(e *Entry, sites string, noEffect Scope, why string) *Entry {
	e.Allowed = AllDeclScopes &^ noEffect
	e.NoEffect = noEffect
	e.Inherited = true
	e.Source += "; " + sites
	e.Meaning += "; per-lease"
	if why != "" {
		e.Meaning += ", no effect in " + noEffect.String() + ": " + why
	}
	return e
}

// unused marks e as accepted but never looked up.
func unused(e *Entry, sites string) *Entry {
	e.NoEffect = AllDeclScopes
	e.Source += "; " + sites
	e.Meaning += "; never looked up, no effect anywhere"
	return e
}

// unsupported marks e as refused everywhere with reason.
func unsupported(e *Entry, reason, sites string) *Entry {
	e.Unsupported = reason
	e.Source += "; " + sites
	return e
}

func init() {
	register(
		perLease(param(178, "default-lease-time", tLeaseTime(), "600", "lease length when the client asks for none"),
			"server/dhcp.c:2658; "+ackLease, 0, ""),
		perLease(param(179, "max-lease-time", tLeaseTime(), "7200", "longest lease granted"),
			"server/dhcp.c:2733; "+ackLease, 0, ""),
		perLease(param(180, "min-lease-time", tLeaseTime(), "300", "shortest lease granted"),
			"server/dhcp.c:2756; "+ackLease, 0, ""),
		perLease(param(181, "dynamic-bootp-lease-cutoff", tLeaseTimeAs(ValueType{Kind: KindRecord, Format: "date"}), "infinite", "absolute end time of dynamic BOOTP leases"),
			"server/dhcp.c:2991; "+ackLease, 0, ""),
		perLease(param(182, "dynamic-bootp-lease-length", tUint(32), "86400", "length of dynamic BOOTP leases"),
			"server/dhcp.c:2978; "+ackLease, 0, ""),
		perLease(param(183, "boot-unknown-clients", tFlag(), "false", "whether clients without a host declaration get leases"),
			"server/dhcp.c:2490 (guarded by !host); "+ackLease, Host,
			"server/dhcp.c:2490 reads it only when no host declaration matched"),
		unused(param(184, "dynamic-bootp", tFlag(), "true", "intended to enable dynamic BOOTP"),
			"server/confpars.c:4703 (parse_allow_deny only stores SV_DYNAMIC_BOOTP; no lookup in server/ or common/)"),
		perLease(param(185, "allow-bootp", tFlag(), "true", "whether BOOTP requests are answered"),
			"server/dhcp.c:2508; server/bootp.c:179; "+ackLease+"; server/bootp.c:156-172 (static BOOTP: subnet, classes, host)", 0, ""),
		perLease(param(186, "allow-booting", tFlag(), "true", "whether the client may boot"),
			"server/dhcp.c:2525; server/bootp.c:190; "+ackLease+"; server/bootp.c:156-172", 0, ""),
		perLease(param(187, "one-lease-per-client", tFlag(), "true", "free other leases of the client on DHCPREQUEST"),
			"server/dhcp.c:2290; "+ackLease, Host, beforeHost),
		perLease(param(188, "get-lease-hostnames", tFlag(), "false", "look up the leased address in DNS for the host-name option"),
			"server/dhcp.c:3455; "+ackLease, 0, ""),
		perLease(param(189, "use-host-decl-names", tFlag(), "on", "send the host declaration's name as host-name"),
			"server/dhcp.c:5687 (use_host_decl_name, called at server/dhcp.c:3447 and server/bootp.c); server/ddns.c:263 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(190, "use-lease-addr-for-default-route", tFlag(), "false", "send the leased address as the router option"),
			"server/dhcp.c:3496; "+ackLease, 0, ""),
		perLease(param(192, "min-secs", tUint(8), "5", "ignore requests whose secs field is lower"),
			"server/dhcp.c:2396; "+ackLease, Host, beforeHost),
		perLease(param(193, "filename", tText(), `"pxelinux.0"`, "boot file name sent to the client"),
			"server/dhcp.c:2614; server/dhcp.c:1478 (dhcpinform); server/bootp.c:314; "+ackLease, 0, ""),
		perLease(param(194, "server-name", tText(), `"boot.example.com"`, "boot server name sent to the client"),
			"server/dhcp.c:2623; server/dhcp.c:1498 (dhcpinform); server/bootp.c:330; "+ackLease, 0, ""),
		perLease(param(195, "next-server", tIPv4OrHost(), "192.0.2.10", "address of the boot file server (siaddr)"),
			"server/dhcp.c:3411; server/dhcp.c:1619 (dhcpinform); server/bootp.c:292; "+ackLease, 0, ""),
		// authoritative: the AUTHORITATIVE case of parse_statement
		// (server/confpars.c:695-700) sets group->authoritative, not the
		// option; SV_AUTHORITATIVE is never looked up. group->authoritative
		// is read only from subnet groups (server/dhcp.c:724, :1236) and
		// shared-network groups (server/dhcp.c:742), and is inherited by
		// groups cloned later (common/memory.c:144, clone_group), so an
		// enclosing group statement counts. Pool and class groups are never
		// read for it (server/db.c:954 only writes class statements).
		&Entry{
			Keyword: "authoritative", Form: Statement, Kind: Parameter, Args: None(),
			Value:      ValueType{Kind: KindNone},
			Repeatable: true, // confpars.c:682-700 has no repeat check
			Allowed:    Global | SharedNetwork | Subnet | Group,
			NoEffect:   Pool | Class | Subclass,
			Inherited:  true,
			Sample:     "",
			Meaning:    "answer and NAK as the authority for the network; rejected in a host (\"authority makes no sense here\"), no effect in pool, class, subclass",
			Source:     "server/stables.c:196; server/confpars.c:695 (AUTHORITATIVE case, host_decl parse_warn at :699); server/dhcp.c:724; server/dhcp.c:742; server/dhcp.c:1236; common/memory.c:144",
		},
		perLease(param(197, "vendor-option-space", tIdentifier(), "PXE", "option space used to encapsulate vendor-encapsulated-options"),
			"common/options.c:1385 (cons_options); common/options.c:4581 (parse_vendor_option); vendor_cfg_option set at server/stables.c:551; "+ackLease, 0, ""),
		perLease(param(198, "always-reply-rfc1048", tFlag(), "true", "answer BOOTP clients in RFC 1048 format"),
			"server/bootp.c:207 (static BOOTP only); server/bootp.c:156 (subnet), :163 (classes), :172 (host)", Pool,
			"read only for static (fixed-address) BOOTP replies, whose option state omits the pool scope; dynamic BOOTP goes through ack_lease, which never reads it"),
		perLease(param(199, "site-option-space", typedArg{Hex(), ValueType{Kind: KindText}}, `"site"`, "option space used for site-local option codes"),
			"server/dhcp.c:3520; server/dhcp.c:1563 (dhcpinform); "+ackLease, 0, ""),
		perLease(param(200, "always-broadcast", tFlag(), "true", "broadcast replies even when the client can take unicast"),
			"server/dhcp.c:3266; server/bootp.c:283; "+ackLease, 0, ""),
		perLease(param(201, "ddns-domainname", tText(), `"example.com"`, "domain appended to the hostname for DNS updates"),
			"server/ddns.c:274 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(202, "ddns-hostname", tText(), `"client"`, "hostname used for DNS updates"),
			"server/ddns.c:250 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(203, "ddns-rev-domainname", tText(), `"in-addr.arpa."`, "reverse zone suffix for PTR updates"),
			"server/ddns.c:430 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		startup(param(204, "lease-file-name", tText(), `"/var/lib/dhcp/dhcpd.leases"`, "path of the lease database"),
			"server/dhcpd.c:1091"),
		startup(param(205, "pid-file-name", tText(), `"/run/dhcpd.pid"`, "path of the PID file"),
			"server/dhcpd.c:1104"),
		perLease(param(206, "duplicates", tFlag(), "true", "allow several leases for one hardware address"),
			"server/dhcp.c:2344; "+ackLease, Host, beforeHost),
		perLease(param(207, "declines", tFlag(), "true", "honour DHCPDECLINE messages"),
			"server/dhcp.c:1025 (dhcpdecline); server/dhcp.c:1010 (subnet scope), server/dhcp.c:1018 (classes)", Pool|Host,
			"dhcpdecline builds its option state from the lease's subnet chain and classes only"),
		perLease(param(208, "ddns-updates", tFlag(), "on", "whether to do DNS updates for the lease"),
			"server/dhcp.c:3180; "+ackLease, 0, ""),
		startup(param(209, "omapi-port", tUint(16), "7911", "TCP port of the OMAPI listener"),
			"server/dhcpd.c:1177"),
		startup(param(210, "local-port", tUint(16), "67", "UDP port dhcpd listens on"),
			"server/dhcpd.c:1205"),
		startup(param(211, "limited-broadcast-address", tIPv4OrHost(), "255.255.255.255", "address used for broadcast replies"),
			"server/dhcpd.c:1228"),
		startup(param(212, "remote-port", tUint(16), "68", "UDP port replies are sent to"),
			"server/dhcpd.c:1216"),
		startup(param(213, "local-address", tIPv4OrHost(), "192.0.2.1", "single address dhcpd binds to"),
			"server/dhcpd.c:1239"),
		startup(param(214, "omapi-key", tKeyName(), "omapi-key", "TSIG key that authenticates OMAPI"),
			"server/dhcpd.c:1188"),
		perLease(param(215, "stash-agent-options", tFlag(), "true", "keep relay agent options with the lease"),
			"server/dhcp.c:3098; "+ackLease, 0, ""),
		perLease(param(216, "ddns-ttl", tLeaseTimeAs(ValueType{Kind: KindDuration}), "300", "TTL of records added by DNS updates"),
			"server/ddns.c:415 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		startup(param(217, "ddns-update-style", tEnum(ddnsStyles...), "standard", "DNS update method ("+enumNote+")"),
			"server/dhcpd.c:1250"),
		perLease(param(218, "client-updates", tFlag(), "false", "let the client update its own A record"),
			"server/ddns.c:194 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(219, "update-optimization", tFlag(), "true", "skip DNS updates when nothing changed"),
			"server/ddns.c:338; server/ddns.c:357 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(220, "ping-check", tFlag(), "true", "ping an address before offering it"),
			"server/dhcp.c:3629 (do_ping_check, called at server/dhcp.c:3575); "+ackLease, 0, ""),
		perLease(param(221, "update-static-leases", tFlag(), "true", "do DNS updates for fixed-address hosts"),
			"server/ddns.c:240 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		startup(param(222, "log-facility", tEnum(syslogFacilities...), "local7", "syslog facility ("+enumNote+")"),
			"server/dhcpd.c:1322"),
		perLease(param(224, "do-forward-updates", tFlag(), "true", "whether to update the forward (A) record"),
			"server/ddns.c:227 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(225, "ping-timeout", tLeaseTimeAs(ValueType{Kind: KindDuration}), "1", "seconds to wait for a ping reply"),
			"server/dhcp.c:3668 (do_ping_check, called at server/dhcp.c:3575); "+ackLease, 0, ""),
		perLease(param(226, "infinite-is-reserved", tFlag(), "true", "treat requests for an infinite lease as reservations"),
			"server/dhcp.c:2711; "+ackLease, 0, ""),
		startup(param(227, "update-conflict-detection", tFlag(), "true", "use DHCID records to detect DNS conflicts"),
			"server/ddns.c:2268 (get_conflict_mask); "+conflictMask),
		perLease(param(228, "leasequery", tFlag(), "true", "answer DHCPLEASEQUERY messages"),
			"server/dhcpleasequery.c:234 (dhcpleasequery); server/dhcpleasequery.c:214 (relay subnet scope or root group), server/dhcpleasequery.c:219 (classes)", Pool|Host,
			"dhcpleasequery builds its option state from the relay's subnet chain and classes only"),
		perLease(param(229, "adaptive-lease-time-threshold", tUint(8), "50", "pool use percentage above which leases are shortened"),
			"server/dhcp.c:2775; "+ackLease, 0, ""),
		perLease(param(230, "do-reverse-updates", tFlag(), "true", "whether to update the PTR record"),
			"server/ddns.c:482 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		perLease(param(231, "fqdn-reply", tFlag(), "true", "send the client-fqdn option in replies"),
			"server/ddns.c:636 (ddns_updates, called at server/dhcp.c:3186); "+ackLease, 0, ""),
		unsupported(param(232, "preferred-lifetime", tLeaseTime(), "3600", "DHCPv6 preferred lifetime"), reasonV6,
			"server/dhcpv6.c:3830; server/dhcpv6.c:5105"),
		unsupported(param(233, "dhcpv6-lease-file-name", tText(), `"/var/lib/dhcp/dhcpd6.leases"`, "DHCPv6 lease database path"), reasonV6,
			"server/dhcpd.c:1124"),
		unsupported(param(234, "dhcpv6-pid-file-name", tText(), `"/run/dhcpd6.pid"`, "DHCPv6 PID file path"), reasonV6,
			"server/dhcpd.c:1138"),
		unsupported(param(235, "limit-addrs-per-ia", tUint(32), "1", "DHCPv6 addresses per IA"), reasonV6,
			"server/dhcpv6.c:2726"),
		unsupported(param(236, "limit-prefs-per-ia", tUint(32), "1", "DHCPv6 prefixes per IA"), reasonV6,
			"server/dhcpv6.c:4670"),
		startup(param(239, "delayed-ack", tUint(16), "28", "number of DHCPACKs queued before a lease file commit (row compiled under DELAYED_ACK, default yes)"),
			"server/dhcpd.c:1347"),
		startup(param(240, "max-ack-delay", tUint(32), "250000", "longest time in microseconds an ACK is delayed"),
			"server/dhcpd.c:1370"),
		unsupported(param(243, "ldap-server", tText(), `"ldap.example.com"`, "LDAP server"), reasonLDAP, "server/ldap.c:1347"),
		unsupported(param(244, "ldap-port", tUint(32), "389", "LDAP port"), reasonLDAP, "server/ldap.c:1350"),
		unsupported(param(245, "ldap-username", tText(), `"cn=dhcp"`, "LDAP bind DN"), reasonLDAP, "server/ldap.c:1431"),
		unsupported(param(246, "ldap-password", tText(), `"x"`, "LDAP bind password"), reasonLDAP, "server/ldap.c:1432"),
		unsupported(param(247, "ldap-base-dn", tText(), `"dc=example,dc=com"`, "LDAP search base"), reasonLDAP, "server/ldap.c:1351"),
		unsupported(param(248, "ldap-method", tEnum(ldapMethods...), "static", "LDAP read method ("+enumNote+")"), reasonLDAP, "server/ldap.c:1352"),
		unsupported(param(249, "ldap-debug-file", tText(), `"/tmp/ldap.log"`, "LDAP debug log path"), reasonLDAP, "server/ldap.c:1354"),
		unsupported(param(250, "ldap-dhcp-server-cn", tText(), `"dhcp"`, "LDAP server object name"), reasonLDAP, "server/ldap.c:1349"),
		unsupported(param(251, "ldap-referrals", tFlag(), "off", "follow LDAP referrals"), reasonLDAP, "server/ldap.c:1355"),
		unsupported(param(253, "ldap-ssl", tEnum(ldapSSLUsage...), "off", "LDAP TLS mode ("+enumNote+")"), reasonLDAP, "server/ldap.c:1359"),
		unsupported(param(254, "ldap-tls-reqcert", tEnum(ldapTLSReqcert...), "demand", "LDAP certificate check ("+enumNote+")"), reasonLDAP, "server/ldap.c:1362"),
		unsupported(param(255, "ldap-tls-ca-file", tText(), `"/etc/ssl/ca.pem"`, "LDAP CA file"), reasonLDAP, "server/ldap.c:1363"),
		unsupported(param(256, "ldap-tls-ca-dir", tText(), `"/etc/ssl/certs"`, "LDAP CA directory"), reasonLDAP, "server/ldap.c:1364"),
		unsupported(param(257, "ldap-tls-cert", tText(), `"/etc/ssl/c.pem"`, "LDAP client certificate"), reasonLDAP, "server/ldap.c:1365"),
		unsupported(param(258, "ldap-tls-key", tText(), `"/etc/ssl/k.pem"`, "LDAP client key"), reasonLDAP, "server/ldap.c:1366"),
		unsupported(param(259, "ldap-tls-crlcheck", tEnum(ldapTLSCRLCheck...), "none", "LDAP CRL check ("+enumNote+")"), reasonLDAP, "server/ldap.c:1367"),
		unsupported(param(260, "ldap-tls-ciphers", tText(), `"HIGH"`, "LDAP TLS ciphers"), reasonLDAP, "server/ldap.c:1368"),
		unsupported(param(261, "ldap-tls-randfile", tText(), `"/dev/urandom"`, "LDAP TLS random source"), reasonLDAP, "server/ldap.c:1369"),
		unsupported(param(262, "ldap-init-retry", tUint(32), "10", "LDAP connection retries"), reasonLDAP, "server/ldap.c:1356"),
		unsupported(param(265, "ldap-gssapi-keytab", tText(), `"/etc/krb5.keytab"`, "LDAP GSSAPI keytab"), reasonLDAP, "server/ldap.c:1382"),
		unsupported(param(266, "ldap-gssapi-principal", tText(), `"dhcp"`, "LDAP GSSAPI principal"), reasonLDAP, "server/ldap.c:1375"),
		perLease(param(269, "dhcp-cache-threshold", tUint(8), "25", "lease age percentage under which a lease is reused unchanged"),
			"server/dhcp.c:5782 (reuse_lease, called at server/dhcp.c:3204); "+ackLease, 0, ""),
		startup(param(270, "dont-use-fsync", tFlag(), "false", "skip fsync on the lease file"),
			"server/dhcpd.c:1387"),
		startup(param(271, "ddns-local-address4", tIPv4OrHost(), "192.0.2.1", "source address of DNS update messages"),
			"server/dhcpd.c:1269"),
		unsupported(param(272, "ddns-local-address6", tIPv6(), "2001:db8::1", "IPv6 source address of DNS update messages"), reasonV6,
			"server/dhcpd.c:1281"),
		perLease(param(273, "ignore-client-uids", tFlag(), "true", "do not record client identifiers on leases"),
			"server/dhcp.c:3013; "+ackLease, 0, ""),
		perLease(param(274, "log-threshold-low", tUint(8), "40", "pool use percentage that resets the high-use warning"),
			"server/dhcp.c:2154 (check_pool_threshold, called at server/dhcp.c:2830); "+ackLease, 0, ""),
		perLease(param(275, "log-threshold-high", tUint(8), "80", "pool use percentage that logs a warning"),
			"server/dhcp.c:2126 (check_pool_threshold, called at server/dhcp.c:2830); "+ackLease, 0, ""),
		perLease(param(276, "echo-client-id", tFlag(), "true", "echo the client identifier in replies"),
			"server/dhcp.c:2037 (echo_client_id, called at server/dhcp.c:3450 and from nak_lease at :1885); "+ackLease, 0, ""),
		startup(param(277, "server-id-check", tFlag(), "true", "drop requests addressed to another server identifier"),
			"server/dhcpd.c:1395"),
		unsupported(param(278, "prefix-length-mode", tEnum(prefixLengthModes...), "exact", "DHCPv6 prefix length selection ("+enumNote+")"), reasonV6,
			"server/dhcpd.c:1404"),
		unsupported(param(279, "dhcpv6-set-tee-times", tFlag(), "true", "DHCPv6 T1/T2 calculation"), reasonV6,
			"server/dhcpv6.c:8417"),
		startup(param(280, "abandon-lease-time", tLeaseTime(), "86400", "how long an abandoned lease stays unusable"),
			"server/dhcpd.c:1419"),
		unsupported(param(282, "use-eui-64", tFlag(), "true", "DHCPv6 EUI-64 addresses (row compiled under EUI_64)"), reasonV6,
			"server/mdb6.c:2698"),
		unsupported(param(283, "persist-eui-64-leases", tFlag(), "true", "write DHCPv6 EUI-64 leases (row compiled under EUI_64)"), reasonV6,
			"server/dhcpd.c:1442"),
		startup(param(286, "check-secs-byte-order", tFlag(), "true", "accept little-endian secs fields in failover load balancing"),
			"server/dhcpd.c:1433"),
		// Not DHCPv6-only: get_conflict_mask feeds both the v4 and v6 DDNS paths.
		startup(param(288, "ddns-dual-stack-mixed-mode", tFlag(), "false", "relax DDNS guard checks for dual-stack clients"),
			"server/ddns.c:2291 (get_conflict_mask); "+conflictMask),
		startup(param(289, "ddns-guard-id-must-match", tFlag(), "true", "require the DHCID guard record to match"),
			"server/ddns.c:2299 (get_conflict_mask); "+conflictMask),
		startup(param(290, "ddns-other-guard-is-dynamic", tFlag(), "false", "let a dynamic entry replace another guard type"),
			"server/ddns.c:2307 (get_conflict_mask); "+conflictMask),
		unsupported(param(291, "release-on-roam", tFlag(), "true", "release DHCPv6 leases when the client moves link"), reasonV6,
			"server/dhcpd.c:1457 (under DHCPv6, sets do_release_on_roam used only at server/dhcpv6.c:8507)"),
		unsupported(param(292, "local-address6", tIPv6(), "2001:db8::1", "DHCPv6 listening address"), reasonV6,
			"server/dhcpd.c:1152"),
		unsupported(param(293, "bind-local-address6", tFlag(), "true", "bind the DHCPv6 socket to local-address6"), reasonV6,
			"server/dhcpd.c:1165"),
		perLease(param(294, "ping-cltt-secs", tLeaseTimeAs(ValueType{Kind: KindDuration}), "60", "skip the ping when the lease was last used this recently"),
			"server/dhcp.c:3644 (do_ping_check, called at server/dhcp.c:3575); "+ackLease, 0, ""),
		perLease(param(295, "ping-timeout-ms", tLeaseTimeAs(ValueType{Kind: KindUint, Bits: 32}), "500", "ping reply wait in milliseconds"),
			"server/dhcp.c:3680 (do_ping_check, called at server/dhcp.c:3575); "+ackLease, 0, ""),
	)
}
