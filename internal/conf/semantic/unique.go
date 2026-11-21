package semantic

import (
	"encoding/hex"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// The uniqueness and identity checks for reserved hosts.
const (
	CheckDupHostName     CheckID = "S-dup-host-name"
	CheckDupHostNameCase CheckID = "S-dup-host-name-case"
	CheckDupFixedAddress CheckID = "S-dup-fixed-address"
	CheckDupClientID     CheckID = "S-dup-client-id"
	CheckDupMAC          CheckID = "S-dup-mac"
	CheckHostNoIdentity  CheckID = "S-host-no-identity"
	CheckIDShadow        CheckID = "S-id-shadow"
)

// Citations. dhcpd refuses a duplicate host name; it accepts the other
// duplicates silently, so those are errors by the dhcpres rules.
const (
	srcDupName = "server/confpars.c:2207-2210 and server/mdb.c:266-274 (exact-match duplicate: enter_host returns ISC_R_EXISTS, parse_warn sets warnings_occurred, " +
		"server/confpars.c:260 turns it into DHCP_R_BADPARSE; dhcpd refuses the file)"
	srcDupNameCase = "server/mdb.c:2973 and omapip/hash.c:231-234 (host names hash and compare as raw bytes, so dhcpd accepts names differing only " +
		"in case); RFC 4343 (DNS names are case-insensitive) and dhcpres C4: such hosts get one DNS name and, with update-conflict-detection off, " +
		"silently overwrite each other's records"
	srcDupAddr = "server/mdb.c:741-760 (fixed addresses are only looked up per lease; dhcpd accepts two hosts with one address silently); " +
		"dhcpres: a fixed-address belongs to one host"
	srcDupCID = "server/mdb.c:346-385 (a second host with the same client identifier is chained onto the first; dhcpd accepts it silently " +
		"and one of them never matches); dhcpres: a client identifier belongs to one host"
	srcDupMAC = "server/mdb.c:290-308 (a second host with the same hardware address is chained onto the first; dhcpd accepts it silently); " +
		"dhcpres R10: hosts matched by a client identifier may share a MAC, any others may not"
	srcR10 = "R10 (Dan, 2026-11-20): dhcpd chains hosts of one identity (server/mdb.c:283-307) and, for a fixed address, takes the " +
		"first in the chain with an address on the client's shared network (server/mdb.c:735-778 find_host_for_network); for a " +
		"dynamic lease, the first without a fixed-address (server/dhcp.c:2435-2470). A later host on the same shared network, or a " +
		"second without a fixed-address, is never used, silently"
	srcShadow = "server/mdb.c:303-305, :367-374 (hardware and client-identifier chains share one n_ipaddr list, walked from its head " +
		"in declaration order); server/dhcp.c:4252-4275 (the identifier lookup runs first and keeps its host even with no address on " +
		"the client's network, skipping the hardware lookup). A warning: whether the client sends that identifier is not known " +
		"statically"
	srcNotInChain = "server/mdb.c:367-374 (enter_host: a host already appended to a hardware-address list, np != NULL, is not linked " +
		"into the existing identifier's list); server/dhcp.c:4252-4275 (the identifier lookup wins and skips the hardware lookup). " +
		"A warning: the host is still used for clients that send no identifier"
	srcNoID = "server/mdb.c:284-420 (a host with no hardware address, client identifier or host-identifier is never entered in a " +
		"lookup hash; dhcpd accepts it silently and it never matches a client); dhcpres: every host needs an identity"
)

// hostFacts is what the identity checks read of one host.
type hostFacts struct {
	path  string
	id    string // stable ID key (walk)
	h     *model.Host
	cid   string // canonical client identifier, "" if none
	mac   string // canonical hardware address, "" if none
	hw    []byte // hardware address bytes, with hwEth for ethernet
	hwEth bool
	fa    bool // has a fixed-address statement
	hasID bool // host-identifier present
	addrs []string
}

// facts collects every host of m in declaration order.
func facts(m *model.Model) []hostFacts {
	var out []hostFacts
	walk(m, func(v *visit) {
		h, ok := v.it.(*model.Host)
		if !ok {
			return
		}
		f := hostFacts{path: v.path, id: v.id, h: h}
		for _, it := range h.Body {
			switch x := it.(type) {
			case *model.Hardware:
				f.mac = x.MAC.Canonical()
				f.hw, f.hwEth = x.MAC.Addr, strings.EqualFold(x.MAC.Type, "ethernet")
			case *model.Option:
				if x.Name == "dhcp-client-identifier" && len(x.Values) > 0 {
					var raw []byte
					for _, v := range x.Values {
						switch b := v.(type) {
						case model.Text:
							raw = append(raw, b...)
						case model.HexData:
							raw = append(raw, b...)
						default:
							raw = append(raw, v.Canonical()...)
						}
					}
					f.cid = hex.EncodeToString(raw)
				}
			case *model.HostIdentifier:
				f.hasID = true
			case *model.FixedAddress:
				f.fa = true
				for _, a := range x.Addrs {
					if ad, ok := a.(model.Addr); ok {
						f.addrs = append(f.addrs, ad.Canonical())
					}
				}
			}
		}
		out = append(out, f)
	}, func(*visit) {})
	return out
}

// Uniqueness reports duplicate host names, fixed addresses, client
// identifiers and MACs, and hosts with no identity. A duplicate is
// reported once on each later host, naming the check and the host's path,
// so the ID is stable; findings come in declaration order.
func Uniqueness(m *model.Model) []Finding {
	var out []Finding
	add := func(c CheckID, sev Severity, f hostFacts, msg, src string) {
		out = append(out, Finding{ID: string(c) + ":" + f.id, Check: c, Severity: sev, Path: f.path, Msg: msg, Source: src})
	}
	names, exact := map[string]bool{}, map[string]bool{}
	addrs := map[string]bool{}
	all := facts(m)
	ix := buildIndex(m)
	reach := make([]netReach, len(all))
	for i, f := range all {
		reach[i] = hostReach(ix, f)
	}
	// dup reports whether host i shares an identity key with an earlier
	// host j that dhcpd would prefer on a network i reaches (R10).
	dup := func(i int, same func(j int) bool) bool {
		for j := range i {
			if same(j) && reach[i].clash(reach[j]) {
				return true
			}
		}
		return false
	}
	for i, f := range all {
		switch n := strings.ToLower(f.h.Name); {
		case exact[f.h.Name]:
			add(CheckDupHostName, Error, f, "host name is already used by an earlier host", srcDupName)
		case names[n]:
			add(CheckDupHostNameCase, Error, f, "host name differs from an earlier host's only in case", srcDupNameCase)
		default:
			names[n] = true
		}
		exact[f.h.Name] = true
		dupAddr := false
		for _, a := range f.addrs {
			if addrs[a] {
				dupAddr = true
			}
			addrs[a] = true
		}
		if dupAddr {
			add(CheckDupFixedAddress, Error, f, "fixed-address is already reserved by an earlier host", srcDupAddr)
		}
		if f.cid != "" {
			switch {
			case dup(i, func(j int) bool { return all[j].cid == f.cid }):
				add(CheckDupClientID, Error, f, "client identifier is already used by an earlier host on the same shared network (or both "+
					"have no fixed-address): dhcpd never uses this host there", srcDupCID+"; "+srcR10)
			case notInIDChain(all, i):
				add(CheckDupClientID, Warning, f, "an earlier host already has this hardware address and another this client identifier: "+
					"dhcpd does not chain this host by its identifier, so a client sending it is matched to the earlier host, never to this one",
					srcNotInChain)
			}
		} else if f.mac != "" {
			if dup(i, func(j int) bool { return all[j].mac == f.mac }) {
				add(CheckDupMAC, Error, f, "hardware address is already used by an earlier host on the same shared network (or both have "+
					"no fixed-address): dhcpd never uses this host there", srcDupMAC+"; "+srcR10)
			}
			// Order matters only for a host with this MAC (an earlier one is
			// S-dup-mac's); one with only a type-1 ID embedding it shadows from
			// anywhere: its ID lookup wins and skips the MAC lookup even with
			// no address here (server/dhcp.c:4265-4275).
			for j, a := range all {
				if j != i && a.cid != "" && (a.mac == f.mac && j > i || a.mac != f.mac && a.embeds(f)) && reach[i].uncovered(reach[j]) {
					add(CheckIDShadow, Warning, f, "another host has this hardware address (declared later) or a client identifier embedding it, and no "+
						"fixed-address on this host's shared network: a client sending that identifier here gets no reservation", srcShadow)
					break
				}
			}
		}
		if f.mac == "" && f.cid == "" && !f.hasID {
			add(CheckHostNoIdentity, Error, f, "host has no hardware address, client identifier or host-identifier", srcNoID)
		}
	}
	return out
}

// netReach is where dhcpd can use a host: dyn (no fixed-address: any
// network, for dynamic leases), the shared networks its fixed addresses
// lie in, or none when they lie in no declared subnet (S-host-outside and
// S-host-unresolved report that; R10 does not report it twice).
type netReach struct {
	dyn  bool
	nets map[*node]bool
}

// hostReach is f's netReach. A subnet directly in a shared network belongs
// to it; any other subnet is its own shared network, as dhcpd makes it.
func hostReach(ix *index, f hostFacts) netReach {
	if !f.fa {
		return netReach{dyn: true}
	}
	r := netReach{nets: map[*node]bool{}}
	for _, a := range hostAddrs(f.h) {
		if s := ix.subnetOf(a, nil); s != nil {
			if s.parent != nil && s.parent.kind == KindSharedNetwork {
				s = s.parent
			}
			r.nets[s] = true
		}
	}
	return r
}

// clash reports whether two hosts of one identity compete, so dhcpd
// takes the earlier: both without a fixed-address (dynamic leases,
// server/dhcp.c:2419-2470), or fixed addresses on a common shared network
// (find_host_for_network skips hosts without one, server/mdb.c:750).
func (r netReach) clash(o netReach) bool {
	if r.dyn || o.dyn {
		return r.dyn && o.dyn
	}
	for n := range r.nets {
		if o.nets[n] {
			return true
		}
	}
	return false
}

// uncovered reports whether r is fixed on some shared network where o has
// no fixed address (o dynamic counts as none).
func (r netReach) uncovered(o netReach) bool {
	for n := range r.nets {
		if !o.nets[n] {
			return true
		}
	}
	return false
}

// notInIDChain reports whether host i, which has a client identifier, is
// left out of its identifier's chain: an earlier host has its hardware
// address (so enter_host appended it to that list, np != NULL) and another
// earlier host already holds the identifier, while no earlier host has
// both (whose list would reach it). server/mdb.c:283-307, :367-374.
func notInIDChain(all []hostFacts, i int) bool {
	f := all[i]
	if f.mac == "" {
		return false
	}
	mac, cid := false, false
	for _, e := range all[:i] {
		switch {
		case e.mac == f.mac && e.cid == f.cid:
			return false
		case e.mac == f.mac:
			mac = true
		case e.cid == f.cid:
			cid = true
		}
	}
	return mac && cid
}

// embeds reports whether a's client identifier is a type-1 (ethernet)
// identifier, 0x01 then six bytes, holding f's ethernet address.
func (a hostFacts) embeds(f hostFacts) bool {
	return f.hwEth && len(f.hw) == 6 && a.cid == "01"+hex.EncodeToString(f.hw)
}
