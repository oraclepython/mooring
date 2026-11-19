package catalogue

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/parser"
)

// Fixture is one generated corpus config: a catalogue entry placed in one
// scope skeleton. Name is "<keyword with spaces as _>@<scope>"; a Block
// entry whose keyword also has a Statement entry gets "_block" after the
// keyword, so both forms have distinct names (subclass, failover peer, key).
type Fixture struct{ Name, Text string }

// corpusScopes are the scopes every non-Deferred, non-OptionStatement entry
// is placed in.
// Substatements are also placed in substatementScopes.
const (
	corpusScopes       = AllDeclScopes
	substatementScopes = Key | Zone | FailoverPeer
)

// fakeSecret is a fixed, fake base64 TSIG secret (32 zero octets).
const fakeSecret = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// Skeleton building blocks, using documentation addresses (RFC 5737).
const (
	subnetOpen = "subnet 192.0.2.0 netmask 255.255.255.0 {\n"
	peerBody   = "primary;\naddress 192.0.2.1;\nport 647;\npeer address 192.0.2.2;\npeer port 647;\n" +
		"max-response-delay 60;\nmax-unacked-updates 10;\nmclt 3600;\nsplit 128;\nload balance max seconds 3;\n"
	// peerUser is a pool referring to a peer: dhcpd -t fails a peer that
	// no pool refers to (server/failover.c:74).
	peerUser = "subnet 198.51.100.0 netmask 255.255.255.0 {\npool {\nfailover peer %q;\nrange 198.51.100.10 198.51.100.20;\n}\n}\n"
	keyBody  = "algorithm hmac-sha256;\nsecret " + fakeSecret + ";\n"
)

// skeleton is the fixed text around the statement under test: pre opens the
// scope, lines are the scope's own required statements and post closes it.
type skeleton struct {
	pre   string
	lines []string
	post  string
}

// skeletons holds one skeleton per scope. Each is accepted by dhcpd -t and by
// Check with nothing added (TestSkeletonsAcceptedByDhcpd).
var skeletons = map[Scope]skeleton{
	Global:        {},
	SharedNetwork: {pre: "shared-network sn {\n" + subnetOpen + "}\n", post: "}\n"},
	Subnet:        {pre: subnetOpen, post: "}\n"},
	Pool:          {pre: subnetOpen + "pool {\n", lines: []string{"range 192.0.2.100 192.0.2.150;"}, post: "}\n}\n"},
	Group:         {pre: "group {\n", post: "}\n"},
	Host:          {pre: "host h {\n", lines: []string{"hardware ethernet 00:00:5e:00:53:01;"}, post: "}\n"},
	Class:         {pre: "class \"c\" {\n", lines: []string{"match if exists user-class;"}, post: "}\n"},
	Subclass:      {pre: "class \"c\" {\nmatch if exists user-class;\n}\nsubclass \"c\" \"x\" {\n", post: "}\n"},
	Key:           {pre: "key k {\n", lines: strings.Split(strings.TrimSuffix(keyBody, "\n"), "\n"), post: "}\n"},
	Zone:          {pre: "zone example.net. {\n", lines: []string{"primary 192.0.2.53;"}, post: "}\n"},
	FailoverPeer:  {pre: "failover peer \"fp\" {\n", lines: strings.Split(strings.TrimSuffix(peerBody, "\n"), "\n"), post: "}\n" + fmt.Sprintf(peerUser, "fp")},
}

// blockBodies is the minimal body dhcpd needs for a Block entry; a block not
// listed here gets an empty body.
var blockBodies = map[string]string{
	"shared-network": "subnet 203.0.113.0 netmask 255.255.255.0 {\n}\n", // server/confpars.c:2656 (empty shared-network decl)
	"pool":           "range 192.0.2.200 192.0.2.210;\n",                // server/confpars.c:1910 (pool with no address range)
	"failover peer":  peerBody,                                          // server/confpars.c:1163-1180 (required peer settings)
	"key":            keyBody,
	"zone":           "primary 192.0.2.53;\n",
}

