package expr

import (
	"slices"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// fakeOptions is an OptionResolver over a fixed set of "space.name" keys.
type fakeOptions map[string]Type

func (f fakeOptions) Option(space, name string) (OptionInfo, bool) {
	if space == "" {
		space = "dhcp"
	}
	t, ok := f[space+"."+name]
	return OptionInfo{Type: t}, ok
}

var testOpts = fakeOptions{
	"dhcp.host-name":                   Data,
	"dhcp.dhcp-client-identifier":      Data,
	"dhcp.dhcp-lease-time":             Numeric,
	"dhcp.agent.circuit-id":            Data,
	"agent.circuit-id":                 Data,
	"dhcp6.client-id":                  Data,
	"dhcp.vendor-class-identifier":     Data,
	"dhcp.dhcp-parameter-request-list": Data,
}

// parseAny parses src as a whole expression in the "any" context.
func parseAny(t *testing.T, src string) Node {
	t.Helper()
	n, rest, err := Parse(sig(t, src), Any)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	if len(rest) != 1 || rest[0].Kind != lexer.EOF {
		t.Fatalf("parse %q: %d tokens left", src, len(rest))
	}
	return n
}

func kinds(ps []Problem) []ProblemKind {
	var out []ProblemKind
	for _, p := range ps {
		out = append(out, p.Kind)
	}
	return out
}

type checkCase struct {
	src   string
	want  Type
	ctx   Context
	funcs map[string]int
	kinds []ProblemKind
}

func runChecks(t *testing.T, cases []checkCase) {
	t.Helper()
	for _, c := range cases {
		got := kinds(Check(parseAny(t, c.src), c.want, c.ctx, testOpts, c.funcs))
		if !slices.Equal(got, c.kinds) {
			t.Errorf("Check(%q, %v, %b) = %v, want %v", c.src, c.want, c.ctx, got, c.kinds)
		}
	}
}

func TestTypes(t *testing.T) {
	const all = Packet | Lease
	runChecks(t, []checkCase{
		// `if substring(…)`: a data expression where a boolean is required.
		{"substring(option host-name, 0, 3)", Boolean, all, nil, []ProblemKind{TypeMismatch}},
		// `option x = exists y`: a boolean where data is required.
		{"exists host-name", Data, all, nil, []ProblemKind{TypeMismatch}},
		{"substring(option host-name, 0, 3) = \"abc\"", Boolean, all, nil, nil},
		{"extract-int(option host-name, 8) + 1", Numeric, all, nil, nil},
		{"extract-int(option host-name, 8)", DataOrNumeric, all, nil, nil},
		{"option host-name", DataOrNumeric, all, nil, nil},
		{"exists host-name", DataOrNumeric, all, nil, []ProblemKind{TypeMismatch}},
		{"concat(option host-name, \"x\")", Numeric, all, nil, []ProblemKind{TypeMismatch}},
		{"not known", Boolean, all, nil, nil},
		{"myvar", Boolean, all, nil, nil}, // variables are "any"
		{"lease-time", Data, all, nil, []ProblemKind{TypeMismatch}},
	})

	// `substring(a, "x", 1)`: dhcpd's parser refuses it already, so build
	// the tree by hand to prove Check verifies argument types itself.
	at := pos.Pos{Line: 1, Col: 14}
	n := &Call{P: pos.Pos{Line: 1, Col: 1}, Name: "substring", T: Data, Args: []Node{
		&VarRef{P: pos.Pos{Line: 1, Col: 11}, Name: "a"},
		&Literal{P: at, Kind: LitString, Bytes: []byte("x")},
		&Literal{P: pos.Pos{Line: 1, Col: 19}, Kind: LitNumber, Num: 1},
	}}
	got := Check(n, Data, 0, testOpts, nil)
	if len(got) != 1 || got[0].Kind != TypeMismatch || got[0].Pos != at {
		t.Errorf("substring(a, \"x\", 1): got %+v, want one TypeMismatch at %v", got, at)
	}

	// Mixed operand types in a hand-built comparison.
	b := &Binary{Op: "=", L: &Literal{Kind: LitNumber, Num: 1}, R: &Literal{Kind: LitString}}
	if k := kinds(Check(b, Boolean, 0, nil, nil)); !slices.Equal(k, []ProblemKind{TypeMismatch}) {
		t.Errorf("1 = \"\": got %v, want TypeMismatch", k)
	}
}

func TestNamesAndOptions(t *testing.T) {
	runChecks(t, []checkCase{
		{"option no-such-option", Data, Packet, nil, []ProblemKind{UnknownOption}},
		{"exists nope.circuit-id", Boolean, Packet, nil, []ProblemKind{UnknownOption}},
		{"config-option nope", Data, Packet, nil, []ProblemKind{UnknownOption}},
		{"option agent.circuit-id", Data, Packet, nil, nil},
		{"option dhcp6.client-id", Data, Packet, nil, nil},
		{"myfn(1, \"x\")", Data, Packet, nil, []ProblemKind{UnknownFunction}},
		{"myfn(1, \"x\")", Data, Packet, map[string]int{"myfn": 2}, nil},
		{"myfn(1)", Data, Packet, map[string]int{"myfn": 2}, []ProblemKind{ArityMismatch}},
		{"ns-update(\"a\")", Data, Packet, nil, []ProblemKind{Unsupported}},
		// A problem inside an argument is found too.
		{"concat(option nope, myfn(1))", Data, Packet, nil, []ProblemKind{UnknownOption, UnknownFunction}},
	})
	// Without a resolver, option names are not checked.
	if p := Check(parseAny(t, "option no-such-option"), Data, Packet, nil, nil); len(p) != 0 {
		t.Errorf("nil resolver: got %v", p)
	}
	for _, name := range []string{"execute", "ns-update", "update", "delete"} {
		f, ok := Lookup(name)
		if !ok || f.Unsupported == "" {
			t.Errorf("Lookup(%q) = %+v, %v; want an Unsupported entry", name, f, ok)
		}
	}
	if f, _ := Lookup("execute"); f != nil && f.Unsupported != reasonExecute {
		t.Errorf("execute reason = %q", f.Unsupported)
	}
}

// TestNoMeaning covers each context flag with a function the source proves
// yields no value outside it (cites in functions.go):
//   - Lease: leased-address, tree.c:1825-1830 (`if (!lease) … return 0`).
//   - Packet: known, tree.c:957-962 (`if (!packet) return 0`).
//   - host-decl-name, tree.c:1881-1884 (`!lease || !lease->host`): Lease.
//   - option / config-option: Packet, tree.c:1315/1335 with in_options and
//     cfg_options NULL in lease events (mdb.c:1532, :1596).
//   - ClientState: client-state, tree.c:2656-2662; dhcpd's server code
//     always passes a null client_state.
func TestNoMeaning(t *testing.T) {
	runChecks(t, []checkCase{
		{"leased-address", Data, Packet, nil, []ProblemKind{NoMeaning}},
		{"leased-address", Data, Lease, nil, nil},
		{"lease-time", Numeric, Packet, nil, []ProblemKind{NoMeaning}},
		{"known", Boolean, Lease, nil, []ProblemKind{NoMeaning}},
		{"known", Boolean, Packet, nil, nil},
		{"packet(0, 4)", Data, 0, nil, []ProblemKind{NoMeaning}},
		// hardware: client_state, packet or lease (tree.c:1355-1405).
		{"hardware", Data, 0, nil, []ProblemKind{NoMeaning}},
		{"hardware", Data, Lease, nil, nil},
		{"filename", Data, Lease, nil, []ProblemKind{NoMeaning}},
		{"host-decl-name", Data, Packet, nil, []ProblemKind{NoMeaning}},
		{"host-decl-name", Data, Lease, nil, nil},
		{"option host-name", Data, Lease, nil, []ProblemKind{NoMeaning}},
		{"option host-name", Data, Packet, nil, nil},
		{"config-option host-name", Data, Lease, nil, []ProblemKind{NoMeaning}},
		{"concat(option host-name, \"a\")", Data, Lease, nil, []ProblemKind{NoMeaning}},
		{"concat(option host-name, \"a\")", Data, Packet, nil, nil},
		{"substring(option host-name, 0, 3)", Data, Lease, nil, []ProblemKind{NoMeaning}},
		{"config-option host-name", Data, Packet, nil, nil},
		// exists names an option but yields false without one (T:938).
		{"exists host-name", Boolean, Lease, nil, nil},
		{"client-state", Numeric, Packet | Lease, nil, []ProblemKind{NoMeaning}},
		{"client-state", Numeric, ClientState, nil, nil},
		// Context-free functions never get NoMeaning.
		{"static", Boolean, 0, nil, nil},
		{"gethostname()", Data, 0, nil, nil},
		// Nested: the problem is reported at the inner call.
		{"concat(\"a\", leased-address)", Data, 0, nil, []ProblemKind{NoMeaning}},
	})
	n := parseAny(t, "concat(\"a\", leased-address)")
	p := Check(n, Data, 0, testOpts, nil)
	if len(p) != 1 || p[0].Pos != n.(*Call).Args[1].Pos() {
		t.Errorf("NoMeaning position: got %+v", p)
	}
}

// producible is every expr_op that parse_non_binary (P:3554-4460) and
// parse_expression (P:4509-4609) can produce, from the grep of
// `op = expr_` / `next_op = expr_` over those lines.
var producible = []string{
	"expr_check", "expr_not", "expr_exists", "expr_static", "expr_known",
	"expr_substring", "expr_suffix", "expr_lcase", "expr_ucase",
	"expr_concat", "expr_binary_to_ascii", "expr_reverse",
	"expr_pick_first_value", "expr_option", "expr_config_option",
	"expr_hardware", "expr_leased_address", "expr_client_state",
	"expr_filename", "expr_sname", "expr_lease_time", "expr_null",
	"expr_host_decl_name", "expr_packet", "expr_const_data",
	"expr_extract_int8", "expr_extract_int16", "expr_extract_int32",
	"expr_encode_int8", "expr_encode_int16", "expr_encode_int32",
	"expr_const_int", "expr_variable_exists", "expr_gethostname",
	"expr_host_lookup", "expr_v6relay", "expr_variable_reference",
	"expr_funcall", "expr_arg",
	"expr_equal", "expr_not_equal", "expr_regex_match", "expr_iregex_match",
	"expr_and", "expr_or", "expr_add", "expr_subtract", "expr_multiply",
	"expr_divide", "expr_remainder", "expr_binary_and", "expr_binary_or",
	"expr_binary_xor",
}

func TestEveryOperatorCatalogued(t *testing.T) {
	for _, op := range producible {
		name, ok := exprOps[op]
		if !ok {
			t.Errorf("%s: no catalogue mapping", op)
			continue
		}
		f, ok := Lookup(name)
		if !ok {
			t.Errorf("%s → %q: not in the catalogue", op, name)
			continue
		}
		if f.Unsupported != "" || f.Source == "" || f.Meaning == "" {
			t.Errorf("%s → %q: want a supported entry with meaning and source, got %+v", op, name, f)
		}
	}
	// The DNS-update operators exist in enum expr_op but no parser case
	// makes them; they map to Unsupported entries.
	for _, op := range []string{"expr_dns_transaction", "expr_ns_add", "expr_ns_delete", "expr_ns_exists", "expr_ns_not_exists"} {
		f, ok := Lookup(exprOps[op])
		if !ok || f.Unsupported == "" {
			t.Errorf("%s: want an Unsupported entry", op)
		}
	}
	// Every keyword form the parser builds is catalogued with its type.
	for k, typ := range noArg {
		if f, ok := Lookup(k); !ok || f.Result != typ || len(f.Args) != 0 {
			t.Errorf("noArg %q: catalogue %+v", k, f)
		}
	}
	for k, fa := range fixedArgs {
		f, ok := Lookup(k)
		if !ok || f.Result != fa.typ || len(f.Args) != len(fa.spec) {
			t.Errorf("fixedArgs %q: catalogue %+v", k, f)
			continue
		}
		for i, c := range fa.spec {
			if (c == 'n') != (f.Args[i] == Numeric) {
				t.Errorf("fixedArgs %q arg %d: catalogue %v", k, i, f.Args[i])
			}
		}
	}
	// Every catalogue entry carries a source cite.
	for _, f := range catalogue {
		if f.Source == "" {
			t.Errorf("%q: no source", f.Name)
		}
	}
}

// TestOptionRefArgument: an option reference used as a value argument is
// type-checked like any other node (only exists/config-option name it).
func TestOptionRefArgument(t *testing.T) {
	at := pos.Pos{Line: 1, Col: 18}
	n := &Call{Name: "substring", T: Data, Args: []Node{
		&Literal{Kind: LitString, Bytes: []byte("a")},
		&OptionRef{P: at, Name: "host-name"},
		&Literal{Kind: LitNumber, Num: 1},
	}}
	got := Check(n, Data, Packet, testOpts, nil)
	if len(got) != 1 || got[0].Kind != TypeMismatch || got[0].Pos != at {
		t.Errorf("substring(\"a\", option host-name, 1): got %+v, want TypeMismatch at %v", got, at)
	}
}
