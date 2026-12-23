package semantic

import (
	"cmp"
	"errors"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func init() {
	model.RegisterAnalyzer(&model.Analyzer{Analyze: Analyze, DhcpdRefuses: DhcpdRefuses})
}

// checkOrder is the order Analyze reports checks in: references,
// declarations, containment, uniqueness, key algorithms, DDNS zones, policy — each group in its own
// declaration order.
var checkOrder = []CheckID{
	CheckRefKey, CheckRefPeer, CheckRefClass, CheckRefGroup, CheckRefGroupDup, CheckPeerUnused,
	CheckPeerIncomplete, CheckPeerDup, CheckClassSubmatch, CheckSubclassDead, CheckDefineHexParam, CheckDefineUnboundRead,
	CheckSubnetMask, CheckRangeOutside, CheckHostOutside, CheckHostScope, CheckHostUnresolved, CheckSubnetOverlap, CheckPoolOverlap,
	CheckShareEmpty, CheckPoolNoRange,
	CheckDupHostName, CheckDupHostNameCase, CheckDupFixedAddress, CheckDupClientID, CheckDupMAC, CheckIDShadow, CheckHostNoIdentity,
	CheckKeyAlgorithm,
	CheckDDNSZone, CheckDDNSClientName,
	CheckGlobalOnly, CheckContradiction, CheckGroupHostsNoEffect, CheckAuthoritativeGroup, CheckHarmfulOption,
	CheckSubnetGroupShare, CheckDupGroupName, CheckComputedParam,
}

// dhcpdRefused are the checks whose findings dhcpd itself refuses the file
// for while parsing (task-3 and task-4 probes, cited in each check's
// Source): undeclared references, a subnet number with bits outside its
// mask, a range outside its subnet or shared network, an exact duplicate
// host name, overlapping ranges ("lease is declared twice"), a host naming
// a group declared twice before it ("unknown group"), a shared network
// without a subnet, a pool without a range, a failover peer no pool
// names ("has no referring pools"), an incomplete or redeclared failover
// peer and a class with two submatches. Import
// refuses on these. Every other check is a condition dhcpd accepts and
// that fails silently (Dan's principle, leg-5b notes): reported, and
// blocking is left to leg 6 (R24).
var dhcpdRefused = map[CheckID]bool{
	CheckRefKey: true, CheckRefPeer: true, CheckRefClass: true, CheckRefGroup: true,
	CheckSubnetMask: true, CheckRangeOutside: true, CheckPoolOverlap: true,
	CheckDupHostName: true, CheckRefGroupDup: true,
	CheckShareEmpty: true, CheckPoolNoRange: true, CheckPeerUnused: true,
	CheckPeerIncomplete: true, CheckPeerDup: true, CheckClassSubmatch: true,
}

// DhcpdRefuses reports whether dhcpd -t refuses a file that has a finding
// of check c, so import must refuse it too.
func DhcpdRefuses(c CheckID) bool { return dhcpdRefused[c] }

// Analyze runs every semantic check on m: References, Declarations, Executables, Containment,
// Uniqueness, KeyAlgorithms, DDNSZones, DDNSClientNames and Policy. Findings are ordered by check (as
// checkOrder lists them), then by ID; they carry no source text or secret.
func Analyze(m *model.Model) ([]Finding, error) {
	if m == nil || m.Global == nil {
		return nil, errors.New("semantic: no model to analyze")
	}
	rank := make(map[CheckID]int, len(checkOrder))
	for i, c := range checkOrder {
		rank[c] = i
	}
	var out []Finding
	for _, check := range []func(*model.Model) []Finding{References, Declarations, Executables, Containment, Uniqueness, KeyAlgorithms, DDNSZones, DDNSClientNames, Policy} {
		out = append(out, check(m)...)
	}
	for _, f := range out {
		if _, ok := rank[f.Check]; !ok {
			return nil, errors.New("semantic: finding of an unordered check " + string(f.Check))
		}
	}
	slices.SortStableFunc(out, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(rank[a.Check], rank[b.Check]), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}
