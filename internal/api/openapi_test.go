package api

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/profile"
)

// TestOpenAPIMatchesRoutes fails when a registered route is missing from the
// OpenAPI description or the description names a route that is not registered.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	ns10, _ := profile.Lookup("ns10")
	s := NewServer(Config{Profile: ns10}, nil, nil, slog.New(slog.DiscardHandler))
	s.RegisterRead()
	s.RegisterGlobal()
	s.RegisterReservations()
	s.RegisterSubnets()
	s.RegisterSharedNetworks()
	s.RegisterGroups()
	s.RegisterClasses()
	s.RegisterFailoverPeers()
	s.RegisterOptionDefs()
	s.RegisterCatalogue()
	s.RegisterImpact()
	s.RegisterKeysZones()
	s.RegisterComments()
	s.RegisterBlocks()
	s.RegisterBatch()
	s.RegisterProfile()
	s.RegisterDeployments(nil)
	s.RegisterPreserved()
	s.RegisterLeases()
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

	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Fatalf("openapi = %q", doc.OpenAPI)
	}
	var spec []string
	for p, ops := range doc.Paths {
		for m := range ops {
			spec = append(spec, strings.ToUpper(m)+" "+p)
		}
	}
	routes := s.Routes()
	for _, r := range routes {
		if !slices.Contains(spec, r) {
			t.Errorf("route %q missing from the spec", r)
		}
	}
	for _, r := range spec {
		if !slices.Contains(routes, r) {
			t.Errorf("spec names unregistered route %q", r)
		}
	}
}

