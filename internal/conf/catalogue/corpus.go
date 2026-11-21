package catalogue

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

// Fixture is one generated corpus config: a catalogue entry placed in one
// scope skeleton. Name is "<keyword with spaces as _>@<scope>"; a Block
// entry whose keyword also has a Statement entry gets "_block" after the
// keyword, so both forms have distinct names (subclass, failover peer, key).
type Fixture struct{ Name, Text string }

// corpusScopes are the scopes every non-Deferred, non-OptionStatement,
// non-Executable entry
// is placed in.
// Substatements are also placed in substatementScopes.
const (
	corpusScopes       = AllDeclScopes
	substatementScopes = Key | Zone | FailoverPeer
)

// fakeSecret is a fixed, fake base64 TSIG secret (32 zero octets).
const fakeSecret = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// Skeleton building blocks, using documentation addresses (RFC 5737).
const (
	subnetOpen = "subnet 192.0.2.0 netmask 255.255.255.0 {\n"
	peerBody   = "primary;\naddress 192.0.2.1;\nport 647;\npeer address 192.0.2.2;\npeer port 647;\n" +
		"max-response-delay 60;\nmax-unacked-updates 10;\nmclt 3600;\nsplit 128;\nload balance max seconds 3;\n"
	// peerUser is a pool referring to a peer: dhcpd -t fails a peer that
	// no pool refers to (server/failover.c:74).
	peerUser = "subnet 198.51.100.0 netmask 255.255.255.0 {\npool {\nfailover peer %q;\nrange 198.51.100.10 198.51.100.20;\n}\n}\n"
	keyBody  = "algorithm hmac-sha256;\nsecret " + fakeSecret + ";\n"
)

// skeleton is the fixed text around the statement under test: pre opens the
// scope, lines are the scope's own required statements and post closes it.
type skeleton struct {
	pre   string
	lines []string
	post  string
}

// skeletons holds one skeleton per scope. Each is accepted by dhcpd -t and by
// Check with nothing added (TestSkeletonsAcceptedByDhcpd).
var skeletons = map[Scope]skeleton{
	Global:        {},
	SharedNetwork: {pre: "shared-network sn {\n" + subnetOpen + "}\n", post: "}\n"},
	Subnet:        {pre: subnetOpen, post: "}\n"},
	Pool:          {pre: subnetOpen + "pool {\n", lines: []string{"range 192.0.2.100 192.0.2.150;"}, post: "}\n}\n"},
	Group:         {pre: "group {\n", post: "}\n"},
	Host:          {pre: "host h {\n", lines: []string{"hardware ethernet 00:00:5e:00:53:01;"}, post: "}\n"},
	Class:         {pre: "class \"c\" {\n", lines: []string{"match if exists user-class;"}, post: "}\n"},
	Subclass:      {pre: "class \"c\" {\nmatch if exists user-class;\n}\nsubclass \"c\" \"x\" {\n", post: "}\n"},
	Key:           {pre: "key k {\n", lines: strings.Split(strings.TrimSuffix(keyBody, "\n"), "\n"), post: "}\n"},
	Zone:          {pre: "zone example.net. {\n", lines: []string{"primary 192.0.2.53;"}, post: "}\n"},
	FailoverPeer:  {pre: "failover peer \"fp\" {\n", lines: strings.Split(strings.TrimSuffix(peerBody, "\n"), "\n"), post: "}\n" + fmt.Sprintf(peerUser, "fp")},
}

// blockBodies is the minimal body dhcpd needs for a Block entry; a block not
// listed here gets an empty body.
var blockBodies = map[string]string{
	"shared-network": "subnet 203.0.113.0 netmask 255.255.255.0 {\n}\n", // server/confpars.c:2656 (empty shared-network decl)
	"pool":           "range 192.0.2.200 192.0.2.210;\n",                // server/confpars.c:1910 (pool with no address range)
	"failover peer":  peerBody,                                          // server/confpars.c:1163-1180 (required peer settings)
	"key":            keyBody,
	"zone":           "primary 192.0.2.53;\n",
}

