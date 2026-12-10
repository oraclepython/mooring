package semantic

import (
	"fmt"
	"strings"
	"sync"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// The policy checks: the rules legs 2–4 left for this leg (spec §1) and
// one silent failure of dhcpd found during it. All are errors except
// S-harmful-option, a warning by Dan's decision (spec §2.1).
const (
	CheckGlobalOnly         CheckID = "S-global-only"
	CheckContradiction      CheckID = "S-contradiction"
	CheckGroupHostsNoEffect CheckID = "S-group-hosts-noeffect"
	CheckAuthoritativeGroup CheckID = "S-authoritative-group"
	CheckHarmfulOption      CheckID = "S-harmful-option"
	CheckSubnetGroupShare   CheckID = "S-subnet-group-sharednet"
	CheckDupGroupName       CheckID = "S-dup-group-name"
	CheckComputedParam      CheckID = "S-computed-param"
)

// The cites of the policy checks.
const (
	srcLeaseIDFormat = "server/confpars.c:813-816, :1486-1499 (parse_lease_id_format sets the global lease_id_format while parsing, wherever it stands; read file-wide by server/db.c:209, :564)"
	srcDBTimeFormat  = "common/parse.c:2119-2126 (sets the global db_time_format while parsing, wherever it stands; read file-wide by common/print.c:1338)"
	srcAuthContra    = "server/confpars.c:682-697 (each statement assigns group->authoritative; the last one in the scope stands)"
	srcPermitContra  = "common/parse.c:2214-2230 (allow, deny and ignore are supersede statements of one server option); common/options.c:2381 (set_option: a later supersede replaces the earlier)"
	srcGroupHosts    = "a group holding only hosts is reached only through a host's scope chain (common/memory.c:131-147 clone_group, server/dhcp.c:2478-2483); the parameter's lookup never runs a host's scope: "
	srcAuthShare     = "common/memory.c:144 (clone_group copies authoritative into subnets declared later); server/dhcp.c:724, :1236 (read from the subnet's group), :742 (the shared network's own flag, read only for a request from outside it)"
	srcAuthBetween   = "common/memory.c:144 (clone_group copies authoritative into subnets and shared networks declared later, not earlier ones); server/dhcp.c:724, :742, :1236 (read only from a subnet's or shared network's group)"
	srcAuthGroup     = "common/memory.c:144 (clone_group copies authoritative into subnets and shared networks declared later); server/dhcp.c:724, :742, :1236 (read only from a subnet's or shared network's group; the global scope's own flag, server/dhcpd.c:760, is never read)"
	srcDupGroup      = "common/memory.c:83-100, :58-61 (supersede_group deletes the registered group, dropping its scope), :115 (and does not register the new one); server/confpars.c:2031-2034 (a later host naming it: \"unknown group\", dhcpd refuses the file); a further declaration is registered again (common/memory.c:100-104, :115-118)"
	srcSubnetShare   = "common/memory.c:131-147 (clone_group gives a group no shared network); server/confpars.c:449-475 (a subnet whose group has no shared network gets an implicit one); server/dhcpd.c:1601-1605 (an interface on both is fatal at startup)"
)

// srcDDNSLocal cites the length check on the DDNS source addresses.
const srcDDNSLocal = "server/dhcpd.c:1271-1290"

// srcComputed cites the parse of a parameter set by an expression.
const srcComputed = "common/parse.c:4903-4918"

// The fixed messages of S-harmful-option, by option.
const (
	msgOverload  = "dhcp-option-overload is sent only to clients that send no parameter request list and is not removed when dhcpd adds its own; without real overloading the client decodes the boot filename and server name as options"
	msgRequested = "is sent in every reply, where it means nothing"
	msgAgent     = "a configured agent sub-option stops dhcpd echoing the relay's option 82: the reply carries only the configured agent sub-options, none of the relay's own"
)

// Cites of S-harmful-option.
const (
	srcOverload  = "common/options.c:656-790 (priority list: sent only without a request list), :833-840 (dhcpd stores its own overload option first)"
	srcRequested = "common/options.c:669-670 (always in the priority list)"
	srcAgent     = "server/dhcp.c:2232, :5643-5654 (maybe_return_agent_options copies the relay's agent options only when none is configured; the XXX note says they are not merged)"
)

// statements maps catalogue statement keywords to their entries.
var statements = sync.OnceValue(func() map[string]*catalogue.Entry {
	out := map[string]*catalogue.Entry{}
	for _, e := range catalogue.Entries() {
		if e.Form == catalogue.Statement {
			out[e.Keyword] = e
		}
	}
	return out
})

// Policy runs the policy checks over m:
//   - S-global-only: lease-id-format or db-time-format outside the global
//     scope; it acts on the whole file wherever it stands.
//   - S-contradiction: an earlier authoritative / not authoritative, or
//     allow / deny / ignore of one server option, that a later statement of
//     the other kind in the same body overrides. Pools are skipped: there
//     allow and deny are permit lists that both apply.
//   - S-group-hosts-noeffect: a parameter or permit that has no effect in a
//     host (catalogue NoEffect Host) in a group whose block holds no
//     subnet, shared network, pool or class.
//   - S-authoritative-group: authoritative or not authoritative in a
//     group, a shared network or the global scope that misses subnets,
//     since only subnets and shared networks declared after it see it. An
//     error when it affects nothing: in a group with none after it, or in
//     the global scope after its last one. A warning when the effect is
//     partial: the first such statement of its scope standing between
//     subnets, so the earlier ones keep the default (a later one only
//     toggles a flag an earlier statement set, which is explicit), or one
//     after the last subnet of a shared network, whose own flag dhcpd
//     still reads. A global or
//     shared-network scope with no subnet at all is not reported.
//   - S-harmful-option: a warning for any dhcp-option-overload,
//     dhcp-requested-address, associated-ip or agent.* option statement.
//   - S-subnet-group-sharednet: a subnet in a group in a shared network.
//   - S-dup-group-name: a warning for the second (fourth, ...) group of one
//     name, which deletes the registered one. Nothing fails silently: hosts
//     naming it before keep their group, and a later host naming it is
//     refused (S-ref-group-dup). The third is registered again and is not
//     reported.
//
// A contradicted statement is reported, not the one that wins. Findings
// come in walk order (a group's findings when its block ends).
func Policy(m *model.Model) []Finding {
	var out []Finding
	add := func(c CheckID, sev Severity, v *visit, msg, src string) {
		out = append(out, Finding{ID: string(c) + ":" + v.id, Check: c, Severity: sev, Path: v.path, Msg: msg, Source: src})
	}
	hasNet := map[*visit]bool{}    // groups whose block holds a subnet, shared network, pool or class
	hasSubnet := map[*visit]bool{} // scopes whose block holds a subnet or shared network
	type authStmt struct {
		v             *visit
		before, after bool // a subnet or shared network precedes / follows it in its scope
		first         bool // no authoritative statement precedes it in its scope
	}
	pending := map[*visit][]int{} // scopes' authoritative statements not yet followed by a subnet
	var auths []authStmt
	byScope := map[*visit][]int{} // every authoritative statement, by scope
	groupDecls := map[string]int{}
	kids := map[*visit][]*visit{} // each visited item's own body items
	walk(m, func(v *visit) {
		kids[v.up] = append(kids[v.up], v)
		switch it := v.it.(type) {
		case *model.Param:
			if it.Expr != nil && (it.Name == "ddns-local-address4" || it.Name == "ddns-local-address6") {
				add(CheckComputedParam, Warning, v, it.Name+" set by an expression: dhcpd ignores a value of the wrong length without a message", srcDDNSLocal)
			}
			switch it.Name {
			case "lease-id-format", "db-time-format":
				if !isA[*model.Global](v.up) {
					src := srcLeaseIDFormat
					if it.Name == "db-time-format" {
						src = srcDBTimeFormat
					}
					add(CheckGlobalOnly, Error, v, it.Name+" acts on the whole file wherever it stands; declare it in the global scope", src)
				}
			case "authoritative", "not authoritative":
				if isA[*model.Group](v.up) || isA[*model.SharedNetwork](v.up) || isA[*model.Global](v.up) {
					pending[v.up] = append(pending[v.up], len(auths))
					auths = append(auths, authStmt{v: v, before: hasSubnet[v.up], first: len(byScope[v.up]) == 0})
					byScope[v.up] = append(byScope[v.up], len(auths)-1)
				}
			}
		case *model.Option:
			if msg, src, ok := harmful(it); ok {
				add(CheckHarmfulOption, Warning, v, msg, src)
			}
		case *model.Subnet, *model.SharedNetwork, *model.Pool, *model.Class, *model.Subclass:
			net := isA[*model.Subnet](v) || isA[*model.SharedNetwork](v)
			for up := v.up; up != nil; up = up.up {
				if net {
					for _, i := range pending[up] {
						auths[i].after = true
					}
					delete(pending, up)
					hasSubnet[up] = true
				}
				if isA[*model.Group](up) {
					hasNet[up] = true
				}
			}
			if isA[*model.Subnet](v) {
				up := v.up
				for isA[*model.Group](up) {
					up = up.up
				}
				if up != v.up && isA[*model.SharedNetwork](up) {
					add(CheckSubnetGroupShare, Error, v, "subnet in a group is not part of the enclosing shared network; dhcpd makes it a shared network of its own", srcSubnetShare)
				}
			}
		}
	}, func(v *visit) {
		if !isA[*model.Pool](v) {
			out = append(out, contradictions(kids[v], func(c *visit) bool {
				return isA[*model.Subnet](c) || isA[*model.SharedNetwork](c) || hasSubnet[c]
			})...)
		}
		for _, i := range byScope[v] {
			a, group := auths[i], isA[*model.Group](v)
			switch {
			case a.before && a.after && !a.first:
				// a per-subnet toggle of a flag an earlier statement set: explicit
			case a.before && a.after:
				add(CheckAuthoritativeGroup, Warning, a.v, "subnets declared before it in this scope do not see it; only those declared after it do", srcAuthBetween)
			case a.after, !group && !a.before:
				// covers every subnet of its scope, or there is none
			case isA[*model.SharedNetwork](v):
				add(CheckAuthoritativeGroup, Warning, a.v, "no subnet follows it in this shared network, so none of its subnets see it; only the shared network's own wrong-network check reads it", srcAuthShare)
			default:
				add(CheckAuthoritativeGroup, Error, a.v, "no subnet or shared network follows it in this scope, so it has no effect", srcAuthGroup)
			}
		}
		g, ok := v.it.(*model.Group)
		if !ok {
			return
		}
		if g.Name != "" {
			if groupDecls[g.Name]++; groupDecls[g.Name]%2 == 0 {
				add(CheckDupGroupName, Warning, v, "a group of this name is already declared: dhcpd deletes it and does not register this one; hosts naming it before here keep their group, and dhcpd refuses a host naming it after here (S-ref-group-dup)", srcDupGroup)
			}
		}
		if hasNet[v] {
			return
		}
		for _, c := range kids[v] {
			kw := ""
			switch it := c.it.(type) {
			case *model.Param:
				kw = it.Name
			case *model.Permit:
				kw = it.Keyword
			}
			if e, ok := statements()[kw]; ok && e.NoEffect&catalogue.Host != 0 && e.Allowed&catalogue.Group != 0 {
				add(CheckGroupHostsNoEffect, Error, c, "no effect: this group holds only hosts, and dhcpd never reads it from a host's scope", srcGroupHosts+e.Source)
			}
		}
	})
	return out
}

// harmful returns the fixed message and cite of S-harmful-option for o.
func harmful(o *model.Option) (msg, src string, ok bool) {
	switch {
	case o.Space == "agent":
		return msgAgent, srcAgent, true
	case o.Space != "dhcp":
		return "", "", false
	case o.Name == "dhcp-option-overload":
		return msgOverload, srcOverload, true
	case o.Name == "dhcp-requested-address", o.Name == "associated-ip":
		return o.Name + " " + msgRequested, srcRequested, true
	}
	return "", "", false
}

// contradictions reports the statements of body, one item's own body, that
// a later statement of the same body overrides: for authoritative, the last of
// authoritative / not authoritative stands; for permits that set a server
// option, the last verb stands. Earlier statements of the winning kind are
// redundant, not contradicted, and are not reported. The authoritative
// flag is copied into each subnet and shared network as it is parsed
// (common/memory.c:144 clone_group), so a body item for which net is true
// (a subnet, shared network, or group holding one) separates two
// authoritative statements: both take effect.
func contradictions(body []*visit, net func(*visit) bool) []Finding {
	type stmt struct {
		v         *visit
		key, kind string
		auth      bool
	}
	var list []stmt
	cut := 0 // subnets and shared networks seen: each starts a new authoritative run
	for _, c := range body {
		if net(c) {
			cut++
		}
		switch it := c.it.(type) {
		case *model.Param:
			if it.Name == "authoritative" || it.Name == "not authoritative" {
				list = append(list, stmt{c, fmt.Sprint("authoritative#", cut), it.Name, true})
			}
		case *model.Permit:
			if e, ok := statements()[it.Keyword]; ok && e.ServerOption != "" {
				verb, _, _ := strings.Cut(it.Keyword, " ")
				list = append(list, stmt{c, e.ServerOption, verb, false})
			}
		}
	}
	last := map[string]string{}
	for _, s := range list {
		last[s.key] = s.kind
	}
	var out []Finding
	for _, s := range list {
		if s.kind == last[s.key] {
			continue
		}
		msg, src := "a later \""+last[s.key]+"\" in the same scope overrides it, so it has no effect", srcPermitContra
		if s.auth {
			src = srcAuthContra
		}
		out = append(out, Finding{ID: string(CheckContradiction) + ":" + s.v.id, Check: CheckContradiction, Severity: Error, Path: s.v.path, Msg: msg, Source: src})
	}
	return out
}