// preludes are global declarations an entry's Sample refers to, placed
// before the skeleton: a subclass needs its parent class
// (server/confpars.c:2258), a "members of" permit its class
// (server/confpars.c:1627), a peer reference its peer, a zone key its key and
// a host group statement its group (server/confpars.c:2033), and so on.
var preludes = map[regKey]string{
	{"subclass", Statement}:         "class \"clients\" {\n}\n",
	{"subclass", Block}:             "class \"clients\" {\n}\n",
	{"allow members of", Statement}: "class \"clients\" {\n}\n",
	{"deny members of", Statement}:  "class \"clients\" {\n}\n",
	{"failover peer", Statement}:    "failover peer \"dhcp-failover\" {\n" + peerBody + "}\n",
	{"key", Statement}:              "key rndc-key {\n" + keyBody + "}\n",
	{"group", Statement}:            "group lab {\n}\n",
	// vendor-class and user-class look up a class with the same name and
	// refuse to go on without it (server/confpars.c:2247-2258).
	{"vendor-class", Block}: "class \"MSFT 5.0\" {\n}\n",
	{"user-class", Block}:   "class \"lab\" {\n}\n",
	// omapi-key names a declared key.
	{"omapi-key", Statement}: "key omapi-key {\n" + keyBody + "}\n",
}

// postludes are global declarations placed after the skeleton: a declared
// peer needs a pool that refers to it.
var postludes = map[regKey]string{
	{"failover peer", Statement}: fmt.Sprintf(peerUser, "dhcp-failover"),
	{"failover peer", Block}:     fmt.Sprintf(peerUser, "dhcp-failover"),
}

// Corpus returns one fixture per entry (not Deferred or OptionStatement) and scope, in Entries
// order then scope order. Each fixture is the scope skeleton with the entry's
// statement (or block) added; a skeleton line that is the entry under test is
// left out, so the fixture checks placement, not repetition.
func Corpus() []Fixture {
	items := corpus()
	out := make([]Fixture, len(items))
	for i, it := range items {
		out[i] = it.Fixture
	}
	return out
}

// corpusItem is a fixture with the entry and scope it was built from.
type corpusItem struct {
	Fixture
	entry *Entry
	scope Scope
}

// corpus builds the fixtures of Corpus with their entry and scope.
func corpus() []corpusItem {
	es := Entries()
	forms := map[string]int{}
	for _, e := range es {
		forms[e.Keyword]++
	}
	var out []corpusItem
	for _, e := range es {
		if e.Kind == Deferred || e.Kind == OptionStatement {
			continue // option statements get their own fixture families
		}
		scopes := corpusScopes
		if e.Kind == Substatement {
			scopes |= substatementScopes
		}
		name := strings.ReplaceAll(e.Keyword, " ", "_")
		if e.Form == Block && forms[e.Keyword] > 1 {
			name += "_block"
		}
		for i := range scopeNames {
			sc := Scope(1 << i)
			if scopes&sc == 0 {
				continue
			}
			out = append(out, corpusItem{Fixture{name + "@" + sc.String(), fixtureText(e, sc)}, e, sc})
		}
	}
	return out
}

// fixtureText renders entry e placed in scope sc.
func fixtureText(e *Entry, sc Scope) string {
	var b strings.Builder
	b.WriteString(preludes[regKey{e.Keyword, e.Form}])
	sk := skeletons[sc]
	b.WriteString(sk.pre)
	for _, l := range sk.lines {
		if lineEntry(l) != e {
			b.WriteString(l + "\n")
		}
	}
	head := e.Keyword
	if e.Sample != "" {
		head += " " + e.Sample
	}
	if e.Form == Block {
		b.WriteString(head + " {\n" + blockBodies[e.Keyword] + "}\n")
	} else {
		b.WriteString(head + ";\n")
	}
	b.WriteString(sk.post)
	b.WriteString(postludes[regKey{e.Keyword, e.Form}])
	return b.String()
}

// lineEntry returns the Statement entry a one-line skeleton statement
// resolves to, or nil.
func lineEntry(line string) *Entry {
	w := strings.Fields(strings.TrimSuffix(strings.TrimSpace(line), ";"))
	e, _, ok := Lookup(w, false)
	if !ok {
		return nil
	}
	return e
}

// MooringAccepts reports whether fx parses and Check finds nothing in it.
func MooringAccepts(fx Fixture) bool {
	f, err := parser.Parse(fx.Text)
	if err != nil {
		return false
	}
	return len(Check(f)) == 0
}
