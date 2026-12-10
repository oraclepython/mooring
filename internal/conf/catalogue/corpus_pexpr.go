package catalogue

// pexprData is the data expression of the pexpr: fixtures whose value width
// does not matter.
const pexprData = `concat("a", "b")`

// pexprValue is the data expression an accept fixture sets parameter kw to:
// a value of the width its server option format stores. Startup-only
// parameters are evaluated by dhcpd -t in postconf_initialization, which
// exits on a value of the wrong length (server/dhcpd.c:1159-1426, for
// example "invalid dns update type" at :1257, "invalid abandon-lease-time"
// at :1426) or an OMAPI key that is not declared (:1201). The values are
// zero for one-byte formats (ddns-update-style none, server/stables.c:356),
// a port, a lease time, 192.0.2.1, and for omapi-key the key pexprKey
// declares.
func pexprValue(kw string) string {
	o, ok := BuiltinOption("server", kw)
	if !ok || o.Format == "" {
		return pexprData
	}
	switch o.Format[0] {
	case 'B', 'f', 'N':
		return "encode-int(0, 8)"
	case 'S':
		return "encode-int(7911, 16)"
	case 'T', 'L':
		return "encode-int(600, 32)"
	case 'I':
		return "concat(encode-int(49152, 16), encode-int(513, 16))"
	case '6':
		return "concat(encode-int(536939960, 32), encode-int(0, 32), encode-int(0, 32), encode-int(1, 32))"
	}
	return pexprData
}

// pexprKey declares the key "ab" that pexprData names for omapi-key.
const pexprKey = "key ab {\n" + keyBody + "}\n"

// pexprCorpus builds the parameter-expression family, "pexpr:<case>": one
// global fixture "pexpr:<keyword>" per Expr parameter, written
// "keyword = <pexprValue>;" (parse_option_statement, common/parse.c:2714-2727
// and :4903-4918; see param), and fixtures that pin the edges of the set:
//
//   - pexpr:<keyword>:bad-value per startup-checked parameter (see
//     startupChecked), set to a 3-byte string: the wrong length for each, and
//     not a declared key for omapi-key; dhcpd -t refuses it, and Mooring
//     refuses the "= expression" form of these parameters altogether, so their
//     pexpr:<keyword> accept fixture is excused as Unsupported;
//   - pexpr:numeric-expression, a numeric-format parameter
//     (default-lease-time) set by a number, which is not a data expression;
//   - pexpr:authoritative, pexpr:hardware and pexpr:fixed-address, keywords
//     with their own parse_statement case (server/confpars.c:695, :566,
//     :584), which never reach parse_option_statement.
//
// Mooring judges them with Check, as the statement family.
func pexprCorpus() []corpusItem {
	var out []corpusItem
	f := func(name, line string, e *Entry, sc Scope, skip *Entry) {
		pre := ""
		if name == "omapi-key" {
			pre = pexprKey
		}
		out = append(out, corpusItem{Fixture: Fixture{"pexpr:" + name, place(pre, line, "", sc, skip)}, entry: e, scope: sc})
	}
	entry := func(kw string) *Entry {
		e, _, _ := Lookup([]string{kw}, false)
		return e
	}
	for _, e := range Entries() {
		if e.Kind == Parameter && e.Expr {
			f(e.Keyword, e.Keyword+" = "+pexprValue(e.Keyword)+";\n", e, Global, nil)
		}
	}
	for _, e := range Entries() {
		if e.Kind == Parameter && e.ExprUnsupported != "" {
			f(e.Keyword+":bad-value", e.Keyword+` = "abc";`+"\n", e, Global, nil)
		}
	}
	f("numeric-expression", "default-lease-time = 600;\n", entry("default-lease-time"), Global, nil)
	f("authoritative", "authoritative = "+pexprData+";\n", entry("authoritative"), Global, nil)
	hw := entry("hardware")
	f("hardware", "hardware = "+pexprData+";\n", hw, Host, hw)
	f("fixed-address", "fixed-address = "+pexprData+";\n", entry("fixed-address"), Host, nil)
	return out
}
