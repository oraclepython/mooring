package catalogue_test

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

// TestExpressionStatements checks every statement form that carries an
// expression: valid uses give no finding, and each form's errors give the
// exact findings.
func TestExpressionStatements(t *testing.T) {
	runCases(t, []checkerCase{
		// Valid forms.
		{"option expr", `option domain-name = concat("a", "b");`, nil},
		{"set unset eval break", `set x = 1; unset x; eval true; eval 1; break;`, nil},
		{"log", `log (info, "x"); log ("y"); log (ERROR, "z");`, nil},
		{"define", `define fun (a, b) { return a; } set y = fun(1, 2); define g = 1; define h () { return "a"; }`, nil},
		{"call before define", `set y = fun(1); define fun (a) { return a; }`, nil},
		{"match if", `class "c" { match if option host-name = "a"; }`, nil},
		{"match spawn", `class "c" { match option host-name; } class "d" { spawn with option host-name; }`, nil},
		{"match lease with check", `class "c" { match leased-address; } class "d" { match if check "default"; }`, nil},
		{"if", `if (option host-name = "a") { } elsif known { } else { } if known { } else if known { }`, nil},
		{"switch", `switch (option host-name) { } switch (lease-time) { }`, nil},
		// Labels may follow each other and may end the body (probed: accepted).
		{"switch labels", `switch (lease-time) { case 1: case 2: break; case 3: }`, nil},
		{"switch default at end", `switch (lease-time) { case 1: break; default: }`, nil},
		{"on", `on commit or release { } on expiry { }`, nil},
		{"subclass data", `class "c" { match option host-name; } subclass "c" "abc"; subclass "c" 1:2:3;`, nil},

		// One type error per form.
		{"option type", `option domain-name = extract-int(option host-name, 8);`,
			[]string{"1:22 L4-type option domain-name in global: expecting a data expression"}},
		{"set type", `set x = 1 + 2;`,
			[]string{"1:13 L4-type set in global: expecting numeric expressions"}},
		{"eval type", `eval 1 + 2;`,
			[]string{"1:10 L4-type eval in global: expecting numeric expressions"}},
		{"log type", `log (info, known);`,
			[]string{"1:12 L4-type log in global: expecting a data expression"}},
		{"return type", `define f () { return 1 + 2; }`,
			[]string{"1:26 L4-type return in global: expecting numeric expressions"}},
		{"match if type", `class "c" { match if "a"; }`,
			[]string{"1:22 L4-type match if in class: expecting a boolean expression"}},
		{"match type", `class "c" { match known; }`,
			[]string{"1:19 L4-type match in class: expecting a data expression"}},
		{"spawn with type", `class "c" { spawn with known; }`,
			[]string{"1:24 L4-type spawn with in class: expecting a data expression"}},
		{"if type", `if "a" { }`,
			[]string{"1:4 L4-type if in global: expecting a boolean expression"}},
		{"elsif type", `if known { } elsif "a" { }`,
			[]string{"1:20 L4-type elsif in global: expecting a boolean expression"}},
		{"switch boolean", `switch (known) { }`,
			[]string{"1:9 L4-no-meaning switch in global: a boolean switch never matches a case; only default runs"}},
		{"switch type", `switch (substring("a", 0, known)) { }`,
			[]string{"1:27 L4-type switch in global: expecting a numeric expression"}},
		{"arity", `define fun (a) { } set y = fun(1, 2);`,
			[]string{"1:28 L4-no-meaning set in global: wrong number of arguments for the defined function; the call never yields a value"}},

		// Meaning, names and support.
		{"match no meaning", `class "c" { match leased-address; }`,
			[]string{"1:19 L4-no-meaning match in class: leased-address has no value here; source: P:3981 T:1824-1830 (no lease: return 0)"}},
		{"unknown function", `set x = foo(1);`,
			[]string{"1:9 L4-no-meaning set in global: no such function; the call never yields a value"}},
		{"call case-insensitive", `define fun (a) { return a; } set y = FUN(1);`, nil},
		{"unknown option", `set x = option nosuch;`,
			[]string{"1:9 L3-unknown-option set in global: not a known option"}},
		{"ns-update", `eval ns-update("a");`,
			[]string{"1:6 L4-unsupported eval in global: DNS-update expressions were removed from dhcpd 4.4"}},
		{"execute", `execute("/bin/true");`,
			[]string{"1:1 L4-unsupported execute in global: execute runs programs on the DHCP server; Mooring never writes it"}},
		{"return outside define", `return "a";`,
			[]string{"1:1 L2-no-effect return in global: return outside a define body neither returns nor stops; use eval"}},
		{"log fatal global", `log (fatal, "x");`,
			[]string{"1:1 L4-unsupported log in global: log (fatal, …) stops dhcpd; not supported"}},
		{"log fatal subnet", `subnet 192.0.2.0 netmask 255.255.255.0 { log (FATAL, "x"); }`,
			[]string{"1:42 L4-unsupported log in subnet: log (fatal, …) stops dhcpd; not supported"}},
		{"log fatal define", `define fun () { log (fatal, "x"); }`,
			[]string{"1:17 L4-unsupported log in global: log (fatal, …) stops dhcpd; not supported"}},

		// Syntax.
		{"log priority", `log (warn, "x");`,
			[]string{"1:10 L4-syntax log in global: right parenthesis expected"}},
		{"set reserved name", `set option = 1;`,
			[]string{"1:5 L4-syntax set in global: expecting a variable name"}},
		{"if paren", `if (known) and known { }`,
			[]string{"1:12 L4-syntax if in global: left brace expected"}},
		{"option trailing", `option domain-name = "a" "b";`,
			[]string{"1:26 L4-syntax option domain-name in global: semicolon expected"}},
		{"on event", `on lease { }`,
			[]string{"1:1 L2-args on in global: expected lease events (commit, release, expiry) joined by or"}},
		{"empty set", `set x =;`,
			[]string{"1:1 L4-syntax set in global: expression expected"}},
	})
}

// TestExpressionCheckIDs pins the L4 check names.
func TestExpressionCheckIDs(t *testing.T) {
	for id, want := range map[catalogue.CheckID]string{
		catalogue.CheckType: "L4-type", catalogue.CheckNoMeaning: "L4-no-meaning",
		catalogue.CheckSyntax: "L4-syntax", catalogue.CheckExprUnsupported: "L4-unsupported",
		catalogue.CheckPairing: "L4-pairing", catalogue.CheckUnknownClass: "L4-unknown-class",
	} {
		if string(id) != want {
			t.Errorf("%s != %s", id, want)
		}
	}
}
