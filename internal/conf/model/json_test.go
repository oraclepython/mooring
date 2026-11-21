package model

import (
	"encoding/json"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

func mustAddr(s string) Addr { return Addr{IP: netip.MustParseAddr(s)} }

const testSecret = "c2VjcmV0c2VjcmV0"

// fullModel covers every item kind, value kind, expression node kind and
// comment kind.
func fullModel() *Model {
	optHost := &expr.OptionRef{Space: "dhcp", Name: "host-name"}
	str := func(s string) *expr.Literal { return &expr.Literal{Kind: expr.LitString, Bytes: []byte(s)} }
	cond := &expr.Binary{Op: "=", L: optHost, R: str("x")}
	c := func(text string, k CommentKind) []Comment { return []Comment{{Text: text, Kind: k}} }
	m := &Model{Version: ModelVersion, Global: &Global{
		Comments: c("# interior", Interior),
		Body: []GlobalItem{
			&FreeComment{Lines: []string{"# ns10", "# managed by Mooring"}},
			&Param{Name: "authoritative", Comments: c("# before", Before)},
			&Param{Name: "default-lease-time", Args: []Value{LeaseTime{Seconds: 600}}, Comments: c("# ten minutes", Inline)},
			&Param{Name: "max-lease-time", Args: []Value{LeaseTime{Infinite: true}}},
			&Param{Name: "ddns-update-style", Args: []Value{Enum("interim")}},
			&Param{Name: "ddns-updates", Args: []Value{Flag(true)}},
			&Param{Name: "filename", Args: []Value{Text("pxe\x00\xff")}},
			&Param{Name: "omapi-key", Args: []Value{Identifier("omapi")}},
			&Param{Name: "next-server", Args: []Value{mustAddr("192.0.2.5")}},
			&Param{Name: "server-identifier", Args: []Value{HostName("ns10.example.net")}},
			&Param{Name: "local-port", Args: []Value{Integer(67)}},
			&Permit{Keyword: "allow unknown-clients"},
			&Option{Op: OpOption, Space: "dhcp", Name: "domain-name-servers", Values: []Value{mustAddr("192.0.2.53"), mustAddr("192.0.2.54")}},
			&Option{Op: OpSupersede, Space: "dhcp", Name: "host-name", Expr: &expr.Call{Name: "concat", Args: []expr.Node{str("h-"), &expr.Call{Name: "binary-to-ascii", Args: []expr.Node{&expr.Literal{Kind: expr.LitNumber, Num: 16}, &expr.Literal{Kind: expr.LitNumber, Num: 8}, str(":"), &expr.Literal{Kind: expr.LitHex, Bytes: []byte{1, 2}}}, T: expr.Data}}, T: expr.Data}},
			&Option{Op: OpSend, Space: "dhcp", Name: "domain-search", Values: []Value{DomainList{"example.net", "example.org"}}},
			&OptionDefinition{Space: "site", Name: "pxe-path", Code: 224, Format: "t"},
			&OptionSpace{Name: "site", CodeWidth: 1, LengthWidth: 1, HashSize: 3},
			&Key{Name: "rndc-key", Body: []KeyItem{
				&Param{Name: "algorithm", Args: []Value{Identifier("hmac-sha256")}},
				&Param{Name: "secret", Args: []Value{Secret(testSecret)}},
			}},
			&Zone{Name: "example.net.", Comments: c("# fwd", Trailing), Body: []ZoneItem{
				&Param{Name: "primary", Args: []Value{mustAddr("127.0.0.1")}},
				&Param{Name: "key", Args: []Value{Identifier("rndc-key")}},
			}},
			&FailoverPeer{Name: Text("fo"), Body: []FailoverPeerItem{
				&Param{Name: "primary"},
				&Param{Name: "address", Args: []Value{mustAddr("192.0.2.1")}},
				&Param{Name: "hba", Args: []Value{HexData{0xff, 0}}},
			}},
			&Class{Keyword: "class", Name: Text("phones"), Body: []ClassItem{
				&ClassExpr{Keyword: "match if", Expr: cond},
				&Param{Name: "lease limit", Args: []Value{Integer(4)}},
			}},
			&Subclass{Class: Text("phones"), Data: HexData{1, 2}},
			&SharedNetwork{Name: "lan", Body: []SharedNetworkItem{
				&Subnet{Network: netip.MustParseAddr("192.0.2.0"), Netmask: netip.MustParseAddr("255.255.255.0"), Body: []SubnetItem{
					&Range{Low: netip.MustParseAddr("192.0.2.10"), High: netip.MustParseAddr("192.0.2.20")},
					&Pool{Body: []PoolItem{
						&Range{DynamicBootp: true, Low: netip.MustParseAddr("192.0.2.30")},
						&Permit{Keyword: "allow after", Args: []Value{Date{Epoch: true, Unix: 5}}},
						&Permit{Keyword: "deny members of", Args: []Value{Text("phones")}},
						&Param{Name: "failover peer", Args: []Value{Text("fo")}},
						&Param{Name: "db-time-format", Args: []Value{Enum("local")}},
						&Permit{Keyword: "allow after", Args: []Value{Date{Never: true}}},
					}},
				}},
			}},
			&Group{ID: "group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0001", Body: []GroupItem{
				&Host{Name: "pc1", Comments: c("# lab", Section), Body: []HostItem{
					&Hardware{MAC: MAC{Type: "ethernet", Addr: []byte{0, 0x1a, 0x2b, 3, 4, 5}}},
					&FixedAddress{Addrs: []Value{mustAddr("192.0.2.40"), HostName("pc1.example.net")}},
					&HostIdentifier{Space: "agent", Name: "circuit-id", Values: []Value{Text("p1")}},
					&Param{Name: "uid", Args: []Value{HexData{1, 0xaa}}},
				}},
			}},
			&If{ID: "if=01a24152-7c3e-7a10-9f2b-5d8e1c0a000a", Cond: cond, Body: []ExecItem{
				&Set{Name: "v", Expr: str("a")},
				&Log{Priority: "info", Expr: &expr.VarRef{Name: "v"}},
			}, Elsifs: []*Elsif{{Cond: &expr.Not{X: cond}, Body: []ExecItem{&Unset{Name: "v"}}}},
				Else: &Else{Body: []ExecItem{&Eval{Expr: &expr.Paren{X: optHost}}}}},
			&Switch{ID: "switch=01a24152-7c3e-7a10-9f2b-5d8e1c0a000b", Expr: optHost, Body: []SwitchItem{
				&Case{Value: str("a")},
				&Add{Class: Text("phones")},
				&Break{},
				&SwitchDefault{},
				&Break{},
			}},
			&On{ID: "on=01a24152-7c3e-7a10-9f2b-5d8e1c0a000c", Events: []string{"commit", "expiry"}, Body: []ExecItem{&Set{Name: "w", Define: true, Expr: str("b")}}},
			&Define{ID: "define=01a24152-7c3e-7a10-9f2b-5d8e1c0a000d", Name: "f", Params: []string{"a"}, Body: []ExecItem{&Return{Expr: &expr.VarRef{Name: "a"}}}},
			&Verbatim{Words: []string{"ddns-txt", "=", `"x"`}},
		},
	}}
	m.fillIDs() // derived, so the same on every call
	return m
}

// collectKinds gathers every "kind" discriminator in decoded JSON.
func collectKinds(v any, out map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		if k, ok := v["kind"].(string); ok {
			out[k] = true
		}
		for _, x := range v {
			collectKinds(x, out)
		}
	case []any:
		for _, x := range v {
			collectKinds(x, out)
		}
	}
}

