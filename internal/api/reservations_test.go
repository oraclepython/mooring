package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
)

// hostFixture imports src (the ns10 fixture plus inheriting when empty)
// with the read, global and reservation routes.
func hostFixture(t *testing.T, src string) (*fixture, string) {
	t.Helper()
	if src == "" {
		src = readFixture(t) + inheriting
	}
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	f.srv.RegisterGlobal()
	f.srv.RegisterReservations()
	f.srv.noAutoSeed = true
	if w := f.do("POST", "/v1/import", f.authHdr(), src, "Content-Type", "text/plain"); w.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	return f, f.etagNow(t)
}

// headModel is the draft head's model.
func headModel(t *testing.T, f *fixture) *model.Model {
	t.Helper()
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := f.srv.pipeline.Revision(context.Background(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// problemOf decodes a problem body's error paths and finding checks.
func problemOf(t *testing.T, body []byte) (paths, checks []string) {
	t.Helper()
	var p struct {
		Errors   []struct{ Path string }
		Findings []struct{ Check string }
	}
	_ = json.Unmarshal(body, &p)
	for _, e := range p.Errors {
		paths = append(paths, e.Path)
	}
	for _, f := range p.Findings {
		checks = append(checks, f.Check)
	}
	return paths, checks
}

func TestReservationPostPlacement(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "POST", "/v1/reservations", tag, `{"name":"new032","mac":"02:00:00:00:00:aa","fixed_addresses":["192.168.30.32"]}`)
	if code != 201 {
		t.Fatal(code, m)
	}
	if m["name"] != "new032" || m["mac"] != "02:00:00:00:00:aa" || m["parent"] != "global" {
		t.Errorf("view: %v", m)
	}
	out, err := render.Render(headModel(t, f))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	a, b, c := strings.Index(s, "host host009"), strings.Index(s, "host new032"), strings.Index(s, "host host010")
	if a < 0 || b < a || c < b {
		t.Errorf("placement: host009 %d new032 %d host010 %d", a, b, c)
	}
	// Without a fixed address: after the last host.
	code, _ = f.write(t, "POST", "/v1/reservations", f.etagNow(t), `{"name":"nofa","mac":"02:00:00:00:00:ab"}`)
	if code != 201 {
		t.Fatal(code)
	}
	var last string
	for _, it := range headModel(t, f).Global.Body {
		if h, ok := it.(*model.Host); ok {
			last = h.Name
		}
	}
	if last != "nofa" {
		t.Errorf("last host %q", last)
	}
}

func TestReservationPostEmptyGlobal(t *testing.T) {
	f, tag := hostFixture(t, "subnet 10.0.0.0 netmask 255.0.0.0 { }\n")
	if code, m := f.write(t, "POST", "/v1/reservations", tag, `{"name":"a","mac":"02:00:00:00:00:01","fixed_addresses":["10.0.0.5"]}`); code != 201 {
		t.Fatal(code, m)
	}
	body := headModel(t, f).Global.Body
	h, ok := body[len(body)-1].(*model.Host)
	if !ok || h.Name != "a" {
		t.Errorf("end of global: %#v", body[len(body)-1])
	}
}

func TestReservationRefusals(t *testing.T) {
	f, tag := hostFixture(t, "")
	for _, tc := range []struct {
		body  string
		code  int
		path  string
		check string
	}{
		{`{"name":"x1","mac":"02:00:00:00:00:zz","fixed_addresses":["192.168.30.40"]}`, 400, "mac", ""},
		{`{"name":"x1","mac":"02:00:00:00:00:a1","fixed_addresses":["192.168.30.400"]}`, 400, "fixed_addresses[0]", ""},
		{`{"name":"x1","mac":"02:00:00:00:00:a1","parent":"Global"}`, 400, "parent", ""},
		{`{"name":"x1","mac":"02:00:00:00:00:a1","comments":["# c"]}`, 400, "comments", ""},
		{`{"name":"host001","mac":"02:00:00:00:00:a1"}`, 409, "", ""},
		{`{"name":"x1","mac":"02:00:00:00:00:01","fixed_addresses":["192.168.30.40"]}`, 422, "", "S-dup-mac"},
		{`{"name":"x1","fixed_addresses":["192.168.30.40"],"statements":[{"text":"fixed-address 192.168.30.41"}]}`, 422, "statements[0]", ""},
	} {
		w := f.do("POST", "/v1/reservations", f.authHdr(), tc.body, "If-Match", tag)
		paths, checks := problemOf(t, w.Body.Bytes())
		if w.Code != tc.code || tc.path != "" && !strings.Contains(strings.Join(paths, " "), tc.path) ||
			tc.check != "" && !strings.Contains(strings.Join(checks, " "), tc.check) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	// The same MAC on another shared network is accepted (leg 5b R10).
	if code, m := f.write(t, "POST", "/v1/reservations", tag, `{"name":"x2","mac":"02:00:00:00:00:01","fixed_addresses":["192.168.40.141"]}`); code != 201 {
		t.Error(code, m)
	}
}

func TestReservationGet(t *testing.T) {
	f, tag := hostFixture(t, "")
	h004 := f.hostIDs()["host004"]
	m := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:host004}"), f.authHdr(), ""))
	if m["client_id"] != `"client-003"` || m["mac"] != "" || m["parent"] != "global" {
		t.Errorf("host004: %v", m)
	}
	if fa := m["fixed_addresses"].([]any); len(fa) != 1 || fa[0] != "192.168.30.24" {
		t.Errorf("fixed: %v", fa)
	}
	if v, ok := optionValue(m, "domain-name-servers"); !ok || v != "192.168.10.10" {
		t.Errorf("options: %v", m["options"])
	}
	if _, ok := optionValue(m, "dhcp-client-identifier"); ok {
		t.Error("client id listed as an option")
	}
	if m["ddns_hostname"] != "host004" || hasStatement(m, `ddns-hostname "host004"`) {
		t.Errorf("ddns_hostname %v, statements: %v", m["ddns_hostname"], m["statements"])
	}
	if w := f.do("GET", "/v1/reservations/"+model.NewID(model.KindHost), f.authHdr(), ""); w.Code != 404 {
		t.Errorf("absent: %d", w.Code)
	}
	l := decodeObject(t, f.do("GET", "/v1/reservations", f.authHdr(), ""))
	list := l["reservations"].([]any)
	if len(list) != 71 || list[0].(map[string]any)["name"] != "host001" || list[70].(map[string]any)["name"] != "inh" {
		t.Errorf("list: %d", len(list))
	}
	if w := f.do("DELETE", f.at(t, "/v1/reservations/{host:host004}"), f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := f.do("GET", "/v1/reservations/"+h004, f.authHdr(), ""); w.Code != 404 {
		t.Errorf("deleted: %d", w.Code)
	}
	if w := f.do("GET", "/v1/reservations/"+h004+"?view=deployed", f.authHdr(), ""); w.Code != 200 {
		t.Errorf("deployed: %d", w.Code)
	}
}

func TestReservationRenameKeepsPositionAndPreExisting(t *testing.T) {
	f, tag := hostFixture(t, "")
	// host006 shares its MAC with host005: a pre-existing S-dup-mac.
	code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host006}"), tag, `{"name":"host006b"}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	var names []string
	for _, it := range headModel(t, f).Global.Body {
		if h, ok := it.(*model.Host); ok {
			names = append(names, h.Name)
		}
	}
	if names[4] != "host005" || names[5] != "host006b" || names[6] != "host007" {
		t.Errorf("order: %v", names[:7])
	}
	if code, _ := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host006b}"), f.etagNow(t), `{"name":"host005"}`); code != 409 {
		t.Errorf("rename onto an existing name: %d", code)
	}
}

