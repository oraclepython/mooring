package expr

// This file is the function and operator catalogue of the dhcp-eval(5)
// language as ISC-DHCP 4.4.3-P1 implements it. Cites: P = common/parse.c
// (parse_non_binary :3554, parse_expression :4463), T = common/tree.c
// (evaluate_boolean_expression :694, evaluate_data_expression :1126,
// evaluate_numeric_expression :2229, is_boolean_expression :3031,
// is_data_expression :3048, is_numeric_expression :3078).

// Context is the set of things available where an expression is evaluated.
// The flags are the evaluator's inputs that some functions cannot do
// without (the packet, lease and client_state arguments of evaluate_*).
type Context uint16

// The context flags. A flag means the thing may be present at run time;
// Check refuses a function only when none of the flags it needs can be
// present. The cites are for the DHCPv4 server (ns10 runs dhcpd -4).
const (
	// Packet: a client packet is being evaluated (class matching, option
	// evaluation while answering a client).
	Packet Context = 1 << iota
	// Lease: a lease is at hand, as inside `on commit|release|expiry` and
	// while building a lease's options.
	Lease
	// ClientState: dhclient's client state. dhcpd's server code always
	// passes a null client_state (every evaluate_* / execute_statements
	// call in server/*.c passes `(struct client_state *)0` or NULL), so a
	// dhcpd.conf never has it.
	ClientState
)

// Func is one catalogue entry: a keyword form, an operator or a literal
// kind. Args lists the argument types (operands, for operators); with
// Variadic the last one repeats. NeedsContext is the set of contexts of which
// at least one must be present, or the source proves the function yields
// no value. Unsupported, when set,
// is the reason Mooring refuses the function.
type Func struct {
	Name         string
	Args         []Type
	Variadic     bool
	Result       Type
	Meaning      string
	Source       string
	Unsupported  string
	NeedsContext Context
}

// The reasons for Unsupported entries.
const (
	reasonExecute = "execute runs programs on the DHCP server; Mooring never writes it"
	reasonDNS     = "DNS-update expressions were removed from dhcpd 4.4"
)

// Literal and reference pseudo-names: they cannot clash with a dhcpd name.
const (
	nameString   = "<string>"
	nameHex      = "<hex>"
	nameNumber   = "<number>"
	nameVariable = "<variable>"
	nameFuncall  = "<funcall>"
	nameArg      = "<arg>"
)

// Short type names for the catalogue table.
const (
	tb = Boolean
	td = Data
	tn = Numeric
	ta = Any
)

