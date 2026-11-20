package catalogue_test

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/lexer"
)

func sig(t *testing.T, src string) []lexer.Token {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("Lex(%q): %v", src, err)
	}
	var out []lexer.Token
	for _, tk := range toks {
		if tk.Kind.IsTrivia() || tk.Kind == lexer.EOF {
			continue
		}
		out = append(out, tk)
	}
	return out
}

func TestGrammars(t *testing.T) {
	ip := catalogue.IPv4()
	tests := []struct {
		name string
		g    catalogue.Grammar
		in   string
		ok   bool
	}{
		{"flag on", catalogue.Flag(), "on", true},
		{"flag FALSE", catalogue.Flag(), "FALSE", true},
		{"flag ignore", catalogue.Flag(), "ignore", true},
		{"flag maybe", catalogue.Flag(), "maybe", false},
		{"flag empty", catalogue.Flag(), "", false},
		{"leasetime", catalogue.LeaseTime(), "86400", true},
		{"leasetime infinite", catalogue.LeaseTime(), "infinite", true},
		{"leasetime neg", catalogue.LeaseTime(), "-1", false},
		{"leasetime word", catalogue.LeaseTime(), "forever", false},
		{"uint16 max", catalogue.Uint(16), "65535", true},
		{"uint16 hex", catalogue.Uint(16), "0xff", true},
		{"uint16 0X refused", catalogue.Uint(16), "0X10", false},
		{"uint16 0o refused", catalogue.Uint(16), "0o17", false},
		{"uint16 0b refused", catalogue.Uint(16), "0b1", false},
		{"uint16 underscore refused", catalogue.Uint(16), "1_0", false},
		{"uint16 plus refused", catalogue.Uint(16), "+1", false},
		{"decimal leading zero", catalogue.Decimal(31), "0647", true},
		{"decimal hex refused", catalogue.Decimal(31), "0x10", false},
		{"decimal neg refused", catalogue.Decimal(31), "-1", false},
		{"decimal int max", catalogue.Decimal(31), "2147483647", true},
		{"decimal over int", catalogue.Decimal(31), "2147483648", false},
		{"uint16 over", catalogue.Uint(16), "65536", false},
		{"uint8 neg", catalogue.Uint(8), "-1", false},
		{"uint8 two", catalogue.Uint(8), "1 2", false},
		{"int8 neg", catalogue.Int(8), "-128", true},
		{"int8 low", catalogue.Int(8), "-129", false},
		{"text string", catalogue.Text(), `"hello world"`, true},
		{"text ident", catalogue.Text(), "hello", true},
		{"text number", catalogue.Text(), "42", false},
		{"text empty", catalogue.Text(), "", false},
		{"ipv4", ip, "192.0.2.1", true},
		{"ipv4 zero", ip, "0.0.0.0", true},
		{"ipv4 short", ip, "192.0.2", false},
		{"ipv4 big", ip, "192.0.2.256", false},
		{"ipv4 host", ip, "example.org", false},
		{"iph ip", catalogue.IPv4OrHost(), "192.0.2.1", true},
		{"iph host", catalogue.IPv4OrHost(), "ns10.example.org", true},
		{"iph numeric short", catalogue.IPv4OrHost(), "192.0.2", false},
		{"iph bad label", catalogue.IPv4OrHost(), "-bad.example", false},
		{"enum ok", catalogue.Enum("none", "interim", "standard"), "standard", true},
		{"enum bad", catalogue.Enum("none", "interim", "standard"), "ad-hoc", false},
		{"enum case", catalogue.Enum("none"), "NONE", false},
		{"domain", catalogue.Domain(), "example.org", true},
		{"domain fqdn", catalogue.Domain(), "example.org.", true},
		{"domain empty label", catalogue.Domain(), "a..b", false},
		{"domain underscore-less", catalogue.Domain(), "ex ample", false},
		{"mac", catalogue.MAC(), "00:a0:c9:00:00:01", true},
		{"mac short octets", catalogue.MAC(), "0:a:c", true},
		{"mac bad", catalogue.MAC(), "00:zz", false},
		{"mac long", catalogue.MAC(), strings.Repeat("00:", 16) + "00", false},
		{"hw eth", catalogue.HardwareType(), "ethernet", true},
		{"hw token-ring", catalogue.HardwareType(), "token-ring", true},
		{"hw unknown", catalogue.HardwareType(), "unknown-32", true},
		{"hw bad", catalogue.HardwareType(), "wifi", false},
		{"b64 split", catalogue.Base64(), "abc+/==", true},
		{"b64 plain", catalogue.Base64(), "YWJjZA==", true},
		{"b64 quoted", catalogue.Base64(), `"YWJjZA=="`, true},
		{"b64 gap", catalogue.Base64(), "abc ==", false},
		{"b64 bad char", catalogue.Base64(), "ab*c", false},
		{"b64 data after pad", catalogue.Base64(), "ab=c", false},
		{"b64 empty", catalogue.Base64(), "", false},
		{"seq", catalogue.Seq(catalogue.Literal("netmask"), ip), "netmask 255.255.255.0", true},
		{"seq missing", catalogue.Seq(catalogue.Literal("netmask"), ip), "netmask", false},
		{"seq extra", catalogue.Seq(catalogue.Literal("netmask"), ip), "netmask 1.2.3.4 5", false},
		{"opt absent", catalogue.Seq(ip, catalogue.Opt(ip)), "1.2.3.4", true},
		{"opt present", catalogue.Seq(ip, catalogue.Opt(ip)), "1.2.3.4 5.6.7.8", true},
		{"opt bad", catalogue.Opt(ip), "x", false},
		{"list one", catalogue.List(ip), "1.2.3.4", true},
		{"list many", catalogue.List(ip), "1.2.3.4, 5.6.7.8,9.9.9.9", true},
		{"list trailing", catalogue.List(ip), "1.2.3.4,", false},
		{"list empty", catalogue.List(ip), "", false},
		{"list bad item", catalogue.List(ip), "1.2.3.4, x", false},
		{"literal", catalogue.Literal("dynamic-bootp"), "dynamic-bootp", true},
		{"literal bad", catalogue.Literal("dynamic-bootp"), "static", false},
		{"none ok", catalogue.None(), "", true},
		{"none bad", catalogue.None(), "x", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.g(sig(t, tc.in))
			if tc.ok && err != nil {
				t.Errorf("%q: unexpected error %v", tc.in, err)
			}
			if !tc.ok && err == nil {
				t.Errorf("%q: expected error", tc.in)
			}
		})
	}
}

