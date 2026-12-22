package api

import (
	"slices"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
)

const catalogueSrc = "option space ubnt;\noption ubnt.unifi-address code 1 = ip-address;\n" +
	"subnet 10.0.10.0 netmask 255.255.255.0 {\n}\n"

func catalogueFixture(t *testing.T) *fixture {
	t.Helper()
	f, _ := subnetFixture(t, catalogueSrc)
	f.srv.RegisterCatalogue()
	return f
}

// catItem finds the item of key whose name (and, when space != "", space) match.
func catItem(t *testing.T, m map[string]any, key, name, space string) map[string]any {
	t.Helper()
	for _, x := range m[key].([]any) {
		it := x.(map[string]any)
		if it["name"] == name && (space == "" || it["space"] == space) {
			return it
		}
	}
	return nil
}

func TestCatalogueParameters(t *testing.T) {
	f := catalogueFixture(t)
	m, code := pageGet(t, f, "/v1/catalogue/parameters")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	it := catItem(t, m, "parameters", "default-lease-time", "")
	if it == nil {
		t.Fatal("default-lease-time missing")
	}
	ty := it["type"].(map[string]any)
	if it["kind"] != "parameter" || ty["kind"] != "duration" || ty["infinite"] != true {
		t.Errorf("default-lease-time: %v", it)
	}
	if it["section"] != "leases" {
		t.Errorf("default-lease-time section: %v", it["section"])
	}
	for _, k := range []string{"name", "kind", "type", "allowed", "no_effect", "repeatable", "inherited", "expression", "meaning", "sample"} {
		if _, ok := it[k]; !ok {
			t.Errorf("key %q missing", k)
		}
	}
	total := len(m["parameters"].([]any))
	w, _ := pageGet(t, f, "/v1/catalogue/parameters?limit=1&offset=1")
	if len(w["parameters"].([]any)) != 1 {
		t.Errorf("window: %v", w["parameters"])
	}
	wantPage(t, w, total, 1, float64(1))
	names := pageField(t, m, "parameters", "name")
	if !slices.IsSorted(names) {
		t.Errorf("not sorted by name")
	}
}

func TestCatalogueParametersScope(t *testing.T) {
	f := catalogueFixture(t)
	e, _, ok := catalogue.Lookup([]string{"authoritative"}, false)
	if !ok || (e.Allowed|e.NoEffect)&catalogue.Host != 0 {
		t.Fatalf("authoritative is allowed in host: %v", e)
	}
	m, _ := pageGet(t, f, "/v1/catalogue/parameters?scope=host")
	if catItem(t, m, "parameters", "default-lease-time", "") == nil {
		t.Error("host: default-lease-time missing")
	}
	if catItem(t, m, "parameters", "authoritative", "") != nil {
		t.Error("host: authoritative present")
	}
	m, _ = pageGet(t, f, "/v1/catalogue/parameters?scope=pool")
	if catItem(t, m, "parameters", "allow members of", "") != nil {
		t.Error("pool: allow members of present (pool permits are its permits field)")
	}
	for _, it := range m["parameters"].([]any) {
		if it.(map[string]any)["kind"] == "permit" {
			t.Errorf("pool: permit listed: %v", it)
		}
	}
	m, _ = pageGet(t, f, "/v1/catalogue/parameters?scope=global")
	if catItem(t, m, "parameters", "allow unknown-clients", "") == nil {
		t.Error("global: allow unknown-clients missing")
	}
	w := f.do("GET", "/v1/catalogue/parameters?scope=nope", f.authHdr(), "")
	if w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_value" {
		t.Errorf("scope=nope: %d %s", w.Code, w.Body.String())
	}
}

func TestCatalogueOptions(t *testing.T) {
	f := catalogueFixture(t)
	m, code := pageGet(t, f, "/v1/catalogue/options")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	d := catItem(t, m, "options", "domain-name-servers", "dhcp")
	if d == nil {
		t.Fatal("dhcp domain-name-servers missing")
	}
	ty := d["type"].(map[string]any)
	of, _ := ty["of"].(map[string]any)
	if ty["kind"] != "list" || of["kind"] != "ipv4" || d["source"] != "builtin" {
		t.Errorf("domain-name-servers: %v", d)
	}
	if r := catItem(t, m, "options", "routers", "dhcp"); r == nil || r["section"] != "other" {
		t.Errorf("routers section: %v", r)
	}
	u := catItem(t, m, "options", "unifi-address", "ubnt")
	if u == nil {
		t.Fatal("ubnt.unifi-address missing")
	}
	if u["source"] != "defined" || u["definition_id"] == "" || u["definition_id"] == nil || u["type"].(map[string]any)["kind"] != "ipv4" {
		t.Errorf("unifi-address: %v", u)
	}
	for _, x := range m["options"].([]any) {
		if x.(map[string]any)["space"] == "server" {
			t.Fatal("space server listed")
		}
	}
	m, _ = pageGet(t, f, "/v1/catalogue/options?space=UBNT")
	if got := pageField(t, m, "options", "name"); !slices.Equal(got, []string{"unifi-address"}) {
		t.Errorf("space=ubnt: %v", got)
	}
	m, _ = pageGet(t, f, "/v1/catalogue/options?q=domain-name-serv")
	if catItem(t, m, "options", "domain-name-servers", "dhcp") == nil {
		t.Error("q: domain-name-servers missing")
	}
	w := f.do("GET", "/v1/catalogue/options?scope=nope", f.authHdr(), "")
	if w.Code != 400 {
		t.Errorf("scope=nope: %d", w.Code)
	}
}

// TestCatalogueOptionsNoEffectListed: an option dhcpd ignores in the scope
// stays in the list, with the scope in no_effect.
func TestCatalogueOptionsNoEffectListed(t *testing.T) {
	f := catalogueFixture(t)
	m, code := pageGet(t, f, "/v1/catalogue/options?scope=host&space=dhcp&q=dhcp-message-type")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	it := catItem(t, m, "options", "dhcp-message-type", "dhcp")
	if it == nil {
		t.Fatalf("dhcp-message-type dropped: %v", m)
	}
	if ne, _ := it["no_effect"].([]any); !slices.Contains(ne, any("host")) {
		t.Errorf("no_effect = %v, want host in it", it["no_effect"])
	}
}
