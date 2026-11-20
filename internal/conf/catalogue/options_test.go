package catalogue_test

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

type optRow struct {
	space, name string
	code        int
	format      string
}

func readDhcpOptions(t *testing.T) []optRow {
	t.Helper()
	f, err := os.Open("../../../testdata/isc/dhcp-options.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []optRow
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		if len(fs) < 3 || len(fs) > 4 {
			t.Fatalf("bad row %q", line)
		}
		code, err := strconv.Atoi(fs[2])
		if err != nil {
			t.Fatalf("bad code in %q", line)
		}
		r := optRow{fs[0], fs[1], code, ""}
		if len(fs) == 4 {
			r.format = fs[3]
		}
		rows = append(rows, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestBuiltinMatchesISC(t *testing.T) {
	want := map[optRow]bool{}
	for _, r := range readDhcpOptions(t) {
		want[r] = true
	}
	got := map[optRow]bool{}
	for _, sp := range catalogue.BuiltinSpaces() {
		for _, o := range catalogue.BuiltinOptions(sp.Name) {
			r := optRow{o.Space, o.Name, o.Code, o.Format}
			if got[r] {
				t.Errorf("duplicate %v", r)
			}
			got[r] = true
			if o.Source == "" {
				t.Errorf("%s.%s: no Source", o.Space, o.Name)
			}
		}
	}
	for r := range want {
		if !got[r] {
			t.Errorf("missing built-in %v", r)
		}
	}
	for r := range got {
		if !want[r] {
			t.Errorf("unexpected built-in %v", r)
		}
	}
}

func TestBuiltinLookups(t *testing.T) {
	for _, r := range readDhcpOptions(t) {
		o, ok := catalogue.BuiltinOption(r.space, r.name)
		if !ok || o.Code != r.code {
			t.Errorf("BuiltinOption(%s,%s) = %v, %v", r.space, r.name, o, ok)
		}
		o, ok = catalogue.BuiltinOptionByCode(r.space, r.code)
		if !ok || o.Name != r.name {
			t.Errorf("BuiltinOptionByCode(%s,%d) = %v, %v", r.space, r.code, o, ok)
		}
	}
	if _, ok := catalogue.BuiltinOption("dhcp", "no-such-option"); ok {
		t.Error("unknown option found")
	}
	if _, ok := catalogue.BuiltinOptionByCode("nosuchspace", 1); ok {
		t.Error("unknown space found")
	}
}

func TestKnownOptions(t *testing.T) {
	o, ok := catalogue.BuiltinOption("dhcp", "routers")
	if !ok || o.Code != 3 || o.Format != "IA" {
		t.Errorf("dhcp.routers = %+v, %v", o, ok)
	}
	if o, ok := catalogue.BuiltinOption("dhcp", "domain-search"); !ok || o.Code != 119 {
		t.Errorf("dhcp.domain-search = %+v, %v", o, ok)
	}
	if o, ok := catalogue.BuiltinOption("agent", "circuit-id"); !ok || o.Code != 1 {
		t.Errorf("agent.circuit-id = %+v, %v", o, ok)
	}
	if _, ok := catalogue.BuiltinOption("server", "default-lease-time"); !ok {
		t.Error("server.default-lease-time missing")
	}
}

func TestServerSpaceFollowsParameters(t *testing.T) {
	params := map[string]string{}
	for _, e := range catalogue.Entries() {
		if e.Kind == catalogue.Parameter {
			params[e.Keyword] = strings.SplitN(e.Source, ";", 2)[0]
		}
	}
	opts := catalogue.BuiltinOptions("server")
	if len(opts) != len(params) {
		t.Errorf("server options %d, parameter entries %d", len(opts), len(params))
	}
	for _, o := range opts {
		src, ok := params[o.Name]
		if !ok {
			t.Errorf("server.%s has no parameter entry", o.Name)
			continue
		}
		if first, _, _ := strings.Cut(o.Source, ";"); first != src {
			t.Errorf("server.%s Source %q, parameter %q", o.Name, o.Source, src)
		}
	}
}

func TestSpaces(t *testing.T) {
	widths := map[string][2]int{
		"dhcp": {1, 1}, "agent": {1, 1}, "server": {4, 1}, "nwip": {1, 1},
		"fqdn": {1, 1}, "vendor-class": {4, 1}, "vendor": {4, 1}, "isc": {2, 2},
		"vsio": {4, 0}, "dhcp6": {2, 2}, "isc6": {4, 0},
	}
	seen := map[string]bool{}
	for _, sp := range catalogue.BuiltinSpaces() {
		seen[sp.Name] = true
		w, ok := widths[sp.Name]
		if !ok {
			t.Errorf("unexpected space %q", sp.Name)
			continue
		}
		if sp.CodeWidth != w[0] || sp.LengthWidth != w[1] {
			t.Errorf("%s widths %d/%d, want %d/%d", sp.Name, sp.CodeWidth, sp.LengthWidth, w[0], w[1])
		}
		if sp.Source == "" {
			t.Errorf("%s: no Source", sp.Name)
		}
	}
	for n := range widths {
		if !seen[n] {
			t.Errorf("missing space %q", n)
		}
	}
}

func TestDhcp6Unsupported(t *testing.T) {
	for _, sp := range catalogue.BuiltinSpaces() {
		unsup := sp.Name == "dhcp6" || sp.Name == "isc6" || sp.Name == "vsio"
		if (sp.Unsupported != "") != unsup {
			t.Errorf("%s: Unsupported = %q", sp.Name, sp.Unsupported)
		}
		if unsup && sp.Name != "vsio" && len(catalogue.BuiltinOptions(sp.Name)) != 0 {
			t.Errorf("%s: unsupported space has options", sp.Name)
		}
	}
}

// TestCompiledInOptions pins the RFC-guarded dhcp options that ns10's dhcpd
// binary was probed to know, and the options it does not know.
func TestCompiledInOptions(t *testing.T) {
	present := []string{
		"auto-config", "geoconf-civic", "ipv4-address-andsf", "name-service-search",
		"option-6rd", "pcode", "pxe-client-id", "pxe-interface-id", "pxe-system-type",
		"rdnss-selection", "sip-ua-cs-domains", "tcode", "tftp-server-address",
		"v4-captive-portal", "v4-portparams", "v6-only-preferred",
		"pana-agent", "v4-lost", "capwap-ac-v4", "loader-configfile", "loader-pathprefix",
		"loader-reboottime", "v4-access-domain",
	}
	for _, n := range present {
		o, ok := catalogue.BuiltinOption("dhcp", n)
		if !ok {
			t.Errorf("dhcp.%s missing", n)
			continue
		}
		if !strings.Contains(o.Source, "compiled in (probed against wastrachan/dhcpd@sha256:12f36271") {
			t.Errorf("dhcp.%s Source %q lacks the probe note", n, o.Source)
		}
	}
	absent := []string{
		"pxe-undefined-1", "pxe-undefined-2", "pxe-undefined-3", "pxe-undefined-4",
		"pxe-undefined-5", "pxe-undefined-6", "pxe-undefined-7", "pxe-undefined-8",
		"pxelinux-magic",
	}
	for _, n := range absent {
		if _, ok := catalogue.BuiltinOption("dhcp", n); ok {
			t.Errorf("dhcp.%s present", n)
		}
	}
}

// TestOptionNoEffect pins the options dhcpd always overwrites (no effect in any
// scope, with the overwrite site cited) against those it only fills in when
// absent (effect).
func TestOptionNoEffect(t *testing.T) {
	for _, name := range []string{"dhcp-message-type", "dhcp-lease-time"} {
		o, ok := catalogue.BuiltinOption("dhcp", name)
		if !ok {
			t.Fatalf("%s missing", name)
		}
		if o.NoEffect != catalogue.AllDeclScopes || !strings.Contains(o.Source, "server/dhcp.c") {
			t.Errorf("%s: NoEffect=%v Source=%q", name, o.NoEffect, o.Source)
		}
	}
	for _, name := range []string{"subnet-mask", "routers", "domain-name-servers",
		"dhcp-renewal-time", "dhcp-rebinding-time", "dhcp-server-identifier",
		"dhcp-parameter-request-list", "dhcp-client-identifier", "host-name"} {
		o, ok := catalogue.BuiltinOption("dhcp", name)
		if !ok {
			t.Fatalf("%s missing", name)
		}
		if o.NoEffect != 0 {
			t.Errorf("%s: NoEffect=%v, want 0", name, o.NoEffect)
		}
	}
	if o, _ := catalogue.BuiltinOption("dhcp", "dhcp-client-identifier"); !strings.Contains(o.Meaning, "match key") {
		t.Errorf("dhcp-client-identifier Meaning %q does not record the host match key", o.Meaning)
	}
	runCases(t, []checkerCase{
		{"lease-time", "subnet 192.0.2.0 netmask 255.255.255.0 { option dhcp-lease-time 600; }",
			[]string{"1:42 L3-no-effect option dhcp-lease-time in subnet: no effect in this scope"}},
		{"message-type host", "host h { option dhcp-message-type 5; }",
			[]string{"1:10 L3-no-effect option dhcp-message-type in host: no effect in this scope"}},
		{"renewal accepted", "option dhcp-renewal-time 300;", nil},
	})
}

// TestOptionNoEffectRelayAndClientOptions pins the follow-up analysis: agent
// and fqdn space options and the client-originated dhcp options can all reach
// a client from configuration, so none has NoEffect, and each Meaning says why.
func TestOptionNoEffectRelayAndClientOptions(t *testing.T) {
	var opts []*catalogue.Option
	opts = append(opts, catalogue.BuiltinOptions("agent")...)
	opts = append(opts, catalogue.BuiltinOptions("fqdn")...)
	for _, name := range []string{"subnet-selection", "client-last-transaction-time",
		"associated-ip", "vendor-class-identifier", "user-class", "fqdn",
		"dhcp-option-overload", "dhcp-requested-address"} {
		o, ok := catalogue.BuiltinOption("dhcp", name)
		if !ok {
			t.Fatalf("%s missing", name)
		}
		opts = append(opts, o)
	}
	if len(opts) < 14 {
		t.Fatalf("only %d options", len(opts))
	}
	for _, o := range opts {
		if o.NoEffect != 0 || o.Meaning == "" || !strings.Contains(o.Source, "; ") {
			t.Errorf("%s.%s: NoEffect=%v Meaning=%q Source=%q", o.Space, o.Name, o.NoEffect, o.Meaning, o.Source)
		}
	}
	for name, cites := range map[string][]string{
		"dhcp-message-type": {"bootp.c:147", "bootp.c:256"},
		"dhcp-lease-time":   {"bootp.c:147", "bootp.c:256", "dhcpleasequery.c:488"},
	} {
		o, _ := catalogue.BuiltinOption("dhcp", name)
		for _, c := range cites {
			if !strings.Contains(o.Meaning, c) {
				t.Errorf("%s Meaning lacks %s: %q", name, c, o.Meaning)
			}
		}
	}
}
