package catalogue

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
)

// SetTestTable swaps the registry for the given entries and returns a restore func.
func SetTestTable(es ...*Entry) (restore func()) {
	old := registry
	registry = map[regKey]*Entry{}
	for _, e := range es {
		register(e)
	}
	return func() { registry = old }
}

// SkeletonFixtures returns one fixture per scope skeleton with nothing added.
func SkeletonFixtures() []Fixture {
	var out []Fixture
	for i := range scopeNames {
		sc := Scope(1 << i)
		sk := skeletons[sc]
		var b strings.Builder
		b.WriteString(sk.pre)
		for _, l := range sk.lines {
			b.WriteString(l + "\n")
		}
		b.WriteString(sk.post)
		out = append(out, Fixture{Name: "skeleton@" + sc.String(), Text: b.String()})
	}
	return out
}

// Origin is what a corpus fixture was built from: the entry (statement
// family) or built-in option (option and value families) under test, and the
// scope the statement is in.
type Origin struct {
	Entry  *Entry
	Option *Option
	Scope  Scope
	// Keyword is the statement keyword under test of an expression-family
	// fixture without an entry; Func the expression catalogue name an expr:
	// fixture uses.
	Keyword, Func string
}

// FixtureOrigin returns what the named corpus fixture was built from.
func FixtureOrigin(name string) (Origin, bool) {
	for _, it := range corpus() {
		if it.Name == name {
			return Origin{it.entry, it.opt, it.scope, it.kw, it.fn}, true
		}
	}
	return Origin{}, false
}

// BadValue exposes badValue to tests.
func BadValue(format string) string { return badValue(format) }

// SupportedOptions exposes supportedOptions to tests.
func SupportedOptions() []*Option { return supportedOptions() }

// NoMeaningCites maps each fixed L4-no-meaning message that carries no
// "source:" text to the source that proves the construct has no effect.
var NoMeaningCites = map[string]string{
	msgNoFunc:     "common/tree.c:539-551",
	msgUserArity:  "common/tree.c:590-606",
	msgBoolSwitch: "common/tree.c:2250-2265; common/execute.c:1084-1116",
	msgCaseType:   "common/execute.c:1054-1098; common/tree.c:2204, 2292",
	msgBeforeCase: "common/execute.c:1042-1116",
	msgDupCase:    "common/execute.c:1042-1116",
	msgDupDefault: "common/execute.c:1108-1113",
}

// Leg4Unsupported are the L4-unsupported messages of statements dhcpd
// accepts: execute (Dan, leg-4 notes §2 item 1) and log (fatal, …).
var Leg4Unsupported = func() map[string]bool {
	f, _ := expr.Lookup("execute")
	return map[string]bool{f.Unsupported: true, msgLogFatal: true}
}()

// MsgReturn is the L2-no-effect message of return outside a define.
const MsgReturn = msgReturn
