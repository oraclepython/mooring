package catalogue

import "fmt"

// Semantic fixture building blocks (RFC 5737 addresses). semPeer is a
// failover peer and semPeerPool a pool naming peer %q.
const (
	semKey      = "key k {\n" + keyBody + "}\n"
	semZone     = "zone example.net. {\nprimary 192.0.2.53;\nkey %s;\n}\n"
	semPeer     = "failover peer %q {\n" + peerBody + "}\n"
	semPeerOf   = "failover peer %q {\n%s}\n"
	semPeerPool = "subnet 198.51.100.0 netmask 255.255.255.0 {\npool {\nfailover peer %q;\nrange 198.51.100.10 198.51.100.20;\n}\n}\n"
	semClass    = "class %q {\nmatch hardware;\n}\n"
	semPermit   = "subnet 192.0.2.0 netmask 255.255.255.0 {\npool {\nallow members of %q;\nrange 192.0.2.10 192.0.2.20;\n}\n}\n"
	semSubclass = "subclass %q 1:00:00:5e:00:53:01;\n"
	semAdd      = "on commit {\nadd %q;\n}\n"
	semGroup    = "group %q {\n}\n"
	semGHost    = "host h {\ngroup %q;\nhardware ethernet 00:00:5e:00:53:01;\n}\n"
	semHost     = "host %s {\nhardware ethernet 00:00:5e:00:53:%02x;\nfixed-address %s;\n}\n"
	semSubnet   = "subnet 192.0.2.0 netmask 255.255.255.0 {\n}\n"
	// semPeerShared is a shared network naming peer %q (server/confpars.c:934-937)
	// and holding a pool; semPeerSharedPool names peer %q in the pool too:
	// dhcpd -t fails a peer that no pool names itself (server/failover.c:74,
	// probe: inheriting it from the shared network, confpars.c:1763, does
	// not count).
	semPeerShared     = "shared-network sn {\nfailover peer %q;\nsubnet 198.51.100.0 netmask 255.255.255.0 {\npool {\n%srange 198.51.100.10 198.51.100.20;\n}\n}\n}\n"
	semPeerSharedPool = "failover peer %q;\n"
	// semDDNSSub is a subnet with a domain and a reserved host, and no zone.
	semDDNSSub = "subnet 192.0.2.0 netmask 255.255.255.0 {\noption domain-name \"example.net\";\n" +
		"host a {\nhardware ethernet 00:00:5e:00:53:01;\nfixed-address 192.0.2.5;\n}\n}\n"
)

// semHostAt is host name with a distinct MAC (from n) reserving addr.
func semHostAt(name string, n int, addr string) string { return fmt.Sprintf(semHost, name, n, addr) }

