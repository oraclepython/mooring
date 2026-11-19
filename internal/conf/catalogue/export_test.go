package catalogue

import "strings"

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

// FixtureOrigin returns the entry and scope the named corpus fixture was
// built from.
func FixtureOrigin(name string) (*Entry, Scope, bool) {
	for _, it := range corpus() {
		if it.Name == name {
			return it.entry, it.scope, true
		}
	}
	return nil, 0, false
}