func TestReservationPatchFields(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host003}"), tag, `{"client_id":"01:aa:bb","fixed_addresses":["192.168.30.27"],"options":[{"name":"dhcp.host-name","op":"option","value":"\"h3\""}]}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if m["client_id"] != "01:aa:bb" || m["mac"] != "02:00:00:00:00:01" {
		t.Errorf("view: %v", m)
	}
	if v, _ := optionValue(m, "host-name"); v != `"h3"` {
		t.Errorf("host-name %q", v)
	}
	// Clearing the client ID keeps the MAC; clearing the MAC too leaves no
	// identity, which L3 refuses.
	tag = f.etagNow(t)
	if code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host003}"), tag, `{"client_id":null}`); code != 200 || m["client_id"] != "" {
		t.Fatal(code, m)
	}
	tag = f.etagNow(t)
	w := f.do("PATCH", f.at(t, "/v1/reservations/{host:host003}"), f.authHdr(), `{"mac":""}`, "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !strings.Contains(strings.Join(checks, " "), "S-host-no-identity") {
		t.Errorf("no identity: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestReservationNestedInGroup(t *testing.T) {
	b, err := os.ReadFile("../../testdata/conf/features.conf")
	if err != nil {
		t.Fatal(err)
	}
	f, tag := hostFixture(t, string(b))
	code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:inner}"), tag, `{"fixed_addresses":["192.0.2.51"]}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if !strings.HasPrefix(m["parent"].(string), "group=") {
		t.Errorf("parent %v", m["parent"])
	}
	out, _ := render.Render(headModel(t, f))
	s := string(out)
	if i, j := strings.Index(s, "host inner"), strings.Index(s, "192.0.2.51"); i < 0 || j < i || strings.Index(s, "# inner host") > i || !strings.Contains(s[i:j], "# mac") {
		t.Errorf("not edited in place:\n%s", s)
	}
	for _, h := range decodeObject(t, f.do("GET", "/v1/reservations", f.authHdr(), ""))["reservations"].([]any) {
		if h.(map[string]any)["name"] == "inner" && !strings.HasPrefix(h.(map[string]any)["parent"].(string), "group=") {
			t.Errorf("list parent: %v", h)
		}
	}
}

func TestReservationDeleteLastOfSubnet(t *testing.T) {
	f, tag := hostFixture(t, "")
	inh := f.hostIDs()["inh"]
	w := f.do("DELETE", f.at(t, "/v1/reservations/{host:inh}"), f.authHdr(), "", "If-Match", tag)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "192.168.50") && strings.Contains(w.Body.String(), "S-ddns-zone") {
		t.Errorf("C6 finding after delete: %s", w.Body.String())
	}
	if w := f.do("DELETE", "/v1/reservations/"+inh, f.authHdr(), "", "If-Match", f.etagNow(t)); w.Code != 404 {
		t.Errorf("again: %d", w.Code)
	}
}

