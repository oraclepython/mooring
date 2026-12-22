package api

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
)

const idsSrc = "host a {\n\thardware ethernet 00:00:00:00:00:01;\n\tfixed-address 192.0.2.5;\n}\n" +
	"host b {\n\thardware ethernet 00:00:00:00:00:02;\n\tfixed-address 192.0.2.6;\n}\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 192.0.2.100 192.0.2.120;\n\t}\n}\n"

// errAt is the first error's path and code of a refused request.
func errAt(t *testing.T, body []byte) (string, string) {
	t.Helper()
	var p struct {
		Errors []struct{ Path, Code string }
	}
	if err := json.Unmarshal(body, &p); err != nil || len(p.Errors) == 0 {
		t.Fatalf("no problem errors in %s", body)
	}
	return p.Errors[0].Path, p.Errors[0].Code
}

func TestIDsEndpoint(t *testing.T) {
	f, _ := hostFixture(t, idsSrc)
	for _, k := range model.Kinds {
		w := f.do("POST", "/v1/ids", f.authHdr(), `{"kind":"`+string(k)+`"}`)
		m := decodeObject(t, w)
		got, _ := m["id"].(string)
		if kind, ok := model.ParseID(got); w.Code != 200 || !ok || kind != k {
			t.Errorf("%s: %d %v", k, w.Code, m)
		}
	}
	for _, body := range []string{`{"kind":"hosts"}`, `{}`} {
		w := f.do("POST", "/v1/ids", f.authHdr(), body)
		path, code := errAt(t, w.Body.Bytes())
		if w.Code != 400 || path != "kind" || code != "invalid_kind" || !strings.HasPrefix(w.Body.String(), `{"type"`) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestEntityByIDOrder(t *testing.T) {
	f, _ := hostFixture(t, idsSrc)
	m := headModel(t, f)
	host := m.Global.Body[0].(*model.Host)
	sub := m.Global.Body[2].(*model.Subnet)
	code := func(err error) (int, string) {
		t.Helper()
		r, ok := err.(*draft.Refusal)
		if !ok {
			t.Fatalf("not a refusal: %v", err)
		}
		c := ""
		if len(r.Errors) > 0 {
			c = r.Errors[0].Code
		}
		return r.Status, c
	}
	_, err := entityByID(m, "dcasus", model.KindHost)
	if st, c := code(err); st != 400 || c != "invalid_id" {
		t.Errorf("malformed: %d %s", st, c)
	}
	_, err = entityByID(m, sub.ID, model.KindHost)
	if st, c := code(err); st != 400 || c != "wrong_kind" || !strings.Contains(err.(*draft.Refusal).Errors[0].Message, "takes a host id, not a subnet id") {
		t.Errorf("wrong kind: %d %s %v", st, c, err)
	}
	_, err = entityByID(m, sub.ID, model.KindHost, model.KindGroup)
	if !strings.Contains(err.(*draft.Refusal).Errors[0].Message, "a host or group id") {
		t.Errorf("message %v", err)
	}
	_, err = entityByID(m, model.NewID(model.KindHost), model.KindHost)
	if st, _ := code(err); st != 404 {
		t.Errorf("unknown: %v", err)
	}
	it, err := entityByID(m, host.ID, model.KindHost)
	if err != nil || it != host {
		t.Errorf("host: %v %v", it, err)
	}
}

func TestViewsCarryID(t *testing.T) {
	f, _ := subnetFixture(t, "failover peer \"fp\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n"+
		strings.Replace(idsSrc, "\t\trange", "\t\tfailover peer \"fp\";\n\t\trange", 1)+
		"shared-network sn {\n\tsubnet 10.9.0.0 netmask 255.255.255.0 {\n\t}\n}\nclass \"c\" {\n\tmatch hardware;\n}\nsubclass \"c\" \"x\" {\n}\n"+
		"key k {\n\talgorithm hmac-sha256;\n\tsecret "+fakeSecretA+";\n}\nzone z.example. {\n\tprimary 10.0.0.1;\n}\n"+
		"option space sp;\noption sp.x code 1 = text;\ngroup {\n}\n")
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	f.srv.RegisterClasses()
	f.srv.RegisterKeysZones()
	f.srv.RegisterFailoverPeers()
	f.srv.RegisterOptionDefs()
	m := headModel(t, f)
	byKind := map[model.Kind]string{}
	for _, e := range model.MooringIDs(m) {
		k, _ := model.KindOf(e.Item)
		if _, dup := byKind[k]; !dup {
			byKind[k] = *e.ID
		}
	}
	for _, tc := range []struct {
		kind model.Kind
		path string
	}{
		{model.KindHost, "/v1/reservations/{host:a}"}, {model.KindSubnet, "/v1/subnets/{subnet:192.0.2.0_24}"},
		{model.KindPool, "/v1/pools/{pool:192.0.2.0_24/192.0.2.100-192.0.2.120}"},
		{model.KindSharedNetwork, "/v1/shared-networks/{shared-network:sn}"}, {model.KindClass, "/v1/classes/{class:c}"},
		{model.KindSubclass, `/v1/subclasses/{subclass:c/"x"}`}, {model.KindKey, "/v1/keys/{key:k}"},
		{model.KindZone, "/v1/zones/{zone:z.example}"}, {model.KindFailoverPeer, "/v1/failover-peers/{failover-peer:fp}"},
		{model.KindOptionSpace, "/v1/option-spaces/{option-space:sp}"}, {model.KindOptionDef, "/v1/option-definitions/{option-definition:sp.x}"},
	} {
		w := f.do("GET", f.at(t, tc.path), f.authHdr(), "")
		v := decodeObject(t, w)
		if w.Code != 200 || byKind[tc.kind] == "" || v["id"] != byKind[tc.kind] {
			t.Errorf("%s: %d id %v, model %q", tc.path, w.Code, v["id"], byKind[tc.kind])
		}
	}
	for _, l := range []string{"reservations", "subnets", "shared-networks", "classes", "keys", "zones", "failover-peers", "option-spaces", "option-definitions", "groups"} {
		body := f.do("GET", "/v1/"+l, f.authHdr(), "").Body.String()
		if !strings.Contains(body, `"id":"`) {
			t.Errorf("list %s has no id: %s", l, body)
		}
	}
}

func TestPatchIDReadOnly(t *testing.T) {
	f, tag := subnetFixture(t, idsSrc)
	m := headModel(t, f)
	sub := m.Global.Body[2].(*model.Subnet)
	for _, path := range []string{"/v1/subnets/{subnet:192.0.2.0_24}", "/v1/reservations/{host:a}"} {
		w := f.do("PATCH", f.at(t, path), f.authHdr(), `{"id":"`+sub.ID+`"}`, "If-Match", tag)
		p, c := errAt(t, w.Body.Bytes())
		if w.Code != 400 || p != "id" || c != "read_only" {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestListByName(t *testing.T) {
	f, _ := hostFixture(t, idsSrc)
	list := func(q string) []any {
		m := decodeObject(t, f.do("GET", "/v1/reservations"+q, f.authHdr(), ""))
		return m["reservations"].([]any)
	}
	if got := list("?name=a"); len(got) != 1 || got[0].(map[string]any)["name"] != "a" {
		t.Errorf("name=a: %v", got)
	}
	if got := list("?name=nope"); len(got) != 0 {
		t.Errorf("name=nope: %v", got)
	}
	if got := list(""); len(got) != 2 {
		t.Errorf("no filter: %v", got)
	}
}

// TestListByNameOtherFamilies: the name filter matches each family's own
// name field.
func TestListByNameOtherFamilies(t *testing.T) {
	f, _ := subnetFixture(t, "key k {\n\talgorithm hmac-sha256;\n\tsecret "+fakeSecretA+";\n}\nclass \"c\" {\n\tmatch hardware;\n}\nsubclass \"c\" \"x\" {\n}\n"+
		"option space sp;\noption sp.x code 1 = text;\n")
	f.srv.RegisterClasses()
	f.srv.RegisterKeysZones()
	f.srv.RegisterOptionDefs()
	for _, tc := range []struct{ path, field, hit string }{
		{"/v1/keys", "keys", "k"}, {"/v1/classes", "classes", "c"}, {"/v1/subclasses", "subclasses", "%22x%22"},
		{"/v1/option-spaces", "option_spaces", "sp"}, {"/v1/option-definitions", "option_definitions", "sp.x"},
	} {
		n := func(q string) int {
			return len(decodeObject(t, f.do("GET", tc.path+q, f.authHdr(), ""))[tc.field].([]any))
		}
		if n("?name="+tc.hit) != 1 || n("?name=nope") != 0 || n("") != 1 {
			t.Errorf("%s: hit %d, miss %d, all %d", tc.path, n("?name="+tc.hit), n("?name=nope"), n(""))
		}
	}
}

func TestParentByID(t *testing.T) {
	f, tag := subnetFixture(t, idsSrc)
	m := headModel(t, f)
	sub := m.Global.Body[2].(*model.Subnet)
	code, v := f.write(t, "POST", "/v1/reservations", tag, `{"name":"c","mac":"02:00:00:00:00:cc","parent":"`+sub.ID+`"}`)
	if code != 201 || v["parent"] != sub.ID {
		t.Fatalf("create: %d %v", code, v)
	}
	got := decodeObject(t, f.do("GET", f.at(t, "/v1/reservations/{host:c}"), f.authHdr(), ""))
	if got["parent"] != sub.ID {
		t.Errorf("get: %v", got["parent"])
	}
	tag = f.etagNow(t)
	w := f.do("POST", "/v1/reservations", f.authHdr(), `{"name":"d","mac":"02:00:00:00:00:dd","parent":"subnet:192.0.2.0_24"}`, "If-Match", tag)
	if p, c := errAt(t, w.Body.Bytes()); w.Code != 400 || p != "parent" || c != "invalid_value" {
		t.Errorf("old form: %d %s", w.Code, w.Body.String())
	}
	w = f.do("POST", "/v1/reservations", f.authHdr(), `{"name":"d","mac":"02:00:00:00:00:dd","parent":"`+model.NewID(model.KindSubnet)+`"}`, "If-Match", tag)
	if p, c := errAt(t, w.Body.Bytes()); w.Code != 422 || p != "parent" || c != "unknown_parent" {
		t.Errorf("unknown: %d %s", w.Code, w.Body.String())
	}
}

// idOf is the id of the subnet ("subnet:10.0.0.0_24"), shared network
// ("shared-network:NAME"), named group ("group:NAME"), host, class,
// failover peer, subclass ("subclass:DATA", any spelling of the bytes, or
// "subclass:CLASS/DATA"), key, zone (name case and trailing dot ignored),
// option space, option definition ("option-definition:space.name") or pool
// ("pool:SUBNETKEY/LOW-HIGH") of the draft head; it fails the test unless
// exactly one entity matches.
func idOf(t *testing.T, f *fixture, ref string) string {
	t.Helper()
	kind, key, _ := strings.Cut(ref, ":")
	if kind == "option-definition" {
		kind = "option-def"
	}
	class, data, _ := strings.Cut(key, "/")
	sameData := func(sc *model.Subclass, class, key string) bool {
		v, ok := parseSubclassData(key)
		return ok && (class == "" || string(sc.Class) == class) && bytes.Equal(dataBytes(sc.Data), dataBytes(v))
	}
	var found []string
	for _, e := range model.MooringIDs(headModel(t, f)) {
		switch n := e.Item.(type) {
		case *model.Subnet:
			if kind == "subnet" && model.SubnetKey(n) == key {
				found = append(found, n.ID)
			}
			for _, it := range n.Body {
				if p, ok := it.(*model.Pool); ok && kind == "pool" && model.SubnetKey(n)+"/"+model.PoolKey(p) == key {
					found = append(found, p.ID)
				}
			}
		case *model.SharedNetwork:
			if kind == "shared-network" && n.Name == key {
				found = append(found, n.ID)
			}
		case *model.Group:
			if kind == "group" && n.Name == key {
				found = append(found, n.ID)
			}
		case *model.Host:
			if kind == "host" && n.Name == key {
				found = append(found, n.ID)
			}
		case *model.Class:
			if kind == "class" && string(n.Name) == key {
				found = append(found, n.ID)
			}
		case *model.FailoverPeer:
			if kind == "failover-peer" && string(n.Name) == key {
				found = append(found, n.ID)
			}
		case *model.Subclass:
			if kind == "subclass" && (sameData(n, "", key) || sameData(n, class, data)) {
				found = append(found, n.ID)
			}
		case *model.Key:
			if kind == "key" && n.Name == key {
				found = append(found, n.ID)
			}
		case *model.Zone:
			if kind == "zone" && zoneID(n.Name) == zoneID(key) {
				found = append(found, n.ID)
			}
		case *model.OptionSpace:
			if kind == "option-space" && n.Name == key {
				found = append(found, n.ID)
			}
		case *model.OptionDefinition:
			if kind == "option-def" && defKey(n) == key {
				found = append(found, n.ID)
			}
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d entities are %s in the draft head, want one", len(found), ref)
	}
	return found[0]
}
