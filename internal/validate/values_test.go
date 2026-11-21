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
	for _, in := range []string{"", "-a", "a-", "a..b", ".a", "a.", "a_b", "a b", strings.Repeat("a", 64), strings.Repeat("a.", 130) + "a"} {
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
	for _, in := range []string{"", `"abc`, `abc"`, `""`, "01:zz", "01::02", "abc", "01:aaa"} {
		if _, errs := ParseClientID("c", in); len(errs) != 1 {
			t.Errorf("ParseClientID(%q) accepted", in)
		}
	}
}

func TestParseUint(t *testing.T) {
	if n, errs := ParseUint("n", "42", 1, 100); errs != nil || n != 42 {
		t.Errorf("got %d %v", n, errs)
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