// TestOpenAPIListSchemasMatchResponses fetches every collection route and
// checks that the single property of its spec'd list schema is the key the
// handler answers with, holding an array.
func TestOpenAPIListSchemasMatchResponses(t *testing.T) {
	f, _ := hostFixture(t, regionSrc)
	f.srv.RegisterSubnets()
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	f.srv.RegisterClasses()
	f.srv.RegisterFailoverPeers()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterCatalogue()
	f.srv.RegisterImpact()
	f.srv.RegisterKeysZones()
	f.srv.RegisterComments()
	f.srv.RegisterBlocks()
	f.srv.RegisterDeployments(nil)
	f.srv.RegisterPreserved()
	f.srv.RegisterLeases()
	f.srv.RegisterExport()
	f.srv.RegisterDhcpEvents()
	f.srv.RegisterHistory()
	f.srv.RegisterDNS()
	f.srv.RegisterWatches()
	f.srv.RegisterLifecycle()
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema struct {
						Ref string `json:"$ref"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Type       string                     `json:"type"`
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	n := 0
	for path, ops := range doc.Paths {
		get, ok := ops["get"]
		if !ok || strings.Contains(path, "{") {
			continue
		}
		ref := get.Responses["200"].Content["application/json"].Schema.Ref
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		if !strings.HasSuffix(name, "List") {
			continue
		}
		sch := doc.Components.Schemas[name]
		w := f.do("GET", path, f.authHdr(), "")
		var got map[string]json.RawMessage
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
			continue
		}
		n++
		// A paged list (leg 17a) adds a page object beside its one array.
		_, paged := sch.Properties["page"]
		if sch.Type != "object" || len(sch.Properties) != 1+btoi(paged) {
			t.Errorf("%s: schema %s is not a one-property object", path, name)
		}
		for k := range sch.Properties {
			if k == "page" {
				if _, ok := got[k]; !ok {
					t.Errorf("%s: response has no page: %s", path, w.Body.String())
				}
				continue
			}
			if v, ok := got[k]; !ok || !strings.HasPrefix(string(v), "[") {
				t.Errorf("%s: response has no array %q: %s", path, k, w.Body.String())
			}
		}
	}
	if n < 8 {
		t.Errorf("only %d list routes checked", n)
	}
	// the nested pool list
	w := f.do("GET", f.at(t, "/v1/pools?subnet={subnet:192.0.2.0_24}"), f.authHdr(), "")
	var pl struct{ Pools []any }
	if json.Unmarshal(w.Body.Bytes(), &pl) != nil || len(pl.Pools) != 1 {
		t.Errorf("pools: %d %s", w.Code, w.Body.String())
	}
}

// TestOpenAPIWriteResponses checks that every write operation of the route
// table documents the answers every write can give: 412 and 428 (If-Match)
// and 422 (an L3 refusal, or a result that does not re-import or moves a
// comment); and that one whose path names an existing resource documents
// 404 (a PUT of an option needs only its scope to exist).
func TestOpenAPIWriteResponses(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]json.RawMessage `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	for _, r := range writeRoutes {
		op, ok := doc.Paths[r.pattern][strings.ToLower(r.method)]
		if !ok {
			t.Errorf("%s %s missing from the spec", r.method, r.pattern)
			continue
		}
		want := []string{"412", "422", "428"}
		scoped := strings.Contains(strings.TrimSuffix(r.pattern, "/options/{name}"), "{")
		if scoped || strings.HasSuffix(r.pattern, "}") && r.method != "PUT" {
			want = append(want, "404")
		}
		for _, code := range want {
			if _, ok := op.Responses[code]; !ok {
				t.Errorf("%s %s documents no %s", r.method, r.pattern, code)
			}
		}
	}
}

// Both batch answers document results through the one BatchResult schema.
func TestOpenAPIBatchResults(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Items struct {
						Ref string `json:"$ref"`
					} `json:"items"`
				} `json:"properties"`
				Required []string `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Batch", "BatchDryRun"} {
		if got := doc.Components.Schemas[n].Properties["results"].Items.Ref; got != "#/components/schemas/BatchResult" {
			t.Errorf("%s results items ref %q", n, got)
		}
	}
	for k, want := range map[string]string{"effects": "Effect", "warnings": "Finding", "pre_existing": "Finding"} {
		if got := doc.Components.Schemas["BatchDryRun"].Properties[k].Items.Ref; got != "#/components/schemas/"+want {
			t.Errorf("BatchDryRun %s items ref %q, want %s", k, got, want)
		}
	}
	if r := doc.Components.Schemas["BatchResult"].Required; len(r) != 3 {
		t.Errorf("BatchResult required %v", r)
	}
}

// TestOpenAPIDraftSchemaMatchesResponse: every top-level key GET /v1/draft
// answers is a property of the Draft schema, and all are required.
func TestOpenAPIDraftSchemaMatchesResponse(t *testing.T) {
	f, _ := hostFixture(t, regionSrc)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string                   `json:"required"`
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	sch := doc.Components.Schemas["Draft"]
	w := f.do("GET", "/v1/draft", f.authHdr(), "")
	var got map[string]json.RawMessage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("draft: %d %s", w.Code, w.Body.String())
	}
	for k := range got {
		if _, ok := sch.Properties[k]; !ok {
			t.Errorf("Draft schema lacks property %q", k)
		}
		if !slices.Contains(sch.Required, k) {
			t.Errorf("Draft schema does not require %q", k)
		}
	}
}

// TestOpenAPIDiffSchemaMatchesResponse: the keys GET /v1/draft/diff answers
// are exactly the Diff schema's properties, and all are required.
func TestOpenAPIDiffSchemaMatchesResponse(t *testing.T) {
	f, _ := hostFixture(t, regionSrc)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string                   `json:"required"`
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	sch := doc.Components.Schemas["Diff"]
	w := f.do("GET", "/v1/draft/diff", f.authHdr(), "")
	var got map[string]json.RawMessage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("diff: %d %s", w.Code, w.Body.String())
	}
	for k := range got {
		if _, ok := sch.Properties[k]; !ok {
			t.Errorf("Diff schema lacks property %q", k)
		}
		if !slices.Contains(sch.Required, k) {
			t.Errorf("Diff schema does not require %q", k)
		}
	}
	for k := range sch.Properties {
		if _, ok := got[k]; !ok {
			t.Errorf("Diff schema documents %q, the API does not answer it", k)
		}
	}
}

// TestOpenAPIReconcileSchemaMatchesResponse: every key POST /v1/reconcile
// answers (a recorded 201) is a property of Draft or of the ReconcileResult extension.
func TestOpenAPIReconcileSchemaMatchesResponse(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	d.setLive(t, d.liveNow(t)+reconHost)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
				AllOf      []struct {
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"allOf"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	sch := doc.Components.Schemas["ReconcileResult"]
	w := d.reconcile(tag)
	var got map[string]json.RawMessage
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("reconcile: %d %s", w.Code, w.Body.String())
	}
	for k := range got {
		_, inDraft := doc.Components.Schemas["Draft"].Properties[k]
		inExt := false
		for _, a := range sch.AllOf {
			if _, ok := a.Properties[k]; ok {
				inExt = true
			}
		}
		if !inDraft && !inExt {
			t.Errorf("ReconcileResult/Draft lack property %q", k)
		}
	}
}

// TestOpenAPIWriteResultFields checks that the success answer of every write
// route documents the fields writeResult adds to every accepted write: etag,
// changed, effects, warnings and pre_existing (through $ref and allOf).
func TestOpenAPIWriteResultFields(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema json.RawMessage `json:"schema"`
				} `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	var props func(raw json.RawMessage, into map[string]bool)
	props = func(raw json.RawMessage, into map[string]bool) {
		var s struct {
			Ref        string                     `json:"$ref"`
			AllOf      []json.RawMessage          `json:"allOf"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if json.Unmarshal(raw, &s) != nil {
			return
		}
		if s.Ref != "" {
			props(doc.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")], into)
		}
		for _, a := range s.AllOf {
			props(a, into)
		}
		for k := range s.Properties {
			into[k] = true
		}
	}
	for _, r := range writeRoutes {
		op, ok := doc.Paths[r.pattern][strings.ToLower(r.method)]
		if !ok {
			continue // TestOpenAPIWriteResponses reports it
		}
		found := false
		for _, code := range []string{"200", "201"} {
			resp, ok := op.Responses[code]
			if !ok {
				continue
			}
			found = true
			got := map[string]bool{}
			props(resp.Content["application/json"].Schema, got)
			for _, f := range []string{"etag", "changed", "effects", "warnings", "pre_existing"} {
				if !got[f] {
					t.Errorf("%s %s %s: schema lacks %q", r.method, r.pattern, code, f)
				}
			}
		}
		if !found {
			t.Errorf("%s %s documents no 200 or 201", r.method, r.pattern)
		}
	}
}

// TestOpenAPIBatchSchemaMatchesResponse: the top-level keys of a real batch
// answer and of a dry-run answer are exactly the properties their documented
// schemas carry (allOf and $ref resolved).
func TestOpenAPIBatchSchemaMatchesResponse(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Content map[string]struct {
					Schema json.RawMessage `json:"schema"`
				} `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	var props func(raw json.RawMessage, into map[string]bool)
	props = func(raw json.RawMessage, into map[string]bool) {
		var s struct {
			Ref        string                     `json:"$ref"`
			AllOf      []json.RawMessage          `json:"allOf"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if json.Unmarshal(raw, &s) != nil {
			return
		}
		if s.Ref != "" {
			props(doc.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")], into)
		}
		for _, a := range s.AllOf {
			props(a, into)
		}
		for k := range s.Properties {
			into[k] = true
		}
	}
	var oneOf struct {
		OneOf []json.RawMessage `json:"oneOf"`
	}
	raw := doc.Paths["/v1/draft/batch"]["post"].Responses["200"].Content["application/json"].Schema
	if err := json.Unmarshal(raw, &oneOf); err != nil || len(oneOf.OneOf) != 2 {
		t.Fatalf("batch 200 schema is not a two-way oneOf: %s", raw)
	}
	d := newDepFixture(t)
	check := func(name, body string, schema json.RawMessage) {
		var got map[string]json.RawMessage
		if json.Unmarshal([]byte(body), &got) != nil {
			t.Fatalf("%s: not JSON: %s", name, body)
		}
		want := map[string]bool{}
		props(schema, want)
		for k := range got {
			if !want[k] {
				t.Errorf("%s: schema lacks property %q", name, k)
			}
		}
		for k := range want {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: schema documents %q, the API does not answer it", name, k)
			}
		}
	}
	code, _, raw2, _ := d.dry(dryOps, d.tag)
	if code != 200 {
		t.Fatalf("dry run: %d %s", code, raw2)
	}
	check("dry run", raw2, oneOf.OneOf[1])
	// Sent twice with one key: the repeated answer has every property, the
	// first one all but "repeated".
	send := func() string {
		w := d.do("POST", "/v1/draft/batch", d.authHdr(), dryOps, "If-Match", d.tag, "Idempotency-Key", "schema")
		if w.Code != 200 {
			t.Fatalf("batch: %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	first := send()
	if strings.Contains(first, `"repeated"`) {
		t.Errorf("a first answer says repeated: %s", first)
	}
	check("batch", `{"repeated":true,`+strings.TrimPrefix(first, "{"), oneOf.OneOf[0])
	check("repeated batch", send(), oneOf.OneOf[0])
}

// Every write route declares the If-Match header parameter (on the operation
// or its path item, directly or by $ref).
func TestOpenAPIWritesDeclareIfMatch(t *testing.T) {
	type param struct {
		Name string `json:"name"`
		In   string `json:"in"`
		Ref  string `json:"$ref"`
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
		Comps struct {
			Parameters map[string]param `json:"parameters"`
		} `json:"components"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	has := func(raw json.RawMessage) bool {
		var ps []param
		if json.Unmarshal(raw, &ps) != nil {
			return false
		}
		for _, p := range ps {
			if p.Ref != "" {
				p = doc.Comps.Parameters[strings.TrimPrefix(p.Ref, "#/components/parameters/")]
			}
			if p.In == "header" && p.Name == "If-Match" {
				return true
			}
		}
		return false
	}
	for _, r := range writeRoutes {
		item := doc.Paths[r.pattern]
		var op struct {
			Parameters json.RawMessage `json:"parameters"`
		}
		if err := json.Unmarshal(item[strings.ToLower(r.method)], &op); err != nil {
			t.Errorf("%s %s: %v", r.method, r.pattern, err)
			continue
		}
		if !has(op.Parameters) && !has(item["parameters"]) {
			t.Errorf("%s %s does not declare the If-Match header", r.method, r.pattern)
		}
	}
}

// TestOpenAPIEventsNamesDhcpEvents: the /v1/events description lists every
// event name the hub publishes.
func TestOpenAPIEventsNamesDhcpEvents(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Summary string `json:"summary"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	sum := doc.Paths["/v1/events"]["get"].Summary
	for _, n := range []string{"drift", "dhcpd", "dhcp-event", "dhcpd-gate", "session-ended"} {
		if !strings.Contains(sum, "`"+n+"`") {
			t.Errorf("/v1/events description does not name %q: %s", n, sum)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
