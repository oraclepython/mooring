package validate

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestParseMAC(t *testing.T) {
	good := map[string]string{
		"aa:bb:cc:dd:ee:ff": "ethernet aa:bb:cc:dd:ee:ff",
		"AA-BB-CC-DD-EE-FF": "ethernet aa:bb:cc:dd:ee:ff",
		"aabb.ccdd.eeff":    "ethernet aa:bb:cc:dd:ee:ff",
		"00:1A:2b:3c:4d:5e": "ethernet 00:1a:2b:3c:4d:5e",
	}
	for in, want := range good {
		m, errs := ParseMAC("mac", in)
		if errs != nil || m.Canonical() != want {
			t.Errorf("ParseMAC(%q) = %q, %v; want %q", in, m.Canonical(), errs, want)
		}
	}
	for _, in := range []string{"", "aa:bb:cc:dd:ee", "aa:bb:cc:dd:ee:ff:00", "gg:bb:cc:dd:ee:ff", "a:b:c:d:e:f", "aabb.ccdd", "aa:bb-cc:dd-ee:ff", "aabbccddeeff"} {
		if _, errs := ParseMAC("mac", in); len(errs) != 1 || errs[0].Path != "mac" || errs[0].Code == "" {
			t.Errorf("ParseMAC(%q) errs = %v; want one error at mac", in, errs)
		}
	}
}

func TestParseIPv4(t *testing.T) {
	a, errs := ParseIPv4("ip", "192.0.2.7")
	if errs != nil || a.Canonical() != "192.0.2.7" {
		t.Fatalf("got %v, %v", a, errs)
	}
	for _, in := range []string{"", "256.0.0.1", "::1", "1.2.3", "01.2.3.4", "1.2.3.4/24", " 1.2.3.4", "::ffff:1.2.3.4"} {
		if _, errs := ParseIPv4("ip", in); len(errs) != 1 {
			t.Errorf("ParseIPv4(%q) accepted", in)
		}
	}
}

func TestParseHostName(t *testing.T) {
	for _, in := range []string{"a", "host-1", "Host.Example.COM", "a.b.c", "1host", strings.Repeat("a", 63)} {
		h, errs := ParseHostName("n", in)
		if errs != nil || string(h) != in {
			t.Errorf("ParseHostName(%q) = %q, %v", in, h, errs)
		}
	}
	for _, in := range []string{"", "-a", "a-", "a..b", ".a", "a.", "a_b", "1.2.3.4", "256.1.1.1", "010.1.1.1", "host.123", "a b", strings.Repeat("a", 64), strings.Repeat("a.", 130) + "a"} {
		if _, errs := ParseHostName("n", in); len(errs) != 1 {
			t.Errorf("ParseHostName(%q) accepted", in)
		}
	}
}

func TestParseClientID(t *testing.T) {
	v, errs := ParseClientID("c", `"abc"`)
	if errs != nil || v != model.Value(model.Text("abc")) {
		t.Errorf("quoted: %#v %v", v, errs)
	}
	v, errs = ParseClientID("c", "01:AA:b:0c")
	if h, ok := v.(model.HexData); errs != nil || !ok || h.Canonical() != "01:aa:0b:0c" {
		t.Errorf("hex: %#v %v", v, errs)
	}
	for _, in := range []string{"", `"abc`, `abc"`, `""`, "01:zz", "01::02", "01:aaa", "\"a\nb\"", "\"a\x00b\""} {
		if _, errs := ParseClientID("c", in); len(errs) != 1 {
			t.Errorf("ParseClientID(%q) accepted", in)
		}
	}
}

