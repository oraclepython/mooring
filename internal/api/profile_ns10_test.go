package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/profile"
	_ "github.com/oraclepython/mooring/internal/profile/ns10"
	"github.com/oraclepython/mooring/internal/store"
)

const ns10Src = `option domain-name-servers 192.168.10.6;
subnet 192.168.10.0 netmask 255.255.255.0 { option routers 192.168.10.1; }
subnet 192.168.30.0 netmask 255.255.255.0 { option routers 192.168.30.1; pool { range 192.168.30.151 192.168.30.253; } }
subnet 192.168.40.0 netmask 255.255.255.0 { option routers 192.168.40.1; }
host p { hardware ethernet 02:00:00:00:00:41; fixed-address 192.168.30.41; }
host pads { option dhcp-client-identifier "\000pads"; fixed-address 192.168.30.42; option domain-name-servers 192.168.10.10; }
host t1 { hardware ethernet 02:00:00:00:01:01; fixed-address 192.168.40.101; }
host t2 { hardware ethernet 02:00:00:00:01:03; fixed-address 192.168.40.103; }
`

const (
	r30 = `{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.20-192.168.30.150"}`
	r40 = `{"static_range":"192.168.40.2-192.168.40.19","reservation_range":"192.168.40.20-192.168.40.150"}`
)

// ns10Fixture imports ns10Src into a server built through NewServer with
// the ns10 profile.
func ns10Fixture(t *testing.T) (*fixture, string) {
	t.Helper()
	return ns10FixtureSrc(t, ns10Src)
}

