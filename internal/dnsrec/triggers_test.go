package dnsrec

import (
	"reflect"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

const trigHead = "ddns-update-style standard;\nupdate-static-leases on;\nkey k { algorithm hmac-sha256; secret \"c2VjcmV0\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key k; }\nzone 0.10.in-addr.arpa. { primary 192.0.2.1; key k; }\nzone 1.10.in-addr.arpa. { primary 192.0.2.1; key k; }\n"

func trigDesired(t *testing.T, name, ip string) []semantic.DesiredRecord {
	t.Helper()
	src := trigHead + "subnet 10.0.0.0 netmask 255.0.0.0 { ddns-domainname \"wired.example\"; ddns-hostname \"" + name + "\"; " +
		"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address " + ip + "; } }\n"
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := semantic.DNSDesired(m)
	if err != nil {
		t.Fatal(err)
	}
	for i := range d {
		d[i].HostID = "host=h1" // ids differ per parse; the host is the same
	}
	return d
}

func TestZonesChanged(t *testing.T) {
	base := trigDesired(t, "h1", "10.0.0.5")
	cases := []struct {
		name  string
		after []semantic.DesiredRecord
		want  []string
	}{
		{"rename", trigDesired(t, "h2", "10.0.0.5"), []string{"0.10.in-addr.arpa.", "wired.example."}},
		{"ip change", trigDesired(t, "h1", "10.1.0.5"), []string{"0.10.in-addr.arpa.", "1.10.in-addr.arpa.", "wired.example."}},
		{"unrelated", trigDesired(t, "h1", "10.0.0.5"), nil},
	}
	for _, c := range cases {
		if got := ZonesChanged(base, c.after); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	if got := ZonesChanged(nil, nil); got != nil {
		t.Errorf("empty: %q", got)
	}
}

func TestHostFor(t *testing.T) {
	d := trigDesired(t, "h1", "10.0.0.5")
	id := d[0].HostID
	if id == "" {
		t.Fatal("no host id")
	}
	for _, c := range []struct{ ip, name, want string }{
		{"10.0.0.5", "", id},
		{"", "h1.wired.example", id},
		{"", "H1.Wired.Example.", id},
		{"", "h1", id},
		{"10.0.0.9", "other", ""},
		{"", "", ""},
	} {
		if got := HostFor(d, c.ip, c.name); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}
