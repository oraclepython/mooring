package main

import (
	"os"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

const testDomain = "corp.test"

func TestAnonymiseRules(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"host names",
			"host alpha {\n\toption host-name \"alpha\";\n\tddns-hostname \"alpha\";\n}\nhost beta { }\n",
			"host host001 {\n\toption host-name \"host001\";\n\tddns-hostname \"host001\";\n}\nhost host002 { }\n"},
		{"host name used before its block",
			"host a { option host-name \"b\"; }\nhost b { }\n",
			"host host001 { option host-name \"host002\"; }\nhost host002 { }\n"},
		{"MACs",
			"hardware ethernet AA:BB:CC:00:11:22;\nhardware ethernet AA:BB:CC:00:11:22;\nhardware ethernet aa:bb:cc:00:11:33;\n",
			"hardware ethernet 02:00:00:00:00:01;\nhardware ethernet 02:00:00:00:00:01;\nhardware ethernet 02:00:00:00:00:02;\n"},
		{"client ID string",
			"option dhcp-client-identifier \"x-1\";\n",
			"option dhcp-client-identifier \"client-001\";\n"},
		{"client ID colon hex",
			"option dhcp-client-identifier 1:aa:bb:cc:dd:ee:ff;\n",
			"option dhcp-client-identifier 1:02:00:00:00:00:01;\n"},
		{"client ID colon hex shares the MAC map",
			"hardware ethernet aa:bb:cc:dd:ee:ff;\noption dhcp-client-identifier 1:AA:BB:CC:DD:EE:FF;\n",
			"hardware ethernet 02:00:00:00:00:01;\noption dhcp-client-identifier 1:02:00:00:00:00:01;\n"},
		{"client ID colon hex, not 6 octets",
			"option dhcp-client-identifier ff:aa:bb:cc;\noption dhcp-client-identifier ff:aa:bb:cc;\noption dhcp-client-identifier 0:12;\n",
			"option dhcp-client-identifier ff:00:00:01;\noption dhcp-client-identifier ff:00:00:01;\noption dhcp-client-identifier 0:02;\n"},
		{"ddns-txt",
			"ddns-txt = \"31abcdef\";\n",
			"ddns-txt = \"txt-001\";\n"},
		{"secret bare",
			"secret abc+/==;\n",
			"secret TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs;\n"},
		{"secret redacted",
			"key k { algorithm hmac-sha256; secret [REDACTED]; }\n",
			"key k { algorithm hmac-sha256; secret TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs; }\n"},
		{"domain",
			"zone wifi.corp.test. {\n}\noption domain-search \"a.corp.test\", \"corp.test\", \"xcorp.test\";\n",
			"zone wifi.example.net. {\n}\noption domain-search \"a.example.net\", \"example.net\", \"xcorp.test\";\n"},
		{"domain twice in one token",
			"option domain-search \"corp.test corp.test,corp.test\";\n",
			"option domain-search \"example.net example.net,example.net\";\n"},
		{"host labels everywhere",
			"host foo { fixed-address foo.corp.test; ddns-domainname \"foo.corp.test\"; server-name \"foo\"; }\n",
			"host host001 { fixed-address host001.example.net; ddns-domainname \"host001.example.net\"; server-name \"host001\"; }\n"},
		{"FQDN and case in host-name values",
			"host foo { option host-name \"foo.corp.test\"; }\nhost bar { ddns-hostname \"BAR\"; }\n",
			"host host001 { option host-name \"host001.example.net\"; }\nhost host002 { ddns-hostname \"host002\"; }\n"},
		{"longest host name first, hyphen is a boundary in values",
			"host nas { }\nhost nas-backup { }\noption x \"nas-backup.corp.test nas nas-old\";\n",
			"host host001 { }\nhost host002 { }\noption x \"host002.example.net host001 host001-old\";\n"},
		{"host name equal to a keyword leaves keywords alone",
			"host pool { }\npool { range 10.0.0.1 10.0.0.2; }\n",
			"host host001 { }\npool { range 10.0.0.1 10.0.0.2; }\n"},
		{"MACs in any statement",
			"subclass \"x\" 1:aa:bb:cc:dd:ee:ff;\nmatch if substring(hardware, 1, 6) = a:b:c:d:e:f;\nhardware ethernet 0a:0b:0c:0d:0e:0f;\n",
			"subclass \"x\" 1:02:00:00:00:00:01;\nmatch if substring(hardware, 1, 6) = 02:00:00:00:00:02;\nhardware ethernet 02:00:00:00:00:02;\n"},
		{"ddns-txt unquoted",
			"ddns-txt = 31abcdef;\n",
			"ddns-txt = txt-001;\n"},
		{"bare host names in address-valued statements",
			"host foo { fixed-address foo; next-server foo; server-name foo; }\n",
			"host host001 { fixed-address host001; next-server host001; server-name host001; }\n"},
		{"bare host names in option *-servers and routers lists, failover",
			"host ns { }\nhost gw { }\noption domain-name-servers ns, 10.0.0.1;\noption routers gw;\nfailover peer \"p\" { peer address gw; address ns; }\n",
			"host host001 { }\nhost host002 { }\noption domain-name-servers host001, 10.0.0.1;\noption routers host002;\nfailover peer \"p\" { peer address host002; address host001; }\n"},
		{"host-name values registered before use",
			"server-name \"bar\";\nhost foo { ddns-hostname \"bar\"; }\n",
			"server-name \"host002\";\nhost host001 { ddns-hostname \"host002\"; }\n"},
		{"host names cannot rewrite the fake domain",
			"host example { }\nhost net { }\noption domain-name \"corp.test\";\nfixed-address example.corp.test;\n",
			"host host001 { }\nhost host002 { }\noption domain-name \"example.net\";\nfixed-address host001.example.net;\n"},
		{"comments",
			"# Bob's phone\n#####\nx; # tail note\n#\n",
			"# comment 1\n#####\nx; # comment 2\n#\n"},
		{"everything else",
			"subnet 10.0.0.0 netmask 255.255.255.0 {\n  range 10.0.0.5 10.0.0.9;\n\tfixed-address 10.1.2.3;\n}\n",
			"subnet 10.0.0.0 netmask 255.255.255.0 {\n  range 10.0.0.5 10.0.0.9;\n\tfixed-address 10.1.2.3;\n}\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Anonymise(tc.in, testDomain)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// shape lists the kind and keyword of every item, depth first.
func shape(items []cst.Item, out []string) []string {
	for _, it := range items {
		switch v := it.(type) {
		case *cst.Statement:
			out = append(out, "stmt "+v.Keyword())
		case *cst.Block:
			out = append(out, "block "+v.Keyword())
			out = shape(v.Body, out)
			out = append(out, "end")
		case *cst.CommentGroup:
			out = append(out, "group")
		}
	}
	return out
}

func commentCount(t *testing.T, src string) int {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, tok := range toks {
		if tok.Kind == lexer.Comment {
			n++
		}
	}
	return n
}

func TestAnonymiseKeepsStructure(t *testing.T) {
	b, err := os.ReadFile("../../testdata/conf/features.conf")
	if err != nil {
		t.Fatal(err)
	}
	in := string(b)
	out, err := Anonymise(in, testDomain)
	if err != nil {
		t.Fatal(err)
	}
	fin, err := parser.Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	fout, err := parser.Parse(out)
	if err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
	if cst.Print(fout) != out {
		t.Error("output round trip differs")
	}
	a, b2 := shape(fin.Items, nil), shape(fout.Items, nil)
	if len(a) != len(b2) {
		t.Fatalf("item count %d, want %d", len(b2), len(a))
	}
	for i := range a {
		if a[i] != b2[i] {
			t.Errorf("item %d: %s, want %s", i, b2[i], a[i])
		}
	}
	if got, want := commentCount(t, out), commentCount(t, in); got != want {
		t.Errorf("comments %d, want %d", got, want)
	}
}
