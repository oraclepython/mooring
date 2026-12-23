package semantic

import (
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// effective returns Effective(m, target) and fails the test on error.
func effective(t *testing.T, m *model.Model, target any) map[string]Value {
	t.Helper()
	v, err := Effective(m, target)
	if err != nil {
		t.Fatalf("Effective: %v", err)
	}
	return v
}

// want checks one key of an effective-value map.
func want(t *testing.T, got map[string]Value, key string, w Value) {
	t.Helper()
	if g, ok := got[key]; !ok || g != w {
		t.Fatalf("%s:\n got  %+v (present %v)\n want %+v", key, g, ok, w)
	}
}

// text is the canonical form of a string value.
func text(s string) string { return model.Text(s).Canonical() }

const orderSrc = `
default-lease-time 100;
option domain-name "g";
ignore client-updates;
shared-network n {
  default-lease-time 200;
  subnet 10.0.1.0 netmask 255.255.255.0 {
    default-lease-time 300;
    option domain-name "s";
    pool {
      default-lease-time 400;
      allow unknown-clients;
      range 10.0.1.10 10.0.1.20;
    }
  }
}
group {
  option domain-name "grp";
  host h {
    hardware ethernet 00:11:22:33:44:55;
    fixed-address 10.0.1.5;
    max-lease-time 900;
  }
}
`

// Later scopes override earlier ones at every level: the subnet chain
// runs global first (server/dhcp.c:2255-2258, execute_statements_in_scope
// walks outermost first, common/execute.c:584-618), then the pool's chain
// (:2260-2266), then the host's (:2478-2483). A parameter is a supersede
// of its server option (common/parse.c:2714-2727, server/confpars.c:778);
// a permit outside a pool's own body is too (common/parse.c:2214-2220),
// while a pool permit is not an option at all.
func TestEffectiveOverrideOrder(t *testing.T) {
	m := load(t, orderSrc)
	sub := "Global/SharedNetwork(n)#0/Subnet(10.0.1.0 255.255.255.0)#0"
	p := effective(t, m, pools(m)[0])
	want(t, p, "default-lease-time", Value{Value: "400", From: sub + "/Pool#0/Param(default-lease-time)#0", Op: "supersede"})
	want(t, p, "dhcp.domain-name", Value{Value: text("s"), From: sub + "/Option(domain-name)#0", Op: "option"})
	want(t, p, "client-updates", Value{Value: "ignore", From: "Global/Permit(ignore client-updates)#0", Op: "supersede"})
	if _, ok := p["boot-unknown-clients"]; ok {
		t.Fatal("a pool permit is not an option")
	}
	h := effective(t, m, hosts(m)["h"])
	want(t, h, "default-lease-time", Value{Value: "300", From: sub + "/Param(default-lease-time)#0", Op: "supersede"})
	want(t, h, "dhcp.domain-name", Value{Value: text("grp"), From: "Global/Group#0/Option(domain-name)#0", Op: "option"})
	want(t, h, "max-lease-time", Value{Value: "900", From: "Global/Group#0/Host(h)#0/Param(max-lease-time)#0", Op: "supersede"})
}

// default sets only when nothing has set the option
// (common/options.c:2373-2378); supersede, like option and send, replaces
// (:2381-2384, option is parsed as supersede, common/parse.c:2200-2210).
func TestEffectiveDefaultSupersede(t *testing.T) {
	m := load(t, `
option routers 10.0.1.1;
subnet 10.0.1.0 netmask 255.255.255.0 {
  default routers 10.0.1.2;
  default domain-name "d";
  option ntp-servers 10.0.1.7;
}
host h {
  hardware ethernet 00:11:22:33:44:55;
  fixed-address 10.0.1.5;
  supersede ntp-servers 10.0.1.8;
}
`)
	v := effective(t, m, hosts(m)["h"])
	sub := "Global/Subnet(10.0.1.0 255.255.255.0)#0"
	want(t, v, "dhcp.routers", Value{Value: "10.0.1.1", From: "Global/Option(routers)#0", Op: "option"})
	want(t, v, "dhcp.domain-name", Value{Value: text("d"), From: sub + "/Option(domain-name)#0", Op: "default"})
	want(t, v, "dhcp.ntp-servers", Value{Value: "10.0.1.8", From: "Global/Host(h)#0/Option(ntp-servers)#0", Op: "supersede"})
}

// prepend and append save the option when it is unset
// (common/options.c:2387-2393) and otherwise concatenate the new value
// before (prepend) or after (append) the one already set (:2411-2420).
func TestEffectivePrependAppend(t *testing.T) {
	m := load(t, `
option domain-name-servers 10.0.1.1;
subnet 10.0.1.0 netmask 255.255.255.0 {
  prepend domain-name-servers 10.0.1.2;
  append ntp-servers 10.0.1.9;
}
host h {
  hardware ethernet 00:11:22:33:44:55;
  fixed-address 10.0.1.5;
  append domain-name-servers 10.0.1.3;
}
`)
	v := effective(t, m, hosts(m)["h"])
	sub := "Global/Subnet(10.0.1.0 255.255.255.0)#0"
	want(t, v, "dhcp.domain-name-servers", Value{
		Value: "10.0.1.2, 10.0.1.1, 10.0.1.3",
		From:  sub + "/Option(domain-name-servers)#0 + Global/Option(domain-name-servers)#0 + Global/Host(h)#0/Option(domain-name-servers)#0",
		Op:    "append",
	})
	want(t, v, "dhcp.ntp-servers", Value{Value: "10.0.1.9", From: sub + "/Option(ntp-servers)#0", Op: "append"})
}

// A value set inside if, switch, on commit or a class scope is reached
// only at run time (common/execute.c:133-200 if/switch,
// server/dhcp.c:2268-2276 classes), so it is conditional; an unconditional
// later assignment makes the value definite again. A matching subclass
// runs its class's statements first, its group being cloned from the
// class's (server/confpars.c:2416, common/memory.c:145); a class with a
// match expression is itself never matched (server/class.c:86-133), a
// "match if" class is. An on commit body
// runs on DHCPACK into the reply options (server/dhcp.c:3167-3170); on
// expiry and on release bodies only run later, with no reply
// (common/execute.c:84-125), and are left out.
func TestEffectiveConditional(t *testing.T) {
	m := load(t, `
if exists user-class {
  option domain-name "c";
} elsif exists vendor-class-identifier {
  option log-servers 10.0.1.4;
} else {
  option time-offset 60;
}
option routers 10.0.1.1;
class "k" {
  match hardware;
  option ntp-servers 10.0.1.6;
  option nis-domain "k";
}
class "m" {
  match if exists user-class;
  option nis-servers 10.0.1.3;
}
subclass "k" 1:00:11:22:33:44:55 {
  option nis-domain "sub";
}
subnet 10.0.1.0 netmask 255.255.255.0 {
  option domain-name "s";
  switch (option host-name) {
    case "a":
      option swap-server 10.0.1.5;
      break;
  }
}
host h {
  hardware ethernet 00:11:22:33:44:55;
  fixed-address 10.0.1.5;
  if exists user-class { option routers 10.0.1.2; }
  on commit { option tftp-server-name "t"; }
  on expiry { option bootfile-name "x"; }
}
`)
	v := effective(t, m, hosts(m)["h"])
	sub := "Global/Subnet(10.0.1.0 255.255.255.0)#0"
	want(t, v, "dhcp.domain-name", Value{Value: text("s"), From: sub + "/Option(domain-name)#0", Op: "option"})
	want(t, v, "dhcp.log-servers", Value{Value: "10.0.1.4", From: "Global/If#0/Elsif#0/Option(log-servers)#0", Op: "option", Conditional: true})
	want(t, v, "dhcp.time-offset", Value{Value: "60", From: "Global/If#0/Else/Option(time-offset)#0", Op: "option", Conditional: true})
	want(t, v, "dhcp.routers", Value{Value: "10.0.1.2", From: "Global/Host(h)#0/If#0/Option(routers)#0", Op: "option", Conditional: true})
	want(t, v, "dhcp.ntp-servers", Value{Value: "10.0.1.6", From: `Global/Class(k class)#0/Option(ntp-servers)#0`, Op: "option", Conditional: true})
	want(t, v, "dhcp.nis-domain", Value{Value: text("sub"), From: "Global/Subclass#0/Option(nis-domain)#0", Op: "option", Conditional: true})
	want(t, v, "dhcp.nis-servers", Value{Value: "10.0.1.3", From: `Global/Class(m class)#0/Option(nis-servers)#0`, Op: "option", Conditional: true})
	want(t, v, "dhcp.swap-server", Value{Value: "10.0.1.5", From: sub + "/Switch#0/Option(swap-server)#0", Op: "option", Conditional: true})
	want(t, v, "dhcp.tftp-server-name", Value{Value: text("t"), From: "Global/Host(h)#0/On#0/Option(tftp-server-name)#0", Op: "option", Conditional: true})
	if _, ok := v["dhcp.bootfile-name"]; ok {
		t.Fatal("an on expiry body does not set reply options")
	}
}

// ns10 (dhcpres §5.3): domain-name-servers is 192.168.10.10 globally,
// subnets 30 and 40 override it with 192.168.10.6, and a host that sets it
// itself (some back to 192.168.10.10) keeps its own value: the host chain
// runs last
// (server/dhcp.c:2478-2483).
func TestEffectiveNS10DomainNameServers(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	m := load(t, string(b))
	own, global := 0, 0
	for name, h := range hosts(m) {
		v := effective(t, m, h)["dhcp.domain-name-servers"]
		if w, ok := hostSets(h, "domain-name-servers"); ok {
			own++
			if w == "192.168.10.10" {
				global++
			}
			if v.Value != w || v.Conditional || !hostPath(v.From, name) {
				t.Fatalf("host %s: %+v", name, v)
			}
			continue
		}
		if v.Value != "192.168.10.6" || v.Conditional {
			t.Fatalf("host %s: %+v", name, v)
		}
	}
	if own == 0 || global == 0 {
		t.Fatalf("hosts setting their own domain-name-servers: %d, to 192.168.10.10: %d", own, global)
	}
	for _, p := range pools(m) {
		s, _ := PoolSubnet(m, p)
		v := effective(t, m, p)["dhcp.domain-name-servers"]
		w := "192.168.10.10"
		if n := s.Network.String(); n == "192.168.30.0" || n == "192.168.40.0" {
			w = "192.168.10.6"
		}
		if v.Value != w {
			t.Fatalf("pool in %v: %+v", s.Network, v)
		}
	}
}

// hostSets returns the value of option name set in h's own body.
func hostSets(h *model.Host, name string) (string, bool) {
	for _, it := range h.Body {
		if o, ok := it.(*model.Option); ok && o.Name == name {
			return o.Values[0].Canonical(), true
		}
	}
	return "", false
}

// hostPath reports whether path lies in the body of host name.
func hostPath(path, name string) bool {
	return strings.Contains(path, "/Host("+name+")#")
}

// Classes join the collection in declaration order
// (server/confpars.c:2575-2583); check_collection walks it
// (server/class.c:73) and a matching subclass is appended to
// packet->classes in its parent class's place (class.c:200). ack_lease runs
// classes[count-1] down to classes[0] (server/dhcp.c:2269), so the first
// matched runs last and wins: a/x beats b.
func TestEffectiveSubclassTakesParentSlot(t *testing.T) {
	m := load(t, `
class "a" { match option host-name; }
class "b" { option routers 10.0.1.9; }
subclass "a" "x" { option routers 10.0.1.7; }
subnet 10.0.1.0 netmask 255.255.255.0 { }
host h { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.1.5; }
`)
	v := effective(t, m, hosts(m)["h"])
	want(t, v, "dhcp.routers", Value{Value: "10.0.1.7", From: "Global/Subclass#0/Option(routers)#0", Op: "option", Conditional: true})
}

// An on statement releases the stored on commit body before keeping its
// own (common/execute.c:118-125): only the last one reached runs, so an
// unconditionally reached on commit drops the earlier ones.
func TestEffectiveLastOnCommit(t *testing.T) {
	m := load(t, `
on commit { option nis-servers 10.0.1.2; }
subnet 10.0.1.0 netmask 255.255.255.0 { }
host h {
  hardware ethernet 00:11:22:33:44:55;
  fixed-address 10.0.1.5;
  on commit { option ntp-servers 10.0.1.3; }
}
`)
	v := effective(t, m, hosts(m)["h"])
	if _, ok := v["dhcp.nis-servers"]; ok {
		t.Fatal("the global on commit is replaced by the host's")
	}
	want(t, v, "dhcp.ntp-servers", Value{Value: "10.0.1.3", From: "Global/Host(h)#0/On#0/Option(ntp-servers)#0", Op: "option", Conditional: true})
}

// A parameter set by "= expression" has a value dhcpd computes at run
// time (common/parse.c:4903-4918): reported as a conditional, computed
// candidate.
func TestEffectiveParamExpr(t *testing.T) {
	const e = `concat("dyn-", binary-to-ascii(10, 8, "-", leased-address))`
	m := load(t, "ddns-hostname = "+e+";\nsubnet 10.0.0.0 netmask 255.255.255.0 { host h { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n")
	got := effective(t, m, hosts(m)["h"])
	v := got["ddns-hostname"]
	if v.Value != e || !v.Conditional || !v.Computed {
		t.Fatalf("ddns-hostname = %+v", v)
	}
}

// An option set by "= expression" is computed too, and stays computed when
// a prepend or append joins it to an earlier value.
func TestEffectiveOptionExprComputed(t *testing.T) {
	const e = `concat("a", "b")`
	m := load(t, "option domain-name = "+e+";\nsubnet 10.0.0.0 netmask 255.255.255.0 { host h { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n")
	if v := effective(t, m, hosts(m)["h"])["dhcp.domain-name"]; !v.Computed || v.Value != e {
		t.Fatalf("domain-name = %+v", v)
	}
	m = load(t, "option domain-name \"x\";\nappend domain-name = "+e+";\nsubnet 10.0.0.0 netmask 255.255.255.0 { host h { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.0.5; } }\n")
	if v := effective(t, m, hosts(m)["h"])["dhcp.domain-name"]; !v.Computed {
		t.Fatalf("appended = %+v", v)
	}
}

// B-126: a pool of a shared network takes the statements of the subnet that
// holds its first range, never a sibling subnet's.
func TestEffectivePoolSubnetInSharedNetwork(t *testing.T) {
	m := load(t, `
shared-network sn {
  subnet 10.0.1.0 netmask 255.255.255.0 { ddns-hostname "one"; }
  subnet 10.0.2.0 netmask 255.255.255.0 { }
  pool { range 10.0.2.10 10.0.2.20; }
  pool { range 10.0.1.10 10.0.1.20; }
}
`)
	var pools []*model.Pool
	for _, it := range m.Global.Body[0].(*model.SharedNetwork).Body {
		if p, ok := it.(*model.Pool); ok {
			pools = append(pools, p)
		}
	}
	if v, ok := effective(t, m, pools[0])["ddns-hostname"]; ok {
		t.Errorf("pool in 10.0.2.0 has ddns-hostname %+v", v)
	}
	if v := effective(t, m, pools[1])["ddns-hostname"]; v.Value != text("one") {
		t.Errorf("pool in 10.0.1.0: ddns-hostname %+v", v)
	}
}