func TestJSONRoundTrip(t *testing.T) {
	m := fullModel()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var got Model
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m, &got) {
		t.Fatalf("round trip differs:\n%s", b)
	}
	b2, err := json.Marshal(&got)
	if err != nil || string(b2) != string(b) {
		t.Fatalf("second encoding differs (err %v)", err)
	}
	if !strings.Contains(string(b), testSecret) {
		t.Error("the stored JSON must keep the secret (it is the storage format)")
	}
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	collectKinds(tree, seen)
	for k := range kindTypes {
		if !seen[k] {
			t.Errorf("kind %q not covered by the round-trip model", k)
		}
	}
	comments := map[CommentKind]bool{}
	walkComments(m, func(c Comment) { comments[c.Kind] = true })
	for k := Before; k <= Interior; k++ {
		if k != Free && !comments[k] {
			t.Errorf("comment kind %s not covered", k)
		}
	}
}

func TestMaskedHidesSecret(t *testing.T) {
	m := fullModel()
	masked, err := m.Masked()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(masked)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), testSecret) {
		t.Fatal("masked model still contains the secret")
	}
	if !strings.Contains(string(b), Redacted) {
		t.Fatal("masked model does not mark the secret as redacted")
	}
	if !reflect.DeepEqual(m, fullModel()) {
		t.Fatal("Masked changed the original model")
	}
	var key *Key
	for _, it := range masked.Global.Body {
		if k, ok := it.(*Key); ok {
			key = k
		}
	}
	if got := key.Body[1].(*Param).Args[0]; got != Secret(Redacted) {
		t.Fatalf("masked secret = %v", got)
	}
}

