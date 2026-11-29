package semantic

import (
	"strings"
	"testing"
)

// KeyAlgorithms: dhcpd -t takes any host name as a key algorithm (corpus
// probe sem:S-key-algorithm:*), so an unknown one is a warning, never a
// refusal. The long forms and any letter case are known.
func TestKeyAlgorithms(t *testing.T) {
	const k = "Global/Key(k)#0"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"unknown", `key k { algorithm hmac-foo; secret AAAA; }`,
			[]string{"S-key-algorithm warning S-key-algorithm:" + k}},
		{"known", `key k { algorithm hmac-sha256; secret AAAA; }`, nil},
		{"every known", `key a { algorithm hmac-md5; secret AAAA; } key b { algorithm hmac-sha1; secret AAAA; }
key c { algorithm hmac-sha224; secret AAAA; } key d { algorithm hmac-sha384; secret AAAA; } key e { algorithm hmac-sha512; secret AAAA; }`, nil},
		{"long form", `key k { algorithm hmac-md5.sig-alg.reg.int; secret AAAA; }`, nil},
		{"upper case", `key k { algorithm HMAC-SHA256; secret AAAA; }`, nil},
		{"long form upper case", `key k { algorithm HMAC-MD5.SIG-ALG.REG.INT; secret AAAA; }`, nil},
		{"long form of an unknown name", `key k { algorithm hmac-foo.sig-alg.reg.int; secret AAAA; }`,
			[]string{"S-key-algorithm warning S-key-algorithm:" + k}},
		{"in a group", `group { key k { algorithm hmac-foo; secret AAAA; } }`,
			[]string{"S-key-algorithm warning S-key-algorithm:Global/Key(k)#0"}},
		{"in a subnet", `subnet 10.0.0.0 netmask 255.255.255.0 { key k { algorithm nope; secret AAAA; } }`,
			[]string{"S-key-algorithm warning S-key-algorithm:Global/Subnet(10.0.0.0 255.255.255.0)#0/Key(k)#0"}},
		{"no algorithm", `key k { secret AAAA; }`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, ids(KeyAlgorithms(load(t, c.src))), c.want) })
	}
}

// The finding names the key and the algorithm and never the secret.
func TestKeyAlgorithmsNeverNameTheSecret(t *testing.T) {
	const secret = "c2VjcmV0LW1hdGVyaWFsLTEyMzQ1Njc4OQ=="
	fs := KeyAlgorithms(load(t, `key "tsig-1" { algorithm hmac-foo; secret `+secret+`; }`))
	if len(fs) != 1 {
		t.Fatalf("findings: %d, want 1", len(fs))
	}
	f := fs[0]
	if !strings.Contains(f.Msg, "tsig-1") || !strings.Contains(f.Msg, "hmac-foo") {
		t.Errorf("message names neither key nor algorithm: %q", f.Msg)
	}
	for _, s := range []string{f.ID, f.Path, f.Msg, f.Source} {
		if strings.Contains(s, secret) || strings.Contains(s, "c2VjcmV0") {
			t.Errorf("finding holds the secret: %q", s)
		}
	}
}

// Analyze reports it, and dhcpd does not refuse the file for it.
func TestKeyAlgorithmsInAnalyze(t *testing.T) {
	fs, err := Analyze(load(t, `key k { algorithm hmac-foo; secret AAAA; }`))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, ids(fs), []string{"S-key-algorithm warning S-key-algorithm:Global/Key(k)#0"})
	if DhcpdRefuses(CheckKeyAlgorithm) {
		t.Error("DhcpdRefuses(S-key-algorithm) = true; dhcpd -t accepts an unknown algorithm")
	}
}
