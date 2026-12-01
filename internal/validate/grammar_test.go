package validate

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestStatementInjectionRefused(t *testing.T) {
	for _, v := range []string{"7200; } host x {", "7200\nhost x", "7200 # c", "7200 }", "7200;", "7200 {"} {
		if it, err := ParseStatement(Global, "default-lease-time "+v); err == nil {
			t.Errorf("%q: accepted as %T", v, it)
		}
		if it, err := ParseStatement(Host, "default-lease-time "+v); err == nil {
			t.Errorf("host %q: accepted as %T", v, it)
		}
	}
	for _, s := range []string{"", "  ", "option domain-name \"a\"; option routers 10.0.0.1", "#x"} {
		if _, err := ParseStatement(Global, s); err == nil {
			t.Errorf("%q accepted", s)
		}
		if _, err := ParseOption(Global, s); err == nil {
			t.Errorf("option %q accepted", s)
		}
	}
}

func TestOptionMatchesImport(t *testing.T) {
	const line = "option domain-name-servers 192.168.10.6, 192.168.10.7"
	m, _, err := model.FromFileNoSemantic(line + ";\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range []Kind{Global, Host} {
		got, err := ParseOption(sc, line)
		if err != nil {
			t.Fatalf("%v: %v", sc, err)
		}
		if !reflect.DeepEqual(&got, m.Global.Body[0]) {
			t.Errorf("%v: got %#v, want %#v", sc, got, m.Global.Body[0])
		}
	}
}

func TestStatementKinds(t *testing.T) {
	it, err := ParseStatement(Global, "default-lease-time 7200")
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := it.(*model.Param); !ok || p.Name != "default-lease-time" {
		t.Errorf("got %#v", it)
	}
	it, err = ParseStatement(Host, "fixed-address 10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := it.(*model.FixedAddress); !ok {
		t.Errorf("got %T", it)
	}
	if _, err := ParseOption(Global, "default-lease-time 7200"); err == nil {
		t.Error("a parameter parsed as an option")
	}
}