func TestUnknownVersionRefused(t *testing.T) {
	for _, in := range []string{
		`{"model_version":99,"global":{}}`,
		`{"model_version":0,"global":{}}`,
		`{"global":{}}`,
	} {
		var m Model
		if err := json.Unmarshal([]byte(in), &m); err == nil {
			t.Errorf("%s: accepted", in)
		}
	}
	if _, err := json.Marshal(&Model{Version: 7, Global: &Global{}}); err == nil {
		t.Error("marshalling an unknown version must fail")
	}
}

func TestDecodeRefusesMisplacedItems(t *testing.T) {
	// A Range is not a Host item; the error names the path, not the input.
	in := `{"model_version":1,"global":{"body":[{"kind":"host","name":"pc","body":[{"kind":"range","low":"192.0.2.1"}]}]}}`
	var m Model
	err := json.Unmarshal([]byte(in), &m)
	if err == nil {
		t.Fatal("range inside a host was accepted")
	}
	if strings.Contains(err.Error(), "192.0.2.1") || strings.Contains(err.Error(), `"pc"`) {
		t.Errorf("error carries input text: %v", err)
	}
}

func TestDecodeErrorsHideInput(t *testing.T) {
	for _, in := range []string{
		`{"model_version":1,"global":{"body":[{"kind":"param","name":"next-server","args":[{"kind":"addr","value":"SECRETVALUE"}]}]}}`,
		`{"model_version":1,"global":{"body":[{"kind":"SECRETVALUE"}]}}`,
		`{"model_version":1,"global":{"body":[{"kind":"param","SECRETVALUE":1}]}}`,
		`{"model_version":1,"global":{"body":[{"kind":"param","name":["SECRETVALUE"]}]}}`,
	} {
		var m Model
		err := json.Unmarshal([]byte(in), &m)
		if err == nil {
			t.Errorf("%s: accepted", in)
			continue
		}
		if strings.Contains(err.Error(), "SECRETVALUE") {
			t.Errorf("error carries input text: %v", err)
		}
	}
}

func TestKindsAreUnique(t *testing.T) {
	var names []string
	for k := range kindTypes {
		names = append(names, k)
	}
	slices.Sort(names)
	if len(slices.Compact(names)) != len(typeKinds) {
		t.Fatal("kind registry is not one-to-one")
	}
}

func TestDecodeRefusesNull(t *testing.T) {
	for _, in := range []string{
		`{"model_version":1,"global":{"body":[{"kind":"host","name":"pc","body":[null]}]}}`,
		`{"model_version":1,"global":{"body":[{"kind":"if","elsifs":[null]}]}}`,
		`{"model_version":1,"global":{"body":[null]}}`,
		`{"model_version":1,"global":{"body":null}}`,
		`{"model_version":1,"global":null}`,
		`{"model_version":1}`,
	} {
		var m Model
		if err := json.Unmarshal([]byte(in), &m); err == nil {
			t.Errorf("%s: accepted", in)
		}
	}
	if _, err := json.Marshal(&Model{Version: ModelVersion}); err == nil {
		t.Error("marshalling a model without Global must fail")
	}
}

func hostAndKey() (*Host, *Key) {
	for _, it := range fullModel().Global.Body {
		if g, ok := it.(*Group); ok {
			h := g.Body[0].(*Host)
			for _, it := range fullModel().Global.Body {
				if k, ok := it.(*Key); ok {
					return h, k
				}
			}
		}
	}
	panic("fixture changed")
}

