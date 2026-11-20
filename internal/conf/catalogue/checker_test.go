package catalogue_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

const allDecl = "global, shared-network, subnet, pool, group, host, class, subclass"

type checkerCase struct {
	name, src string
	want      []string
}

func runCases(t *testing.T, cases []checkerCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range findings(t, tc.src) {
				got = append(got, f.String())
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOptionStatements(t *testing.T) {
	runCases(t, []checkerCase{
		{"known", "option routers 192.0.2.1;", nil},
		{"unknown", "option frobnitz 1;", []string{"1:1 L3-unknown-option option in global: not a known option"}},
		{"bad value", "option routers 192.0.2.300;", []string{"1:1 L3-value option routers in global: expected a comma-separated list"}},
		{"in subnet", "subnet 192.0.2.0 netmask 255.255.255.0 { option routers 192.0.2.1; }", nil},
		{"in key", "key k { algorithm hmac-sha256; secret AAAA; option routers 192.0.2.1; }", []string{"1:45 L2-placement option in key: allowed in: " + allDecl}},
		{"expression", `option routers = concat("a", "b");`, nil},
		{"bare", "option routers;", []string{"1:1 L3-value option routers in global: expected a value"}},
		{"no name", "option;", []string{"1:1 L3-unknown-option option in global: expecting an option name"}},
		{"space prefix", "option agent.circuit-id \"x\";", nil},
		{"unknown space", "option nosuch.foo 1;", []string{"1:1 L3-unknown-option option in global: not a known option space"}},
		{"v6 space", "option dhcp6.name-servers 2001:db8::1;", []string{"1:1 L3-unsupported option in global: DHCPv6 option space; Mooring manages DHCPv4 only"}},
		{"server ok", "option server.default-lease-time 60;", nil},
		{"server no-effect", "subnet 192.0.2.0 netmask 255.255.255.0 { option server.log-facility local7; }", []string{"1:42 L3-no-effect option server.log-facility in subnet: no effect in this scope"}},
		{"server value", "option server.default-lease-time x;", []string{"1:1 L3-value option server.default-lease-time in global: arguments do not match the expected form"}},
		{"supersede", "supersede routers 192.0.2.1;", nil},
		{"prepend", "subnet 192.0.2.0 netmask 255.255.255.0 { prepend domain-name-servers 192.0.2.1; }", nil},
		{"append unknown", "append frobnitz 1;", []string{"1:1 L3-unknown-option append in global: not a known option"}},
		{"supersede in zone", "zone example.net. { primary 192.0.2.53; supersede routers 192.0.2.1; }", []string{"1:41 L2-placement supersede in zone: allowed in: " + allDecl}},
	})
}

func TestOptionDefinitions(t *testing.T) {
	runCases(t, []checkerCase{
		{"space and use", "option space foo; option foo.bar code 1 = text; option foo.bar \"x\";", nil},
		{"user option value", "option foo code 200 = unsigned integer 8; option foo 300;", []string{"1:43 L3-value option foo in global: arguments do not match the expected form"}},
		{"bad space", "option space foo code width 3;", []string{"1:1 L3-definition option in global: invalid code width; expecting 1, 2 or 4"}},
		{"duplicate space", "option space agent;", []string{"1:1 L3-definition option in global: option space is already defined"}},
		{"bad definition", "option foo code 200 = banana;", []string{"1:1 L3-definition option in global: unknown option data type"}},
		{"builtin redefined", "option domain-name code 15 = unsigned integer 8;", []string{"1:1 L3-definition option in global: a built-in option may not be redefined differently"}},
		{"builtin identical", "option domain-name code 15 = text;", nil},
		{"code clash", "option foo code 200 = text; option bar code 200 = text;", []string{"1:29 L3-definition option in global: option code is already used by another option in the space"}},
		{"unknown def space", "option nosuch.foo code 1 = text;", []string{"1:1 L3-definition option in global: option space is not defined or is not supported"}},
		{"definition in key", "key k { algorithm hmac-sha256; secret AAAA; option foo code 200 = text; }", []string{"1:45 L2-placement option in key: allowed in: " + allDecl}},
	})
}

func TestDefineBeforeUse(t *testing.T) {
	runCases(t, []checkerCase{
		{"use first", "option foo 1; option foo code 200 = unsigned integer 8;", []string{"1:1 L3-undefined option in global: option is used before its definition"}},
		{"define first", "option foo code 200 = unsigned integer 8; option foo 1;", nil},
		{"nested use first", "subnet 192.0.2.0 netmask 255.255.255.0 { option foo 1; } option foo code 200 = unsigned integer 8;", []string{"1:42 L3-undefined option in subnet: option is used before its definition"}},
		{"spaced use first", "option space s; option s.foo 1; option s.foo code 1 = text;", []string{"1:17 L3-undefined option in global: option is used before its definition"}},
	})
}

func TestDefinitionScope(t *testing.T) {
	runCases(t, []checkerCase{
		{"definition", "subnet 192.0.2.0 netmask 255.255.255.0 { option foo code 200 = text; }", []string{"1:42 L3-scope option in subnet: option definitions are allowed only at global scope"}},
		{"space", "group { option space foo; }", []string{"1:9 L3-scope option in group: option space declarations are allowed only at global scope"}},
		{"not registered", "group { option foo code 200 = text; } option foo \"x\";", []string{
			"1:9 L3-scope option in group: option definitions are allowed only at global scope",
			"1:39 L3-unknown-option option in global: not a known option"}},
	})
}

func TestDefaultDisambiguation(t *testing.T) {
	runCases(t, []checkerCase{
		{"switch default", "default;", []string{"1:1 L2-placement default in global: only allowed as a label inside a switch"}},
		{"option default", "default routers 192.0.2.1;", nil},
		{"option default in host", "host h { default domain-name \"example.net\"; }", nil},
		{"unknown", "default frobnitz 1;", []string{"1:1 L3-unknown-option default in global: not a known option"}},
		{"bad value", "default routers 192.0.2.300;", []string{"1:1 L3-value default routers in global: expected a comma-separated list"}},
	})
}

func TestOptionFindingsDoNotQuoteSource(t *testing.T) {
	for _, src := range []string{"option S3CR3T 1;", "option routers S3CR3T!;", "option S3CR3T.x 1;", "option x code 1 = S3CR3T;", "default S3CR3T;"} {
		for _, f := range findings(t, src) {
			if strings.Contains(f.String(), "S3CR3T") {
				t.Errorf("leak in %q", f.String())
			}
		}
	}
}

// walkStatements calls fn for every statement and block header of items in
// scope, descending into checkable blocks as the file walk does.
func walkStatements(items []cst.Item, scope catalogue.Scope, fn func([]lexer.Token, bool, catalogue.Scope)) {
	for _, it := range items {
		switch n := it.(type) {
		case *cst.Statement:
			fn(n.Words(), false, scope)
		case *cst.Block:
			fn(n.HeaderWords(), true, scope)
			if bs, executable, ok := catalogue.BlockScope(n); ok && !executable {
				walkStatements(n.Body, bs, fn)
			}
		}
	}
}

func TestCheckStatementMatchesFileWalk(t *testing.T) {
	for _, tc := range checkCases {
		if strings.Contains(strings.Join(tc.want, "\n"), "L2-repeat") {
			continue // repeat checks need the whole scope: Check, not CheckStatement
		}
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatal(err)
			}
			c := catalogue.NewChecker()
			var got []string
			walkStatements(f.Items, catalogue.Global, func(w []lexer.Token, block bool, sc catalogue.Scope) {
				for _, fd := range c.CheckStatement(w, block, catalogue.Context{Scope: sc}) {
					got = append(got, fd.String())
				}
			})
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func firstWords(t *testing.T, src string) []lexer.Token {
	t.Helper()
	f, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return f.Items[0].(*cst.Statement).Words()
}

func TestCheckStatementUsesFileRegistry(t *testing.T) {
	c := catalogue.NewChecker()
	use := firstWords(t, "option foo \"x\";")
	if fs := c.CheckStatement(use, false, catalogue.Context{Scope: catalogue.Subnet}); len(fs) != 1 || fs[0].Check != catalogue.CheckUnknownOption {
		t.Fatalf("before Check: got %v", fs)
	}
	f, err := parser.Parse("option foo code 200 = text;")
	if err != nil {
		t.Fatal(err)
	}
	if fs := c.Check(f); len(fs) != 0 {
		t.Fatalf("Check: %v", fs)
	}
	if fs := c.CheckStatement(use, false, catalogue.Context{Scope: catalogue.Subnet}); len(fs) != 0 {
		t.Errorf("after Check: got %v", fs)
	}
	// A definition checked on its own is validated but not registered.
	def := firstWords(t, "option bar code 201 = text;")
	if fs := c.CheckStatement(def, false, catalogue.Context{Scope: catalogue.Global}); len(fs) != 0 {
		t.Errorf("definition: got %v", fs)
	}
	if fs := c.CheckStatement(firstWords(t, "option bar \"x\";"), false, catalogue.Context{Scope: catalogue.Global}); len(fs) != 1 {
		t.Errorf("CheckStatement registered a definition: %v", fs)
	}
	// A new file starts again from the built-ins.
	g, err := parser.Parse("option foo \"x\";")
	if err != nil {
		t.Fatal(err)
	}
	if fs := c.Check(g); len(fs) != 1 || fs[0].Check != catalogue.CheckUnknownOption {
		t.Errorf("second file: got %v", fs)
	}
}

func TestCheckStatementConcurrent(t *testing.T) {
	c := catalogue.NewChecker()
	f, err := parser.Parse("option foo code 200 = text;")
	if err != nil {
		t.Fatal(err)
	}
	c.Check(f)
	words := [][]lexer.Token{
		firstWords(t, "option foo \"x\";"),
		firstWords(t, "option bar code 201 = text;"),
		firstWords(t, "option routers 192.0.2.300;"),
	}
	var wg sync.WaitGroup
	for g := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				c.CheckStatement(words[(i+g)%len(words)], false, catalogue.Context{Scope: catalogue.Global})
			}
		}()
	}
	wg.Wait()
	if _, ok := c.Registry().Option("dhcp", "bar"); ok {
		t.Error("CheckStatement changed the Registry")
	}
}

