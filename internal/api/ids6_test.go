package api

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// findingsSrc holds a host whose fixed-address is a name (a warning) and
// a global parameter that no check names.
const findingsSrc = "subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 10.0.0.100 10.0.0.150;\n\t}\n}\n" +
	"host a {\n\tfixed-address foo.example.com;\n}\n" +
	"host b {\n\tfixed-address 10.0.0.7;\n}\n"

// TestFindingsCarryID: a warning on a host names the host's id; a finding
// whose path names no entity has none.
func TestFindingsCarryID(t *testing.T) {
	f, tag := hostFixture(t, findingsSrc)
	code, b := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11"}`)
	if code != 200 {
		t.Fatalf("write: %d %v", code, b)
	}
	hostID := idOf(t, f, "host:a")
	found := false
	for _, w := range b["warnings"].([]any) {
		w := w.(map[string]any)
		if w["check"] == "S-host-unresolved" {
			found = true
			if w["id"] != hostID {
				t.Errorf("id %v, want %s: %v", w["id"], hostID, w)
			}
		}
		if id, _ := w["id"].(string); id != "" && !strings.Contains(w["subject"].(string), "/") {
			t.Errorf("a finding with no entity has id %q: %v", id, w)
		}
	}
	if !found {
		t.Errorf("no S-host-unresolved warning: %v", b["warnings"])
	}
}

// TestEffectsCarryID: host and pool effects name the entity's id, a key
// rename's reference effects the holder's.
func TestEffectsCarryID(t *testing.T) {
	f, tag := hostFixture(t, findingsSrc)
	var poolID string
	for _, x := range model.MooringIDs(headModel(t, f)) {
		if p, ok := x.Item.(*model.Pool); ok {
			poolID = p.ID
		}
	}
	hostA, hostB := idOf(t, f, "host:a"), idOf(t, f, "host:b")
	code, b := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11"}`)
	if code != 200 {
		t.Fatalf("write: %d %v", code, b)
	}
	seen := map[string]bool{}
	for _, e := range b["effects"].([]any) {
		e := e.(map[string]any)
		s := e["subject"].(string)
		switch {
		case s == "host b" && e["id"] == hostB, s == "host a" && e["id"] == hostA,
			strings.HasPrefix(s, "pool ") && e["id"] == poolID:
			seen[s[:strings.IndexByte(s+" ", ' ')]] = true
		default:
			t.Errorf("effect %v has the wrong id", e)
		}
	}
	if !seen["host"] || !seen["pool"] {
		t.Errorf("effects %v", b["effects"])
	}

	r, rtag := refFixture(t)
	kid, zid := idOf(t, r, "key:TSIG"), idOf(t, r, "zone:example.com.")
	w := r.do("PATCH", "/v1/keys/"+kid, r.authHdr(), `{"name":"Renamed"}`, "If-Match", rtag)
	m := decodeObject(t, w)
	ok := false
	for _, e := range m["effects"].([]any) {
		e := e.(map[string]any)
		if e["kind"] == "reference" && e["id"] == zid {
			ok = true
		}
	}
	if w.Code != 200 || !ok {
		t.Errorf("rename: %d %v", w.Code, m["effects"])
	}
}