func TestStatementPlacementNamesAllowed(t *testing.T) {
	_, err := ParseStatement(Host, "authoritative")
	errs, ok := err.(Errors)
	if !ok || len(errs) != 1 || errs[0].Code != CodeNotAllowed {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(errs[0].Message, "global") {
		t.Errorf("message does not name where it is allowed: %s", errs[0].Message)
	}
}

func TestIncludeRefused(t *testing.T) {
	for _, sc := range []Kind{Global, Host} {
		_, err := ParseStatement(sc, `include "/etc/x.conf"`)
		if errs, ok := err.(Errors); !ok || errs[0].Code != CodeNotAllowed {
			t.Errorf("%v: got %v", sc, err)
		}
	}
}

// TestExpressionForms: the "= expression" option form is accepted by L2, as
// by import. A parameter in "= expression" form (ddns-hostname) is refused by
// import of a real file too, so L2 refuses it the same way; L2 must never
// accept what import refuses.
func TestExpressionForms(t *testing.T) {
	if _, err := ParseOption(Global, `option domain-name = concat("a", "b")`); err != nil {
		t.Errorf("option = expression refused: %v", err)
	}
	const param = `ddns-hostname = concat("a", "b")`
	_, l2 := ParseStatement(Global, param)
	_, _, imp := model.FromFileNoSemantic(param + ";\n")
	if (l2 == nil) != (imp == nil) {
		t.Errorf("L2 (%v) and import (%v) disagree on %q", l2, imp, param)
	}
}

// TestSubnetScope parses statement text in a subnet: subnet statements are
// accepted, host-only ones refused naming where they are allowed.
func TestSubnetScope(t *testing.T) {
	if it, err := ParseStatement(Subnet, "option routers 10.0.0.1"); err != nil {
		t.Fatal(err)
	} else if _, ok := it.(*model.Option); !ok {
		t.Errorf("option: %T", it)
	}
	if it, err := ParseStatement(Subnet, "range 10.0.0.10 10.0.0.20"); err != nil {
		t.Fatal(err)
	} else if _, ok := it.(*model.Range); !ok {
		t.Errorf("range: %T", it)
	}
	_, err := ParseStatement(Subnet, "fixed-address 10.0.0.1")
	if errs, ok := err.(Errors); !ok || len(errs) != 1 || errs[0].Code != CodeNotAllowed || !strings.Contains(errs[0].Message, "host") {
		t.Errorf("fixed-address: %v", err)
	}
}

// TestPoolScope parses statement text in a pool: permits, pool options and
// the failover peer are pool statements; a host statement is refused.
func TestPoolScope(t *testing.T) {
	for _, text := range []string{"allow unknown-clients", "deny members of \"x\"", "option routers 10.0.0.1", "failover peer \"p\"", "range 10.0.0.10 10.0.0.20"} {
		if _, err := ParseStatement(Pool, text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
	if _, err := ParseStatement(Pool, "fixed-address 10.0.0.1"); err == nil {
		t.Error("fixed-address accepted in a pool")
	}
}

// TestParseStatementClassScopes: a class takes match expressions and
// parameters; a subclass takes neither match expression nor a type error.
func TestParseStatementClassScopes(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		text string
		ok   bool
	}{
		{Class, `match if option vendor-class-identifier = "x"`, true},
		{Class, `match pick-first-value (option dhcp-client-identifier, hardware)`, true},
		{Class, `spawn with option agent.circuit-id`, true},
		{Class, `lease limit 4`, true},
		{Class, `match if 1 + "a"`, false},
		{Class, `match if (option host-name`, false},
		{Subclass, `option routers 10.0.0.1`, true},
		{Subclass, `match if true`, false},
	} {
		_, err := ParseStatement(tc.kind, tc.text)
		if (err == nil) != tc.ok {
			t.Errorf("%d %q: err %v", tc.kind, tc.text, err)
		}
	}
}

// TestParseStatementFailoverPeerScope: a failover peer takes its own
// substatements and nothing else.
func TestParseStatementFailoverPeerScope(t *testing.T) {
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{`primary`, true},
		{`address 10.0.0.2`, true},
		{`load balance max seconds 3`, true},
		{`max-response-delay abc`, false},
		{`range 10.0.0.1 10.0.0.9`, false},
	} {
		_, err := ParseStatement(FailoverPeer, tc.text)
		if (err == nil) != tc.ok {
			t.Errorf("%q: err %v", tc.text, err)
		}
	}
}

// TestParseExecStatement: a statement of an executable body parses in the
// body's context (inside an if in the region of scope) and comes back as
// an ExecItem; a label, a region-only statement and injection are refused.
func TestParseExecStatement(t *testing.T) {
	for _, tc := range []struct {
		scope Kind
		text  string
		want  string
	}{
		{Global, "default-lease-time 600", "*model.Param"},
		{Global, "option routers 10.0.0.1", "*model.Option"},
		{Global, `set x = "a"`, "*model.Set"},
		{Global, "break", "*model.Break"},
		{Host, `log (info, "x")`, "*model.Log"},
		{Subnet, "max-lease-time 60", "*model.Param"},
		{Class, "unset x", "*model.Unset"},
	} {
		it, err := ParseExecStatementAfter(tc.scope, "", tc.text)
		if err != nil || reflect.TypeOf(it).String() != tc.want {
			t.Errorf("%d %q: %T %v, want %s", tc.scope, tc.text, it, err, tc.want)
		}
	}
	for _, tc := range []struct {
		scope Kind
		text  string
	}{
		{Global, "case 1:"}, {Global, "default:"}, {Subnet, "range 192.0.2.10 192.0.2.20"},
		{Global, "if known { default-lease-time 1"}, {Global, "default-lease-time 1; default-lease-time 2"},
		{Host, "hardware ethernet 02:00:00:00:00:01"},
	} {
		if it, err := ParseExecStatementAfter(tc.scope, "", tc.text); err == nil {
			t.Errorf("%d %q: accepted as %T", tc.scope, tc.text, it)
		}
	}
}

// TestParseExecStatementIn: the header sets the body's context (an expiry
// has no packet, return is a define's) in every scope, and the model's
// functions are callable with their arity.
func TestParseExecStatementIn(t *testing.T) {
	funcs := map[string]int{"fn": 1}
	for _, tc := range []struct {
		scope  Kind
		header string
		text   string
		ok     bool
	}{
		{Global, "on commit", `set v = option host-name`, true},
		{Global, "on expiry", `set v = option host-name`, false},
		{Host, "on release or expiry", `set v = option host-name`, true},
		{Host, "on expiry", `set v = option host-name`, false},
		{Host, "on commit", `set v = option host-name`, true},
		{Global, "on commit", `return "x"`, false},
		{Global, "define gn(px)", `return px`, true},
		{Subnet, "define gn(px)", `return px`, true},
		{Global, "", `set v = fn("x")`, true},
		{Pool, "on commit", `set v = fn("x")`, true},
		{Global, "", `set v = fn("x", "y")`, false},
		{Global, "", `set v = gn("x")`, false},
	} {
		_, err := ParseExecStatementIn(tc.scope, "", ExecBody{Header: tc.header, Funcs: funcs}, tc.text)
		if (err == nil) != tc.ok {
			t.Errorf("%v %q %q: %v", tc.scope, tc.header, tc.text, err)
		}
	}
}
