package semantic

import (
	"os"
	"testing"
)

func uniq(t *testing.T, src string) []string {
	t.Helper()
	m := load(t, src)
	return ids(append(Uniqueness(m), DDNSZones(m)...))
}

func TestUniqueness(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"ok", "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:56; fixed-address 10.0.0.6; }", nil},
		{"name", "host a { hardware ethernet 00:11:22:33:44:55; }\nhost a { hardware ethernet 00:11:22:33:44:56; }",
			[]string{"S-dup-host-name error S-dup-host-name:Global/Host(a)#1"}},
		{"name case", "host a { hardware ethernet 00:11:22:33:44:55; }\nhost A { hardware ethernet 00:11:22:33:44:56; }",
			[]string{"S-dup-host-name-case error S-dup-host-name-case:Global/Host(A)#0"}},
		{"cid quoted vs hex", "host a { option dhcp-client-identifier \"abc\"; }\nhost b { option dhcp-client-identifier 61:62:63; }",
			[]string{"S-dup-client-id error S-dup-client-id:Global/Host(b)#0"}},
		{"addr", "host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; }\nhost b { hardware ethernet 00:11:22:33:44:56; fixed-address 10.0.0.5; }",
			[]string{"S-dup-fixed-address error S-dup-fixed-address:Global/Host(b)#0"}},
		{"cid", "host a { option dhcp-client-identifier \"x\"; }\nhost b { option dhcp-client-identifier \"x\"; }",
			[]string{"S-dup-client-id error S-dup-client-id:Global/Host(b)#0"}},
		{"mac", "host a { hardware ethernet 00:11:22:33:44:55; }\nhost b { hardware ethernet 00:11:22:33:44:55; }",
			[]string{"S-dup-mac error S-dup-mac:Global/Host(b)#0"}},
		{"mac shared with client id (R10)", "host a { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"x\"; }\nhost b { hardware ethernet 00:11:22:33:44:55; option dhcp-client-identifier \"y\"; }", nil},
		{"no identity", "host a { fixed-address 10.0.0.5; }",
			[]string{"S-host-no-identity error S-host-no-identity:Global/Host(a)#0"}},
		{"host-identifier", "host a { host-identifier option agent.circuit-id \"c\"; }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, uniq(t, c.src), c.want) })
	}
}

const ddnsBase = "ddns-update-style standard;\nzone example.org. { primary 127.0.0.1; }\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\n"
const ddnsSub = "subnet 10.0.0.0 netmask 255.255.255.0 { option domain-name \"example.org\"; host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n"

func TestDDNSZones(t *testing.T) {
	const sub = "Global/Subnet(10.0.0.0 255.255.255.0)#0"
	cases := []struct {
		name, src string
		want      []string
	}{
		{"both declared", ddnsBase + ddnsSub, nil},
		{"no reverse", "ddns-update-style standard;\nzone example.org. { primary 127.0.0.1; }\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
		{"no forward", "ddns-update-style standard;\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/forward"}},
		{"neither", "ddns-update-style standard;\n" + ddnsSub, []string{
			"S-ddns-zone error S-ddns-zone:" + sub + "/forward", "S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
		{"no domain", "ddns-update-style standard;\nzone 0.0.10.in-addr.arpa. { primary 127.0.0.1; }\nsubnet 10.0.0.0 netmask 255.255.255.0 { host a { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n",
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/domain"}},
		{"ddns-updates off", "ddns-updates off;\n" + ddnsSub, nil},
		{"style none", ddnsSub, nil},
		{"ddns-domainname wins", ddnsBase + "ddns-domainname \"other.org.\";\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/forward"}},
		{"ddns-rev-domainname", ddnsBase + "ddns-rev-domainname \"rev.example.\";\n" + ddnsSub,
			[]string{"S-ddns-zone error S-ddns-zone:" + sub + "/reverse"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { eq(t, uniq(t, c.src), c.want) })
	}
}

// ns10: reservations only in .30 and .40, both with forward and reverse
// zones; client IDs are unique and twins share MACs only with client IDs.
func TestNS10Unique(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, uniq(t, string(b)), nil)
}