func TestItemJSON(t *testing.T) {
	h, k := hostAndKey()
	b, err := MarshalItem(h)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"kind":"host"`) || !strings.Contains(string(b), `"kind":"hardware"`) {
		t.Fatalf("item JSON lacks kinds: %s", b)
	}
	var got *Host
	if err := UnmarshalItem(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h, got) {
		t.Fatalf("host round trip differs: %s", b)
	}
	var gi GlobalItem
	if err := UnmarshalItem(b, &gi); err != nil || !reflect.DeepEqual(gi, GlobalItem(h)) {
		t.Fatalf("decode into GlobalItem: %v", err)
	}
	var ki KeyItem
	if err := UnmarshalItem(b, &ki); err == nil {
		t.Error("a host decoded as a KeyItem")
	}
	var wrong *Subnet
	if err := UnmarshalItem(b, &wrong); err == nil {
		t.Error("a host decoded as a Subnet")
	}
	kb, err := MarshalItem(k)
	if err != nil || !strings.Contains(string(kb), testSecret) {
		t.Fatalf("stored key JSON must keep the secret (err %v)", err)
	}
	mb, err := MarshalItemMasked(k)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mb), testSecret) || !strings.Contains(string(mb), Redacted) {
		t.Fatalf("masked key JSON: %s", mb)
	}
	sb, err := MarshalItemMasked(Secret(testSecret))
	if err != nil || strings.Contains(string(sb), testSecret) {
		t.Fatalf("masked bare secret: %s (err %v)", sb, err)
	}
}

func TestTextJSONStrict(t *testing.T) {
	var x Text
	if err := json.Unmarshal([]byte(`{"bytes":"/w==","extra":1}`), &x); err == nil {
		t.Error("extra key accepted")
	}
	if err := json.Unmarshal([]byte(`{"bytes":"/w=="}`), &x); err != nil || x != "\xff" {
		t.Errorf("bytes form: %q %v", x, err)
	}
}

func TestPositionFree(t *testing.T) {
	p := pos.Pos{Offset: 3, Line: 1, Col: 4}
	n := &expr.Binary{P: p, Op: "=", L: &expr.Call{P: p, Name: "f", Args: []expr.Node{&expr.VarRef{P: p, Name: "v"}}},
		R: &expr.Not{P: p, X: &expr.Paren{P: p, X: &expr.OptionRef{P: p, Space: "dhcp", Name: "x"}}}}
	got := PositionFree(n)
	want := &expr.Binary{Op: "=", L: &expr.Call{Name: "f", Args: []expr.Node{&expr.VarRef{Name: "v"}}},
		R: &expr.Not{X: &expr.Paren{X: &expr.OptionRef{Space: "dhcp", Name: "x"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("positions not stripped")
	}
	if n.P != p {
		t.Fatal("PositionFree changed its input")
	}
}

// TestMaskedNestedSecret: a secret inside Group -> Key is masked in every
// shown form (Masked model, masked item JSON of the enclosing region), and
// the storage form keeps it.
func TestMaskedNestedSecret(t *testing.T) {
	src := "group {\n\tkey k {\n\t\talgorithm hmac-md5;\n\t\tsecret " + testSecret + ";\n\t}\n}\n"
	m, _, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := m.Global.Body[0].(*Group)
	if !ok {
		t.Fatalf("first item is %T", m.Global.Body[0])
	}
	masked, err := m.Masked()
	if err != nil {
		t.Fatal(err)
	}
	mj, err := masked.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	gj, err := MarshalItemMasked(g)
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"Masked model": mj, "masked group": gj} {
		if strings.Contains(string(b), testSecret) || !strings.Contains(string(b), Redacted) {
			t.Errorf("%s: secret not masked", name)
		}
	}
	sj, err := MarshalItem(g)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sj), testSecret) {
		t.Error("storage form lost the secret")
	}
}

func TestModelV1Upgrade(t *testing.T) {
	var m Model
	if err := json.Unmarshal([]byte(`{"model_version":1,"global":{}}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != ModelVersion || ModelVersion != 3 || m.Profiles != nil {
		t.Fatalf("version %d profiles %v", m.Version, m.Profiles)
	}
}