func TestParseClientIDEscapes(t *testing.T) {
	for in, want := range map[string]string{
		`"\000examplehost"`: "\x00examplehost",
		`"a\\b"`:            `a\b`,
		`"\x41"`:            "A",
	} {
		v, errs := ParseClientID("c", in)
		if errs != nil || v != model.Value(model.Text(want)) {
			t.Errorf("ParseClientID(%s) = %#v %v; want %q", in, v, errs, want)
		}
	}
	for _, s := range []string{"\x00", "\"", `\`, "\t", "\n", "\x7f", "\x80", "a\x00\"\\b", "\x00\x01\xff"} {
		tx := model.Text(s)
		v, errs := ParseClientID("c", tx.Canonical())
		if errs != nil || v != model.Value(tx) {
			t.Errorf("round trip %q via %s: %#v %v", s, tx.Canonical(), v, errs)
		}
	}
	for _, in := range []string{`""`, `"\"`, `"\01"`, `"a"b"`, "\"a\tb\""} {
		if _, errs := ParseClientID("c", in); len(errs) != 1 {
			t.Errorf("ParseClientID(%q) accepted", in)
		}
	}
}

func TestParseUint(t *testing.T) {
	if n, errs := ParseUint("n", "42", 1, 100); errs != nil || n != 42 {
		t.Errorf("got %d %v", n, errs)
	}
	if _, errs := ParseUint("n", "5", 10, 1); len(errs) != 1 {
		t.Error("min > max accepted")
	}
	for _, in := range []string{"", "0", "101", "-1", "+5", "1.5", "x", "99999999999999999999"} {
		if _, errs := ParseUint("n", in, 1, 100); len(errs) != 1 {
			t.Errorf("ParseUint(%q) accepted", in)
		}
	}
}

func TestErrorsError(t *testing.T) {
	e := Errors{{Path: "a", Code: "c", Message: "m1"}, {Path: "b", Code: "c", Message: "m2"}}
	if s := e.Error(); !strings.Contains(s, "a: m1") || !strings.Contains(s, "b: m2") {
		t.Errorf("Error() = %q", s)
	}
}

func TestParseParity(t *testing.T) {
	m, _, err := model.FromFileNoSemantic("host h {\nhardware ethernet AA:bb:cc:dd:ee:0f;\nfixed-address 192.0.2.9, Foo.Example.com;\n" +
		"option dhcp-client-identifier \"abc\";\n}\nhost i {\noption dhcp-client-identifier 01:aa:0b;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	var hs []*model.Host
	for _, it := range m.Global.Body {
		if h, ok := it.(*model.Host); ok {
			hs = append(hs, h)
		}
	}
	if len(hs) != 2 {
		t.Fatalf("hosts = %d", len(hs))
	}
	var gotMAC, gotIP, gotName, gotC1, gotC2 model.Value
	for _, it := range hs[0].Body {
		switch x := it.(type) {
		case *model.Hardware:
			gotMAC = x.MAC
		case *model.FixedAddress:
			gotIP, gotName = x.Addrs[0], x.Addrs[1]
		case *model.Option:
			gotC1 = x.Values[0]
		}
	}
	for _, it := range hs[1].Body {
		if x, ok := it.(*model.Option); ok {
			gotC2 = x.Values[0]
		}
	}
	mac, _ := ParseMAC("p", "aa-bb-cc-dd-ee-0f")
	ip, _ := ParseIPv4("p", "192.0.2.9")
	name, _ := ParseHostName("p", "Foo.Example.com")
	c1, _ := ParseClientID("p", `"abc"`)
	c2, _ := ParseClientID("p", "01:AA:0b")
	for i, p := range [][2]model.Value{{mac, gotMAC}, {ip, gotIP}, {name, gotName}, {c1, gotC1}, {c2, gotC2}} {
		if p[1] == nil || !p[0].Equal(p[1]) {
			t.Errorf("parity %d: parser %#v vs import %#v", i, p[0], p[1])
		}
	}
}

func TestParseClientIDPlainName(t *testing.T) {
	for in, want := range map[string]string{
		"myphone": "\x00myphone",
		`"\000x"`: "\x00x",
		"ab":      "\x00ab",
		"abc":     "\x00abc",
	} {
		v, errs := ParseClientID("c", in)
		if errs != nil || v != model.Value(model.Text(want)) {
			t.Errorf("ParseClientID(%q) = %#v %v; want %q", in, v, errs, want)
		}
	}
	v, errs := ParseClientID("c", "01:aa")
	if h, ok := v.(model.HexData); errs != nil || !ok || h.Canonical() != "01:aa" {
		t.Errorf("hex: %#v %v", v, errs)
	}
	for _, in := range []string{"my phone", `a"b`, `a\b`, "", "a\x7fb", "caf\xc3\xa9"} {
		if _, errs := ParseClientID("c", in); len(errs) != 1 {
			t.Errorf("ParseClientID(%q) accepted", in)
		}
	}
}