func TestReservationOptionsAndStatements(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "PUT", f.at(t, "/v1/reservations/{host:host001}/options/dhcp.routers"), tag, `{"value":"192.168.30.1"}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if v, _ := optionValue(m, "routers"); v != "192.168.30.1" {
		t.Errorf("routers %q", v)
	}
	if code, _ := f.write(t, "DELETE", f.at(t, "/v1/reservations/{host:host001}/options/routers"), f.etagNow(t), ""); code != 200 {
		t.Error("delete option", code)
	}
	if w := f.do("DELETE", f.at(t, "/v1/reservations/{host:host001}/options/routers"), f.authHdr(), "", "If-Match", f.etagNow(t)); w.Code != 404 {
		t.Error("delete absent option", w.Code)
	}
	if w := f.do("PUT", f.at(t, "/v1/reservations/{host:host001}/options/dhcp-client-identifier"), f.authHdr(), `{"value":"\"x\""}`, "If-Match", f.etagNow(t)); w.Code != 422 {
		t.Error("client id through options", w.Code)
	}
	tag = f.etagNow(t)
	code, m = f.write(t, "POST", f.at(t, "/v1/reservations/{host:host001}/statements"), tag, `{"statement":"default-lease-time 600"}`)
	if code != 200 || !hasStatement(m, "default-lease-time 600") {
		t.Fatal(code, m)
	}
	tag = f.etagNow(t)
	if w := f.do("POST", f.at(t, "/v1/reservations/{host:host001}/statements"), f.authHdr(), `{"statement":"default-lease-time 700"}`, "If-Match", tag); w.Code != 409 {
		t.Error("second param", w.Code)
	}
	f.unchanged(t, tag)
	if code, m := f.write(t, "POST", f.at(t, "/v1/reservations/{host:host001}/statements"), tag, `{"statement":"default-lease-time 700","replace":"default-lease-time 600"}`); code != 200 || !hasStatement(m, "default-lease-time 700") {
		t.Error("replace", code, m)
	}
	if code, _ := f.write(t, "DELETE", f.at(t, "/v1/reservations/{host:host001}/statements"), f.etagNow(t), `{"statement":"default-lease-time 700"}`); code != 200 {
		t.Error("delete statement", code)
	}
	if w := f.do("POST", f.at(t, "/v1/reservations/{host:host001}/statements"), f.authHdr(), `{"statement":"option routers 192.168.30.1"}`, "If-Match", f.etagNow(t)); w.Code != 422 {
		t.Error("option as statement", w.Code)
	}
	if w := f.do("PUT", "/v1/reservations/"+model.NewID(model.KindHost)+"/options/routers", f.authHdr(), `{"value":"192.168.30.1"}`, "If-Match", f.etagNow(t)); w.Code != 404 {
		t.Error("absent host", w.Code)
	}
}

func TestReservationOptionAmbiguous(t *testing.T) {
	// Import refuses a repeated option, so the model is built directly.
	id := model.NewID(model.KindHost)
	mk := func() *model.Model {
		o := func(v string) *model.Option {
			return &model.Option{Op: model.OpOption, Name: "routers", Values: []model.Value{model.Addr{IP: netip.MustParseAddr(v)}}}
		}
		h := &model.Host{Name: "a", ID: id, Body: []model.HostItem{o("10.0.0.1"), o("10.0.0.2")}}
		return &model.Model{Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{h}}}
	}
	put, _, err := editHostOptionPut(id, "routers", []byte(`{"value":"10.0.0.3"}`))
	if err != nil {
		t.Fatal(err)
	}
	del, _, _ := editHostOptionDelete(id, "routers")
	for _, edit := range []func(*model.Model) error{put, del} {
		var r *draft.Refusal
		if err := edit(mk()); !errors.As(err, &r) || r.Status != 409 {
			t.Errorf("ambiguous: %v", err)
		}
	}
}

func TestReservationOtherItems(t *testing.T) {
	src := readFixture(t) + "host hid {\n\thost-identifier option agent.circuit-id \"c1\";\n\tfixed-address 192.168.40.141;\n}\n"
	f, tag := hostFixture(t, src)
	m := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:host001}"), f.authHdr(), ""))
	if b, _ := json.Marshal(m["other"]); !strings.Contains(string(b), `"kind":"Verbatim"`) || !strings.Contains(string(b), "txt-001") {
		t.Errorf("host001 other: %s", b)
	}
	m = decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:hid}"), f.authHdr(), ""))
	if b, _ := json.Marshal(m["other"]); !strings.Contains(string(b), `"kind":"HostIdentifier"`) || !strings.Contains(string(b), "circuit-id") {
		t.Errorf("hid other: %s", b)
	}
	g := f.do("GET", "/v1/global", f.authHdr(), "")
	if !strings.Contains(g.Body.String(), `"other"`) {
		t.Errorf("global has no other: %s", g.Body.String())
	}
	for _, p := range []string{"/v1/global", "/v1/reservations"} {
		if w := f.do("GET", p, f.authHdr(), ""); strings.Contains(w.Body.String(), fixtureSecret) {
			t.Errorf("%s leaks the secret", p)
		}
	}
	for _, req := range [][2]string{{"PATCH /v1/reservations/{host:host001}", `{"other":[]}`}, {"PATCH /v1/global", `{"other":[]}`}} {
		mp := strings.SplitN(req[0], " ", 2)
		w := f.do(mp[0], f.at(t, mp[1]), f.authHdr(), req[1], "If-Match", tag)
		if paths, _ := problemOf(t, w.Body.Bytes()); w.Code != 400 || strings.Join(paths, " ") != "other" {
			t.Errorf("%s other: %d %s", req[0], w.Code, w.Body.String())
		}
	}
}

func TestReservationPostCreated(t *testing.T) {
	f, tag := hostFixture(t, "")
	w := f.do("POST", "/v1/reservations", f.authHdr(), `{"name":"new-1","mac":"02:00:00:00:00:aa"}`, "If-Match", tag)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/reservations/"+fmt.Sprint(decodeObject(t, w)["id"]) || !strings.Contains(w.Body.String(), `"effects"`) {
		t.Errorf("post: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
}

func TestReservationRenameEffectsPersist(t *testing.T) {
	f, tag := hostFixture(t, "")
	if code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host006}"), tag, `{"name":"host006b"}`); code != 200 {
		t.Fatal(code, m)
	}
	if code, m := f.write(t, "PUT", f.at(t, "/v1/reservations/{host:host001}/options/routers"), f.etagNow(t), `{"value":"192.168.30.1"}`); code != 200 {
		t.Fatal(code, m)
	} else if b, _ := json.Marshal(m["effects"]); strings.Contains(string(b), "host006") && strings.Contains(string(b), "removed") {
		t.Errorf("write effects: %s", b)
	}
	check := func() {
		t.Helper()
		w := f.do("GET", "/v1/draft", f.authHdr(), "")
		var d struct{ Effects []effectView }
		_ = json.Unmarshal(w.Body.Bytes(), &d)
		for _, e := range d.Effects {
			if strings.Contains(e.Subject, "host006") && (e.Kind == "removed" || e.Kind == "added") {
				t.Errorf("rename shown as %s of %s", e.Kind, e.Subject)
			}
		}
	}
	check()
	f.srv.pipeline = &draft.Pipeline{Store: f.srv.pipeline.Store}
	check()
}

func TestReservationSecondHardwareRefused(t *testing.T) {
	id := model.NewID(model.KindHost)
	hw := func(b byte) *model.Hardware {
		return &model.Hardware{MAC: model.MAC{Type: "ethernet", Addr: model.HexData{2, 0, 0, 0, 0, b}}}
	}
	h := &model.Host{Name: "a", ID: id, Body: []model.HostItem{hw(1), hw(2)}}
	m := &model.Model{Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{h}}}
	edit, _, err := editHostPatch(id, []byte(`{"fixed_addresses":["10.0.0.5"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var r *draft.Refusal
	if err := edit(m); !errors.As(err, &r) || r.Status != 409 {
		t.Errorf("second hardware: %v", err)
	}
}

func TestReservationHardwareTypesRoundTrip(t *testing.T) {
	for i, tc := range []struct{ typ, addr, want string }{
		{"ethernet", "02:00:00:00:00:a1", "02:00:00:00:00:a1"},
		{"token-ring", "02:00:00:00:00:a2", "02:00:00:00:00:a2"},
		{"FDDI", "02:00:00:00:00:a3", "02:00:00:00:00:a3"},
		{"infiniband", "00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff", "00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"},
	} {
		f, tag := hostFixture(t, "")
		name := "hw" + strconv.Itoa(i)
		body := `{"name":"` + name + `","hardware":{"type":"` + tc.typ + `","address":"` + tc.addr + `"},"fixed_addresses":["192.168.30.50"]}`
		code, m := f.write(t, "POST", "/v1/reservations", tag, body)
		if code != 201 {
			t.Fatalf("%s: %d %v", tc.typ, code, m)
		}
		hw, _ := m["hardware"].(map[string]any)
		if hw["type"] != strings.ToLower(tc.typ) || hw["address"] != tc.want {
			t.Errorf("%s: hardware %v", tc.typ, m["hardware"])
		}
		if eth := strings.EqualFold(tc.typ, "ethernet"); eth != (m["mac"] == tc.want) || !eth && m["mac"] != "" {
			t.Errorf("%s: mac %v", tc.typ, m["mac"])
		}
		w := f.do("GET", f.at(t, "/v1/reservations/{host:"+name+"}"), f.authHdr(), "")
		var g map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &g)
		if ghw, _ := g["hardware"].(map[string]any); w.Code != 200 || ghw["type"] != strings.ToLower(tc.typ) {
			t.Errorf("%s: GET %d %v", tc.typ, w.Code, g)
		}
	}
}

func TestReservationHardwareRefusals(t *testing.T) {
	f, tag := hostFixture(t, "")
	for _, tc := range []struct{ body, path string }{
		{`{"name":"y1","mac":"02:00:00:00:00:b1","hardware":{"type":"fddi","address":"02:00:00:00:00:b2"},"fixed_addresses":["192.168.30.51"]}`, "hardware"},
		{`{"name":"y1","hardware":{"type":"arcnet","address":"02:00:00:00:00:b2"},"fixed_addresses":["192.168.30.51"]}`, "hardware.type"},
		{`{"name":"y1","hardware":{"type":"fddi","address":"00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff:00"},"fixed_addresses":["192.168.30.51"]}`, "hardware.address"},
		{`{"name":"y1","hardware":{"type":"fddi","address":"02:00:zz"},"fixed_addresses":["192.168.30.51"]}`, "hardware.address"},
		{`{"name":"y1","hardware":{"type":"fddi","address":""},"fixed_addresses":["192.168.30.51"]}`, "hardware.address"},
		{`{"name":"y1","hardware":{"type":"fddi","address":"02:00:00:00:00:b2","x":1},"fixed_addresses":["192.168.30.51"]}`, ""},
	} {
		w := f.do("POST", "/v1/reservations", f.authHdr(), tc.body, "If-Match", tag)
		paths, _ := problemOf(t, w.Body.Bytes())
		if w.Code != 400 || tc.path != "" && !strings.Contains(strings.Join(paths, " "), tc.path) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
}

func TestReservationHardwarePatchAndEffect(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host003}"), tag, `{"hardware":{"type":"token-ring","address":"02:00:00:00:00:c1"}}`)
	if code != 200 {
		t.Fatal(code, m)
	}
	if hw, _ := m["hardware"].(map[string]any); hw["type"] != "token-ring" || m["mac"] != "" {
		t.Errorf("view: %v", m)
	}
	if !slices.Contains(effectKeys(m), "host host003 hardware") {
		t.Errorf("effects %v", effectKeys(m))
	}
	// Same type, new address: still an effect.
	tag = f.etagNow(t)
	_, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host003}"), tag, `{"hardware":{"type":"token-ring","address":"02:00:00:00:00:c2"}}`)
	if !slices.Contains(effectKeys(m), "host host003 hardware") {
		t.Errorf("address change effects %v", effectKeys(m))
	}
	// Back to ethernet through mac replaces the single hardware line.
	tag = f.etagNow(t)
	code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:host003}"), tag, `{"mac":"02:00:00:00:00:c3"}`)
	if code != 200 || m["mac"] != "02:00:00:00:00:c3" || !slices.Contains(effectKeys(m), "host host003 hardware") {
		t.Errorf("mac patch: %d %v", code, m)
	}
	// null clears; sending both mac and hardware on a PATCH is a 400.
	tag = f.etagNow(t)
	w := f.do("PATCH", f.at(t, "/v1/reservations/{host:host003}"), f.authHdr(), `{"mac":"02:00:00:00:00:c4","hardware":{"type":"fddi","address":"02:00:00:00:00:c5"}}`, "If-Match", tag)
	if w.Code != 400 {
		t.Errorf("both: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	w = f.do("PATCH", f.at(t, "/v1/reservations/{host:host003}"), f.authHdr(), `{"hardware":null,"client_id":"01:aa:bb"}`, "If-Match", tag)
	if w.Code != 200 {
		t.Errorf("clear: %d %s", w.Code, w.Body.String())
	}
}

func TestReservationClientIDEscapedRoundTrip(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "POST", "/v1/reservations", tag, `{"name":"esc1","mac":"02:00:00:00:00:a1","client_id":"\"\\000examplehost\"","fixed_addresses":["192.168.30.40"]}`)
	if code != 201 {
		t.Fatal(code, m)
	}
	const shown = "examplehost" // NUL + plain name reads back bare
	if m["client_id"] != shown {
		t.Errorf("POST view client_id %v", m["client_id"])
	}
	if got := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:esc1}"), f.authHdr(), ""))["client_id"]; got != shown {
		t.Errorf("GET client_id %v", got)
	}
	w := f.do("GET", "/v1/draft/diff", f.authHdr(), "")
	if !strings.Contains(w.Body.String(), `option dhcp-client-identifier \"\\000examplehost\";`) {
		t.Errorf("rendered line missing: %s", w.Body.String())
	}
	code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:esc1}"), f.etagNow(t), `{"fixed_addresses":["192.168.30.41"]}`)
	if code != 200 || m["client_id"] != shown {
		t.Errorf("PATCH unrelated: %d %v", code, m["client_id"])
	}
}