func TestModelProfilesRoundTrip(t *testing.T) {
	m := &Model{Version: ModelVersion, Global: &Global{}, Profiles: map[string]json.RawMessage{"x": json.RawMessage(`{"a": 1}`)}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"profiles":{"x":{"a":1}}`) {
		t.Fatalf("no compact profiles: %s", b)
	}
	var got Model
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !got.ProfilesEqual(m) {
		t.Fatal("profiles differ after round trip")
	}
	b, err = json.Marshal(&Model{Version: ModelVersion, Global: &Global{}})
	if err != nil || strings.Contains(string(b), "profiles") {
		t.Fatalf("profiles written when none: %s %v", b, err)
	}
	mm, err := m.Masked()
	if err != nil || !mm.ProfilesEqual(m) {
		t.Fatalf("masked profiles: %v", err)
	}
}

func TestModelTopLevelRefusals(t *testing.T) {
	for _, in := range []string{
		`{"model_version":4,"global":{}}`,
		`{"model_version":2,"global":{},"profiles":{"x":1}}`,
		`{"model_version":2,"global":{},"foo":{}}`,
	} {
		var m Model
		if err := json.Unmarshal([]byte(in), &m); err == nil {
			t.Errorf("%s: accepted", in)
		}
	}
}

func TestProfilesEqual(t *testing.T) {
	mk := func(p map[string]string) *Model {
		m := &Model{}
		if p != nil {
			m.Profiles = map[string]json.RawMessage{}
			for k, v := range p {
				m.Profiles[k] = json.RawMessage(v)
			}
		}
		return m
	}
	for _, c := range []struct {
		a, b map[string]string
		want bool
	}{
		{nil, map[string]string{}, true},
		{map[string]string{"a": `{"a":1}`}, map[string]string{"a": `{ "a" : 1 }`}, true},
		{map[string]string{"a": `{"a":1}`}, map[string]string{"a": `{"a":2}`}, false},
		{map[string]string{"a": `{"a":1}`}, map[string]string{"b": `{"a":1}`}, false},
	} {
		if got := mk(c.a).ProfilesEqual(mk(c.b)); got != c.want {
			t.Errorf("%v vs %v: %v", c.a, c.b, got)
		}
	}
}

// v2JSON returns the model JSON of a small config as a revision stored before
// leg 13a: model_version 2, no entity ids except a legacy group and if id.
// extraHost, when set, is a host inserted before host a.
func v2JSON(t *testing.T, extraHost string) string {
	t.Helper()
	body := []GlobalItem{}
	if extraHost != "" {
		body = append(body, &Host{Name: extraHost})
	}
	body = append(body,
		&Host{Name: "a"},
		&Host{Name: "b"},
		&SharedNetwork{Name: "campus", Body: []SharedNetworkItem{
			&Subnet{Network: netip.MustParseAddr("192.0.2.0"), Netmask: netip.MustParseAddr("255.255.255.0"), Body: []SubnetItem{
				&Pool{Body: []PoolItem{&Range{Low: netip.MustParseAddr("192.0.2.10"), High: netip.MustParseAddr("192.0.2.20")}}},
			}},
		}},
		&Group{Name: "lab", Body: []GroupItem{&Host{Name: "c"}}},
		&If{Cond: &expr.Binary{Op: "=", L: &expr.OptionRef{Space: "dhcp", Name: "host-name"}, R: &expr.Literal{Kind: expr.LitString, Bytes: []byte("x")}}},
	)
	b, err := json.Marshal(&Model{Version: ModelVersion, Global: &Global{Body: body}})
	if err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	var strip func(any)
	strip = func(x any) {
		switch v := x.(type) {
		case map[string]any:
			delete(v, "id")
			switch v["kind"] {
			case "group":
				v["id"] = "g-0a1b2c3d"
			case "if":
				v["id"] = "b-0000abcd"
			}
			for _, y := range v {
				strip(y)
			}
		case []any:
			for _, y := range v {
				strip(y)
			}
		}
	}
	strip(x)
	x.(map[string]any)["model_version"] = 2
	out, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func decodeModel(t *testing.T, in string) *Model {
	t.Helper()
	var m Model
	if err := json.Unmarshal([]byte(in), &m); err != nil {
		t.Fatalf("decode: %v\n%s", err, in)
	}
	return &m
}

func idsOf(m *Model) []string {
	var out []string
	for _, x := range MooringIDs(m) {
		out = append(out, x.Path+"="+*x.ID)
	}
	return out
}

func entityByPath(t *testing.T, m *Model, path string) string {
	t.Helper()
	for _, x := range MooringIDs(m) {
		if x.Path == path {
			return *x.ID
		}
	}
	t.Fatalf("no entity at %s", path)
	return ""
}

func TestDecodeV2StableIDs(t *testing.T) {
	in := v2JSON(t, "")
	m1, m2 := decodeModel(t, in), decodeModel(t, in)
	if !slices.Equal(idsOf(m1), idsOf(m2)) {
		t.Fatalf("ids differ between decodes:\n%v\n%v", idsOf(m1), idsOf(m2))
	}
	for _, x := range MooringIDs(m1) {
		if _, ok := ParseID(*x.ID); !ok {
			t.Errorf("%s: id %q malformed", x.Path, *x.ID)
		}
	}
	out, err := json.Marshal(m1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"model_version":3`) {
		t.Fatalf("not written as version 3: %s", out)
	}
	m3 := decodeModel(t, string(out))
	if !slices.Equal(idsOf(m1), idsOf(m3)) {
		t.Fatalf("ids differ after v3 round trip:\n%v\n%v", idsOf(m1), idsOf(m3))
	}
}

