package catalogue

import (
	"slices"
	"testing"
)

func sectionSubjectEntries() []*Entry {
	var out []*Entry
	for _, e := range Entries() {
		if e.Form == Statement && e.Unsupported == "" && (e.Kind == Parameter || e.Kind == Permit) {
			out = append(out, e)
		}
	}
	return out
}

func TestSectionsCoverCatalogue(t *testing.T) {
	for _, e := range sectionSubjectEntries() {
		if _, ok := sectionOf[sectionSubject(e.Keyword)]; !ok {
			t.Errorf("no section for %q", e.Keyword)
		}
	}
}

func TestSectionsNoStrayKeys(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range sectionSubjectEntries() {
		seen[sectionSubject(e.Keyword)] = true
	}
	for k := range sectionOf {
		if !seen[k] {
			t.Errorf("sectionOf key %q matches no entry", k)
		}
	}
}

func TestSectionExamples(t *testing.T) {
	want := map[string]Section{
		"default-lease-time":    SectionLeases,
		"allow unknown-clients": SectionServer,
		"ignore client-updates": SectionDDNS,
		"deny declines":         SectionLeases,
		"ignore-client-uids":    SectionLeases,
		"log-facility":          SectionLogging,
		"authoritative":         SectionServer,
	}
	for kw, sec := range want {
		var found *Entry
		for _, e := range Entries() {
			if e.Keyword == kw && e.Form == Statement {
				found = e
			}
		}
		if found == nil {
			t.Errorf("%q not in catalogue", kw)
			continue
		}
		if got := found.Section(); got != sec {
			t.Errorf("%q: %s, want %s", kw, got, sec)
		}
	}
	for _, c := range []struct {
		space, name string
		want        Section
	}{{"fqdn", "server-update", SectionDDNS}, {"dhcp", "routers", SectionOther}} {
		o, ok := BuiltinOption(c.space, c.name)
		if !ok {
			t.Errorf("%s.%s missing", c.space, c.name)
			continue
		}
		if got := o.Section(); got != c.want {
			t.Errorf("%s.%s: %s, want %s", c.space, c.name, got, c.want)
		}
	}
}

func TestSectionsOrder(t *testing.T) {
	want := []Section{"server", "leases", "ddns", "logging", "other"}
	if !slices.Equal(Sections(), want) {
		t.Errorf("Sections() = %v", Sections())
	}
}