func TestReservationClientIDPlainName(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "POST", "/v1/reservations", tag, `{"name":"pl1","mac":"02:00:00:00:00:a2","client_id":"adciphone16promax","fixed_addresses":["192.168.30.42"]}`)
	if code != 201 {
		t.Fatal(code, m)
	}
	if m["client_id"] != "adciphone16promax" {
		t.Errorf("POST view client_id %v", m["client_id"])
	}
	if got := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:pl1}"), f.authHdr(), ""))["client_id"]; got != "adciphone16promax" {
		t.Errorf("GET client_id %v", got)
	}
	w := f.do("GET", "/v1/draft/diff", f.authHdr(), "")
	if !strings.Contains(w.Body.String(), `option dhcp-client-identifier \"\\000adciphone16promax\";`) {
		t.Errorf("rendered line missing: %s", w.Body.String())
	}
	code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:pl1}"), f.etagNow(t), `{"client_id":"adciphone16promax","fixed_addresses":["192.168.30.43"]}`)
	if code != 200 || m["client_id"] != "adciphone16promax" {
		t.Errorf("PATCH same: %d %v", code, m["client_id"])
	}
	for in, want := range map[string]string{`\"\\001abc\"`: `"\001abc"`, `\"\\000my phone\"`: `"\000my phone"`, "01:aa:bb": "01:aa:bb"} {
		code, m = f.write(t, "PATCH", f.at(t, "/v1/reservations/{host:pl1}"), f.etagNow(t), `{"client_id":"`+in+`"}`)
		if code != 200 || m["client_id"] != want {
			t.Errorf("PATCH %s: %d %v; want %s", in, code, m["client_id"], want)
		}
	}
}

