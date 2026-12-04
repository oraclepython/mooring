package render_test

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/parser"
	"github.com/oraclepython/mooring/internal/conf/render"
)

var fixtures = []string{"ns10-anon.conf", "features.conf"}

func importFixture(t *testing.T, name string) (*model.Model, *model.ImportReport) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "conf", name))
	if err != nil {
		t.Fatal(err)
	}
	m, rep, err := model.FromFile(string(b))
	if err != nil {
		t.Fatalf("%s: import: %v", name, err)
	}
	return m, rep
}

func mustRender(t *testing.T, m *model.Model) []byte {
	t.Helper()
	out, err := render.Render(m)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return out
}

// TestRenderParsesAndChecks: each fixture's render parses, the checker
// reports only the Verbatim statements (L2-unknown), it imports again, and
// rendering that import gives the same bytes.
func TestRenderParsesAndChecks(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			m, rep := importFixture(t, name)
			out := mustRender(t, m)
			f, err := parser.Parse(string(out))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			fs := catalogue.Check(f)
			for _, fd := range fs {
				if fd.Check != catalogue.CheckUnknown {
					t.Errorf("finding %s at %v", fd.Check, fd.Pos)
				}
			}
			if len(fs) != len(rep.Verbatim) {
				t.Errorf("%d findings, want %d (the Verbatim items)", len(fs), len(rep.Verbatim))
			}
			m2, _, err := model.FromFile(string(out))
			if err != nil {
				t.Fatalf("re-import: %v", err)
			}
			if again := mustRender(t, m2); !bytes.Equal(again, out) {
				t.Error("render of the re-import differs from the first render")
			}
		})
	}
}

func TestRenderDeterministic(t *testing.T) {
	for _, name := range fixtures {
		m, _ := importFixture(t, name)
		if a, b := mustRender(t, m), mustRender(t, m); !bytes.Equal(a, b) {
			t.Errorf("%s: two renders differ", name)
		}
	}
}

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

func cm(kind model.CommentKind, text string) model.Comment {
	return model.Comment{Text: text, Kind: kind}
}

func TestRenderStyle(t *testing.T) {
	m := &model.Model{Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{
		&model.FreeComment{Lines: []string{"# head", "# second"}},
		&model.Param{Name: "authoritative"},
		&model.Param{Name: "default-lease-time", Args: []model.Value{model.LeaseTime{Seconds: 600}},
			Comments: []model.Comment{cm(model.Inline, "# ten minutes")}},
		&model.Option{Op: model.OpOption, Space: "dhcp", Name: "domain-name-servers",
			Values: []model.Value{model.Addr{IP: addr("192.0.2.1")}, model.Addr{IP: addr("192.0.2.2")}}},
		&model.Key{Name: "k", Body: []model.KeyItem{
			&model.Param{Name: "algorithm", Args: []model.Value{model.Identifier("hmac-sha256")}},
			&model.Param{Name: "secret", Args: []model.Value{model.Secret("c2VjcmV0")}},
		}},
		&model.Subnet{Network: addr("192.0.2.0"), Netmask: addr("255.255.255.0"),
			Comments: []model.Comment{cm(model.Section, "####"), cm(model.Section, "# hosts"),
				cm(model.Before, "# lab"), cm(model.Inline, "# hdr"), cm(model.Inline, "# hdr2"),
				cm(model.Trailing, "# end")},
			Body: []model.SubnetItem{
				&model.Pool{Body: []model.PoolItem{&model.Range{Low: addr("192.0.2.10")},
					&model.Range{Low: addr("192.0.2.20"), High: addr("192.0.2.29")}}},
				&model.Option{Op: model.OpOption, Space: "dhcp", Name: "routers",
					Values: []model.Value{model.Addr{IP: addr("192.0.2.254")}}},
			}},
		&model.Host{Name: "h0", Body: []model.HostItem{
			&model.FixedAddress{Addrs: []model.Value{model.Addr{IP: addr("198.51.100.1")}}}}},
		&model.Host{Name: "h1", Comments: []model.Comment{cm(model.Before, "# first")}, Body: []model.HostItem{
			&model.Hardware{MAC: model.MAC{Type: "ethernet", Addr: model.HexData{0, 0x11, 0x22, 0x33, 0x44, 0x55}}},
			&model.FixedAddress{Addrs: []model.Value{model.Addr{IP: addr("192.0.2.40")}}},
			&model.Option{Op: model.OpOption, Space: "dhcp", Name: "host-name", Values: []model.Value{model.Text("h1")},
				Comments: []model.Comment{cm(model.Interior, "# why")}},
		}},
		&model.On{Events: []string{"commit"}, Body: []model.ExecItem{
			&model.Set{Name: "x", Expr: &expr.Literal{Kind: expr.LitString, Bytes: []byte("a")}},
		}},
	}}}
	want := `# head
# second

authoritative;
default-lease-time 600; # ten minutes
option domain-name-servers 192.0.2.1, 192.0.2.2;

key k
{
	algorithm hmac-sha256;
	secret c2VjcmV0;
}

# lab
subnet 192.0.2.0 netmask 255.255.255.0 # hdr
	# hdr2
{
	pool
	{
		range 192.0.2.10;
		range 192.0.2.20 192.0.2.29;
	}
	option routers 192.0.2.254;
	# end
}

host h0
{
	fixed-address 198.51.100.1;
}

####
# hosts

# first
host h1
{
	hardware ethernet 00:11:22:33:44:55;
	fixed-address 192.0.2.40;
	option
		# why
		host-name "h1";
}

on commit
{
	set x = "a";
}
`
	got := mustRender(t, m)
	if string(got) != want {
		t.Errorf("render:\n%s\nwant:\n%s", got, want)
	}
}