// semCorpus builds the semantic family, "sem:<check>:<case>" (leg 5b): for
// each condition dhcpd refuses at parse time (undeclared or forward
// references, a subnet number outside its mask, a range outside its subnet,
// an exact duplicate host name, overlapping ranges, a shared network without
// a subnet, a pool without a range, an incomplete or redeclared failover
// peer, a class with two submatches; and, checked after parsing, a failover
// peer no pool names) a fixture dhcpd rejects and a corrected twin it
// accepts; the name-case rules of the reference lookups (keys case-insensitive, classes, groups and peers exact); and a
// few conditions dhcpd accepts that Mooring refuses on purpose because they
// fail silently (host outside every subnet, names differing in case,
// duplicate fixed address, no identity, overlapping subnets, a missing DDNS
// zone, a duplicate group name, lease-id-format in a subnet). Mooring judges
// these fixtures by import plus semantic analysis, not by Check alone.
func semCorpus() []corpusItem {
	sf, f := fmt.Sprintf, func(name, text string) corpusItem {
		return corpusItem{Fixture: Fixture{"sem:" + name, text}, scope: Global}
	}
	permitAll := sf(semClass, "c") + sf(semPermit, "c") + sf(semSubclass, "c") + sf(semAdd, "c")
	return []corpusItem{
		f("S-ref-key:undeclared", sf(semZone, "k")),
		f("S-ref-key:forward", sf(semZone, "k")+semKey),
		f("S-ref-key:declared", semKey+sf(semZone, "k")),
		f("S-ref-key:case", semKey+sf(semZone, "K")),
		f("S-ref-peer:undeclared", sf(semPeerPool, "p")),
		f("S-ref-peer:forward", sf(semPeerPool, "p")+sf(semPeer, "p")),
		f("S-ref-peer:declared", sf(semPeer, "p")+sf(semPeerPool, "p")),
		f("S-ref-peer:shared-network", sf(semPeerShared, "p", "")),
		f("S-ref-peer:shared-network-declared", sf(semPeer, "p")+sf(semPeerShared, "p", sf(semPeerSharedPool, "p"))),
		f("S-ref-peer:case", sf(semPeer, "P")+sf(semPeerPool, "p")),
		// A peer no pool names: dhcpd -t refuses (server/failover.c:74).
		f("S-peer-unused:unused", sf(semPeer, "p")),
		f("S-peer-unused:used", sf(semPeer, "p")+sf(semPeerPool, "p")),
		// Failover peer declarations dhcpd -t refuses (probe 2026-12-01):
		// no peer address; a primary (also by default) without split or
		// hba, or without mclt; a secondary with split or hba. A secondary
		// with mclt or load balance max seconds, and a peer without address
		// or max-response-delay, it accepts.
		f("S-peer-incomplete:no-peer-address", sf(semPeerOf, "p", "primary;\nmclt 3600;\nsplit 128;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:primary-no-split", sf(semPeerOf, "p", "primary;\npeer address 192.0.2.2;\nmclt 3600;\nload balance max seconds 3;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:primary-no-mclt", sf(semPeerOf, "p", "primary;\npeer address 192.0.2.2;\nsplit 128;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:no-role-no-split", sf(semPeerOf, "p", "peer address 192.0.2.2;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:secondary-split", sf(semPeerOf, "p", "secondary;\npeer address 192.0.2.2;\nsplit 128;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:primary-minimal", sf(semPeerOf, "p", "primary;\npeer address 192.0.2.2;\nmclt 3600;\nsplit 128;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:secondary-minimal", sf(semPeerOf, "p", "secondary;\npeer address 192.0.2.2;\n")+sf(semPeerPool, "p")),
		f("S-peer-incomplete:secondary-mclt-balance", sf(semPeerOf, "p", "secondary;\npeer address 192.0.2.2;\nmclt 3600;\nload balance max seconds 3;\n")+sf(semPeerPool, "p")),
		// A peer name declared twice, in any scope: dhcpd -t refuses
		// ("redeclaration of failover peer"); names are exact bytes.
		f("S-peer-dup:twice", sf(semPeer, "p")+sf(semPeer, "p")+sf(semPeerPool, "p")),
		f("S-peer-dup:shared-network", sf(semPeer, "p")+"shared-network sn {\n"+sf(semPeer, "p")+sf(semPeerPool, "p")+"}\n"),
		f("S-peer-dup:case", sf(semPeer, "p")+sf(semPeer, "P")+sf(semPeerPool, "p")+
			"subnet 203.0.113.0 netmask 255.255.255.0 {\npool {\nfailover peer \"P\";\nrange 203.0.113.10 203.0.113.20;\n}\n}\n"),
		f("S-ref-class:permit", sf(semPermit, "c")),
		f("S-ref-class:subclass", sf(semSubclass, "c")),
		f("S-ref-class:add", sf(semAdd, "c")),
		f("S-ref-class:forward", sf(semPermit, "c")+sf(semClass, "c")),
		f("S-ref-class:declared", permitAll),
		// match and spawn with both set a class's submatch: dhcpd -t refuses
		// ("can't override existing submatch/spawn"); match if is no submatch.
		f("S-class-submatch:match-spawn", "class \"c\" {\nmatch hardware;\nspawn with hardware;\n}\n"),
		f("S-class-submatch:match-if-spawn", "class \"c\" {\nmatch if exists user-class;\nspawn with hardware;\n}\n"),
		// A subclass of a class without a submatch never matches; dhcpd -t
		// accepts it and Mooring warns (S-subclass-dead).
		f("S-subclass-dead:match-if", "class \"c\" {\nmatch if exists user-class;\n}\n"+sf(semSubclass, "c")),
		f("S-subclass-dead:submatch", sf(semClass, "c")+sf(semSubclass, "c")),
		// A define parameter of hex digits only reads as a number in the body;
		// dhcpd -t accepts the file and Mooring warns (S-define-hex-param).
		f("S-define-hex-param:ab", "define fn(ab) {\nreturn ab;\n}\n"),
		f("S-define-hex-param:px", "define fn(px) {\nreturn px;\n}\n"),
		// A define body reading a name that is no parameter and no set: dhcpd -t
		// accepts it (the read is empty at run time); Mooring warns (S-define-unbound-read).
		f("S-define-unbound-read:px", "define fn(py) {\nreturn px;\n}\n"),
		f("S-define-unbound-read:set", "set px = \"a\";\ndefine fn(py) {\nreturn px;\n}\n"),
		f("S-ref-class:case-permit", sf(semClass, "C")+sf(semPermit, "c")),
		f("S-ref-class:case-subclass", sf(semClass, "C")+sf(semSubclass, "c")),
		f("S-ref-class:case-add", sf(semClass, "C")+sf(semAdd, "c")),
		f("S-ref-group:undeclared", sf(semGHost, "g")),
		f("S-ref-group:forward", sf(semGHost, "g")+sf(semGroup, "g")),
		f("S-ref-group:declared", sf(semGroup, "g")+sf(semGHost, "g")),
		// A host naming a group declared twice before it: dhcpd -t refuses
		// ("unknown group", server/confpars.c:2031-2034); once or three
		// times it accepts (the third declaration is registered again).
		f("S-ref-group-dup:twice", sf(semGroup, "g")+sf(semGroup, "g")+sf(semGHost, "g")),
		f("S-ref-group-dup:once", sf(semGroup, "g")+sf(semGHost, "g")),
		f("S-ref-group-dup:thrice", sf(semGroup, "g")+sf(semGroup, "g")+sf(semGroup, "g")+sf(semGHost, "g")),
		f("S-ref-group:case", sf(semGroup, "G")+sf(semGHost, "g")),
		f("S-subnet-mask:host-bits", "subnet 192.0.2.1 netmask 255.255.255.0 {\n}\n"),
		f("S-subnet-mask:ok", semSubnet),
		f("S-range-outside:subnet", "subnet 192.0.2.0 netmask 255.255.255.0 {\nrange 192.0.2.10 198.51.100.20;\n}\n"),
		f("S-range-outside:shared-network", "shared-network sn {\n"+semSubnet+"pool {\nrange 198.51.100.10 198.51.100.20;\n}\n}\n"),
		f("S-range-outside:ok", "shared-network sn {\n"+semSubnet+"pool {\nrange 192.0.2.10 192.0.2.20;\n}\n}\n"),
		f("S-dup-host-name:exact", semSubnet+semHostAt("a", 1, "192.0.2.5")+semHostAt("a", 2, "192.0.2.6")),
		f("S-dup-host-name:distinct", semSubnet+semHostAt("a", 1, "192.0.2.5")+semHostAt("b", 2, "192.0.2.6")),
		f("S-pool-overlap:pools", "subnet 192.0.2.0 netmask 255.255.255.0 {\npool {\nrange 192.0.2.10 192.0.2.20;\n}\npool {\nrange 192.0.2.15 192.0.2.25;\n}\n}\n"),
		f("S-pool-overlap:pool-range", "subnet 192.0.2.0 netmask 255.255.255.0 {\npool {\nrange 192.0.2.10 192.0.2.20;\n}\nrange 192.0.2.20;\n}\n"),
		f("S-pool-overlap:ok", "subnet 192.0.2.0 netmask 255.255.255.0 {\npool {\nrange 192.0.2.10 192.0.2.20;\n}\nrange 192.0.2.21;\n}\n"),
		f("S-sharednet-empty:empty", "shared-network sn {\n}\n"),
		f("S-sharednet-empty:group-subnet", "shared-network sn {\ngroup {\n"+semSubnet+"}\n}\n"),
		f("S-sharednet-empty:ok", "shared-network sn {\n"+semSubnet+"}\n"),
		f("S-pool-no-range:empty", "subnet 192.0.2.0 netmask 255.255.255.0 {\npool {\n}\n}\n"),
		f("S-pool-no-range:ok", "subnet 192.0.2.0 netmask 255.255.255.0 {\npool {\nrange 192.0.2.10 192.0.2.20;\n}\n}\n"),
		// The key algorithm is a free host name to dhcpd -t (common/parse.c
		// parse_key); an unknown one fails only at DDNS time (D9).
		f("S-key-algorithm:unknown", "key k {\nalgorithm hmac-foo;\nsecret "+fakeSecret+";\n}\n"),
		f("S-key-algorithm:in-group", "group {\nkey k {\nalgorithm hmac-foo;\nsecret "+fakeSecret+";\n}\n}\n"),
		f("S-key-algorithm:long-form", "key k {\nalgorithm hmac-md5.sig-alg.reg.int;\nsecret "+fakeSecret+";\n}\n"),
		f("S-key-algorithm:case", "key k {\nalgorithm HMAC-SHA256;\nsecret "+fakeSecret+";\n}\n"),
		f("S-key-algorithm:ok", semKey),
		// dhcpd accepts these; Mooring refuses them as silent failures.
		f("S-host-outside:outside", semSubnet+semHostAt("a", 1, "198.51.100.5")),
		f("S-dup-host-name-case:case", semSubnet+semHostAt("a", 1, "192.0.2.5")+semHostAt("A", 2, "192.0.2.6")),
		f("S-dup-fixed-address:dup", semSubnet+semHostAt("a", 1, "192.0.2.5")+semHostAt("b", 2, "192.0.2.5")),
		f("S-host-no-identity:none", semSubnet+"host a {\nfixed-address 192.0.2.5;\n}\n"),
		f("S-subnet-overlap:overlap", semSubnet+"subnet 192.0.2.0 netmask 255.255.255.128 {\n}\n"),
		f("S-ddns-zone:no-zones", "ddns-update-style standard;\nupdate-static-leases on;\n"+semDDNSSub),
		// dhcpd takes a client's name with a line break and logs it raw (issue #149).
		f("S-ddns-client-name:exposed", "ddns-update-style standard;\nsubnet 192.0.2.0 netmask 255.255.255.0 {\nrange 192.0.2.10 192.0.2.20;\n}\n"),
		f("S-ddns-client-name:guarded", "ddns-update-style standard;\nclass \"line-break-name\" {\nmatch if option host-name ~= \"[\\n\\r]\" or option fqdn.fqdn ~= \"[\\n\\r]\";\nddns-updates off;\n}\nsubnet 192.0.2.0 netmask 255.255.255.0 {\nrange 192.0.2.10 192.0.2.20;\n}\n"),
		f("S-contradiction:authoritative", "authoritative;\nnot authoritative;\n"+semSubnet),
		f("S-group-hosts-noeffect:hosts-only", semSubnet+"group {\nmin-secs 5;\n"+semHostAt("a", 1, "192.0.2.5")+"}\n"),
		f("S-authoritative-group:no-subnet", "group {\nauthoritative;\n}\n"),
		f("S-subnet-group-sharednet:in-group", "shared-network sn {\n"+semSubnet+"group {\nsubnet 198.51.100.0 netmask 255.255.255.0 {\n}\n}\n}\n"),
		// dhcpd and Mooring accept these: no DDNS update is attempted. A
		// reserved host's lease is static and is updated only under
		// update-static-leases (server/ddns.c:234-245); ddns-update-style is
		// read from the global scope at startup only (server/dhcpd.c:1250-1261),
		// where a conditional one does not apply.
		f("S-ddns-zone:static-leases-absent", "ddns-update-style standard;\n"+semDDNSSub),
		f("S-ddns-zone:static-leases-off", "ddns-update-style standard;\nupdate-static-leases off;\n"+semDDNSSub),
		f("S-ddns-zone:style-conditional", "if option host-name = \"x\" {\nddns-update-style standard;\n}\nupdate-static-leases on;\n"+semDDNSSub),
		// R10 (Dan): one identity on two shared networks is accepted; on one
		// it shadows the later host, whatever the earlier host's client ID
		// (ruling 12). S-id-shadow is a warning (accepted): a later type-1
		// client identifier embedding a MAC-only host's address, fixed only
		// on another network.
		f("S-dup-mac:cross-network", semSubnet+"subnet 198.51.100.0 netmask 255.255.255.0 {\n}\n"+semHostAt("a", 1, "192.0.2.5")+semHostAt("b", 1, "198.51.100.5")),
		f("S-dup-mac:same-network", semSubnet+semHostAt("a", 1, "192.0.2.5")+semHostAt("b", 1, "192.0.2.6")),
		f("S-dup-mac:earlier-client-id", semSubnet+"host a {\nhardware ethernet 00:00:5e:00:53:01;\noption dhcp-client-identifier \"x\";\n"+
			"fixed-address 192.0.2.5;\n}\n"+semHostAt("b", 1, "192.0.2.6")),
		f("S-id-shadow:embedded-warning", semSubnet+"subnet 198.51.100.0 netmask 255.255.255.0 {\n}\n"+semHostAt("b", 1, "192.0.2.6")+
			"host a {\noption dhcp-client-identifier 1:00:00:5e:00:53:01;\nfixed-address 198.51.100.5;\n}\n"),
		f("S-dup-group-name:dup", sf(semGroup, "g")+sf(semGroup, "g")),
		f("S-global-only:subnet", "subnet 192.0.2.0 netmask 255.255.255.0 {\nlease-id-format hex;\n}\n"),
	}
}
