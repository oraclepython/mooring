package semantic

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// The declaration checks, on failover peer and class declarations
// themselves. S-peer-incomplete, S-peer-dup and S-class-submatch are
// refusals of dhcpd -t (probe 2026-12-01, the pinned 4.4.3-P1);
// S-subclass-dead is a silent failure dhcpd accepts.
const (
	// CheckPeerIncomplete: a failover peer dhcpd refuses for a missing or
	// misplaced statement: no peer address; a primary (the default role,
	// the last role statement winning) without split or hba, or without a
	// non-zero mclt; a secondary with split or hba.
	CheckPeerIncomplete CheckID = "S-peer-incomplete"
	// CheckPeerDup: a failover peer whose name an earlier peer declares,
	// by exact bytes, in any scope ("redeclaration of failover peer").
	CheckPeerDup CheckID = "S-peer-dup"
	// CheckClassSubmatch: a class with both match and spawn with, each of
	// which sets its submatch ("can't override existing submatch/spawn").
	CheckClassSubmatch CheckID = "S-class-submatch"
	// CheckSubclassDead: a subclass of a class with no match or spawn
	// with. dhcpd finds subclasses through the class's submatch only, so
	// this subclass never matches a client; dhcpd -t accepts the file.
	CheckSubclassDead CheckID = "S-subclass-dead"
)

// The cites of the declaration checks.
const (
	srcPeer = "server/confpars.c parse_failover_peer (\"peer address may not be omitted\", \"primary failover server must " +
		"have hba or split.\", \"primary failover server must have mclt.\", \"secondary may not define load balance " +
		"settings.\"); dhcpd -t refuses the file (probe 2026-12-01)"
	srcPeerDup = "server/confpars.c parse_failover_peer (\"redeclaration of failover peer\"); dhcpd -t refuses the file " +
		"(probe 2026-12-01)"
	srcSubmatch = "server/confpars.c parse_class_declaration (\"can't override existing submatch/spawn\"); dhcpd -t " +
		"refuses the file (probe 2026-12-01)"
	srcSubclassDead = "server/class.c check_collection (subclasses are looked up by the class's submatch only); dhcpd -t " +
		"accepts the file (probe 2026-12-01)"
)

// Declarations checks each failover peer's statements (S-peer-incomplete)
// and name (S-peer-dup), each class's submatch (S-class-submatch) and each
// subclass's class (S-subclass-dead). Findings come in declaration order.
func Declarations(m *model.Model) []Finding {
	var out []Finding
	add := func(c CheckID, sev Severity, v *visit, msg, src string) {
		out = append(out, Finding{ID: string(c) + ":" + v.id, Check: c, Severity: sev, Path: v.path, Msg: msg, Source: src})
	}
	peers := map[string]bool{}
	submatch := map[string]bool{} // class name -> some declaration has a submatch
	walk(m, func(v *visit) {
		switch it := v.it.(type) {
		case *model.FailoverPeer:
			if peers[string(it.Name)] {
				add(CheckPeerDup, Error, v, "failover peer name is declared again", srcPeerDup)
			}
			peers[string(it.Name)] = true
			if msg := peerDefects(it); msg != "" {
				add(CheckPeerIncomplete, Error, v, msg, srcPeer)
			}
		case *model.Class:
			n := 0
			for _, b := range it.Body {
				if e, ok := b.(*model.ClassExpr); ok && (e.Keyword == "match" || e.Keyword == "spawn with") {
					n++
				}
			}
			if n > 1 {
				add(CheckClassSubmatch, Error, v, "class has both match and spawn with", srcSubmatch)
			}
			if n > 0 {
				submatch[string(it.Name)] = true
			}
		}
	}, func(v *visit) {
		if it, ok := v.it.(*model.Subclass); ok && !submatch[string(it.Class)] {
			add(CheckSubclassDead, Warning, v, "subclass of a class with no match or spawn with never matches a client", srcSubclassDead)
		}
	})
	return out
}

// peerDefects names what makes dhcpd refuse peer p ("" when nothing):
// the fixed phrases, joined by "; ".
func peerDefects(p *model.FailoverPeer) string {
	primary, peerAddr, hba, mclt := true, false, false, false
	for _, b := range p.Body {
		prm, ok := b.(*model.Param)
		if !ok {
			continue
		}
		switch prm.Name {
		case "primary":
			primary = true
		case "secondary":
			primary = false
		case "peer address":
			peerAddr = true
		case "split", "hba":
			hba = true
		case "mclt":
			mclt = len(prm.Args) == 1 && canonical(prm.Args[0]) != "0"
		}
	}
	var d []string
	if !peerAddr {
		d = append(d, "failover peer declares no peer address")
	}
	switch {
	case primary && !hba:
		d = append(d, "primary failover peer declares no split or hba")
	case primary && !mclt:
		d = append(d, "primary failover peer declares no mclt (or mclt 0)")
	case !primary && hba:
		d = append(d, "secondary failover peer declares split or hba")
	}
	return strings.Join(d, "; ")
}