// TestRenderExprError: an expression that has no text in its position is a
// Render error, never wrong text.
func TestRenderExprError(t *testing.T) {
	m := &model.Model{Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{
		&model.Option{Op: model.OpOption, Space: "dhcp", Name: "host-name",
			Expr: &expr.Literal{Kind: expr.LitNumber, Num: 7}},
	}}}
	if out, err := render.Render(m); err == nil {
		t.Errorf("want an error, got %q", out)
	}
}

func TestRenderAcceptedByDhcpd(t *testing.T) {
	if !dhcpdtest.Enabled() {
		t.Skip("set MOORING_DHCPD=1 to run the real dhcpd -t harness")
	}
	dir := t.TempDir()
	for _, name := range fixtures {
		m, _ := importFixture(t, name)
		if err := os.WriteFile(filepath.Join(dir, name), mustRender(t, m), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := dhcpdtest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range fixtures {
		if !got[name] {
			t.Errorf("%s: render rejected by dhcpd -t", name)
		}
	}
}

// TestRenderNS10KeepsLayout: ns10's own file is already in house style, so
// its render differs only in the case of hex digits (canonical lower case).
func TestRenderNS10KeepsLayout(t *testing.T) {
	m, _ := importFixture(t, "ns10-anon.conf")
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "conf", "ns10-anon.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if got := render.StripMarkers(mustRender(t, m)); !bytes.EqualFold(got, b) {
		t.Error("render of ns10 differs from the source beyond hex case")
	}
}

const markerHostID = "host=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"

const markerAllKindsSrc = `key "k1" {
	algorithm hmac-sha256;
	secret "c2VjcmV0";
}
zone example.org. {
	primary 192.0.2.53;
	key k1;
}
failover peer "fo" {
	primary;
	address 192.0.2.1;
	port 647;
	peer address 192.0.2.2;
	peer port 647;
	max-response-delay 30;
	max-unacked-updates 10;
	mclt 3600;
	split 128;
	load balance max seconds 3;
}
option space acme;
option acme.code code 1 = text;
class "c1" {
	match if option host-name = "x";
}
subclass "c1" "data1" {
	max-lease-time 10;
}
subclass "c1" "data2";
shared-network "sn" {
	subnet 192.0.2.0 netmask 255.255.255.0 {
		pool {
			failover peer "fo";
			range 192.0.2.10 192.0.2.20;
		}
	}
}
group "g1" {
	host h1 {
		hardware ethernet 00:00:5e:00:53:01;
		fixed-address 198.51.100.5;
	}
}
if option host-name = "a" {
	default-lease-time 600;
} elsif option host-name = "b" {
	default-lease-time 650;
} else {
	default-lease-time 700;
}
switch (option host-name) {
case "d":
	max-lease-time 2;
	break;
default:
	max-lease-time 3;
}
on commit {
	set x = "1";
}
define f(a) {
	return a;
}
`

func markerFixture(t *testing.T) *model.Model {
	t.Helper()
	m, _, err := model.FromFile(markerAllKindsSrc)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRenderMarkerFirst(t *testing.T) {
	m, _, err := model.FromFile("# before\nhost a # head\n{\n  # first\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	m.Global.Body[0].(*model.Host).ID = markerHostID
	out := string(mustRender(t, m))
	want := "{\n\t# mooring-id: " + markerHostID + "\n\t# first\n"
	if !strings.Contains(out, want) {
		t.Errorf("render:\n%s", out)
	}
}

func TestRenderMarkerCarriers(t *testing.T) {
	m := markerFixture(t)
	out := string(mustRender(t, m))
	lines := strings.Split(out, "\n")
	var n int
	for i, l := range lines {
		if _, ok := model.MarkerID(strings.TrimSpace(l)); !ok {
			continue
		}
		n++
		if i == 0 || !strings.HasSuffix(lines[i-1], "{") {
			t.Errorf("marker at line %d not first after a brace", i+1)
		}
		if h := lines[i-1]; strings.HasPrefix(h, "} else") || strings.HasPrefix(h, "} elsif") {
			t.Errorf("marker in a branch: %q", h)
		}
		if strings.HasPrefix(l, "# mooring-id") {
			t.Errorf("marker at top level")
		}
	}
	// key zone failover class subclass(block) shared-network subnet pool group host if switch on define
	if n != 14 {
		t.Errorf("markers = %d, want 14\n%s", n, out)
	}
	if strings.Contains(out, "option space acme;\n\t#") || strings.Contains(out, "data2\" {") {
		t.Errorf("marker on a statement")
	}
	i := strings.Index(out, "switch (")
	rest := out[i:]
	if strings.Index(rest, "mooring-id") > strings.Index(rest, "case") {
		t.Errorf("switch marker after case")
	}
	elsif := out[strings.Index(out, "elsif"):]
	if strings.Index(elsif, "mooring-id") < strings.Index(elsif, "on commit") && strings.Index(elsif, "mooring-id") < strings.Index(elsif, "switch") {
		t.Errorf("marker inside elsif/else")
	}
}

func TestRenderNoIDNoMarker(t *testing.T) {
	m := markerFixture(t)
	for _, x := range model.MooringIDs(m) {
		*x.ID = ""
	}
	if out := string(mustRender(t, m)); strings.Contains(out, "mooring-id") {
		t.Errorf("marker rendered without id:\n%s", out)
	}
}

func TestStripMarkers(t *testing.T) {
	in := "host a {\n\t# mooring-id: " + markerHostID + "\n\t# note\n}\n"
	if got := string(render.StripMarkers([]byte(in))); got != "host a {\n\t# note\n}\n" {
		t.Errorf("got %q", got)
	}
}