// preludes are global declarations an entry's Sample refers to, placed
// before the skeleton: a subclass needs its parent class
// (server/confpars.c:2258), a "members of" permit its class
// (server/confpars.c:1627), a peer reference its peer, a zone key its key and
// a host group statement its group (server/confpars.c:2033), and so on.
var preludes = map[regKey]string{
	{"subclass", Statement}:         "class \"clients\" {\n}\n",
	{"subclass", Block}:             "class \"clients\" {\n}\n",
	{"allow members of", Statement}: "class \"clients\" {\n}\n",
	{"deny members of", Statement}:  "class \"clients\" {\n}\n",
	{"failover peer", Statement}:    "failover peer \"dhcp-failover\" {\n" + peerBody + "}\n",
	{"key", Statement}:              "key rndc-key {\n" + keyBody + "}\n",
	{"group", Statement}:            "group lab {\n}\n",
	// vendor-class and user-class look up a class with the same name and
	// refuse to go on without it (server/confpars.c:2247-2258).
	{"vendor-class", Block}: "class \"MSFT 5.0\" {\n}\n",
	{"user-class", Block}:   "class \"lab\" {\n}\n",
	// omapi-key names a declared key.
	{"omapi-key", Statement}: "key omapi-key {\n" + keyBody + "}\n",
}

// postludes are global declarations placed after the skeleton: a declared
// peer needs a pool that refers to it.
var postludes = map[regKey]string{
	{"failover peer", Statement}: fmt.Sprintf(peerUser, "dhcp-failover"),
	{"failover peer", Block}:     fmt.Sprintf(peerUser, "dhcp-failover"),
}

// Corpus returns every corpus fixture: the statement family (one fixture per
// entry, not Deferred, OptionStatement or Executable, and scope, in Entries order then
// scope order), then the option, value and definition families (see
// optionCorpus, valueCorpus and defCorpus) and the expression families of
// leg 4 (expr:, type:, body:, pair:, case:; see exprCorpus) and the
// semantic family of leg 5b (sem:; see semCorpus) and the parameter-expression
// family (pexpr:; see pexprCorpus). A statement fixture is the scope
// skeleton with the entry's statement (or block) added; a skeleton line that
// is the entry under test is left out, so the fixture checks placement, not
// repetition.
func Corpus() []Fixture {
	items := corpus()
	out := make([]Fixture, len(items))
	for i, it := range items {
		out[i] = it.Fixture
	}
	return out
}

// corpusItem is a fixture with what it was built from: the entry (statement
// family) or the built-in option (option and value families) under test, and
// the scope the statement is in. Definition fixtures have neither.
type corpusItem struct {
	Fixture
	entry *Entry
	opt   *Option
	scope Scope
	// kw is the statement keyword under test of an expression-family
	// fixture (leg 4) that has no entry, and fn the expression catalogue
	// name an expr: fixture uses.
	kw, fn string
}

// corpus builds the fixtures of Corpus with their origin.
func corpus() []corpusItem {
	out := statementCorpus()
	out = append(out, optionCorpus()...)
	out = append(out, valueCorpus()...)
	out = append(out, defCorpus()...)
	out = append(out, exprCorpus()...)
	out = append(out, semCorpus()...)
	return append(out, pexprCorpus()...)
}

// statementCorpus builds the statement family, named "<keyword>@<scope>".
func statementCorpus() []corpusItem {
	es := Entries()
	forms := map[string]int{}
	for _, e := range es {
		forms[e.Keyword]++
	}
	var out []corpusItem
	for _, e := range es {
		if e.Kind == Deferred || e.Kind == OptionStatement || e.Kind == Executable {
			continue // option statements get their own fixture families
		}
		scopes := corpusScopes
		if e.Kind == Substatement {
			scopes |= substatementScopes
		}
		name := strings.ReplaceAll(e.Keyword, " ", "_")
		if e.Form == Block && forms[e.Keyword] > 1 {
			name += "_block"
		}
		for i := range scopeNames {
			sc := Scope(1 << i)
			if scopes&sc == 0 {
				continue
			}
			out = append(out, corpusItem{Fixture{name + "@" + sc.String(), fixtureText(e, sc)}, e, nil, sc, "", ""})
		}
	}
	return out
}

// fixtureText renders entry e placed in scope sc.
func fixtureText(e *Entry, sc Scope) string {
	k := regKey{e.Keyword, e.Form}
	return place(preludes[k], entryText(e), postludes[k], sc, e)
}

