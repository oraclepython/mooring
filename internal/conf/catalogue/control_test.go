package catalogue_test

import "testing"

// Messages of the control-flow checks.
const (
	msgPairing    = "else or elsif must directly follow an if or elsif block"
	msgBeforeCase = "a statement before the first case of a switch never runs"
	msgDupCase    = "an earlier case has the same value; this case never matches"
	msgDupDefault = "only the first default of a switch is used"
	msgHexCase    = "expecting hexadecimal number"
	msgColon      = "colon expected"
	msgCaseType   = "case value type differs from the switch; it never matches"
	msgNotInBody  = "not allowed inside a conditional or event block"
)

// TestIfElse checks that else and elsif follow an if or elsif block in the
// same body: dhcpd parses them as part of the if (common/parse.c:3301
// parse_if_statement), so a stray one fails (probed: "expecting a parameter
// or declaration").
func TestIfElse(t *testing.T) {
	runCases(t, []checkerCase{
		{"valid chain", `if known { } elsif known { } else if known { } else { }`, nil},
		{"comment between", "if known { }\n# c\nelse { }", nil},
		{"else without if", `else { }`,
			[]string{"1:1 L4-pairing else in global: " + msgPairing}},
		{"elsif after else", `if known { } else { } elsif known { }`,
			[]string{"1:23 L4-pairing elsif in global: " + msgPairing}},
		{"else after a statement", `if known { } option domain-name "x"; else { }`,
			[]string{"1:38 L4-pairing else in global: " + msgPairing}},
		{"else in a body", `if known { else { } }`,
			[]string{"1:12 L4-pairing else in global: " + msgPairing}},
		{"unpaired body not walked", `else { frobnicate; }`,
			[]string{"1:1 L4-pairing else in global: " + msgPairing}},
		{"chain in a body", `subnet 10.0.0.0 netmask 255.0.0.0 { if known { } else { } }`, nil},
	})
}

// TestSwitchCase checks switch bodies: case labels split from the statement
// that follows them, case values typed by the switch expression
// (common/parse.c:3186-3285, common/execute.c:1042-1116). Each dhcpd
// acceptance or refusal below was probed with dhcpd 4.4.3-P1 -t.
func TestSwitchCase(t *testing.T) {
	const hs = `switch (option host-name) { `
	runCases(t, []checkerCase{
		{"valid data switch", hs + `case "a": option domain-name "x"; break; case "b" : break; default: option domain-name "y"; }`, nil},
		{"default spaced", hs + `case "a": break; default : break; }`, nil},
		{"numeric switch", `switch (extract-int(option host-name, 8)) { case 1: break; case 2 : break; default: break; }`, nil},
		{"numeric case in data switch", hs + `case extract-int(option host-name, 8): break; }`,
			[]string{"1:34 L4-no-meaning case in global: " + msgCaseType}},
		{"data case in numeric switch", `switch (extract-int(option host-name, 8)) { case "a": break; }`,
			[]string{"1:50 L4-no-meaning case in global: " + msgCaseType}},
		// parse_cshl takes the colon after a number in a data context.
		{"hex case in data switch", hs + `case 1: break; }`,
			[]string{"1:34 L4-syntax case in global: " + msgHexCase}},
		{"no colon", hs + `case "a" break; }`,
			[]string{"1:38 L4-syntax case in global: " + msgColon}},
		{"default with statement", hs + `default: option domain-name "y"; }`, nil},
		{"nested option checked", hs + `case "a": option frobnitz 1; }`,
			[]string{"1:39 L3-unknown-option option in global: not a known option"}},
		{"unknown statement", hs + `case "a": frobnicate 1; }`,
			[]string{"1:39 L2-unknown in global: not a dhcpd statement"}},
		{"host after a label", hs + `case "a": host h { } }`,
			[]string{"1:39 L2-placement host in global: " + msgNotInBody}},
		{"statement before the first case", hs + `option domain-name "x"; case "a": break; }`,
			[]string{"1:29 L4-no-meaning option in global: " + msgBeforeCase}},
		{"duplicates", hs + `case "a": break; case "a": break; default: break; default: break; }`,
			[]string{"1:46 L4-no-meaning case in global: " + msgDupCase,
				"1:79 L4-no-meaning default in global: " + msgDupDefault}},
		{"case in an if in a switch", hs + `case "a": if known { case "b": break; } }`,
			[]string{"1:50 L2-placement case in global: only allowed as a label inside a switch"}},
		{"if else after a label", hs + `case "a": if known { } else { } }`, nil},
		{"flags inherited", `subnet 10.0.0.0 netmask 255.0.0.0 { on expiry { switch (lease-time) { case 1: set y = option host-name; } } }`,
			[]string{"1:87 L4-no-meaning set in subnet: option has no value here; source: " +
				"P:3954 T:1314-1323 (no in_options: s0 = 0); mdb.c:1532,1596"}},
		{"repeat after break", hs + `case "a": option routers 10.0.0.1; break; case "b": option routers 10.0.0.2; }`, nil},
		{"repeat on fall-through", hs + `case "a": option routers 10.0.0.1; case "b": option routers 10.0.0.2; }`,
			[]string{"1:74 L2-repeat option routers in global: may appear only once per scope"}},
	})
}

// TestAddClass checks that add names a class declared earlier in the file:
// dhcpd looks it up while parsing (common/parse.c:2158 find_class, a
// case-sensitive name match), and a class joins the list only after its
// body (server/confpars.c:2575). Probed: each refusal fails with
// "class NAME: not found".
func TestAddClass(t *testing.T) {
	const msg = "the class is not declared before this statement"
	runCases(t, []checkerCase{
		{"declared before", `class "c" { } if known { add "c"; }`, nil},
		{"declared later", `if known { add "c"; } class "c" { }`,
			[]string{"1:12 L4-unknown-class add in global: " + msg}},
		{"own body", `class "c" { if known { add "c"; } }`,
			[]string{"1:24 L4-unknown-class add in class: " + msg}},
		{"case differs", `class "c" { } if known { add "C"; }`,
			[]string{"1:26 L4-unknown-class add in global: " + msg}},
	})
}

// TestRefusedHeaderBodyNotWalked: an executable block refused by placement
// is not walked, as a refused declaration's body is not.
func TestRefusedHeaderBodyNotWalked(t *testing.T) {
	runCases(t, []checkerCase{
		{"if in key", `key k { if known { frobnicate; host h { } } }`,
			[]string{"1:9 L2-placement if in key: allowed in: global, shared-network, subnet, pool, group, host, class, subclass"}},
	})
}