func TestGrammarErrorsDoNotQuote(t *testing.T) {
	const secret = "S3CR3T!"
	gs := map[string]catalogue.Grammar{
		"Flag": catalogue.Flag(), "LeaseTime": catalogue.LeaseTime(), "Uint": catalogue.Uint(8),
		"Text": catalogue.Text(), "IPv4OrHost": catalogue.IPv4OrHost(), "Enum": catalogue.Enum("a"),
		"Domain": catalogue.Domain(), "IPv4": catalogue.IPv4(), "MAC": catalogue.MAC(),
		"HardwareType": catalogue.HardwareType(), "Base64": catalogue.Base64(),
		"Seq": catalogue.Seq(catalogue.IPv4()), "List": catalogue.List(catalogue.IPv4()),
		"Literal": catalogue.Literal("x"), "None": catalogue.None(), "Hex": catalogue.Hex(),
		"Int": catalogue.Int(8), "Opt": catalogue.Opt(catalogue.IPv4()),
	}
	for name, g := range gs {
		err := g(sig(t, secret))
		if err != nil && strings.Contains(err.Error(), "S3CR3T") {
			t.Errorf("%s error quotes input: %v", name, err)
		}
	}
}

func TestHex(t *testing.T) {
	g := catalogue.Hex()
	for in, ok := range map[string]bool{`"text"`: true, "0a:1b:ff": true, "10": true, "zz:00": false, "": false} {
		if err := g(sig(t, in)); (err == nil) != ok {
			t.Errorf("Hex(%q) err=%v want ok=%v", in, err, ok)
		}
	}
}

func TestNumReaders(t *testing.T) {
	for _, c := range []struct {
		in     string
		conv   int64
		convOK bool
		atoi   int64
		atoiOK bool
	}{
		{"0647", 0647, true, 647, true},
		{"010", 8, true, 10, true},
		{"0x10", 16, true, 0, false},
		{"0X10", 0, false, 0, false},
		{"0o17", 0, false, 0, false},
		{"1_000", 0, false, 0, false},
		{"+5", 0, false, 0, false},
		{"-5", -5, true, -5, true},
		{"08", 0, false, 8, true},
	} {
		if v, ok := catalogue.ConvertNum(c.in); ok != c.convOK || v != c.conv {
			t.Errorf("ConvertNum(%q) = %d, %v; want %d, %v", c.in, v, ok, c.conv, c.convOK)
		}
		if v, ok := catalogue.AtoiNum(c.in); ok != c.atoiOK || v != c.atoi {
			t.Errorf("AtoiNum(%q) = %d, %v; want %d, %v", c.in, v, ok, c.atoi, c.atoiOK)
		}
	}
}