func TestOptionRepeat(t *testing.T) {
	const rep = " in global: may appear only once per scope"
	const sub = "subnet 192.0.2.0 netmask 255.255.255.0 { option routers 192.0.2.1; }"
	runCases(t, []checkerCase{
		{"routers twice", "option routers 192.0.2.1; option routers 192.0.2.2;", []string{"1:27 L2-repeat option routers" + rep}},
		{"case folded", "option routers 192.0.2.1; option ROUTERS 192.0.2.2;", []string{"1:27 L2-repeat option routers" + rep}},
		{"option then supersede", "option routers 192.0.2.1; supersede routers 192.0.2.2;", []string{"1:27 L2-repeat supersede routers" + rep}},
		{"default then option", "default routers 192.0.2.1; option routers 192.0.2.2;", []string{"1:28 L2-repeat option routers" + rep}},
		{"option then default", "option routers 192.0.2.1; default routers 192.0.2.2;", []string{"1:27 L2-repeat default routers" + rep}},
		{"expression counts", `option routers 192.0.2.1; option routers = concat("a", "b");`, []string{"1:27 L2-repeat option routers" + rep}},
		{"prepend and option", "prepend domain-name-servers 192.0.2.1; option domain-name-servers 192.0.2.2; append domain-name-servers 192.0.2.3;", nil},
		{"parameter then server option", "default-lease-time 60; option server.default-lease-time 70;", []string{"1:24 L2-repeat option server.default-lease-time" + rep}},
		{"server option then parameter", "option server.default-lease-time 70; default-lease-time 60;", []string{"1:38 L2-repeat default-lease-time" + rep}},
		{"permit then server option", "deny bootp; option server.allow-bootp true;", []string{"1:13 L2-repeat option server.allow-bootp" + rep}},
		{"server option then permit", "option server.allow-bootp true; allow bootp;", nil},
		{"permits repeat", "allow bootp; deny bootp;", nil},
		{"sibling subnets", sub + " " + sub, nil},
		{"outer and inner", "option routers 192.0.2.1; " + sub, nil},
	})
}

func TestSpaceNamesCaseFolded(t *testing.T) {
	runCases(t, []checkerCase{
		{"encapsulate", "option space Foo; option bar code 200 = encapsulate Foo;", nil},
		{"encapsulate other case", "option space Foo; option bar code 200 = encapsulate FOO;", nil},
		{"use", "option space foo; option FOO.x code 1 = text; option foo.X \"a\";", nil},
	})
	r := catalogue.NewRegistry()
	if _, ok := r.Space("AGENT"); !ok {
		t.Error("Space is case-sensitive for built-ins")
	}
	if _, ok := r.Option("DHCP", "Routers"); !ok {
		t.Error("Option is case-sensitive for built-ins")
	}
}