// TestReservationSubnet: the answer names the subnet dhcpd places the host
// in by its fixed address, or null (#19).
func TestReservationSubnet(t *testing.T) {
	src := readFixture(t) + inheriting +
		"\nhost nofix { hardware ethernet 02:00:00:00:09:01; }\nhost far { fixed-address 172.31.9.9; }\n"
	f, tag := hostFixture(t, src)
	want := map[string]any{"inh": "192.168.50.0_24", "nofix": nil, "far": nil}

	single := func(name string) any {
		m := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:"+name+"}"), f.authHdr(), ""))
		v, ok := m["subnet_label"]
		if !ok {
			t.Errorf("%s: no subnet_label key: %v", name, m)
		}
		if (v == nil) != (m["subnet"] == nil) {
			t.Errorf("%s: subnet %v with label %v", name, m["subnet"], v)
		}
		return v
	}
	l := decodeObject(t, f.do("GET", "/v1/reservations", f.authHdr(), ""))
	for _, r := range l["reservations"].([]any) {
		r := r.(map[string]any)
		name := r["name"].(string)
		if w, ok := want[name]; ok && r["subnet_label"] != w {
			t.Errorf("list %s: subnet_label %v, want %v", name, r["subnet_label"], w)
		}
	}
	for name, w := range want {
		if got := single(name); got != w {
			t.Errorf("get %s: subnet %v, want %v", name, got, w)
		}
	}
	w := f.do("POST", "/v1/reservations", f.authHdr(), `{"name":"x1","mac":"02:00:00:00:00:a1","subnet":"x"}`, "If-Match", tag)
	paths, _ := problemOf(t, w.Body.Bytes())
	if w.Code != 400 || !slices.Contains(paths, "subnet") || !strings.Contains(w.Body.String(), "read_only") {
		t.Errorf("write subnet: %d %s", w.Code, w.Body.String())
	}
}