func TestDecodeV2LegacyGroupID(t *testing.T) {
	m := decodeModel(t, v2JSON(t, ""))
	if got, want := entityByPath(t, m, "Global/Group(lab)#0"), DerivedID(KindGroup, "legacy\x00g-0a1b2c3d"); got != want {
		t.Errorf("group id %s, want %s", got, want)
	}
	if got, want := entityByPath(t, m, "Global/If#0"), DerivedID(KindIf, "legacy\x00b-0000abcd"); got != want {
		t.Errorf("if id %s, want %s", got, want)
	}
}

func TestDerivedNaturalKey(t *testing.T) {
	m := decodeModel(t, v2JSON(t, ""))
	if got, want := entityByPath(t, m, "Global/Host(a)#0"), DerivedID(KindHost, "\x00key\x00a"); got != want {
		t.Errorf("host a: %s, want %s", got, want)
	}
	// the subnet's parent is the shared network
	sn := entityByPath(t, m, "Global/SharedNetwork(campus)#0")
	sub := DerivedID(KindSubnet, sn+"\x00key\x00192.0.2.0/255.255.255.0")
	if got := entityByPath(t, m, "Global/SharedNetwork(campus)#0/Subnet(192.0.2.0 255.255.255.0)#0"); got != sub {
		t.Errorf("subnet: %s, want %s", got, sub)
	}
	pool := DerivedID(KindPool, sub+"\x00key\x00192.0.2.10-192.0.2.20")
	if got := entityByPath(t, m, "Global/SharedNetwork(campus)#0/Subnet(192.0.2.0 255.255.255.0)#0/Pool#0"); got != pool {
		t.Errorf("pool: %s, want %s", got, pool)
	}
}

func TestDerivedNaturalKeyTopSubnet(t *testing.T) {
	m := decodeModel(t, `{"model_version":2,"global":{"body":[{"kind":"subnet","network":"192.0.2.0","netmask":"255.255.255.0"}]}}`)
	if got, want := entityByPath(t, m, "Global/Subnet(192.0.2.0 255.255.255.0)#0"), DerivedID(KindSubnet, "\x00key\x00192.0.2.0/255.255.255.0"); got != want {
		t.Errorf("subnet: %s, want %s", got, want)
	}
}

func TestDerivedIDSurvivesInsert(t *testing.T) {
	before := entityByPath(t, decodeModel(t, v2JSON(t, "")), "Global/Host(a)#0")
	m := decodeModel(t, v2JSON(t, "z"))
	if got := entityByPath(t, m, "Global/Host(a)#0"); got != before {
		t.Errorf("host a id changed: %s -> %s", before, got)
	}
}

func TestDecodeV1(t *testing.T) {
	m := decodeModel(t, `{"model_version":1,"global":{"body":[{"kind":"host","name":"pc"}]}}`)
	if got, want := entityByPath(t, m, "Global/Host(pc)#0"), DerivedID(KindHost, "\x00key\x00pc"); got != want {
		t.Errorf("host: %s, want %s", got, want)
	}
}

func TestDecodeV3OldFormRefused(t *testing.T) {
	var m Model
	in := `{"model_version":3,"global":{"body":[{"kind":"group","id":"g-0a1b2c3d","body":[]}]}}`
	if err := json.Unmarshal([]byte(in), &m); err == nil {
		t.Fatal("old-form id accepted in a version 3 model")
	}
}

func TestDecodeV2LegacyDefineID(t *testing.T) {
	m := decodeModel(t, `{"model_version":2,"global":{"body":[{"kind":"define","id":"b-0000beef","name":"d"}]}}`)
	if got, want := entityByPath(t, m, "Global/Define(d)#0"), DerivedID(KindDefine, "legacy\x00b-0000beef"); got != want {
		t.Errorf("define id %s, want %s", got, want)
	}
}