// entryText is entry e written out with its Sample: a statement line, or a
// block with the minimal body dhcpd needs.
func entryText(e *Entry) string {
	head := e.Keyword
	if e.Sample != "" {
		head += " " + e.Sample
	}
	if e.Form == Block {
		return head + " {\n" + blockBodies[e.Keyword] + "}\n"
	}
	return head + ";\n"
}

// place renders body (one or more complete lines) inside the skeleton of sc,
// with prelude before and postlude after it. A skeleton line that resolves to
// skip is left out; skip may be nil.
func place(prelude, body, postlude string, sc Scope, skip *Entry) string {
	var b strings.Builder
	b.WriteString(prelude)
	sk := skeletons[sc]
	b.WriteString(sk.pre)
	for _, l := range sk.lines {
		if skip == nil || lineEntry(l) != skip {
			b.WriteString(l + "\n")
		}
	}
	b.WriteString(body)
	b.WriteString(sk.post)
	b.WriteString(postlude)
	return b.String()
}

// lineEntry returns the Statement entry a one-line skeleton statement
// resolves to, or nil.
func lineEntry(line string) *Entry {
	w := strings.Fields(strings.TrimSuffix(strings.TrimSpace(line), ";"))
	e, _, ok := Lookup(w, false)
	if !ok {
		return nil
	}
	return e
}

// MooringAccepts reports whether fx parses and Check finds nothing in it.
func MooringAccepts(fx Fixture) bool {
	f, err := parser.Parse(fx.Text)
	if err != nil {
		return false
	}
	return len(Check(f)) == 0
}

// formatElems splits a dhcpd option format into its value elements, as
// FormatGrammar reads it: "E<space>.", "N<enum>." and "Dc" are one element
// each, and the modifiers 'a', 'A' and 'o' are dropped.
func formatElems(format string) []string {
	var out []string
	for i := 0; i < len(format); i++ {
		switch c := format[i]; c {
		case 'a', 'A', 'o':
		case 'E', 'N':
			j := strings.IndexByte(format[i:], '.')
			if j < 0 {
				j = len(format) - i - 1
			}
			out = append(out, format[i:i+j+1])
			i += j
		case 'D':
			if i+1 < len(format) && format[i+1] == 'c' {
				out = append(out, "Dc")
				i++
			} else {
				out = append(out, "D")
			}
		default:
			out = append(out, string(c))
		}
	}
	return out
}

// sampleKeyName is the key SampleValue uses for format 'k'; a fixture that
// needs it declares the key (the omapi-key prelude).
const sampleKeyName = "omapi-key"

// goodElem returns a value for one format element that dhcpd and
// FormatGrammar accept. Addresses are documentation addresses (RFC 5737,
// RFC 3849), never host names that would need resolving.
func goodElem(el string) string {
	switch el[0] {
	case 'I':
		return "192.0.2.1"
	case '6':
		return "2001:db8::1"
	case 't':
		return `"x"`
	case 'X', 'E':
		return "01:02"
	case 'D':
		return `"example.net"`
	case 'd':
		return "example.net"
	case 'U':
		return "x"
	case 'k':
		return sampleKeyName
	case 'N':
		if vals := enumTables[strings.TrimSuffix(el[1:], ".")]; len(vals) > 0 {
			return vals[0]
		}
	case 'T':
		return "600"
	case 'L', 'l', 'S', 's', 'B', 'b':
		return "1"
	case 'f':
		return "true"
	}
	return ""
}

// badElem returns a value for one format element that dhcpd rejects: the wrong
// token kind, a number just past the element's range, or a malformed number.
func badElem(el string) string {
	switch el[0] {
	case 'I':
		return `"x"`
	case '6':
		return "192.0.2.1"
	case 't', 'U':
		return "1"
	case 'X', 'E':
		return "xyz"
	case 'D':
		return "example.net"
	case 'd':
		return `"example.net"`
	case 'k':
		return "-x"
	case 'N':
		return "nosuchvalue"
	case 'T':
		return "infinitely"
	case 'L', 'l':
		// Not 2^32: convert_num accumulates in a u_int32_t and its 32-bit max
		// computes to all ones, so dhcpd wraps any 32-bit overflow silently
		// (common/parse.c:813-862) where Mooring refuses it. A leading 0 makes
		// the number octal, and 8 is not an octal digit (:824-852).
		// 32-bit overflow stays refused: leg-2 ruling, stricter on junk.
		return "08"
	case 'S', 's':
		return "65536"
	case 'B', 'b':
		return "256"
	case 'f':
		return "maybe"
	case 'Z':
		return "1"
	}
	return ""
}

