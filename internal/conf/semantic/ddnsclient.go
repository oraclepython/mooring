package semantic

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// CheckDDNSClientName warns where dhcpd may register a name the client
// sends and no guard refuses one with a line break (issue #149).
const CheckDDNSClientName CheckID = "S-ddns-client-name"

const srcDDNSClientName = "server/ddns.c (the name is the client's fqdn or host-name without ddns-hostname, and the client's whole fqdn when " +
	"client-updates is allowed and the client asks for its own update); common/dns.c logs it raw, so a line break in it starts a log line " +
	"the client wrote (probe 2026-12-23, dhcpd 4.4.3-P1)"

// lineBreakGuard is the guard the finding proposes. A class runs after the
// global, subnet and pool scopes (Chain), so none of them can undo it; an
// if in the global scope is undone by a ddns-updates in a subnet.
const lineBreakGuard = `class "line-break-name" { match if option host-name ~= "[\n\r]" or option fqdn.fqdn ~= "[\n\r]"; ddns-updates off; }`

// clientNamed matches an expression that reads the name the client sent.
var clientNamed = regexp.MustCompile(`(^|[^-])option (host-name|fqdn\.)`)

// DDNSClientNames gives one finding when DDNS is on and some dynamic range
// or reservation lets dhcpd log a name of the client's choosing with a line
// break in it: ddns-updates is not surely off, the name is the client's (no
// ddns-hostname, one read from the client, or client-updates not denied), and
// the ddns-updates that applies is not a guard's.
func DDNSClientNames(m *model.Model) []Finding {
	if !globalDDNS(m) {
		return nil
	}
	guards := lineBreakGuards(m)
	possibly := func(v Value) bool { return v.Computed || v.Conditional || isTrue(v) }
	exposed := func(eff map[string]Value, static bool) bool {
		if static && !possibly(eff["update-static-leases"]) {
			return false
		}
		if u, ok := eff["ddns-updates"]; ok && (!possibly(u) || guards[u.From]) {
			return false
		}
		name, named := eff["ddns-hostname"]
		if !named || (name.Computed && clientNamed.MatchString(name.Value)) {
			return true
		}
		cu, set := eff["client-updates"]
		return !set || possibly(cu) || cu.Value == "allow"
	}
	first, n := "", 0
	add := func(where string) {
		if n++; n == 1 {
			first = where
		}
	}
	// The guards count here, unlike in Effective.
	effective := func(target any) (map[string]Value, error) {
		chain, err := Chain(m, target)
		if err != nil {
			return nil, err
		}
		return effectiveOf(m, chain, nil)
	}
	ix := buildIndex(m)
	for _, nd := range ix.order {
		switch t := nd.v.(type) {
		case *model.Pool:
			// A pool with no subnet is refused by the range checks.
			if eff, err := effective(t); err == nil && exposed(eff, false) {
				add("a pool of " + placeOf(nd.parent))
			}
		case *model.Subnet:
			for _, it := range t.Body {
				if _, ok := it.(*model.Range); !ok {
					continue
				}
				if eff, err := effectiveOf(m, append(ix.outward(nd, nil), ix.classes()...), nil); err == nil && exposed(eff, false) {
					add("the range of " + placeOf(nd))
				}
				break
			}
		case *model.Host:
			// One without a fixed address gets a pool's lease.
			if eff, err := effective(t); err == nil && exposed(eff, true) {
				add("reservation " + t.Name)
			}
		}
	}
	if n == 0 {
		return nil
	}
	if n > 1 {
		first += fmt.Sprintf(" and %d more", n-1)
	}
	return []Finding{{ID: string(CheckDDNSClientName) + ":Global", Check: CheckDDNSClientName, Severity: Warning, Path: "Global",
		Msg:    "dhcpd can register a name the client sends (" + first + "); a line break in it forges lines in dhcpd's log. Refuse such names with: " + lineBreakGuard,
		Source: srcDDNSClientName}}
}

// lineBreakGuards returns the paths of the "ddns-updates off" statements that
// apply to every client whose name holds a line break, and to nearly no other.
func lineBreakGuards(m *model.Model) map[string]bool {
	out := map[string]bool{}
	walk(m, func(v *visit) {
		p, ok := v.it.(*model.Param)
		if !ok || p.Name != "ddns-updates" || p.Expr != nil || len(p.Args) != 1 || v.up == nil {
			return
		}
		if a := p.Args[0].Canonical(); (a == "off" || a == "false") && refusesLineBreaks(v.up.it) {
			out[v.path] = true
		}
	}, func(*visit) {})
	return out
}

// placeOf names the subnet or shared network n, or the nearest one around it.
func placeOf(n *node) string {
	for ; n != nil; n = n.parent {
		switch t := n.v.(type) {
		case *model.Subnet:
			return "subnet " + strings.Replace(model.SubnetKey(t), "_", "/", 1)
		case *model.SharedNetwork:
			return "shared network " + t.Name
		}
	}
	return "the global scope"
}

// refusesLineBreaks reports whether region is an if or a class entered by
// every client whose host-name or fqdn holds a line break.
func refusesLineBreaks(region any) bool {
	var cond expr.Node
	switch r := region.(type) {
	case *model.If:
		cond = r.Cond
	case *model.Class:
		if submatch(r) {
			return false
		}
		for _, it := range r.Body {
			if x, ok := it.(*model.ClassExpr); ok && x.Keyword == "match if" {
				cond = x.Expr
			}
		}
	}
	tested := map[string]bool{}
	var leaves func(n expr.Node)
	leaves = func(n expr.Node) {
		switch x := n.(type) {
		case *expr.Paren:
			leaves(x.X)
		case *expr.Binary:
			if x.Op == "or" {
				leaves(x.L)
				leaves(x.R)
				return
			}
			o, isOpt := x.L.(*expr.OptionRef)
			l, isLit := x.R.(*expr.Literal)
			if (x.Op != "~=" && x.Op != "~~") || !isOpt || !isLit || l.Kind != expr.LitString {
				return
			}
			if re, err := regexp.Compile(string(l.Bytes)); err == nil && re.MatchString("a\nb") {
				space := o.Space
				if space == "" {
					space = "dhcp"
				}
				tested[space+"."+o.Name] = true
			}
		}
	}
	leaves(cond)
	return tested["dhcp.host-name"] && tested["fqdn.fqdn"]
}