// TestDerivedIDGolden pins the ids a v2 model JSON decodes to. These ids are
// permanent once stored, so a failure here means old revisions would
// re-derive other ids; never update the literals to make the test pass.
func TestDerivedIDGolden(t *testing.T) {
	const in = `{"global":{"body":[{"kind":"host","name":"a"},{"body":[{"body":[{"high":"192.0.2.20","kind":"range","low":"192.0.2.10"}],"kind":"pool"}],"kind":"subnet","netmask":"255.255.255.0","network":"192.0.2.0"},{"body":[{"kind":"host","name":"c"}],"kind":"group","name":"lab","id":"g-0a1b2c3d"},{"body":[{"kind":"host","name":"d"}],"kind":"group"},{"cond":{"kind":"binary","l":{"kind":"option-ref","name":"host-name","space":"dhcp"},"op":"=","r":{"bytes":"eA==","kind":"literal"}},"kind":"if","id":"b-0000abcd"},{"kind":"define","name":"d1","id":"b-0000beef"}]},"model_version":2}`
	got := idsOf(decodeModel(t, in))
	want := []string{
		"Global/Host(a)#0=host=19ebf84e-aa25-81d6-b86f-a3ae6b192c79",
		"Global/Subnet(192.0.2.0 255.255.255.0)#0=subnet=75b9334e-adbc-8481-832d-4c37c6994723",
		"Global/Subnet(192.0.2.0 255.255.255.0)#0/Pool#0=pool=5502e16d-16a1-84d7-a9c8-9521e35e62c2",
		"Global/Group(lab)#0=group=7616a3c1-5234-8200-96f6-732b46ef0b26",
		"Global/Group(lab)#0/Host(c)#0=host=c9e4e9c5-d6b5-82a8-bd5c-cddc9924a6e4",
		"Global/Group#0=group=d4f95b5c-7d51-8ed6-af91-a44d8e1a2bf9",
		"Global/Group#0/Host(d)#0=host=328ec52d-6d6c-8b12-bea1-9bc1c06a0d75",
		"Global/If#0=if=a1552be8-be9e-8d8f-8167-4d25cbddb948",
		"Global/Define(d1)#0=define=728c0a04-ed6e-860e-9fd3-823f7ec40ce1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("ids:\n%q\nwant\n%q", got, want)
	}
	if x := DerivedID(KindHost, "x"); x != "host=e79cac20-f7d5-8a0e-b25f-4b0d5480c1c0" {
		t.Errorf("DerivedID(KindHost, x) = %s", x)
	}
}

// TestJSONFromMainUnchanged: model JSON written by main (before Param had
// an expression) decodes, validates and re-encodes to the same bytes.
func TestJSONFromMainUnchanged(t *testing.T) {
	for _, name := range []string{"ns10-anon", "features"} {
		want, err := os.ReadFile("../../../testdata/conf/" + name + ".model.golden.json")
		if err != nil {
			t.Fatal(err)
		}
		var m Model
		if err := json.Unmarshal(want, &m); err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		got, err := m.MarshalJSON()
		if err != nil {
			t.Fatalf("%s: encode: %v", name, err)
		}
		if string(got) != string(want) {
			t.Errorf("%s: re-encoded JSON differs from main's", name)
		}
	}
}

// TestParamExprJSON: a Param with an expression round-trips through the
// optional "expr" key, and a Param with both arguments and an expression
// is refused.
func TestParamExprJSON(t *testing.T) {
	x := &expr.Call{Name: "concat", T: expr.Data, Args: []expr.Node{
		&expr.Literal{Kind: expr.LitString, Bytes: []byte("a")}, &expr.Literal{Kind: expr.LitString, Bytes: []byte("b")}}}
	m := &Model{Version: ModelVersion, Global: &Global{Body: []GlobalItem{&Param{Name: "ddns-hostname", Expr: x}}}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"expr":{"kind":"call"`) {
		t.Errorf("no expr key: %s", b)
	}
	var back Model
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if p := back.Global.Body[0].(*Param); p.Expr == nil || !expr.Equal(p.Expr, x) || p.Args != nil {
		t.Errorf("decoded %#v", p)
	}
	both := &Model{Version: ModelVersion, Global: &Global{Body: []GlobalItem{&Param{Name: "ddns-hostname", Args: []Value{Text("h")}, Expr: x}}}}
	if err := both.Validate(); err == nil {
		t.Error("Validate accepted a Param with both Args and Expr")
	}
}
