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
	hasID bool   // host-identifier present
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
	add := func(c CheckID, f hostFacts, msg, src string) {
		out = append(out, Finding{ID: string(c) + ":" + f.id, Check: c, Severity: Error, Path: f.path, Msg: msg, Source: src})
	}
	names, exact, cids, macs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	addrs := map[string]bool{}
	for _, f := range facts(m) {
		switch n := strings.ToLower(f.h.Name); {
		case exact[f.h.Name]:
			add(CheckDupHostName, f, "host name is already used by an earlier host", srcDupName)
		case names[n]:
			add(CheckDupHostNameCase, f, "host name differs from an earlier host's only in case", srcDupNameCase)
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
			add(CheckDupFixedAddress, f, "fixed-address is already reserved by an earlier host", srcDupAddr)
		}
		if f.cid != "" {
			if cids[f.cid] {
				add(CheckDupClientID, f, "client identifier is already used by an earlier host", srcDupCID)
			}
			cids[f.cid] = true
		} else if f.mac != "" {
			if macs[f.mac] {
				add(CheckDupMAC, f, "hardware address is already used by an earlier host without a client identifier", srcDupMAC)
			}
			macs[f.mac] = true
		}
		if f.mac == "" && f.cid == "" && !f.hasID {
			add(CheckHostNoIdentity, f, "host has no hardware address, client identifier or host-identifier", srcNoID)
		}
	}
	return out
}