// SampleValue returns a value for an option with the given dhcpd format: one
// good value per element (an array gets one item, an optional element is
// given). A zero-length format ("Z") gets the empty value.
func SampleValue(format string) string {
	var parts []string
	for _, el := range formatElems(format) {
		if v := goodElem(el); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}

// badValue returns SampleValue with its first element replaced by a value
// dhcpd rejects; for "Z" it is a value where none is allowed.
func badValue(format string) string {
	els := formatElems(format)
	if len(els) == 0 {
		return ""
	}
	parts := []string{badElem(els[0])}
	for _, el := range els[1:] {
		if v := goodElem(el); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}

// optionRef is how a fixture names o: bare in the dhcp space, else space.name.
func optionRef(o *Option) string {
	if o.Space == "dhcp" {
		return o.Name
	}
	return o.Space + "." + o.Name
}

// optionLudes returns the prelude and postlude a statement setting o needs: a
// server option shares those of its parameter's plain form.
func optionLudes(o *Option) (pre, post string) {
	if o.Space != "server" {
		return "", ""
	}
	k := regKey{o.Name, Statement}
	return preludes[k], postludes[k]
}

// supportedOptions returns the built-in options of the supported spaces that
// are not Unsupported themselves, in BuiltinSpaces then code order.
func supportedOptions() []*Option {
	var out []*Option
	for _, sp := range BuiltinSpaces() {
		if sp.Unsupported != "" {
			continue
		}
		for _, o := range BuiltinOptions(sp.Name) {
			if o.Unsupported == "" {
				out = append(out, o)
			}
		}
	}
	return out
}

// optionCorpus builds the option family, "option:<space>.<name>@<scope>": every
// supported built-in option set to SampleValue of its format in every
// declaration scope and in key, zone and failover peer bodies.
func optionCorpus() []corpusItem {
	var out []corpusItem
	for _, o := range supportedOptions() {
		pre, post := optionLudes(o)
		stmt := strings.TrimSpace("option "+optionRef(o)+" "+SampleValue(o.Format)) + ";\n"
		for i := range scopeNames {
			sc := Scope(1 << i)
			if (corpusScopes|substatementScopes)&sc == 0 {
				continue
			}
			name := "option:" + o.Space + "." + o.Name + "@" + sc.String()
			out = append(out, corpusItem{Fixture{name, place(pre, stmt, post, sc, nil)}, nil, o, sc, "", ""})
		}
	}
	return out
}

// bareOptionFixture names the fixture that gives a non-zero-length option
// (format "IA") without a value. dhcpd rejects it: parse_option_statement eats
// the ";" and then parse_semi wants another one (common/parse.c:4924), so
// Mooring reports L3-value and it needs no excuse.
const bareOptionFixture = "value:bare@global"

// valueCorpus builds the value family, "value:<format>:good|bad@global": per
// distinct built-in format, a representative option (the first supported one
// that has effect at global scope, else the first) set to SampleValue and to
// badValue; plus bareOptionFixture. The empty format (nwip illegal-1 to -4)
// has no valid value and is covered by the option family only.
func valueCorpus() []corpusItem {
	rep := map[string]*Option{}
	var formats []string
	for _, o := range supportedOptions() {
		if o.Format == "" {
			continue
		}
		cur, seen := rep[o.Format]
		if !seen {
			formats = append(formats, o.Format)
		}
		if !seen || (cur.NoEffect&Global != 0 && o.NoEffect&Global == 0) {
			rep[o.Format] = o
		}
	}
	var out []corpusItem
	for _, f := range formats {
		o := rep[f]
		pre, post := optionLudes(o)
		for _, v := range []struct{ tag, value string }{{"good", SampleValue(f)}, {"bad", badValue(f)}} {
			stmt := strings.TrimSpace("option "+optionRef(o)+" "+v.value) + ";\n"
			name := "value:" + f + ":" + v.tag + "@" + Global.String()
			out = append(out, corpusItem{Fixture{name, place(pre, stmt, post, Global, nil)}, nil, o, Global, "", ""})
		}
	}
	o, _ := BuiltinOption("dhcp", "domain-name-servers")
	out = append(out, corpusItem{Fixture{bareOptionFixture, "option domain-name-servers;\n"}, nil, o, Global, "", ""})
	return out
}

// Definition fixture building blocks: a dhcp-space code that is not built in
// (site-specific range, RFC 3942) and the option space encapsulate names.
const (
	defName     = "mooring-test"
	defCode     = "240"
	defSpace    = "mooring"
	defSpaceDec = "option space " + defSpace + ";\n"
)

// defTypes lists one TYPE per form of parse_option_code_definition
// (common/parse.c:1572-1770), with a name tag for the fixture.
var defTypes = []struct{ tag, typ string }{
	{"boolean", "boolean"},
	{"integer-8", "integer 8"},
	{"integer-16", "integer 16"},
	{"integer-32", "integer 32"},
	{"signed-integer-8", "signed integer 8"},
	{"signed-integer-16", "signed integer 16"},
	{"signed-integer-32", "signed integer 32"},
	{"unsigned-integer-8", "unsigned integer 8"},
	{"unsigned-integer-16", "unsigned integer 16"},
	{"unsigned-integer-32", "unsigned integer 32"},
	{"ip-address", "ip-address"},
	{"ip6-address", "ip6-address"},
	{"text", "text"},
	{"string", "string"},
	{"domain-name", "domain-name"},
	{"domain-list", "domain-list"},
	{"domain-list-compressed", "domain-list compressed"},
	{"encapsulate", "encapsulate " + defSpace},
	{"zerolen", "zerolen"},
	{"record", "{ unsigned integer 8, ip-address, text }"},
	{"array", "array of ip-address"},
	{"array-of-record", "array of { ip-address, unsigned integer 16 }"},
	{"record-with-array", "{ unsigned integer 8, array of ip-address }"},
}

// defFormat returns the format Mooring compiles a definition line to. Every
// defTypes entry must compile, so a failure is a bug in the corpus or in the
// parser and panics rather than producing a fixture without a value.
func defFormat(line string) string {
	f, err := parser.Parse(line)
	if err == nil && len(f.Items) == 1 {
		if st, ok := f.Items[0].(*cst.Statement); ok {
			if _, _, _, format, err := ParseOptionDefinition(st.Words()[1:]); err == nil {
				return format
			}
		}
	}
	panic("catalogue: corpus option definition does not compile")
}

// defCorpus builds the definition family: "def:<type>@global" (the definition
// and a statement using it with SampleValue of its format) and
// "def:<type>@subnet" (the definition inside a subnet), per defTypes; plus
// "def-use-before@global" (a use before the definition, R11) and
// "def-redefine-builtin@global" (a built-in option given another type).
func defCorpus() []corpusItem {
	var out []corpusItem
	for _, d := range defTypes {
		pre := ""
		if strings.HasPrefix(d.typ, "encapsulate") {
			pre = defSpaceDec
		}
		def := "option " + defName + " code " + defCode + " = " + d.typ + ";\n"
		use := strings.TrimSpace("option "+defName+" "+SampleValue(defFormat(def))) + ";\n"
		out = append(out,
			corpusItem{Fixture: Fixture{"def:" + d.tag + "@" + Global.String(), pre + def + use}, scope: Global},
			corpusItem{Fixture: Fixture{"def:" + d.tag + "@" + Subnet.String(), place(pre, def, "", Subnet, nil)}, scope: Subnet})
	}
	return append(out,
		corpusItem{Fixture: Fixture{"def-use-before@global",
			"option " + defName + " 1;\noption " + defName + " code " + defCode + " = unsigned integer 8;\n"}, scope: Global},
		corpusItem{Fixture: Fixture{RedefineBuiltinFixture, "option domain-name code 15 = unsigned integer 8;\n"}, scope: Global})
}

// RedefineBuiltinFixture names the fixture that redefines a built-in option
// with a different type.
const RedefineBuiltinFixture = "def-redefine-builtin@global"
