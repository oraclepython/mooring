package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/logsub"
	"github.com/oraclepython/mooring/internal/profile"
	"github.com/oraclepython/mooring/internal/store"
)

// schemaSkips lists the GET routes the answers test cannot check, each with
// its reason.
var schemaSkips = map[string]string{}

// schemaGaps lists known violations as "path: message" with the reason. An
// entry that no answer produces any more fails the test.
var schemaGaps = map[string]string{}

// answerDoc decodes the spec for checkSchema.
func answerDoc(t *testing.T) map[string]any {
	t.Helper()
	doc, ok := decodeNumbers(t, string(openAPISpec)).(map[string]any)
	if !ok {
		t.Fatal("spec is not an object")
	}
	return doc
}

// opSchema is the schema of the application/json body of an answer to
// method on pattern with status code, or nil.
func opSchema(doc map[string]any, pattern, method, code string) any {
	cur := any(doc)
	for _, k := range []string{"paths", pattern, method, "responses", code, "content", "application/json", "schema"} {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[k]
	}
	return cur
}

// firstID is the id of the first item of the first array of the list answer
// at path, "" when there is none.
func (f *fixture) firstID(t *testing.T, path string) string {
	t.Helper()
	w := f.do("GET", path, f.authHdr(), "")
	if w.Code != 200 {
		return ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(w.Body.Bytes(), &m) != nil {
		return ""
	}
	for _, raw := range m {
		var items []map[string]any
		if json.Unmarshal(raw, &items) == nil && len(items) > 0 {
			if id, ok := items[0]["id"].(string); ok {
				return id
			}
		}
	}
	return ""
}

// answerFixture is a fixture with every route registered and data behind
// every list: a lease, a history entry, a watch, a DHCP event, a deployment.
func answerFixture(t *testing.T) (*leaseFx, string) {
	t.Helper()
	f := newLeaseFx(t)
	ns10, _ := profile.Lookup("ns10")
	f.srv.cfg.Profile = ns10
	s := f.srv
	s.RegisterPreserved()
	s.RegisterGroups()
	s.RegisterSharedNetworks()
	s.RegisterClasses()
	s.RegisterFailoverPeers()
	s.RegisterCatalogue()
	s.RegisterImpact()
	s.RegisterBlocks()
	s.RegisterProfile()
	s.RegisterExport()
	s.RegisterDhcpEvents()
	s.RegisterHistory()
	s.RegisterDNS()
	s.RegisterLifecycleSettings()
	s.RegisterMooringSettings()
	s.RegisterWatches()
	s.RegisterLifecycle()
	s.RegisterSession()
	s.RegisterOpenAPI()

	now := time.Now().UTC().Truncate(time.Second)
	s.cfg.HelperSocket = helperSock(t, true, true, now.Add(-time.Minute))
	lease := fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01")
	body(t, f.put(snapBody(t, now.Add(-time.Minute), false, nil, lease)), 200)
	f.putHistory(t, store.HistoryEntry{ID: "h1", Cause: "deploy", By: "manual", Entity: "subnet", Name: "n", Action: "created", Time: now})
	f.putEvent(t, store.DhcpEvent{ID: "e1", Seq: 1, Type: "dhcpack", Time: now, IP: "192.168.30.200", MAC: "02:00:00:00:00:77", Line: "x"})
	if hid := f.firstID(t, "/v1/reservations"); hid != "" {
		body(t, f.do("POST", "/v1/watches", f.authHdr(), `{"type":"dhcpack","target_kind":"host","target":"`+hid+`"}`), 201)
	}
	body(t, f.deploy(f.tag), 201)
	body(t, f.keep("answers"), 201)
	d, err := s.store.Draft(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqliteOf(f.fixture).CommitOperation(t.Context(), time.Time{}, d.HeadID, store.Revision{}, nil,
		store.Operation{ID: "answers", Kind: store.OperationBatch, Status: store.OperationDone, Result: []byte(`{"etag":"\"x\"","changed":true,"effects":[],"warnings":[],"pre_existing":[],"results":[]}`), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	ev := collectEvents(t, f.depFixture)
	rm := body(t, f.do("POST", "/v1/dhcpd/restart", f.authHdr(), "", "Prefer", "respond-async"), 202)
	restartID, _ := rm["id"].(string)
	ev.until(t) // the restart has finished
	// One row each in lists that are otherwise empty, to exercise their items:
	// another lease has taken the first one's place, a notification, a DDNS failure.
	body(t, f.put(snapBody(t, now, false, nil, fl("192.168.30.101", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:02"))), 200)
	s.Notify(t.Context(), "host-stale", "warning", "t", "host=h", map[string]any{"k": "v"})
	f.h.DDNSLines = []helperproto.LogLine{{Time: at(time.Now(), 0), Line: "Unable to add forward map from a.example. to 10.0.0.2: timed out"}}
	f.srv.SetDNS(&statusDNS{st: dnsrec.Status{Zones: []dnsrec.ZoneStatus{{Name: "example.org.", Server: "192.0.2.1", Mode: "transfer", Updates: "conditional", LastCheck: now}}, LastSweep: now}})
	t0 := now.Add(-time.Hour)
	f.putFinding(t, "dns-finding=0190a000-0000-7000-8000-000000000001", "example.org.", "unattributed", t0, nil)
	f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{{{ID: "a", Operation: "a", Kind: durable.KindChangeSet, Status: "SUSPENDED", Started: t0}}}})
	sub := &logsub.Subscriber{}
	sub.Feed(dhcpevent.LogLine{Time: now, Line: "DHCPACK on 192.0.2.5"})
	s.SetLogSource(sub)
	return f, restartID
}

// richSrc has one of every family: a class with a subclass, a failover peer,
// a shared network, groups, keys, zones, an option space and a host.
const richSrc = famSrc + "key \"TSIG\" {\n\talgorithm hmac-sha256;\n\tsecret " + fakeSecretA + ";\n}\n" +
	"key \"other\" {\n\talgorithm hmac-sha256;\n\tsecret " + fakeSecretB + ";\n}\n" +
	"zone example.com. {\n\tprimary 127.0.0.1;\n\tkey \"tsig\";\n}\n" +
	"option space corp code width 2;\noption corp.foo code 1 = text;\n"

// blockIDs name the blocks a fixture holds: an if with an elsif and an else,
// and a switch with cases and a default.
type blockIDs struct{ ifID, switchID, restartID string }

func richFixture(t *testing.T) (*fixture, blockIDs) {
	t.Helper()
	f, tag := subnetFixture(t, richSrc)
	ns10, _ := profile.Lookup("ns10")
	f.srv.cfg.Profile = ns10
	s := f.srv
	s.RegisterSharedNetworks()
	s.RegisterPreserved()
	s.RegisterGroups()
	s.RegisterClasses()
	s.RegisterFailoverPeers()
	s.RegisterOptionDefs()
	s.RegisterKeysZones()
	s.RegisterBlocks()
	s.RegisterProfile()
	var ids blockIDs
	code, m, tag := f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"if","expr":{"op":"=","left":{"option":"host-name"},"right":{"string":"a"}},
		"body":[{"text":"default-lease-time 600"}],
		"elsifs":[{"expr":{"text":"option host-name = \"b\""},"body":[{"text":"max-lease-time 1"}]}],
		"else":{"body":[{"text":"max-lease-time 3"}]}}`)
	if code != 201 {
		t.Fatalf("if block: %d %v", code, m)
	}
	ids.ifID, _ = m["id"].(string)
	code, m, _ = f.bwrite(t, "POST", "/v1/global/blocks", tag, `{"kind":"switch","expr":{"option":"host-name"},
		"cases":[{"value":{"string":"a"},"body":[{"text":"set v = \"1\""},{"text":"break"}]}],
		"default":{"body":[{"text":"set v = \"3\""}]}}`)
	if code != 201 {
		t.Fatalf("switch block: %d %v", code, m)
	}
	ids.switchID, _ = m["id"].(string)
	return f, ids
}

// answerPath fills the placeholders of a GET pattern, "" when it cannot.
func (f *fixture) answerPath(t *testing.T, pattern string, blocks blockIDs) string {
	t.Helper()
	p := pattern
	if strings.Contains(p, "{id}") {
		var id string
		switch {
		case strings.HasPrefix(p, "/v1/blocks/{id}/elsif/"), strings.HasPrefix(p, "/v1/blocks/{id}/else"):
			id = blocks.ifID
		case strings.HasPrefix(p, "/v1/blocks/{id}/cases/"), strings.HasPrefix(p, "/v1/blocks/{id}/default"):
			id = blocks.switchID
		case strings.HasPrefix(p, "/v1/blocks/"):
			id = blocks.ifID
		case strings.HasPrefix(p, "/v1/profile/subnets/"):
			w := f.do("GET", "/v1/profile/subnets", f.authHdr(), "")
			var m struct{ Subnets map[string]json.RawMessage }
			_ = json.Unmarshal(w.Body.Bytes(), &m)
			for k := range m.Subnets {
				id = k
			}
		case strings.HasPrefix(p, "/v1/dhcpd/restarts/"):
			id = blocks.restartID
		default:
			id = f.firstID(t, strings.TrimSuffix(p[:strings.Index(p, "{id}")], "/"))
		}
		if id == "" {
			return ""
		}
		p = strings.Replace(p, "{id}", url.PathEscape(id), 1)
	}
	return strings.ReplaceAll(p, "{n}", "0")
}

// getsWithJSON is every GET pattern of the spec whose 200 answers JSON.
func getsWithJSON(doc map[string]any) []string {
	var out []string
	paths, _ := doc["paths"].(map[string]any)
	for p, ops := range paths {
		if _, ok := ops.(map[string]any)["get"]; ok && opSchema(doc, p, "get", "200") != nil {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// gapsUsed records which schemaGaps entries an answer produced.
var gapsUsed, reported = map[string]bool{}, map[string]bool{}

// verdict reports the violations of one answer, minus the known gaps.
func verdict(t *testing.T, where string, got []string) {
	t.Helper()
	for _, msg := range got {
		key := where + ": " + msg
		if _, ok := schemaGaps[key]; ok {
			gapsUsed[key] = true
			continue
		}
		if !reported[key] {
			reported[key] = true
			t.Errorf("%s", key)
		}
	}
}

func TestOpenAPIAnswersMatchSchemas(t *testing.T) {
	doc := answerDoc(t)
	clear(gapsUsed)
	clear(reported)
	a, restartID := answerFixture(t)
	b, blocks := richFixture(t)
	blocks.restartID = restartID
	c, ctag := ns10Fixture(t)
	var subs struct {
		Subnets []struct{ ID, Key string }
	}
	if err := json.Unmarshal(c.do("GET", "/v1/subnets", c.authHdr(), "").Body.Bytes(), &subs); err != nil {
		t.Fatal(err)
	}
	for _, sn := range subs.Subnets {
		if sn.Key == "192.168.30.0_24" {
			if w := c.do("PUT", "/v1/profile/subnets/"+sn.ID, c.authHdr(), r30, "If-Match", ctag); w.Code != 200 {
				t.Fatalf("profile range: %d %s", w.Code, w.Body.String())
			}
		}
	}
	covered := map[string]bool{}
	emptyIn := map[string]*emptySeen{}
	for i, f := range []*fixture{a.fixture, b, c} {
		checked := 0
		var notOK []string
		// each id belongs to the store of the fixture that made it
		var ids blockIDs
		switch f {
		case a.fixture:
			ids.restartID = blocks.restartID
		case b:
			ids.ifID, ids.switchID = blocks.ifID, blocks.switchID
		}
		for _, p := range getsWithJSON(doc) {
			if _, skipped := schemaSkips[p]; skipped {
				continue
			}
			path := f.answerPath(t, p, ids)
			if path == "" {
				continue
			}
			w := f.do("GET", path, f.authHdr(), "")
			if w.Code != http.StatusOK && f != a.fixture {
				// a route wired in the other fixture only; a server error is a failure
				notOK = append(notOK, fmt.Sprintf("%s=%d", path, w.Code))
				if w.Code >= 500 {
					t.Errorf("GET %s (fixture %d): %d %s", path, i+1, w.Code, w.Body.String())
				}
				continue
			}
			if w.Code != http.StatusOK {
				t.Errorf("GET %s: %d %s", path, w.Code, w.Body.String())
				continue
			}
			covered[p] = true
			checked++
			verdict(t, "GET "+p, checkSchema(doc, opSchema(doc, p, "get", "200"), decodeNumbers(t, w.Body.String()), p))
			noteEmptyLists(p, w.Body.Bytes(), emptyIn)
		}
		t.Logf("fixture %d: %d GET answers checked; not 200: %v", i+1, checked, notOK)
	}
	for _, p := range getsWithJSON(doc) {
		_, skipped := schemaSkips[p]
		switch {
		case skipped && covered[p]:
			t.Errorf("schemaSkips %q is answered after all: remove the entry", p)
		case !skipped && !covered[p]:
			t.Errorf("GET %s is neither checked nor in schemaSkips", p)
		}
	}
	for p, why := range schemaSkips {
		if !slices.Contains(getsWithJSON(doc), p) {
			t.Errorf("schemaSkips %q (%s) names no JSON GET route", p, why)
		}
	}
	t.Logf("%d GET answers checked", len(covered))
	var thin []string
	for k, in := range emptyIn {
		if in.empty == in.seen {
			thin = append(thin, k)
		}
	}
	slices.Sort(thin)
	t.Logf("list answers empty in every fixture that answered (%d): %v", len(thin), thin)
	for k, why := range schemaGaps {
		if !gapsUsed[k] {
			t.Errorf("schemaGaps %q (%s) is unused", k, why)
		}
	}
}

// TestOpenAPIWriteAnswersMatchSchemas makes one write of each kind and
// checks the answer against the schema of its status.
func TestOpenAPIWriteAnswersMatchSchemas(t *testing.T) {
	doc := answerDoc(t)
	clear(gapsUsed)
	clear(reported)
	f, _ := richFixture(t)
	id := func(list, key string) string {
		t.Helper()
		w := f.do("GET", list, f.authHdr(), "")
		var m map[string][]struct{ ID, Key, Name string }
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		for _, items := range m {
			for _, it := range items {
				if it.Key == key || it.Name == key {
					return it.ID
				}
			}
		}
		t.Fatalf("no %q in %s", key, list)
		return ""
	}
	opt := `{"options":[{"name":"domain-name","op":"option","value":"\"w.example\""}]}`
	steps := []struct {
		method, pattern, path, body string
		code                        int
	}{
		{"PATCH", "/v1/reservations/{id}", "/v1/reservations/" + id("/v1/reservations", "h1"), opt, 200},
		{"PATCH", "/v1/subnets/{id}", "/v1/subnets/" + id("/v1/subnets", "10.0.0.0_24"), opt, 200},
		{"PATCH", "/v1/pools/{id}", "/v1/pools/" + f.firstID(t, "/v1/pools"), `{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}`, 200},
		{"PATCH", "/v1/groups/{id}", "/v1/groups/" + id("/v1/groups", "gn"), `{"options":[{"name":"domain-name","op":"option","value":"\"g.example\""}]}`, 200},
		{"PATCH", "/v1/keys/{id}", "/v1/keys/" + id("/v1/keys", "other"), `{"algorithm":"hmac-sha512"}`, 200},
		{"PATCH", "/v1/zones/{id}", "/v1/zones/" + id("/v1/zones", "example.com."), `{"primary":["127.0.0.9"]}`, 200},
		{"POST", "/v1/reservations", "/v1/reservations", `{"name":"new032","mac":"02:00:00:00:00:aa","fixed_addresses":["10.0.0.32"]}`, 201},
		{"POST", "/v1/draft/batch", "/v1/draft/batch?dry_run=true", dryOps, 200},
	}
	for _, st := range steps {
		w := f.do(st.method, st.path, f.authHdr(), st.body, "If-Match", f.etagNow(t))
		if w.Code != st.code {
			t.Errorf("%s %s: %d %s", st.method, st.path, w.Code, w.Body.String())
			continue
		}
		sc := opSchema(doc, st.pattern, strings.ToLower(st.method), fmt.Sprint(st.code))
		if sc == nil {
			t.Errorf("%s %s documents no JSON %d answer", st.method, st.pattern, st.code)
			continue
		}
		verdict(t, st.method+" "+st.pattern, checkSchema(doc, sc, decodeNumbers(t, w.Body.String()), st.pattern))
	}
	for _, del := range []struct{ pattern, list, key string }{
		{"/v1/reservations/{id}", "/v1/reservations", "new032"},
		{"/v1/groups/{id}", "/v1/groups", "dest"},
	} {
		w := f.do("DELETE", strings.Replace(del.pattern, "{id}", id(del.list, del.key), 1), f.authHdr(), "", "If-Match", f.etagNow(t))
		if w.Code != 200 {
			t.Fatalf("DELETE %s: %d %s", del.pattern, w.Code, w.Body.String())
		}
		sc := opSchema(doc, del.pattern, "delete", "200")
		if sc == nil {
			t.Errorf("DELETE %s documents no JSON 200 answer", del.pattern)
			continue
		}
		verdict(t, "DELETE "+del.pattern, checkSchema(doc, sc, decodeNumbers(t, w.Body.String()), del.pattern))
	}
	for k, why := range schemaGaps {
		if strings.HasPrefix(k, "GET ") {
			continue
		}
		if !gapsUsed[k] {
			t.Errorf("schemaGaps %q (%s) is unused", k, why)
		}
	}
}

// emptySeen counts, for one list property of one route, the fixtures that
// answered and those whose array was empty.
type emptySeen struct{ seen, empty int }

// noteEmptyLists records every top-level array property of a JSON answer, so a
// list that no fixture fills (its item schema never exercised) shows in -v.
func noteEmptyLists(route string, body []byte, into map[string]*emptySeen) {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return
	}
	for prop, v := range m {
		arr, ok := v.([]any)
		if !ok {
			continue
		}
		k := route + " ." + prop
		if into[k] == nil {
			into[k] = &emptySeen{}
		}
		into[k].seen++
		if len(arr) == 0 {
			into[k].empty++
		}
	}
}