// ns10FixtureSrc is ns10Fixture over another source.
func ns10FixtureSrc(t *testing.T, src string) (*fixture, string) {
	t.Helper()
	p, ok := profile.Lookup("ns10")
	if !ok {
		t.Fatal("ns10 not registered")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	id, tok, err := st.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rec := &auditRecorder{Store: st}
	logs := &bytes.Buffer{}
	s := NewServer(Config{Profile: p}, rec, &draft.Pipeline{Store: rec, Profile: p}, slog.New(slog.NewJSONHandler(logs, nil)))
	f := &fixture{srv: s, audit: rec, logs: logs, token: tok, tokID: id}
	s.RegisterRead()
	s.RegisterGlobal()
	s.RegisterReservations()
	s.RegisterSubnets()
	s.RegisterBatch()
	s.RegisterProfile()
	if w := f.do("POST", "/v1/import", f.authHdr(), src, "Content-Type", "text/plain"); w.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	return f, f.etagNow(t)
}

func (f *fixture) jsonOf(t *testing.T, method, path, body, tag string) (int, map[string]any, string) {
	t.Helper()
	var hdr []string
	if tag != "" {
		hdr = []string{"If-Match", tag}
	}
	w := f.do(method, path, f.authHdr(), body, hdr...)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m, w.Body.String()
}

func hasEffect(m map[string]any, subject, key, kind string) bool {
	es, _ := m["effects"].([]any)
	for _, e := range es {
		em, _ := e.(map[string]any)
		if em["subject"] == subject && em["key"] == key && em["kind"] == kind {
			return true
		}
	}
	return false
}

func hasWarning(m map[string]any, check string) bool {
	ws, _ := m["warnings"].([]any)
	for _, w := range ws {
		wm, _ := w.(map[string]any)
		if wm["check"] == check {
			return true
		}
	}
	return false
}

func TestNS10RangesPutGet(t *testing.T) {
	f, tag := ns10Fixture(t)
	code, m, body := f.jsonOf(t, "PUT", f.at(t, "/v1/profile/subnets/{subnet:192.168.30.0_24}"), r30, tag)
	if code != 200 {
		t.Fatalf("PUT: %d %s", code, body)
	}
	tag2 := f.etagNow(t)
	if tag2 == tag || m["changed"] != true || !hasEffect(m, "subnet 192.168.30.0/24", "reservation_range", "added") {
		t.Fatalf("PUT answer: %s", body)
	}
	subs, _ := f.subnetIDs()
	id := subs["192.168.30.0_24"]
	for _, k := range []string{"{subnet:192.168.30.0_24}", id} {
		code, g, body := f.jsonOf(t, "GET", f.at(t, "/v1/profile/subnets/"+k), "", "")
		if code != 200 || g["subnet"] != id || g["subnet_label"] != "192.168.30.0_24" || g["static_range"] != "192.168.30.2-192.168.30.19" || g["reservation_range"] != "192.168.30.20-192.168.30.150" {
			t.Errorf("GET %s: %d %s", k, code, body)
		}
	}
	code, l, body := f.jsonOf(t, "GET", "/v1/profile/subnets", "", "")
	sn, _ := l["subnets"].(map[string]any)
	if e, ok := sn[id].(map[string]any); code != 200 || !ok || e["subnet_label"] != "192.168.30.0_24" || sn["192.168.30.0_24"] != nil {
		t.Errorf("list: %d %s", code, body)
	}
	code, m, body = f.jsonOf(t, "PUT", f.at(t, "/v1/profile/subnets/{subnet:192.168.30.0_24}"), r30, tag2)
	if code != 200 || m["changed"] != false {
		t.Errorf("repeat PUT: %d %s", code, body)
	}
	_, d, body := f.jsonOf(t, "GET", "/v1/draft", "", "")
	if !hasEffect(d, "subnet 192.168.30.0/24", "static_range", "added") {
		t.Errorf("draft effects: %s", body)
	}
}

func TestNS10PutErrors(t *testing.T) {
	f, tag := ns10Fixture(t)
	for _, c := range []struct {
		path, body string
		code       int
		want       string
	}{
		{"/v1/profile/subnets/bogus", r30, 400, "invalid_id"},
		{"/v1/profile/subnets/" + model.NewID(model.KindHost), r30, 400, "wrong_kind"},
		{"/v1/profile/subnets/{subnet:192.168.30.0_24}", `{"reservation_range":"x"}`, 400, "invalid_range"},
		{"/v1/profile/subnets/{subnet:192.168.30.0_24}", `{"nope":"x"}`, 400, "invalid_body"},
		{"/v1/profile/subnets/" + model.NewID(model.KindSubnet), r30, 404, "not_found"},
	} {
		code, _, body := f.jsonOf(t, "PUT", f.at(t, c.path), c.body, tag)
		if code != c.code || problemCode(t, body) != c.want {
			t.Errorf("PUT %s %s: %d %s; want %d %s", c.path, c.body, code, body, c.code, c.want)
		}
	}
	code, _, body := f.jsonOf(t, "GET", f.at(t, "/v1/profile/subnets/{subnet:192.168.30.0_24}"), "", "")
	if code != 404 || problemCode(t, body) != "not_found" {
		t.Errorf("GET without entry: %d %s", code, body)
	}
	code, _, body = f.jsonOf(t, "GET", "/v1/profile/subnets/bogus", "", "")
	if code != 400 || problemCode(t, body) != "invalid_id" || !strings.Contains(body, "not an entity id: ") {
		t.Errorf("GET bad key: %d %s", code, body)
	}
	code, _, body = f.jsonOf(t, "GET", "/v1/profile/subnets/"+model.NewID(model.KindPool), "", "")
	if code != 400 || problemCode(t, body) != "wrong_kind" || !strings.Contains(body, "this path takes a subnet id, not a pool id") {
		t.Errorf("GET wrong kind: %d %s", code, body)
	}
	code, _, body = f.jsonOf(t, "DELETE", f.at(t, "/v1/profile/subnets/{subnet:192.168.30.0_24}"), "", tag)
	if code != 404 || problemCode(t, body) != "not_found" {
		t.Errorf("DELETE without entry: %d %s", code, body)
	}
	f.unchanged(t, tag)
}

const resv160 = `{"name":"h","mac":"02:00:00:00:01:60","fixed_addresses":["192.168.30.160"]}`

func TestNS10C2Refusal(t *testing.T) {
	f, tag := ns10Fixture(t)
	if code, _, body := f.jsonOf(t, "PUT", f.at(t, "/v1/profile/subnets/{subnet:192.168.30.0_24}"), r30, tag); code != 200 {
		t.Fatal(code, body)
	}
	tag = f.etagNow(t)
	code, _, body := f.jsonOf(t, "POST", "/v1/reservations", resv160, tag)
	var p struct {
		Findings []struct{ Check, Subject string }
	}
	_ = json.Unmarshal([]byte(body), &p)
	// The API view carries no finding ID; the subject is the host.
	if code != 422 || len(p.Findings) == 0 || p.Findings[0].Check != "ns10-C2" || p.Findings[0].Subject != "Global/Host(h)#0" {
		t.Fatalf("POST: %d %s", code, body)
	}
	f.unchanged(t, tag)
	// An unrelated write is still accepted after the refusal.
	if code, _, body := f.jsonOf(t, "PUT", "/v1/global/options/domain-name", `{"value":"\"x.example\""}`, tag); code != 200 {
		t.Errorf("unrelated write: %d %s", code, body)
	}
}

func TestNS10RangeShrinkRefused(t *testing.T) {
	f, tag := ns10Fixture(t)
	code, _, body := f.jsonOf(t, "PUT", f.at(t, "/v1/profile/subnets/{subnet:192.168.40.0_24}"), `{"reservation_range":"192.168.40.20-192.168.40.100"}`, tag)
	var p struct {
		Findings []struct{ Check, Subject string }
	}
	_ = json.Unmarshal([]byte(body), &p)
	var subj []string
	for _, x := range p.Findings {
		if x.Check == "ns10-C2" {
			subj = append(subj, x.Subject)
		}
	}
	// The API view carries no finding ID or kind; the subjects are t1, t2.
	if code != 422 || len(subj) != 2 || subj[0] != "Global/Host(t1)#0" || subj[1] != "Global/Host(t2)#0" {
		t.Fatalf("PUT: %d %v %s", code, subj, body)
	}
	f.unchanged(t, tag)
}

func TestNS10SubnetDeleteNeedsRanges(t *testing.T) {
	f, tag := ns10Fixture(t)
	if code, _, body := f.jsonOf(t, "PUT", f.at(t, "/v1/profile/subnets/{subnet:192.168.40.0_24}"), r40, tag); code != 200 {
		t.Fatal(code, body)
	}
	tag = f.etagNow(t)
	for _, h := range []string{"t1", "t2"} {
		if code, _, body := f.jsonOf(t, "DELETE", f.at(t, "/v1/reservations/{host:"+h+"}"), "", tag); code != 200 {
			t.Fatalf("delete %s: %d %s", h, code, body)
		}
		tag = f.etagNow(t)
	}
	code, _, body := f.jsonOf(t, "DELETE", f.at(t, "/v1/subnets/{subnet:192.168.40.0_24}"), "", tag)
	if code != 422 || !strings.Contains(body, "ns10-orphan") {
		t.Fatalf("DELETE subnet alone: %d %s", code, body)
	}
	code, _, body = f.batch2(t, tag, f.at(t, `[
		{"method":"DELETE","path":"/v1/profile/subnets/{subnet:192.168.40.0_24}"},
		{"method":"DELETE","path":"/v1/subnets/{subnet:192.168.40.0_24}"}]`))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
}

func (f *fixture) batch2(t *testing.T, tag, ops string) (int, map[string]any, string) {
	t.Helper()
	c, m, b := f.batch(t, tag, ops)
	return c, m, string(b)
}

func TestNS10NoPairWarnings(t *testing.T) {
	none := func(m map[string]any) bool {
		for _, id := range []string{"ns10-pair", "ns10-twin-alone", "ns10-dns"} {
			if hasWarning(m, id) {
				return false
			}
		}
		return true
	}
	f, tag := ns10Fixture(t)
	code, m, body := f.jsonOf(t, "DELETE", f.at(t, "/v1/reservations/{host:p}"), "", tag)
	if code != 200 || !none(m) {
		t.Fatalf("delete p: %d %s", code, body)
	}
	f, tag = ns10Fixture(t)
	code, m, body = f.jsonOf(t, "DELETE", f.at(t, "/v1/reservations/{host:pads}/options/domain-name-servers"), "", tag)
	if code != 200 || !none(m) {
		t.Fatalf("remove dns: %d %s", code, body)
	}
}

func TestNS10Batch400(t *testing.T) {
	f, tag := ns10Fixture(t)
	code, _, body := f.batch2(t, tag, f.at(t, `[
		{"method":"PUT","path":"/v1/profile/subnets/{subnet:192.168.30.0_24}","body":{"static_range":"nope"}}]`))
	if code != 400 || problemCode(t, body) != "invalid_range" || !strings.Contains(body, "operations[0]") {
		t.Fatalf("batch: %d %s", code, body)
	}
}

func TestNS10OpenAPI(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct{ Description string }
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	for _, o := range []struct{ path, method string }{
		{"/v1/profile/subnets", "get"}, {"/v1/profile/subnets/{id}", "get"},
		{"/v1/profile/subnets/{id}", "put"}, {"/v1/profile/subnets/{id}", "delete"},
	} {
		if d := doc.Paths[o.path][o.method].Description; !strings.Contains(d, "MOORING_PROFILE=ns10") {
			t.Errorf("%s %s: description %q", o.method, o.path, d)
		}
	}
}

// A reservation without a fixed address is valid; the profile must not
// turn it into a 500 (#15).
func TestNS10UnplacedReservation(t *testing.T) {
	f, tag := ns10Fixture(t)
	code, _, body := f.jsonOf(t, "POST", "/v1/reservations", `{"name":"examplehost","mac":"02:00:00:00:00:01"}`, tag)
	if code != 201 {
		t.Fatalf("POST: %d %s", code, body)
	}
	f, tag = ns10Fixture(t)
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(),
		`{"operations":[{"method":"POST","path":"/v1/reservations","body":{"name":"examplehost","mac":"02:00:00:00:00:01"}}]}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("batch: %d %s", w.Code, w.Body)
	}
}

// TestNS10KeyConflictDroppedByWrite: profile data holding an old-key entry
// that differs from the id entry is reported, and a write of that subnet's
// ranges drops it (#31).
func TestNS10KeyConflictDroppedByWrite(t *testing.T) {
	f, tag := ns10Fixture(t)
	subs, _ := f.subnetIDs()
	id := subs["192.168.30.0_24"]
	r, err := f.srv.pipeline.Apply(context.Background(), tag,
		draft.ChangeDesc{Method: "PUT", Path: "/v1/test", Summary: "seed"},
		func(m *model.Model) error {
			m.Profiles = map[string]json.RawMessage{"ns10": json.RawMessage(`{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19"},"` + id + `":{"static_range":"192.168.30.3-192.168.30.19"}}}`)}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	_, d, body := f.jsonOf(t, "GET", "/v1/draft", "", "")
	if !hasWarning(d, "ns10-profile-conflict") {
		t.Fatalf("no conflict warning: %s", body)
	}
	code, _, body := f.jsonOf(t, "PUT", "/v1/profile/subnets/"+id, `{"static_range":"192.168.30.3-192.168.30.19"}`, r.ETag)
	if code != 200 {
		t.Fatalf("PUT: %d %s", code, body)
	}
	_, d, body = f.jsonOf(t, "GET", "/v1/draft", "", "")
	if hasWarning(d, "ns10-profile-conflict") {
		t.Errorf("warning after write: %s", body)
	}
	if strings.Contains(string(headModel(t, f).Profiles["ns10"]), "192.168.30.0_24") {
		t.Errorf("old key kept: %s", headModel(t, f).Profiles["ns10"])
	}
}
