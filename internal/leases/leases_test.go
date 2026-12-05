package leases

import (
	"net/netip"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func mustParse(t *testing.T, s string) *File {
	t.Helper()
	f, err := Parse([]byte(s))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return f
}

func tp(y int, mo time.Month, d, h, mi, s int) *time.Time {
	t := time.Date(y, mo, d, h, mi, s, 0, time.UTC)
	return &t
}

func TestParseLeaseStatements(t *testing.T) {
	src := `lease 10.0.0.5 {
  starts 3 2026/12/02 08:00:00;
  ends epoch 1764662400; # Tue Dec  2 08:00:00 2025
  tstp never;
  binding state active;
  next binding state free;
  rewind binding state expired;
  uid 1:AA:b;
  uid "\001\000x";
  hardware ethernet 02:0:0:AA:00:01;
  client-hostname "pc-1";
  reserved;
  dynamic-bootp;
  abandoned;
  billing class "gold";
  set vendor-class-identifier = "MSFT 5.0";
  set blob = 1:2:3;
  option agent.circuit-id 1:2:3;
  supersede agent.remote-id "r1";
  on expiry | release { set x = "y"; }
}
`
	f := mustParse(t, src)
	if len(f.Leases) != 1 {
		t.Fatalf("leases = %d", len(f.Leases))
	}
	l := f.Leases[0]
	if l.Address != netip.MustParseAddr("10.0.0.5") || l.Line != 1 {
		t.Fatalf("lease header %v line %d", l.Address, l.Line)
	}
	epoch := time.Unix(1764662400, 0).UTC()
	want := []Statement{
		{Kind: "time", Keyword: "starts", Time: tp(2026, 12, 2, 8, 0, 0), Raw: "starts 3 2026/12/02 08:00:00;", Line: 2},
		{Kind: "time", Keyword: "ends", Time: &epoch, Raw: "ends epoch 1764662400;", Line: 3},
		{Kind: "time", Keyword: "tstp", Never: true, Raw: "tstp never;", Line: 4},
		{Kind: "state", Keyword: "binding state", Value: "active", Raw: "binding state active;", Line: 5},
		{Kind: "state", Keyword: "next binding state", Value: "free", Raw: "next binding state free;", Line: 6},
		{Kind: "state", Keyword: "rewind binding state", Value: "expired", Raw: "rewind binding state expired;", Line: 7},
		{Kind: "uid", Keyword: "uid", Value: "01:aa:0b", Raw: "uid 1:AA:b;", Line: 8},
		{Kind: "uid", Keyword: "uid", Value: "01:00:78", Raw: `uid "\001\000x";`, Line: 9},
		{Kind: "hardware", Keyword: "hardware", Name: "ethernet", Value: "02:00:00:aa:00:01", Raw: "hardware ethernet 02:0:0:AA:00:01;", Line: 10},
		{Kind: "client-hostname", Keyword: "client-hostname", Value: "pc-1", Raw: `client-hostname "pc-1";`, Line: 11},
		{Kind: "flag", Keyword: "reserved", Raw: "reserved;", Line: 12},
		{Kind: "flag", Keyword: "dynamic-bootp", Raw: "dynamic-bootp;", Line: 13},
		{Kind: "flag", Keyword: "abandoned", Raw: "abandoned;", Line: 14},
		{Kind: "class", Keyword: "billing class", Name: "gold", Raw: `billing class "gold";`, Line: 15},
		{Kind: "set", Keyword: "set", Name: "vendor-class-identifier", Value: "MSFT 5.0", Raw: `set vendor-class-identifier = "MSFT 5.0";`, Line: 16},
		{Kind: "set", Keyword: "set", Name: "blob", Value: "1:2:3", Raw: "set blob = 1:2:3;", Line: 17},
		{Kind: "option", Keyword: "option", Name: "agent.circuit-id", Value: "1:2:3", Raw: "option agent.circuit-id 1:2:3;", Line: 18},
		{Kind: "option", Keyword: "supersede", Name: "agent.remote-id", Value: "r1", Raw: `supersede agent.remote-id "r1";`, Line: 19},
		{Kind: "on", Keyword: "on", Events: []string{"expiry", "release"}, Raw: `on expiry | release { set x = "y"; }`, Line: 20},
	}
	if len(l.Statements) != len(want) {
		t.Fatalf("statements = %d, want %d: %+v", len(l.Statements), len(want), l.Statements)
	}
	for i := range want {
		if !reflect.DeepEqual(l.Statements[i], want[i]) {
			t.Errorf("stmt %d:\n got %+v\nwant %+v", i, l.Statements[i], want[i])
		}
	}
	if len(f.Findings) != 0 {
		t.Errorf("findings: %+v", f.Findings)
	}
}

func TestUnknownLeaseStatement(t *testing.T) {
	f := mustParse(t, "lease 10.0.0.5 {\n  frobnicate 1 2;\n  binding state free;\n}\n")
	s := f.Leases[0].Statements
	if len(s) != 2 || s[0].Kind != "unknown" || s[0].Raw != "frobnicate 1 2;" {
		t.Fatalf("%+v", s)
	}
	if len(f.Findings) != 1 || f.Findings[0].Code != "L-unknown" || f.Findings[0].Message != "unknown statement frobnicate in lease 10.0.0.5" {
		t.Fatalf("%+v", f.Findings)
	}
}

func TestParseAccessors(t *testing.T) {
	f := mustParse(t, `lease 10.0.0.5 {
  starts 3 2026/12/02 08:00:00;
  ends 3 2026/12/02 20:00:00;
  cltt 3 2026/12/02 08:01:00;
  binding state active;
  next binding state free;
  uid "\001a";
  hardware ethernet 02:00:00:AA:00:01;
  client-hostname "pc-1";
}
lease 10.0.0.6 { ends never; }
lease 10.0.0.7 { }
`)
	l := f.Leases[0]
	if l.State() != "active" || l.NextState() != "free" {
		t.Errorf("state %q %q", l.State(), l.NextState())
	}
	if e, never, ok := l.Ends(); !ok || never || !e.Equal(*tp(2026, 12, 2, 20, 0, 0)) {
		t.Errorf("ends %v %v %v", e, never, ok)
	}
	if s, ok := l.Starts(); !ok || !s.Equal(*tp(2026, 12, 2, 8, 0, 0)) {
		t.Errorf("starts %v %v", s, ok)
	}
	if c, ok := l.Cltt(); !ok || !c.Equal(*tp(2026, 12, 2, 8, 1, 0)) {
		t.Errorf("cltt %v %v", c, ok)
	}
	if l.UID() != "01:61" || l.Hardware() != "ethernet 02:00:00:aa:00:01" || l.ClientHostname() != "pc-1" {
		t.Errorf("uid/hw/host %q %q %q", l.UID(), l.Hardware(), l.ClientHostname())
	}
	if _, never, ok := f.Leases[1].Ends(); !ok || !never {
		t.Errorf("never: %v %v", never, ok)
	}
	e := f.Leases[2]
	if e.State() != "" || e.UID() != "" || e.Hardware() != "" || e.ClientHostname() != "" {
		t.Errorf("empty lease accessors not empty")
	}
	if _, _, ok := e.Ends(); ok {
		t.Errorf("Ends ok on empty lease")
	}
}

func TestJournalLastWins(t *testing.T) {
	f := mustParse(t, `lease 10.0.0.9 { binding state active; }
lease 10.0.0.5 { binding state active; }
lease 10.0.0.9 { binding state expired; }
lease 10.0.0.9 { binding state free; }
`)
	if len(f.Leases) != 2 {
		t.Fatalf("leases = %d", len(f.Leases))
	}
	if f.Leases[0].Address.String() != "10.0.0.5" || f.Leases[1].Address.String() != "10.0.0.9" {
		t.Fatalf("order %v %v", f.Leases[0].Address, f.Leases[1].Address)
	}
	if f.Leases[1].State() != "free" || f.Leases[1].Line != 4 {
		t.Errorf("kept %q line %d", f.Leases[1].State(), f.Leases[1].Line)
	}
}

func TestTopLevelFindings(t *testing.T) {
	src := `authoring-byte-order big-endian;
lease-id-format hex;
host h1 { hardware ethernet 02:00:00:00:00:01; fixed-address 10.0.0.1; }
host h2 { deleted; }
group { option routers 10.0.0.1; }
class "c1" { match if 1 = 1; }
subclass "c1" 1:2:3;
failover peer "f" state { my state normal at 1 2026/01/01 00:00:00; }
server-duid "\000\001";
ia-na 1:2:3 { starts 1; }
ia-pd 1:2:4 { starts 1; }
frob 1;
lease 10.0.0.5 { binding state free; }
lease fe80::1 { binding state free; }
`
	f := mustParse(t, src)
	if f.AuthoringByteOrder != "big-endian" || f.LeaseIDFormat != "hex" {
		t.Errorf("header %q %q", f.AuthoringByteOrder, f.LeaseIDFormat)
	}
	if len(f.Leases) != 1 {
		t.Errorf("leases %d", len(f.Leases))
	}
	type fc struct {
		code string
		line int
		sub  string
	}
	want := []fc{
		{"L-unstored", 3, "host h1 is not stored (line 3)"},
		{"L-unstored", 4, "deleted host h2 is not stored (line 4)"},
		{"L-unstored", 5, "group "},
		{"L-unstored", 6, "class c1 is not stored (line 6)"},
		{"L-unstored", 7, "subclass c1 is not stored (line 7)"},
		{"L-unstored", 8, "failover peer f"},
		{"L-unstored", 10, "ia-na 1:2:3 is not stored (line 10)"},
		{"L-unstored", 11, "ia-pd 1:2:4 is not stored (line 11)"},
		{"L-unknown", 12, "frob"},
		{"L-unknown", 14, "fe80::1"},
	}
	if len(f.Findings) != len(want) {
		t.Fatalf("findings %d: %+v", len(f.Findings), f.Findings)
	}
	for i, w := range want {
		g := f.Findings[i]
		if g.Code != w.code || g.Line != w.line || !strings.Contains(g.Message, w.sub) {
			t.Errorf("finding %d: %+v, want %+v", i, g, w)
		}
	}
}

func TestTruncated(t *testing.T) {
	for name, src := range map[string]string{
		"mid-statement": "lease 10.0.0.5 { binding state free; }\nlease 10.0.0.6 {\n  starts 3 2026/12/02 08:00:00;\n  binding st",
		"open-string":   "lease 10.0.0.5 { binding state free; }\nlease 10.0.0.6 {\n  client-hostname \"abc",
		"no-brace":      "lease 10.0.0.5 { binding state free; }\nlease 10.0.0.6 { binding state free;\n",
	} {
		f, err := Parse([]byte(src))
		if err != nil {
			t.Errorf("%s: error %v", name, err)
			continue
		}
		if !f.Truncated || len(f.Leases) != 1 || f.Leases[0].Address.String() != "10.0.0.5" {
			t.Errorf("%s: truncated=%v leases=%+v", name, f.Truncated, f.Leases)
		}
	}
	f := mustParse(t, "lease 10.0.0.5 { binding state free; }\n")
	if f.Truncated {
		t.Errorf("complete file marked truncated")
	}
}

func TestMalformed(t *testing.T) {
	_, err := Parse([]byte("lease 10.0.0.5 { binding state free; }\n}\nlease 10.0.0.6 { binding state free; }\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("err = %v", err)
	}
}

func TestNS10Sample(t *testing.T) {
	b, err := os.ReadFile("testdata/ns10-sample.leases")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if f.AuthoringByteOrder != "little-endian" || f.Truncated || len(f.Findings) != 0 {
		t.Fatalf("%+v %v %+v", f.AuthoringByteOrder, f.Truncated, f.Findings)
	}
	if len(f.Leases) != 5 {
		t.Fatalf("leases = %d", len(f.Leases))
	}
	l := f.Leases[0]
	if l.Address.String() != "192.168.30.151" || l.ClientHostname() != "lab-pc-01-renewed" {
		t.Errorf("second occurrence not kept: %v %q", l.Address, l.ClientHostname())
	}
	free := 0
	for _, x := range f.Leases {
		if x.State() == "free" {
			free++
		}
	}
	if free != 1 {
		t.Errorf("free = %d", free)
	}
	if l.UID() != "01:02:00:00:aa:00:01" {
		t.Errorf("uid %q", l.UID())
	}
}

func TestServerDUIDIsFileInfo(t *testing.T) {
	f := mustParse(t, `server-duid "\000\001\000\0012\246e\331\000PV\242z\347";`+"\n")
	if f.ServerDUID != "00:01:00:01:32:a6:65:d9:00:50:56:a2:7a:e7" {
		t.Fatalf("ServerDUID = %q", f.ServerDUID)
	}
	if len(f.Findings) != 0 {
		t.Fatalf("findings: %+v", f.Findings)
	}
	f = mustParse(t, "server-duid 00:AB:c;\nserver-duid \"\\001\";\n")
	if f.ServerDUID != "01" {
		t.Fatalf("last wins: %q", f.ServerDUID)
	}
	f = mustParse(t, "server-duid 00:AB:c;\n")
	if f.ServerDUID != "00:ab:c" {
		t.Fatalf("colon hex: %q", f.ServerDUID)
	}
	f = mustParse(t, "server-duid \"\\001\"")
	if !f.Truncated {
		t.Fatalf("want truncated")
	}
}

func TestUnstoredMessageHex(t *testing.T) {
	f := mustParse(t, "host \"\\001\\002x\" { }\nhost \"pc-a\" { }\n")
	if len(f.Findings) != 2 {
		t.Fatalf("findings: %+v", f.Findings)
	}
	if m := f.Findings[0].Message; !strings.Contains(m, "01:02:78") || strings.ContainsAny(m, "\x01\x02") {
		t.Fatalf("binary message: %q", m)
	}
	if m := f.Findings[1].Message; !strings.Contains(m, "pc-a") {
		t.Fatalf("text message: %q", m)
	}
}
