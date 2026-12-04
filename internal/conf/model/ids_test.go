package model_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestNewIDForm(t *testing.T) {
	for _, k := range model.Kinds {
		id := model.NewID(k)
		re := regexp.MustCompile(`^` + regexp.QuoteMeta(string(k)) + `=[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
		if !re.MatchString(id) {
			t.Errorf("NewID(%s) = %q", k, id)
		}
		if got, ok := model.ParseID(id); !ok || got != k {
			t.Errorf("ParseID(%q) = %q, %v", id, got, ok)
		}
	}
}

func TestParseID(t *testing.T) {
	for _, bad := range []string{
		"hosts=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77",
		"host:01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77",
		"host=01A24152-7C3E-7A10-9F2B-5D8E1C0A4B77",
		"=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77",
		"host=", "host=01a24152",
	} {
		if _, ok := model.ParseID(bad); ok {
			t.Errorf("ParseID(%q) accepted", bad)
		}
	}
	if k, ok := model.ParseID("shared-network=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"); !ok || k != model.KindSharedNetwork {
		t.Errorf("shared-network id: %q, %v", k, ok)
	}
}

func TestDerivedIDStable(t *testing.T) {
	a := model.DerivedID(model.KindHost, "a")
	if a != model.DerivedID(model.KindHost, "a") {
		t.Error("not stable")
	}
	if a == model.DerivedID(model.KindHost, "b") || a == model.DerivedID(model.KindSubnet, "a") {
		t.Error("seed or kind ignored")
	}
	if !regexp.MustCompile(`^host=[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(a) {
		t.Errorf("form: %q", a)
	}
	if k, ok := model.ParseID(a); !ok || k != model.KindHost {
		t.Errorf("ParseID: %q %v", k, ok)
	}
}

func TestKindOf(t *testing.T) {
	for it, want := range map[any]model.Kind{
		&model.Host{}: model.KindHost, &model.Subnet{}: model.KindSubnet, &model.Pool{}: model.KindPool,
		&model.SharedNetwork{}: model.KindSharedNetwork, &model.Group{}: model.KindGroup,
		&model.Class{}: model.KindClass, &model.Subclass{}: model.KindSubclass, &model.Key{}: model.KindKey,
		&model.Zone{}: model.KindZone, &model.FailoverPeer{}: model.KindFailoverPeer, &model.If{}: model.KindIf,
		&model.Switch{}: model.KindSwitch, &model.On{}: model.KindOn, &model.Define{}: model.KindDefine,
		&model.OptionSpace{}: model.KindOptionSpace, &model.OptionDefinition{}: model.KindOptionDef,
	} {
		if got, ok := model.KindOf(it); !ok || got != want {
			t.Errorf("KindOf(%T) = %q, %v", it, got, ok)
		}
	}
	for _, it := range []any{&model.Global{}, &model.Option{}, &model.Param{}} {
		if _, ok := model.KindOf(it); ok {
			t.Errorf("KindOf(%T) true", it)
		}
	}
}

const allKindsSrc = `key "k1" {
	algorithm hmac-sha256;
	secret "c2VjcmV0";
}
zone example.org. {
	primary 192.0.2.53;
	key k1;
}
failover peer "fo" {
	primary;
	address 192.0.2.1;
	port 647;
	peer address 192.0.2.2;
	peer port 647;
	max-response-delay 30;
	max-unacked-updates 10;
	mclt 3600;
	split 128;
	load balance max seconds 3;
}
option space acme;
option acme.code code 1 = text;
class "c1" {
	match if option host-name = "x";
}
subclass "c1" "data1" {
	max-lease-time 10;
}
shared-network "sn" {
	subnet 192.0.2.0 netmask 255.255.255.0 {
		pool {
			failover peer "fo";
			range 192.0.2.10 192.0.2.20;
		}
	}
}
group "g1" {
	host h1 {
		hardware ethernet 00:00:5e:00:53:01;
		fixed-address 198.51.100.5;
	}
}
if option host-name = "a" {
	default-lease-time 600;
} else {
	default-lease-time 700;
}
switch (option host-name) {
case "d":
	max-lease-time 2;
	break;
default:
	max-lease-time 3;
}
on commit {
	set x = "1";
}
define f(a) {
	return a;
}
`

func allKindsModel(t *testing.T) *model.Model {
	t.Helper()
	m, _, err := model.FromFile(allKindsSrc)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAssignIDsAllKinds(t *testing.T) {
	m := allKindsModel(t)
	got := map[model.Kind]int{}
	parts := map[string]bool{}
	for _, x := range model.MooringIDs(m) {
		k, ok := model.KindOf(x.Item)
		if !ok {
			t.Errorf("%s: %T holds an id but has no kind", x.Path, x.Item)
			continue
		}
		if gk, ok := model.ParseID(*x.ID); !ok || gk != k {
			t.Errorf("%s: id %q is not of kind %s", x.Path, *x.ID, k)
			continue
		}
		u := (*x.ID)[strings.IndexByte(*x.ID, '=')+1:]
		if parts[u] {
			t.Errorf("%s: repeated uuid %s", x.Path, u)
		}
		parts[u] = true
		got[k]++
	}
	for _, k := range model.Kinds {
		if got[k] == 0 {
			t.Errorf("fixture has no %s", k)
		}
	}
}

func TestCheckIDsUUIDAcrossKinds(t *testing.T) {
	m := allKindsModel(t)
	var host *model.Host
	var sub *model.Subnet
	for _, x := range model.MooringIDs(m) {
		switch v := x.Item.(type) {
		case *model.Host:
			host = v
		case *model.Subnet:
			sub = v
		}
	}
	const u = "01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"
	host.ID, sub.ID = "host="+u, "subnet="+u
	err := m.Validate()
	if err == nil || !strings.Contains(err.Error(), "repeated id") {
		t.Fatalf("err = %v", err)
	}
}

func TestJSONRoundTripIDs(t *testing.T) {
	m := allKindsModel(t)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var m2 model.Model
	if err := json.Unmarshal(b, &m2); err != nil {
		t.Fatal(err)
	}
	ids := func(m *model.Model) string {
		var out []string
		for _, x := range model.MooringIDs(m) {
			out = append(out, x.Path+"="+*x.ID)
		}
		return strings.Join(out, "\n")
	}
	if ids(m) == "" || ids(m) != ids(&m2) {
		t.Errorf("ids changed:\n%s\n--\n%s", ids(m), ids(&m2))
	}
}

func TestFindByID(t *testing.T) {
	m := importGroups(t, "subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 10.0.0.10 10.0.0.20;\n\t}\n}\nhost h {\n\thardware ethernet 00:00:00:00:00:01;\n}\n")
	sub := m.Global.Body[0].(*model.Subnet)
	pool := sub.Body[0].(*model.Pool)
	host := m.Global.Body[1].(*model.Host)
	for _, tc := range []struct {
		id string
		it any
	}{{host.ID, host}, {pool.ID, pool}, {sub.ID, sub}} {
		it, path, ok := model.FindByID(m, tc.id)
		if !ok || it != tc.it || path == "" {
			t.Errorf("FindByID(%s) = %v %q %v", tc.id, it, path, ok)
		}
	}
	if _, _, ok := model.FindByID(m, model.NewID(model.KindHost)); ok {
		t.Error("unknown id found")
	}
}

func TestIDTaken(t *testing.T) {
	m := allKindsModel(t)
	var hostID string
	for _, x := range model.MooringIDs(m) {
		if _, ok := x.Item.(*model.Host); ok {
			hostID = *x.ID
			break
		}
	}
	if hostID == "" {
		t.Fatal("fixture has no host")
	}
	if !model.IDTaken(m, hostID) {
		t.Error("a host's id is not taken")
	}
	if !model.IDTaken(m, "subnet="+strings.TrimPrefix(hostID, "host=")) {
		t.Error("the same uuid of another kind is not taken")
	}
	if model.IDTaken(m, model.NewID(model.KindHost)) {
		t.Error("a fresh id is taken")
	}
}

func TestNameByID(t *testing.T) {
	m := allKindsModel(t)
	for _, x := range model.MooringIDs(m) {
		if h, ok := x.Item.(*model.Host); ok && h.Name != "" {
			if n, ok := model.NameByID(m, *x.ID); !ok || n != h.Name {
				t.Errorf("NameByID(%s) = %q, %v; want %q", *x.ID, n, ok, h.Name)
			}
			break
		}
	}
	if n, ok := model.NameByID(m, model.NewID(model.KindHost)); ok {
		t.Errorf("unknown id has a name %q", n)
	}
}

func TestNameByIDSubnetAndPool(t *testing.T) {
	m, _, err := model.FromFileNoSemantic("subnet 192.0.2.0 netmask 255.255.255.0 {\n pool { range 192.0.2.10 192.0.2.20; }\n pool { range 192.0.2.30; }\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	sn := m.Global.Body[0].(*model.Subnet)
	if n, ok := model.NameByID(m, sn.ID); !ok || n != "192.0.2.0_24" {
		t.Errorf("subnet name %q, %v", n, ok)
	}
	for i, want := range []string{"192.0.2.10-192.0.2.20", "192.0.2.30-192.0.2.30"} {
		p := sn.Body[i].(*model.Pool)
		if n, ok := model.NameByID(m, p.ID); !ok || n != want {
			t.Errorf("pool %d name %q, %v; want %q", i, n, ok, want)
		}
	}
}

// TestNameByIDFamilies: shared networks, classes and failover peers are
// named by their name, a subclass by its data (as the API shows it), and an
// anonymous group has no name.
func TestNameByIDFamilies(t *testing.T) {
	src := "class \"c1\" {\n}\nsubclass \"c1\" \"abc\";\nfailover peer \"fp\" {\n\tprimary;\n}\n" +
		"shared-network sn {\n}\ngroup {\n}\ngroup \"gn\" {\n}\n"
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	want := map[model.Kind]string{model.KindClass: "c1", model.KindSubclass: `"abc"`, model.KindFailoverPeer: "fp", model.KindSharedNetwork: "sn"}
	groups := 0
	for _, x := range model.MooringIDs(m) {
		k, _ := model.KindOf(x.Item)
		n, ok := model.NameByID(m, *x.ID)
		if k == model.KindGroup {
			groups++
			if g := x.Item.(*model.Group); (g.Name == "") == ok || ok && n != g.Name {
				t.Errorf("group %q: NameByID = %q, %v", g.Name, n, ok)
			}
			continue
		}
		if w, has := want[k]; has && (!ok || n != w) {
			t.Errorf("%s: NameByID = %q, %v; want %q", k, n, ok, w)
		}
	}
	if groups != 2 {
		t.Errorf("groups %d", groups)
	}
}
