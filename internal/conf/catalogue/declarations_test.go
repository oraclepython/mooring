package catalogue_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

func look(t *testing.T, kw string, block bool) *catalogue.Entry {
	t.Helper()
	e, n, ok := catalogue.Lookup(strings.Fields(kw), block)
	if !ok || n != len(strings.Fields(kw)) {
		t.Fatalf("Lookup(%q, block=%v) = %v, %d, %v", kw, block, e, n, ok)
	}
	return e
}

func TestDeclarationScopes(t *testing.T) {
	const (
		noHost = catalogue.Global | catalogue.SharedNetwork | catalogue.Subnet | catalogue.Pool | catalogue.Group
	)
	cases := []struct {
		kw    string
		block bool
		want  catalogue.Scope
	}{
		{"host", true, noHost},
		{"group", true, noHost},
		{"pool", true, catalogue.Subnet | catalogue.SharedNetwork},
		{"range", false, catalogue.Subnet | catalogue.Pool},
		{"failover peer", true, catalogue.Global | catalogue.SharedNetwork},
		{"failover peer", false, catalogue.SharedNetwork | catalogue.Pool},
		{"hardware", false, catalogue.Host},
		{"fixed-address", false, catalogue.Host},
		{"shared-network", true, catalogue.Global | catalogue.Pool | catalogue.Group},
		{"key", true, catalogue.AllDeclScopes},
		{"key", false, catalogue.Zone},
		{"zone", true, catalogue.AllDeclScopes},
		{"match", false, catalogue.Class},
		{"lease limit", false, catalogue.Class | catalogue.Subclass},
	}
	for _, c := range cases {
		if got := look(t, c.kw, c.block).Allowed; got != c.want {
			t.Errorf("%s (block=%v): Allowed = %v, want %v", c.kw, c.block, got, c.want)
		}
	}
	for _, s := range []catalogue.Scope{catalogue.Host, catalogue.Class} {
		if look(t, "host", true).Allowed&s != 0 {
			t.Errorf("host allowed in %v", s)
		}
	}
	na := look(t, "not authoritative", false)
	if na.Allowed&catalogue.Host != 0 || na.Allowed&catalogue.Global == 0 || na.NoEffect&catalogue.Pool == 0 {
		t.Errorf("not authoritative scopes: allowed %v, no effect %v", na.Allowed, na.NoEffect)
	}
}

func TestPermits(t *testing.T) {
	u := look(t, "allow unknown-clients", false)
	if u.Kind != catalogue.Permit || u.Allowed&catalogue.Global == 0 || u.Allowed&catalogue.Pool == 0 || !u.Repeatable {
		t.Errorf("allow unknown-clients: %+v", u)
	}
	if m := look(t, "allow members of", false); m.Allowed != catalogue.Pool || m.Kind != catalogue.Permit {
		t.Errorf("allow members of: %+v", m)
	}
	e, _, ok := catalogue.Lookup([]string{"deny", "known-clients"}, false)
	if !ok || e.Keyword != "deny known-clients" || e.Allowed != catalogue.Pool {
		t.Errorf("deny known-clients resolved to %+v", e)
	}
	if b := look(t, "allow bootp", false); b.Allowed&catalogue.Pool != 0 {
		t.Errorf("allow bootp must be rejected in a pool (get_permit): %v", b.Allowed)
	}
	if b := look(t, "ignore bootp", false); b.Allowed&catalogue.Pool == 0 {
		t.Errorf("ignore bootp is accepted in a pool: %v", b.Allowed)
	}
	for _, e := range catalogue.Entries() {
		if e.Kind == catalogue.Permit && !e.Repeatable {
			t.Errorf("%s: permit not repeatable", e.Keyword)
		}
	}
}

func TestSubstatements(t *testing.T) {
	s := look(t, "secret", false)
	if s.Allowed != catalogue.Key {
		t.Errorf("secret Allowed = %v", s.Allowed)
	}
	if err := s.Args(sig(t, "abc+def/ghi==")); err != nil {
		t.Errorf("split base64 rejected: %v", err)
	}
	for _, kw := range []string{"algorithm", "primary", "secondary"} {
		if look(t, kw, false).Kind != catalogue.Substatement {
			t.Errorf("%s is not a Substatement", kw)
		}
	}
	if look(t, "split", false).Allowed != catalogue.FailoverPeer {
		t.Error("split not in failover peer")
	}
}

func TestDeferredAndUnsupported(t *testing.T) {
	if e := look(t, "if", true); e.Kind != catalogue.Executable {
		t.Errorf("if: %+v", e)
	}
	if e := look(t, "set", false); e.Kind != catalogue.Executable {
		t.Errorf("set: %+v", e)
	}
	for _, kw := range []string{"subnet6", "pool6"} {
		if e := look(t, kw, true); e.Unsupported == "" {
			t.Errorf("%s not unsupported", kw)
		}
	}
	for _, kw := range []string{"range6", "prefix6", "fixed-address6", "fixed-prefix6", "server-duid", "primary6", "secondary6"} {
		if e := look(t, kw, false); e.Unsupported == "" {
			t.Errorf("%s not unsupported", kw)
		}
	}
}

func TestDeclarationSourcesAndSamples(t *testing.T) {
	site := regexp.MustCompile(`^(server|common)/[a-z0-9_]+\.c:\d+`)
	for _, e := range catalogue.Entries() {
		if !site.MatchString(e.Source) {
			t.Errorf("%s: Source %q", e.Keyword, e.Source)
		}
		if e.Kind == catalogue.Deferred || e.Kind == catalogue.OptionStatement || e.Kind == catalogue.Executable || e.Unsupported != "" || strings.HasPrefix(e.Source, "server/stables.c") {
			continue
		}
		if e.Args == nil {
			t.Errorf("%s: no Args", e.Keyword)
		} else if err := e.Args(sig(t, e.Sample)); err != nil {
			t.Errorf("%s: sample %q: %v", e.Keyword, e.Sample, err)
		}
		if e.Meaning == "" {
			t.Errorf("%s: no Meaning", e.Keyword)
		}
	}
}

func TestPrimarySecondaryArgsByScope(t *testing.T) {
	for _, kw := range []string{"primary", "secondary"} {
		e := look(t, kw, false)
		if err := e.ArgsIn(catalogue.Zone)(sig(t, "")); err == nil {
			t.Errorf("%s with no address accepted in a zone", kw)
		}
		if err := e.ArgsIn(catalogue.Zone)(sig(t, "192.0.2.53, ns.example.net")); err != nil {
			t.Errorf("%s address list refused in a zone: %v", kw, err)
		}
		if err := e.ArgsIn(catalogue.FailoverPeer)(sig(t, "")); err != nil {
			t.Errorf("%s refused bare in a failover peer: %v", kw, err)
		}
		if err := e.ArgsIn(catalogue.FailoverPeer)(sig(t, "192.0.2.53")); err == nil {
			t.Errorf("%s with an address accepted in a failover peer", kw)
		}
	}
}
