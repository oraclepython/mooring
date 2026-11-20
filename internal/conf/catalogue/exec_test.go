package catalogue_test

import "testing"

// TestExecutableBodies checks the bodies of if, elsif, else, on and define
// with dhcpd's executable-statement rules (common/parse.c:2095
// parse_executable_statement). Each refusal below was probed with dhcpd
// 4.4.3-P1 -t.
func TestExecutableBodies(t *testing.T) {
	const noMeaningOption = "L4-no-meaning set in subnet: option has no value here; source: " +
		"P:3954 T:1314-1323 (no in_options: s0 = 0); mdb.c:1532,1596"
	const notInBody = "not allowed inside a conditional or event block"
	runCases(t, []checkerCase{
		// From the brief.
		{"host in if", `if exists agent.circuit-id { host h { } }`,
			[]string{"1:30 L2-placement host in global: " + notInBody}},
		{"option and parameter in if", `if exists agent.circuit-id { option domain-name "x"; default-lease-time 60; }`, nil},
		{"on commit set", `subnet 10.0.0.0 netmask 255.0.0.0 { on commit { set x = "y"; } }`, nil},
		{"if in key", `key k { if exists agent.circuit-id { } }`,
			[]string{"1:9 L2-placement if in key: allowed in: global, shared-network, subnet, pool, group, host, class, subclass"}},
		{"repeat in one body", `if exists agent.circuit-id { option routers 10.0.0.1; option routers 10.0.0.2; }`,
			[]string{"1:55 L2-repeat option routers in global: may appear only once per scope"}},
		{"if and else are separate", `if exists agent.circuit-id { option routers 10.0.0.1; } else { option routers 10.0.0.2; }`, nil},

		// Declarations and non-executable statements (probed: refused).
		{"range in if", `subnet 10.0.0.0 netmask 255.0.0.0 { if known { range 10.0.0.5 10.0.0.9; } }`,
			[]string{"1:48 L2-placement range in subnet: " + notInBody}},
		{"host in define", `define f (a) { host h { } }`,
			[]string{"1:16 L2-placement host in global: " + notInBody}},
		{"not authoritative in if", `if known { not authoritative; }`,
			[]string{"1:12 L2-placement not authoritative in global: " + notInBody}},
		{"pool permit in if", `subnet 10.0.0.0 netmask 255.0.0.0 { pool { range 10.0.0.5 10.0.0.9; if known { allow known-clients; } } }`,
			[]string{"1:80 L2-placement allow known-clients in pool: " + notInBody}},
		{"key statement in if", `if known { key k; }`,
			[]string{"1:12 L2-placement key in global: " + notInBody}},
		{"option definition in if", `if known { option foo code 200 = text; }`,
			[]string{"1:12 L3-scope option in global: option definitions are not allowed inside a conditional or event block"}},
		{"option space in if", `if known { option space foo; }`,
			[]string{"1:12 L3-scope option in global: option space declarations are not allowed inside a conditional or event block"}},

		// Accepted by parse_executable_statement (probed).
		{"key and zone in if", `key k { algorithm hmac-md5; secret "c2VjcmV0c2VjcmV0"; }
if known { key j { algorithm hmac-md5; secret "c2VjcmV0c2VjcmV0"; } zone example.com. { primary 127.0.0.1; key k; } }`, nil},
		{"permit parameter in pool if", `subnet 10.0.0.0 netmask 255.0.0.0 { pool { range 10.0.0.5 10.0.0.9; if known { allow bootp; } } }`, nil},
		{"db-time-format in if", `if known { db-time-format local; }`, nil},
		// A parameter in a body is parsed as a server option with the
		// option's format (config_universe fallback, P:2714-2727).
		// Probed: "authoritative;" fails, "authoritative true;" passes; the
		// server option is never read (authority is group->authoritative).
		{"parameter bare in if", `if known { default-lease-time; }`,
			[]string{"1:12 L3-value supersede server.default-lease-time in global: expected a value"}},
		{"parameter value in if", `if known { default-lease-time 60; }`, nil},
		{"authoritative in if", `if known { authoritative true; }`,
			[]string{"1:12 L3-no-effect supersede server.authoritative in global: no effect in this scope"}},
		{"parameter keeps its scope", `subnet 10.0.0.0 netmask 255.0.0.0 { if known { lease-file-name "x"; } }`,
			[]string{"1:48 L3-no-effect supersede server.lease-file-name in subnet: no effect in this scope"}},
		{"repeat in body uses the server option key", `if known { default-lease-time 60; option server.default-lease-time 70; }`,
			[]string{"1:35 L2-repeat option server.default-lease-time in global: may appear only once per scope"}},

		// Context flags.
		{"on expiry has no packet", `subnet 10.0.0.0 netmask 255.0.0.0 { on expiry { set x = option host-name; } }`,
			[]string{"1:57 " + noMeaningOption}},
		{"on commit has a packet", `subnet 10.0.0.0 netmask 255.0.0.0 { on commit { set x = option host-name; } }`, nil},
		{"on in on replaces", `subnet 10.0.0.0 netmask 255.0.0.0 { on commit { on expiry { set x = option host-name; } } }`,
			[]string{"1:69 " + noMeaningOption}},
		{"on in if replaces", `subnet 10.0.0.0 netmask 255.0.0.0 { if known { on expiry { set x = option host-name; } } }`,
			[]string{"1:68 " + noMeaningOption}},
		{"if in on inherits", `subnet 10.0.0.0 netmask 255.0.0.0 { on expiry { if known { } } }`,
			[]string{"1:52 L4-no-meaning if in subnet: known has no value here; source: P:3664 T:956-962 (no packet: return 0)"}},
		{"return in if in define", `define f () { if known { return 1; } }`, nil},
		{"return in if", `if known { return 1; }`,
			[]string{"1:12 L2-no-effect return in global: return outside a define body neither returns nor stops; use eval"}},
		{"return in on in define", `define f () { on commit { return 1; } }`,
			[]string{"1:27 L2-no-effect return in global: return outside a define body neither returns nor stops; use eval"}},
	})
}