// firstSubnetID is the id of the first subnet of the head.
func firstSubnetID(t *testing.T, f *fixture) string {
	t.Helper()
	for _, x := range model.MooringIDs(headModel(t, f)) {
		if _, ok := x.Item.(*model.Subnet); ok {
			return *x.ID
		}
	}
	t.Fatal("no subnet")
	return ""
}

func problemCodes(t *testing.T, body []byte) []string {
	t.Helper()
	var p struct{ Errors []struct{ Code string } }
	_ = json.Unmarshal(body, &p)
	var out []string
	for _, e := range p.Errors {
		out = append(out, e.Code)
	}
	return out
}

func TestHostByID(t *testing.T) {
	f, _ := hostFixture(t, "")
	id := f.hostIDs()["host004"]
	m := decodeObject(t, f.do("GET", "/v1/reservations/"+id, f.authHdr(), ""))
	if m["id"] != id || m["name"] != "host004" {
		t.Errorf("by id: %v", m)
	}
	for _, tc := range []struct {
		path string
		code int
		prob string
	}{
		{"/v1/reservations/host004", 400, "invalid_id"},
		{"/v1/reservations/" + firstSubnetID(t, f), 400, "wrong_kind"},
		{"/v1/reservations/" + model.NewID(model.KindHost), 404, ""},
	} {
		w := f.do("GET", tc.path, f.authHdr(), "")
		if w.Code != tc.code || (tc.prob != "" && !slices.Contains(problemCodes(t, w.Body.Bytes()), tc.prob)) {
			t.Errorf("GET %s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestHostCreateWithID(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := model.NewID(model.KindHost)
	w := f.do("POST", "/v1/reservations", f.authHdr(), `{"id":"`+id+`","name":"idn1","mac":"02:00:00:00:01:01"}`, "If-Match", tag)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/reservations/"+id || decodeObject(t, w)["id"] != id {
		t.Fatalf("create: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	subUUID := strings.TrimPrefix(firstSubnetID(t, f), "subnet=")
	for _, tc := range []struct {
		body string
		code int
		prob string
	}{
		{`{"id":"` + id + `","name":"idn2","mac":"02:00:00:00:01:02"}`, 409, "id_taken"},
		{`{"id":"host=` + subUUID + `","name":"idn3","mac":"02:00:00:00:01:03"}`, 409, "id_taken"},
		{`{"id":"x","name":"idn4","mac":"02:00:00:00:01:04"}`, 400, "invalid_id"},
		{`{"id":"` + firstSubnetID(t, f) + `","name":"idn5","mac":"02:00:00:00:01:05"}`, 400, "wrong_kind"},
	} {
		w := f.do("POST", "/v1/reservations", f.authHdr(), tc.body, "If-Match", f.etagNow(t))
		if w.Code != tc.code || !slices.Contains(problemCodes(t, w.Body.Bytes()), tc.prob) {
			t.Errorf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	w = f.do("POST", "/v1/reservations", f.authHdr(), `{"name":"idn6","mac":"02:00:00:00:01:06"}`, "If-Match", f.etagNow(t))
	if k, ok := model.ParseID(fmt.Sprint(decodeObject(t, w)["id"])); w.Code != 201 || !ok || k != model.KindHost {
		t.Errorf("no id: %d %s", w.Code, w.Body.String())
	}
}

func TestHostRenameKeepsID(t *testing.T) {
	f, tag := hostFixture(t, "")
	// inh has a pre-existing S-host-no-identity error.
	id := f.hostIDs()["inh"]
	code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, `{"name":"inh2"}`)
	if code != 200 || m["id"] != id || m["name"] != "inh2" {
		t.Fatal(code, m)
	}
	if got := decodeObject(t, f.do("GET", "/v1/reservations/"+id, f.authHdr(), ""))["name"]; got != "inh2" {
		t.Errorf("name by id: %v", got)
	}
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s := d.Changes[len(d.Changes)-1].Summary; s != "rename reservation inh to inh2" {
		t.Errorf("summary %q", s)
	}
	pre, _ := json.Marshal(m["pre_existing"])
	if !strings.Contains(string(pre), "Host(inh2)") {
		t.Errorf("the finding is not pre-existing on the renamed host: %s", pre)
	}
}

func TestHostSubnetIDAndLabel(t *testing.T) {
	src := readFixture(t) + inheriting
	f, tag := hostFixture(t, src)
	m := decodeObject(t, f.do("GET", "/v1/reservations/"+f.hostIDs()["inh"], f.authHdr(), ""))
	sn, ok := m["subnet"].(string)
	if k, pok := model.ParseID(sn); !ok || !pok || k != model.KindSubnet || m["subnet_label"] != "192.168.50.0_24" {
		t.Errorf("subnet %v label %v", m["subnet"], m["subnet_label"])
	}
	w := f.do("PATCH", "/v1/reservations/"+f.hostIDs()["inh"], f.authHdr(), `{"subnet_label":"x"}`, "If-Match", tag)
	if w.Code != 400 || !slices.Contains(problemCodes(t, w.Body.Bytes()), "read_only") {
		t.Errorf("write subnet_label: %d %s", w.Code, w.Body.String())
	}
}

// ddnsErr decodes the first error of a problem body.
func ddnsErr(t *testing.T, body []byte) (path, code string) {
	t.Helper()
	var p struct {
		Errors []struct{ Path, Code string }
	}
	_ = json.Unmarshal(body, &p)
	if len(p.Errors) == 0 {
		t.Fatalf("no errors in %s", body)
	}
	return p.Errors[0].Path, p.Errors[0].Code
}

func TestReservationDDNSHostnameDefault(t *testing.T) {
	f, tag := hostFixture(t, "")
	for i, c := range []struct{ extra, want string }{{``, "b0"}, {`,"ddns_hostname":null`, "b1"}, {`,"ddns_hostname":"other"`, "other"}} {
		name := fmt.Sprintf("b%d", i)
		body := fmt.Sprintf(`{"name":%q,"mac":"02:00:00:00:00:9%d","fixed_addresses":["192.168.30.9%d"]%s}`, name, i, i, c.extra)
		code, m := f.write(t, "POST", "/v1/reservations", tag, body)
		if code != 201 {
			t.Fatal(code, m)
		}
		if m["ddns_hostname"] != c.want {
			t.Errorf("%s: ddns_hostname %v", body, m["ddns_hostname"])
		}
		for _, s := range m["statements"].([]any) {
			if strings.Contains(fmt.Sprint(s), "ddns-hostname") {
				t.Errorf("statement listed: %v", s)
			}
		}
		tag = f.etagNow(t)
	}
}

func TestReservationDDNSHostnameFollowsRename(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, `{"name":"renamed"}`)
	if code != 200 || m["ddns_hostname"] != "renamed" {
		t.Fatal(code, m["ddns_hostname"])
	}
}

func TestReservationDDNSHostnameFollowsRenameIgnoringCase(t *testing.T) {
	for _, c := range []struct{ host, ddns, rename, want string }{
		{"Host2", "host2", "other", "other"},
		{"Host1", "Host1", "host1", "host1"},
		{"Host1", "custom", "other", "custom"},
	} {
		t.Run(c.host+"/"+c.ddns, func(t *testing.T) {
			f, tag := hostFixture(t, readFixture(t)+inheriting+fmt.Sprintf("\nhost %s { fixed-address 192.168.50.7; hardware ethernet 02:00:00:00:00:77; ddns-hostname %q; }\n", c.host, c.ddns))
			id := f.hostIDs()[c.host]
			code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, fmt.Sprintf(`{"name":%q}`, c.rename))
			if code != 200 || m["ddns_hostname"] != c.want {
				t.Errorf("%d %v, want %q", code, m["ddns_hostname"], c.want)
			}
		})
	}
}

func TestReservationDDNSHostnameKeepsDifferentOnRename(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	if code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, `{"ddns_hostname":"custom"}`); code != 200 || m["ddns_hostname"] != "custom" {
		t.Fatal(code, m["ddns_hostname"])
	}
	code, m := f.write(t, "PATCH", "/v1/reservations/"+id, f.etagNow(t), `{"name":"renamed2"}`)
	if code != 200 || m["ddns_hostname"] != "custom" {
		t.Fatal(code, m["ddns_hostname"])
	}
	// null resets to the current name.
	code, m = f.write(t, "PATCH", "/v1/reservations/"+id, f.etagNow(t), `{"ddns_hostname":null}`)
	if code != 200 || m["ddns_hostname"] != "renamed2" {
		t.Fatal(code, m["ddns_hostname"])
	}
}

func TestReservationDDNSHostnameEmptyRefused(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/v1/reservations", `{"name":"e1","mac":"02:00:00:00:00:98","fixed_addresses":["192.168.30.98"],"ddns_hostname":""}`},
		{"PATCH", "/v1/reservations/" + id, `{"ddns_hostname":""}`},
	} {
		w := f.do(c.method, c.path, f.authHdr(), c.body, "If-Match", tag)
		if p, code := ddnsErr(t, w.Body.Bytes()); w.Code != 422 || p != "ddns_hostname" || code != "invalid_ddns_hostname" {
			t.Errorf("%s: %d %s", c.method, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
}

func TestReservationDDNSHostnameExpressionReadOnly(t *testing.T) {
	f, tag := hostFixture(t, readFixture(t)+inheriting+"\nhost xh { fixed-address 192.168.50.7; hardware ethernet 02:00:00:00:00:77; ddns-hostname = concat(\"h-\", \"x\"); }\n")
	id := f.hostIDs()["xh"]
	w := f.do("GET", "/v1/reservations/"+id, f.authHdr(), "")
	m := decodeObject(t, w)
	if d, _ := m["ddns_hostname"].(map[string]any); d["expression"] != `concat("h-", "x")` {
		t.Fatalf("view: %v", m["ddns_hostname"])
	}
	if !hasStatement(m, `ddns-hostname = concat("h-", "x")`) {
		t.Errorf("statements: %v", m["statements"])
	}
	for body, want := range map[string]string{`{"ddns_hostname":"y"}`: "set_by_expression", `{"ddns_hostname":{"expression":"x"}}`: "read_only"} {
		w := f.do("PATCH", "/v1/reservations/"+id, f.authHdr(), body, "If-Match", tag)
		wantStatus := 422
		if want == "read_only" {
			wantStatus = 400
		}
		if p, code := ddnsErr(t, w.Body.Bytes()); w.Code != wantStatus || p != "ddns_hostname" || code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, `{"name":"z"}`)
	if d, _ := m["ddns_hostname"].(map[string]any); code != 200 || d["expression"] != `concat("h-", "x")` {
		t.Errorf("rename: %d %v", code, m["ddns_hostname"])
	}
}

func TestReservationDDNSHostnameStatementRefused(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	w := f.do("PATCH", "/v1/reservations/"+id, f.authHdr(), `{"statements":[{"text":"ddns-hostname \"x\""}]}`, "If-Match", tag)
	if p, code := ddnsErr(t, w.Body.Bytes()); w.Code != 422 || p != "statements[0]" || code != "wrong_kind" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func ddnsCount(t *testing.T, f *fixture, id string) int {
	t.Helper()
	n := 0
	for _, h := range findHosts(headModel(t, f)) {
		if h.host.ID == id {
			for _, x := range h.host.Body {
				if isDDNSHostname(x) {
					n++
				}
			}
		}
	}
	return n
}

func TestReservationDDNSHostnameExpressionReplacesText(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	const st = `{"statements":[{"text":"ddns-hostname = concat(\"a\", \"b\")"}]`
	code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, st+`}`)
	if d, _ := m["ddns_hostname"].(map[string]any); code != 200 || d["expression"] != `concat("a", "b")` || ddnsCount(t, f, id) != 1 {
		t.Fatalf("%d %v n=%d", code, m["ddns_hostname"], ddnsCount(t, f, id))
	}
	// With a text ddns_hostname in the same request: refused.
	f2, tag2 := hostFixture(t, "")
	id2 := f2.hostIDs()["host003"]
	w := f2.do("PATCH", "/v1/reservations/"+id2, f2.authHdr(), st+`,"ddns_hostname":"x"}`, "If-Match", tag2)
	if p, c := ddnsErr(t, w.Body.Bytes()); w.Code != 422 || p != "ddns_hostname" || c != "set_by_expression" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	f2.unchanged(t, tag2)
	// POST /statements cannot add a second one.
	f3, tag3 := hostFixture(t, "")
	id3 := f3.hostIDs()["host003"]
	w = f3.do("POST", "/v1/reservations/"+id3+"/statements", f3.authHdr(), `{"statement":"ddns-hostname = concat(\"a\", \"b\")"}`, "If-Match", tag3)
	if p, c := ddnsErr(t, w.Body.Bytes()); w.Code != 409 || p != "statement" || c != "exists" {
		t.Errorf("duplicate via /statements: %d %s", w.Code, w.Body.String())
	}
	f3.unchanged(t, tag3)
}

func TestReservationDDNSHostnamePostTextAndExpression(t *testing.T) {
	f, tag := hostFixture(t, "")
	w := f.do("POST", "/v1/reservations", f.authHdr(), `{"name":"pt","mac":"02:00:00:00:00:96","fixed_addresses":["192.168.30.96"],"ddns_hostname":"q","statements":[{"text":"ddns-hostname = concat(\"a\", \"b\")"}]}`, "If-Match", tag)
	if p, c := ddnsErr(t, w.Body.Bytes()); w.Code != 422 || p != "ddns_hostname" || c != "set_by_expression" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestReservationDDNSHostnameWrongJSONType(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	for _, v := range []string{`5`, `true`, `["a"]`} {
		w := f.do("PATCH", "/v1/reservations/"+id, f.authHdr(), `{"ddns_hostname":`+v+`}`, "If-Match", tag)
		if p, c := ddnsErr(t, w.Body.Bytes()); w.Code != 400 || p != "body" || c != "invalid_body" {
			t.Errorf("%s: %d %s", v, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
}

func TestReservationDDNSHostnameFieldWinsOverFollow(t *testing.T) {
	f, tag := hostFixture(t, "")
	id := f.hostIDs()["host003"]
	code, m := f.write(t, "PATCH", "/v1/reservations/"+id, tag, `{"name":"nn","ddns_hostname":"keepme"}`)
	if code != 200 || m["ddns_hostname"] != "keepme" {
		t.Fatal(code, m["ddns_hostname"])
	}
}

func TestReservationDDNSHostnameNullOnExpressionRefused(t *testing.T) {
	f, tag := hostFixture(t, readFixture(t)+inheriting+"\nhost xh { fixed-address 192.168.50.7; hardware ethernet 02:00:00:00:00:77; ddns-hostname = concat(\"h-\", \"x\"); }\n")
	id := f.hostIDs()["xh"]
	w := f.do("PATCH", "/v1/reservations/"+id, f.authHdr(), `{"ddns_hostname":null}`, "If-Match", tag)
	if p, c := ddnsErr(t, w.Body.Bytes()); w.Code != 422 || p != "ddns_hostname" || c != "set_by_expression" {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestReservationDDNSHostnamePostExpressionStatement(t *testing.T) {
	f, tag := hostFixture(t, "")
	code, m := f.write(t, "POST", "/v1/reservations", tag, `{"name":"px","mac":"02:00:00:00:00:97","fixed_addresses":["192.168.30.97"],"statements":[{"text":"ddns-hostname = concat(\"a\", \"b\")"}]}`)
	if d, _ := m["ddns_hostname"].(map[string]any); code != 201 || d["expression"] != `concat("a", "b")` {
		t.Fatal(code, m["ddns_hostname"])
	}
	if n := ddnsCount(t, f, m["id"].(string)); n != 1 {
		t.Errorf("ddns-hostname params: %d", n)
	}
}