// catalogue lists every function, operator and literal kind.
var catalogue = []Func{
	// Boolean.
	{Name: "check", Args: []Type{td}, Result: tb, Meaning: "is the packet in the named class collection (only \"default\" exists)", Source: "P:3573 T:716"},
	// T:938: with no in_options the result is false, still a value.
	{Name: "exists", Args: []Type{td}, Result: tb, Meaning: "is the option present in the incoming options", Source: "P:3640 T:936"},
	{Name: "defined", Args: []Type{ta}, Result: tb, Meaning: "is the variable bound in the current scope", Source: "P:4304 T:989"},
	{Name: "known", Result: tb, Meaning: "does the client match a host declaration", Source: "P:3664 T:956-962 (no packet: return 0)", NeedsContext: Packet},
	{Name: "static", Result: tb, Meaning: "is the lease a static (host) lease; false without a lease", Source: "P:3657 T:970"},
	{Name: "not", Args: []Type{tb}, Result: tb, Meaning: "boolean negation", Source: "P:3596 T:919"},
	{Name: "=", Args: []Type{DataOrNumeric, DataOrNumeric}, Result: tb, Meaning: "equality of two data or two numeric values", Source: "P:4524 T:726"},
	{Name: "!=", Args: []Type{DataOrNumeric, DataOrNumeric}, Result: tb, Meaning: "inequality of two data or two numeric values", Source: "P:4509 T:727"},
	{Name: "~=", Args: []Type{td, td}, Result: tb, Meaning: "regular expression match", Source: "P:4529 T:798"},
	{Name: "~~", Args: []Type{td, td}, Result: tb, Meaning: "case-insensitive regular expression match", Source: "P:4529 T:793"},
	{Name: "and", Args: []Type{tb, tb}, Result: tb, Meaning: "boolean and", Source: "P:4558 T:865"},
	{Name: "or", Args: []Type{tb, tb}, Result: tb, Meaning: "boolean or", Source: "P:4563 T:892"},

	// Data.
	{Name: "substring", Args: []Type{td, tn, tn}, Result: td, Meaning: "bytes of data from offset, at most length", Source: "P:3671 T:1151"},
	{Name: "suffix", Args: []Type{td, tn}, Result: td, Meaning: "last length bytes of data", Source: "P:3740 T:1201"},
	{Name: "lcase", Args: []Type{td}, Result: td, Meaning: "data in lower case", Source: "P:3767 T:1241"},
	{Name: "ucase", Args: []Type{td}, Result: td, Meaning: "data in upper case", Source: "P:3785 T:1277"},
	{Name: "concat", Args: []Type{td, td}, Variadic: true, Result: td, Meaning: "concatenation of two or more data values", Source: "P:3804 T:1502"},
	{Name: "binary-to-ascii", Args: []Type{tn, tn, td, td}, Result: td, Meaning: "data as text in base, width bits per number, separated", Source: "P:3846 T:1636"},
	{Name: "reverse", Args: []Type{tn, td}, Result: td, Meaning: "data with its width-byte chunks reversed", Source: "P:3889 T:1764"},
	{Name: "pick-first-value", Args: []Type{td}, Variadic: true, Result: td, Meaning: "the first argument that yields a value", Source: "P:3916 T:1848"},
	// option and config-option: T:1315/T:1335 yield nothing without
	// in_options/cfg_options, which the v4 server leaves NULL when no
	// packet is evaluated (lease events: server/mdb.c:1532, :1596).
	{Name: "option", Args: []Type{td}, Result: td, Meaning: "the option's value from the incoming options", Source: "P:3954 T:1314-1323 (no in_options: s0 = 0); mdb.c:1532,1596", NeedsContext: Packet},
	{Name: "config-option", Args: []Type{td}, Result: td, Meaning: "the option's value as configured for this client", Source: "P:3955 T:1334-1343 (no cfg_options: s0 = 0); mdb.c:1532,1596", NeedsContext: Packet},
	{Name: "hardware", Result: td, Meaning: "the client's hardware type and address", Source: "P:3974 T:1355-1405 (client_state, packet->raw or lease, else return 0)", NeedsContext: Packet | Lease},
	{Name: "leased-address", Result: td, Meaning: "the lease's IP address", Source: "P:3981 T:1824-1830 (no lease: return 0)", NeedsContext: Lease},
	{Name: "filename", Result: td, Meaning: "the packet's boot file name field", Source: "P:3995 T:1959-1984 (no packet: s0 = 0)", NeedsContext: Packet},
	{Name: "server-name", Result: td, Meaning: "the packet's server name field", Source: "P:4002 T:1991-2016 (no packet: s0 = 0)", NeedsContext: Packet},
	{Name: "null", Result: td, Meaning: "the empty value", Source: "P:4016 T:1901"},
	{Name: "host-decl-name", Result: td, Meaning: "the name of the host declaration the lease belongs to", Source: "P:4023 T:1880-1884 (!lease || !lease->host: return 0; lease->host is set for any client matching a host, dhcp.c:3047, mdb.c:1722)", NeedsContext: Lease},
	{Name: "packet", Args: []Type{tn, tn}, Result: td, Meaning: "raw bytes of the client packet", Source: "P:4030 T:1415-1419 (no raw packet: return 0)", NeedsContext: Packet},
	{Name: "encode-int", Args: []Type{tn, tn}, Result: td, Meaning: "a number as 8, 16 or 32-bit network-order data", Source: "P:4134 T:1545-1606"},
	{Name: "gethostname", Result: td, Meaning: "the DHCP server's host name", Source: "P:4331 T:2023"},
	{Name: "gethostbyname", Args: []Type{td}, Result: td, Meaning: "an address the name resolves to (DNS lookup)", Source: "P:4346 T:1490 (expr_host_lookup)"},
	// UNSURE: T:2083 returns 0 for a non-zero hop without a relayed
	// packet, but hop 0 evaluates the option anyway; no refusal.
	{Name: "v6relay", Args: []Type{tn, td}, Result: td, Meaning: "an option from the given DHCPv6 relay hop", Source: "P:4370 T:2069"},
	{Name: nameString, Result: td, Meaning: "a string constant", Source: "P:4057 (expr_const_data) T:1479"},
	{Name: nameHex, Result: td, Meaning: "a colon-separated hex constant", Source: "P:4214 P:3454 (expr_const_data) T:1479"},

	// Numeric.
	{Name: "extract-int", Args: []Type{td, tn}, Result: tn, Meaning: "an 8, 16 or 32-bit network-order number from data", Source: "P:4064 T:2296-2334"},
	{Name: "lease-time", Result: tn, Meaning: "seconds until the lease expires", Source: "P:4009 T:2362-2366 (no lease: return 0)", NeedsContext: Lease},
	{Name: "client-state", Result: tn, Meaning: "dhclient's state (booting, reboot, …)", Source: "P:3988 T:2655-2662 (no client_state: return 0)", NeedsContext: ClientState},
	{Name: nameNumber, Result: tn, Meaning: "a decimal constant", Source: "P:4201 (expr_const_int) T:2355"},
	{Name: "+", Args: []Type{tn, tn}, Result: tn, Meaning: "sum", Source: "P:4568 T:2431"},
	// "-": dhcpd 4.4.3-P1 never lexes the MINUS token (common/conflex.c:687-691
	// tests the terminator), so P:4573 is unreachable and any subtraction
	// fails to parse (probed); kept for the enum expr_op mapping.
	{Name: "-", Args: []Type{tn, tn}, Result: tn, Meaning: "difference; unreachable in dhcpd 4.4.3-P1, which never lexes MINUS", Source: "P:4573 T:2458; conflex.c:687-691"},
	{Name: "*", Args: []Type{tn, tn}, Result: tn, Meaning: "product", Source: "P:4583 T:2485"},
	{Name: "/", Args: []Type{tn, tn}, Result: tn, Meaning: "quotient", Source: "P:4578 T:2512"},
	{Name: "%", Args: []Type{tn, tn}, Result: tn, Meaning: "remainder", Source: "P:4588 T:2543"},
	{Name: "&", Args: []Type{tn, tn}, Result: tn, Meaning: "bitwise and", Source: "P:4593 T:2574"},
	{Name: "|", Args: []Type{tn, tn}, Result: tn, Meaning: "bitwise or", Source: "P:4598 T:2601"},
	{Name: "^", Args: []Type{tn, tn}, Result: tn, Meaning: "bitwise exclusive or", Source: "P:4603 T:2628"},

	// Any: dhcpd cannot know the type while parsing.
	{Name: nameVariable, Result: ta, Meaning: "the value of a variable set with `set`", Source: "P:4416 T:1907 T:2381"},
	{Name: nameFuncall, Args: []Type{ta}, Variadic: true, Result: ta, Meaning: "a call of a function declared with `define`", Source: "P:4424 T:1935 T:2409"},
	{Name: nameArg, Result: ta, Meaning: "one argument of a user function call", Source: "P:4432 T:1117"},

	// Unsupported.
	{Name: "execute", Args: []Type{td}, Variadic: true, Result: ta, Meaning: "run an external program (a statement, not an expression)", Source: "P:2486 (parse_executable_statement)", Unsupported: reasonExecute},
	{Name: "ns-update", Result: ta, Meaning: "DNS update transaction (with its update, delete, exists and not exists forms)", Source: "includes/tree.h:164 expr_dns_transaction; no case in P:3554-4460", Unsupported: reasonDNS},
	{Name: "update", Result: ta, Meaning: "DNS update: add a record", Source: "includes/tree.h:166 expr_ns_add; conflex.c:1536 tokenises UPDATE, P has no case", Unsupported: reasonDNS},
	{Name: "delete", Result: ta, Meaning: "DNS update: delete a record", Source: "includes/tree.h:167 expr_ns_delete; conflex.c:923 tokenises TOKEN_DELETE, P has no case", Unsupported: reasonDNS},
}

