package api

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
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
	f.byID = true
	code, b := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11"}`)
	if code != 200 {
		t.Fatalf("write: %d %v", code, b)
	}
	hostID := f.hostIDs()["a"]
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
	f.byID = true
	var poolID string
	for _, x := range model.MooringIDs(headModel(t, f)) {
		if p, ok := x.Item.(*model.Pool); ok {
			poolID = p.ID
		}
	}
	hostA, hostB := f.hostIDs()["a"], f.hostIDs()["b"]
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

var (
	anchorBodyRe  = regexp.MustCompile(`"anchor"\s*:\s*("(?:[^"\\]|\\.)*")`)
	anchorQueryRe = regexp.MustCompile(`([?&]anchor=)([^&]*)`)
)

// legacyAnchors turns the readable anchor labels ("reservation:a",
// "subnet:10.0.0.0_24", "block:ID", ...) of a comment request, in a body or
// a ?anchor= query, into the id-form anchors the API takes: the legacy
// tests are written with labels. A label that names no holder (or several)
// stays as written, so refusals of unknown anchors still show.
func (f *fixture) legacyAnchors(path, body string) (string, string) {
	if f.byID || !strings.Contains(body+path, "anchor") {
		return path, body
	}
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		return path, body
	}
	m, _, err := f.srv.pipeline.Revision(context.Background(), d.HeadID)
	if err != nil {
		return path, body
	}
	byLabel := map[string][]string{}
	for _, h := range holdersOf(m) {
		if _, ok := h.it.(*model.FreeComment); ok {
			continue
		}
		a := h.anchorOf()
		byLabel[h.label] = append(byLabel[h.label], a)
	}
	conv := func(label string) string {
		if as := byLabel[label]; len(as) == 1 {
			return as[0]
		}
		return label
	}
	body = anchorBodyRe.ReplaceAllStringFunc(body, func(s string) string {
		g := anchorBodyRe.FindStringSubmatch(s)
		var label string
		if json.Unmarshal([]byte(g[1]), &label) != nil || conv(label) == label {
			return s
		}
		b, _ := json.Marshal(conv(label))
		return `"anchor":` + string(b)
	})
	path = anchorQueryRe.ReplaceAllStringFunc(path, func(s string) string {
		g := anchorQueryRe.FindStringSubmatch(s)
		label, err := url.QueryUnescape(g[2])
		if err != nil || conv(label) == label {
			return s
		}
		return g[1] + url.QueryEscape(conv(label))
	})
	return path, body
}
