package catalogue_test

import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

type iscRow struct{ name, format string }

func readServerOptions(t *testing.T) []iscRow {
	t.Helper()
	f, err := os.Open("../../../testdata/isc/server-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []iscRow
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		if len(fs) != 3 {
			t.Fatalf("bad row %q", line)
		}
		rows = append(rows, iscRow{fs[0], fs[1]})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func parameters() map[string]*catalogue.Entry {
	m := map[string]*catalogue.Entry{}
	for _, e := range catalogue.Entries() {
		if e.Kind == catalogue.Parameter {
			m[e.Keyword] = e
		}
	}
	return m
}

// formatCases gives, per format letter, argument texts the letter accepts and
// texts it refuses (common/parse.c parse_option_token).
var formatCases = map[byte]struct{ good, bad []string }{
	'f': {[]string{"on", "false", "ignore"}, []string{"5", `"on"`}},
	'T': {[]string{"600", "infinite"}, []string{"on", "-1"}},
	'L': {[]string{"0", "4294967295"}, []string{"4294967296", "on"}},
	'S': {[]string{"65535"}, []string{"65536"}},
	'B': {[]string{"255"}, []string{"256"}},
	't': {[]string{`"x"`, "word"}, []string{"1"}},
	'I': {[]string{"10.0.0.1", "ns.example.com"}, []string{`"x"`}},
	'U': {[]string{"ident"}, []string{`"x"`}},
	'X': {[]string{`"x"`, "01:0a"}, []string{"g1:02"}},
	'k': {[]string{`"k"`, "key.example"}, []string{"10.0.0.1 x"}},
	'6': {[]string{"2001:db8::1"}, []string{"10.0.0.1"}},
	'N': {nil, []string{"bogus-value", "1"}},
}

func TestParametersMatchISC(t *testing.T) {
	rows := readServerOptions(t)
	if len(rows) != 103 {
		t.Fatalf("extract has %d rows, want 103", len(rows))
	}
	ps := parameters()
	if len(ps) != len(rows) {
		t.Errorf("catalogue has %d parameters, want %d", len(ps), len(rows))
	}
	for _, r := range rows {
		e, ok := ps[r.name]
		if !ok {
			t.Errorf("%s: missing", r.name)
			continue
		}
		if e.Form != catalogue.Statement || e.Repeatable != (r.name == "authoritative") || e.Args == nil {
			t.Errorf("%s: want Statement with Args, repeatable only for authoritative", r.name)
			continue
		}
		if r.name == "authoritative" {
			// Dedicated parse_statement case: no argument (server/confpars.c:695).
			if e.Args(nil) != nil || e.Args(sig(t, "on")) == nil {
				t.Errorf("authoritative: want no-argument grammar")
			}
			continue
		}
		c, ok := formatCases[r.format[0]]
		if !ok {
			t.Fatalf("%s: unhandled format %q", r.name, r.format)
		}
		for _, g := range c.good {
			if err := e.Args(sig(t, g)); err != nil {
				t.Errorf("%s (%s): %q refused: %v", r.name, r.format, g, err)
			}
		}
		for _, b := range append(c.bad, "") {
			if e.Args(sig(t, b)) == nil {
				t.Errorf("%s (%s): %q accepted", r.name, r.format, b)
			}
		}
		if e.Sample == "" || e.Args(sig(t, e.Sample)) != nil {
			t.Errorf("%s: sample %q not accepted", r.name, e.Sample)
		}
		if e.Meaning == "" {
			t.Errorf("%s: no Meaning", r.name)
		}
	}
	for name := range ps {
		found := false
		for _, r := range rows {
			found = found || r.name == name
		}
		if !found {
			t.Errorf("%s: not a server_options row", name)
		}
	}
}

func TestParameterEnums(t *testing.T) {
	ps := parameters()
	tests := map[string][]string{
		"ddns-update-style":  {"none", "ad-hoc", "interim", "standard"},
		"log-facility":       {"kern", "daemon", "local0", "local7", "authpriv"},
		"prefix-length-mode": {"ignore", "prefer", "exact", "minimum", "maximum"},
		"ldap-method":        {"static", "dynamic"},
		"ldap-ssl":           {"off", "on", "ldaps", "start_tls"},
		"ldap-tls-reqcert":   {"never", "hard", "demand", "allow", "try"},
		"ldap-tls-crlcheck":  {"none", "peer", "all"},
	}
	for kw, vals := range tests {
		for _, v := range vals {
			if err := ps[kw].Args(sig(t, v)); err != nil {
				t.Errorf("%s %s refused", kw, v)
			}
		}
	}
	if ps["log-facility"].Args(sig(t, "LOCAL0")) == nil {
		t.Error("enumerations are case-sensitive")
	}
}

func TestNoEffectStartupOnly(t *testing.T) {
	ps := parameters()
	for _, kw := range []string{"log-facility", "ddns-update-style", "lease-file-name", "pid-file-name", "omapi-port"} {
		e := ps[kw]
		if e.Allowed != catalogue.Global || e.NoEffect&catalogue.Subnet == 0 ||
			!strings.Contains(e.Source, "server/dhcpd.c:") {
			t.Errorf("%s: Allowed=%v NoEffect=%v Source=%q", kw, e.Allowed, e.NoEffect, e.Source)
		}
	}
}

func TestPerLeaseEverywhere(t *testing.T) {
	ps := parameters()
	for _, kw := range []string{"default-lease-time", "max-lease-time", "ddns-hostname", "use-host-decl-names"} {
		if e := ps[kw]; e.Allowed&catalogue.Host == 0 {
			t.Errorf("%s: not allowed in host (%v)", kw, e.Allowed)
		}
	}
}

func TestScopeFindings(t *testing.T) {
	ps := parameters()
	tests := []struct {
		kw       string
		noEffect catalogue.Scope
		rejected catalogue.Scope
	}{
		// Read in ack_lease before the host scope is applied (server/dhcp.c:2478).
		{"one-lease-per-client", catalogue.Host, 0},
		{"duplicates", catalogue.Host, 0},
		{"min-secs", catalogue.Host, 0},
		{"boot-unknown-clients", catalogue.Host, 0},
		// Option state built from the subnet chain and classes only.
		{"declines", catalogue.Pool | catalogue.Host, 0},
		{"leasequery", catalogue.Pool | catalogue.Host, 0},
		{"always-reply-rfc1048", catalogue.Pool, 0},
		// Read once from the root group via get_conflict_mask (server/dhcpd.c:1307).
		{"update-conflict-detection", catalogue.AllDeclScopes &^ catalogue.Global, 0},
		// Never looked up.
		{"dynamic-bootp", catalogue.AllDeclScopes, 0},
		// Dedicated parse_statement case; host is a parse_warn.
		{"authoritative", catalogue.Pool | catalogue.Class | catalogue.Subclass, catalogue.Host},
	}
	for _, tc := range tests {
		e := ps[tc.kw]
		want := catalogue.AllDeclScopes &^ tc.noEffect &^ tc.rejected
		if e.NoEffect != tc.noEffect || e.Allowed != want {
			t.Errorf("%s: Allowed=%v NoEffect=%v, want %v / %v", tc.kw, e.Allowed, e.NoEffect, want, tc.noEffect)
		}
	}
}

func TestUnsupported(t *testing.T) {
	n := 0
	for kw, e := range parameters() {
		v6 := strings.HasPrefix(kw, "dhcpv6-")
		if strings.HasPrefix(kw, "ldap-") || v6 {
			n++
			if e.Unsupported == "" {
				t.Errorf("%s: Unsupported empty", kw)
			}
		}
		if e.Unsupported != "" && (e.Allowed != 0 || e.NoEffect != 0) {
			t.Errorf("%s: unsupported but has scopes", kw)
		}
	}
	if n != 24 {
		t.Errorf("ldap-/dhcpv6- rows = %d, want 24", n)
	}
}

func TestEverySourceCited(t *testing.T) {
	head := regexp.MustCompile(`^server/stables\.c:\d+`)
	site := regexp.MustCompile(`(server|common)/[a-z0-9]+\.c:\d+`)
	for kw, e := range parameters() {
		if !head.MatchString(e.Source) {
			t.Errorf("%s: Source %q does not start with the stables.c row", kw, e.Source)
		}
		if e.NoEffect != 0 && len(site.FindAllString(e.Source, -1)) < 2 {
			t.Errorf("%s: NoEffect without a lookup-site citation: %q", kw, e.Source)
		}
	}
}

// TestParameterExpressions checks "keyword = <data-expression>;" on
// parameters: every server_options row except authoritative is reached
// through parse_option_statement (common/parse.c:2714-2727, :4903-4918) and
// takes a data expression, also for a numeric format; authoritative has its
// own parse_statement case (server/confpars.c:695-702) and takes none.
func TestParameterExpressions(t *testing.T) {
	for kw, e := range parameters() {
		if e.Expr != (kw != "authoritative") {
			t.Errorf("%s: Expr = %v", kw, e.Expr)
		}
	}
	const dlt = "default-lease-time"
	runCases(t, []checkerCase{
		{"text", `ddns-hostname = concat("h-", binary-to-ascii(16, 8, "-", substring(hardware, 1, 6)));`, nil},
		{"numeric format", dlt + " = encode-int(600, 32);", nil},
		{"in subnet", "subnet 192.0.2.0 netmask 255.255.255.0 { " + dlt + ` = concat("a", "b"); }`, nil},
		{"numeric expression", dlt + " = 600;", []string{"1:22 L4-syntax " + dlt + " in global: invalid hex byte"}},
		{"no expression", dlt + " =;", []string{"1:20 L4-syntax " + dlt + " in global: expression expected"}},
		{"trailing", dlt + ` = "a" "b";`, []string{"1:26 L4-syntax " + dlt + " in global: semicolon expected"}},
		{"repeat", dlt + " 60; " + dlt + ` = "a";`, []string{"1:24 L2-repeat " + dlt + " in global: may appear only once per scope"}},
		{"authoritative", `authoritative = "a";`, []string{"1:1 L2-args authoritative in global: unexpected arguments"}},
		{"startup-checked", "log-facility = encode-int(0, 8);", []string{"1:1 L2-unsupported log-facility in global: " + startupMsg("1341")}},
		{"startup-checked plain", "log-facility local7;", nil},
		{"startup-checked option", "option server.log-facility = encode-int(0, 8);", []string{"1:1 L3-unsupported option server.log-facility in global: " + startupMsg("1341")}},
		{"startup-checked in body", "if exists user-class { log-facility = encode-int(0, 8); }", []string{"1:24 L3-unsupported supersede server.log-facility in global: " + startupMsg("1341")}},
	})
	// The parameters whose computed value dhcpd -t evaluates at startup and
	// exits on when it has the wrong length or is invalid (server/dhcpd.c
	// postconf_initialization; probed with a 3-byte value on every Expr row).
	want := map[string]bool{"abandon-lease-time": true, "ddns-update-style": true, "delayed-ack": true,
		"limited-broadcast-address": true, "local-address": true, "local-port": true, "log-facility": true,
		"max-ack-delay": true, "omapi-key": true, "omapi-port": true, "prefix-length-mode": true, "remote-port": true}
	for kw, e := range parameters() {
		if (e.ExprUnsupported != "") != want[kw] {
			t.Errorf("%s: ExprUnsupported = %q", kw, e.ExprUnsupported)
		}
	}
}

func startupMsg(line string) string {
	return "set by an expression: dhcpd -t computes it at startup and exits when it has the wrong length or is invalid (server/dhcpd.c:" + line + ")"
}

// TestInfiniteOnlyWhereItMeans: ddns-ttl, ping-timeout and ping-cltt-secs
// are plain durations; max-lease-time keeps infinite. The grammar still
// reads infinite, since a file may hold it.
func TestInfiniteOnlyWhereItMeans(t *testing.T) {
	ps := parameters()
	for _, kw := range []string{"ddns-ttl", "ping-timeout", "ping-cltt-secs"} {
		if ps[kw].Value.Infinite {
			t.Errorf("%s: Infinite is set", kw)
		}
	}
	if !ps["max-lease-time"].Value.Infinite {
		t.Error("max-lease-time: Infinite is not set")
	}
}