// constants are the keyword constants of P:4225-4303: DNS rcodes and
// dhclient states. Each parses to expr_const_int.
var constants = []struct{ name, src string }{
	{"ns-formerr", "P:4225"}, {"ns-noerror", "P:4236"}, {"ns-notauth", "P:4240"},
	{"ns-notimp", "P:4244"}, {"ns-notzone", "P:4248"}, {"ns-nxdomain", "P:4252"},
	{"ns-nxrrset", "P:4256"}, {"ns-refused", "P:4260"}, {"ns-servfail", "P:4264"},
	{"ns-yxdomain", "P:4268"}, {"ns-yxrrset", "P:4272"},
	{"booting", "P:4276"}, {"reboot", "P:4280"}, {"select", "P:4284"},
	{"request", "P:4288"}, {"bound", "P:4292"}, {"renew", "P:4296"},
	{"rebind", "P:4300"},
}

// exprOps maps each enum expr_op (includes/tree.h:131) that has a catalogue
// entry to that entry's name. expr_none, expr_match, expr_encapsulate,
// expr_function and expr_concat_dclist are internal and never written.
var exprOps = map[string]string{
	"expr_check": "check", "expr_not": "not", "expr_exists": "exists",
	"expr_static": "static", "expr_known": "known",
	"expr_substring": "substring", "expr_suffix": "suffix",
	"expr_lcase": "lcase", "expr_ucase": "ucase", "expr_concat": "concat",
	"expr_binary_to_ascii": "binary-to-ascii", "expr_reverse": "reverse",
	"expr_pick_first_value": "pick-first-value", "expr_option": "option",
	"expr_config_option": "config-option", "expr_hardware": "hardware",
	"expr_leased_address": "leased-address", "expr_client_state": "client-state",
	"expr_filename": "filename", "expr_sname": "server-name",
	"expr_lease_time": "lease-time", "expr_null": "null",
	"expr_host_decl_name": "host-decl-name", "expr_packet": "packet",
	"expr_const_data":   nameString,
	"expr_extract_int8": "extract-int", "expr_extract_int16": "extract-int",
	"expr_extract_int32": "extract-int",
	"expr_encode_int8":   "encode-int", "expr_encode_int16": "encode-int",
	"expr_encode_int32": "encode-int",
	"expr_const_int":    nameNumber, "expr_variable_exists": "defined",
	"expr_gethostname": "gethostname", "expr_host_lookup": "gethostbyname",
	"expr_v6relay": "v6relay", "expr_variable_reference": nameVariable,
	"expr_funcall": nameFuncall, "expr_arg": nameArg,
	"expr_equal": "=", "expr_not_equal": "!=", "expr_regex_match": "~=",
	"expr_iregex_match": "~~", "expr_and": "and", "expr_or": "or",
	"expr_add": "+", "expr_subtract": "-", "expr_multiply": "*",
	"expr_divide": "/", "expr_remainder": "%", "expr_binary_and": "&",
	"expr_binary_or": "|", "expr_binary_xor": "^",
	"expr_dns_transaction": "ns-update", "expr_ns_add": "update",
	"expr_ns_delete": "delete", "expr_ns_exists": "ns-update",
	"expr_ns_not_exists": "ns-update",
}

var byName = func() map[string]*Func {
	for _, c := range constants {
		catalogue = append(catalogue, Func{Name: c.name, Result: Numeric,
			Meaning: "a constant (DNS rcode or dhclient state)", Source: c.src + " (expr_const_int) T:2355"})
	}
	m := make(map[string]*Func, len(catalogue))
	for i := range catalogue {
		m[catalogue[i].Name] = &catalogue[i]
	}
	return m
}()

// Lookup returns the catalogue entry for a keyword form or operator name
// (lower case, as Call.Name and Binary.Op hold them).
func Lookup(name string) (*Func, bool) {
	f, ok := byName[name]
	return f, ok
}

// Names returns the name of every catalogue entry (functions, operators,
// literal and reference kinds, constants), in catalogue order.
func Names() []string {
	out := make([]string, len(catalogue))
	for i, f := range catalogue {
		out[i] = f.Name
	}
	return out
}

// Constants returns the keyword constants (DNS rcodes and dhclient
// states), in source order.
func Constants() []string {
	out := make([]string, len(constants))
	for i, c := range constants {
		out[i] = c.name
	}
	return out
}
