package exprjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/expr"
)

// sample is a representative expression of one catalogue entry and the
// context it is parsed in.
type sample struct {
	text string
	ctx  expr.Type
}

const (
	b = expr.Boolean
	d = expr.Data
	n = expr.Numeric
)

// samples covers every catalogue entry Mooring writes.
var samples = map[string][]sample{
	"check":            {{`check "default"`, b}},
	"exists":           {{`exists host-name`, b}, {`exists agent.circuit-id`, b}},
	"defined":          {{`defined(foo)`, b}},
	"known":            {{`known`, b}},
	"static":           {{`static`, b}},
	"not":              {{`not known`, b}, {`not (known and static)`, b}},
	"=":                {{`option host-name = "a"`, b}, {`lease-time = 5`, b}},
	"!=":               {{`lease-time != 5`, b}},
	"~=":               {{`option host-name ~= "^a"`, b}},
	"~~":               {{`option host-name ~~ "^A"`, b}},
	"and":              {{`known and static`, b}, {`(known or static) and not (lease-time = 1)`, b}},
	"or":               {{`known or static or exists host-name`, b}},
	"substring":        {{`substring(option host-name, 0, 3)`, d}},
	"suffix":           {{`suffix(option host-name, 2)`, d}},
	"lcase":            {{`lcase(option host-name)`, d}},
	"ucase":            {{`ucase(hardware)`, d}},
	"concat":           {{`concat("a", "b", 01:02)`, d}},
	"binary-to-ascii":  {{`binary-to-ascii(16, 8, ":", hardware)`, d}},
	"reverse":          {{`reverse(1, hardware)`, d}},
	"pick-first-value": {{`pick-first-value(option host-name, "x")`, d}, {`pick(null)`, d}},
	"option":           {{`option host-name`, d}, {`option dhcp6.client-id`, d}},
	"config-option":    {{`config-option domain-name`, d}},
	"hardware":         {{`hardware`, d}},
	"leased-address":   {{`leased-address`, d}},
	"filename":         {{`filename`, d}},
	"server-name":      {{`server-name`, d}},
	"null":             {{`null`, d}},
	"host-decl-name":   {{`host-decl-name`, d}},
	"packet":           {{`packet(0, 4)`, d}},
	"encode-int":       {{`encode-int(lease-time, 32)`, d}},
	"gethostname":      {{`gethostname()`, d}},
	"gethostbyname":    {{`gethostbyname("example.org")`, d}},
	"v6relay":          {{`v6relay(1, option dhcp6.client-id)`, d}},
	"<string>":         {{`"a\"b\001é"`, d}},
	"<hex>":            {{`01:02:FF`, d}, {`ab`, d}},
	"extract-int":      {{`extract-int(option host-name, 16)`, n}},
	"lease-time":       {{`lease-time`, n}},
	"client-state":     {{`client-state`, n}},
	"<number>":         {{`42`, n}},
	"+":                {{`1 + 2`, n}, {`1 + 2 * 3`, n}, {`(1 + 2) * 3`, n}},
	"*":                {{`lease-time * 2`, n}},
	"/":                {{`lease-time / 2`, n}},
	"%":                {{`lease-time % 2`, n}},
	"&":                {{`lease-time & 255`, n}},
	"|":                {{`lease-time | 1`, n}},
	"^":                {{`lease-time ^ 1`, n}},
	"<variable>":       {{`myvar`, d}, {`myvar = "x"`, b}},
	"<funcall>":        {{`myfunc(1, "a", known)`, d}},
}

// skipped are catalogue entries with no sample, and why.
var skipped = map[string]string{
	"-":         "dhcpd 4.4.3-P1 never lexes MINUS, so no text has it",
	"<arg>":     "internal to user function calls; no text form",
	"execute":   "unsupported (see TestDecodeRefusesUnsupported)",
	"ns-update": "unsupported",
	"update":    "unsupported",
	"delete":    "unsupported",
}

var allFlags = Defs{Flags: expr.Packet | expr.Lease | expr.ClientState}

func text(s string) json.RawMessage {
	raw, _ := json.Marshal(map[string]string{"text": s})
	return raw
}

func TestRoundTripCatalogue(t *testing.T) {
	for _, c := range expr.Constants() {
		samples[c] = []sample{{c, n}}
	}
	for _, name := range expr.Names() {
		ss, ok := samples[name]
		if !ok {
			if _, skip := skipped[name]; !skip {
				t.Errorf("catalogue entry %q has no round-trip sample", name)
			}
			continue
		}
		for _, s := range ss {
			n1, err := Decode(text(s.text), s.ctx, allFlags)
			if err != nil {
				t.Errorf("%s: Decode text %q: %v", name, s.text, err)
				continue
			}
			t1, err := expr.Format(n1, s.ctx)
			if err != nil {
				t.Errorf("%s: Format %q: %v", name, s.text, err)
				continue
			}
			j, err := Encode(n1)
			if err != nil {
				t.Errorf("%s: Encode %q: %v", name, s.text, err)
				continue
			}
			if strings.Contains(string(j), `"text"`) || strings.Contains(string(j), "paren") {
				t.Errorf("%s: tree %s has a text or paren node", name, j)
			}
			n2, err := Decode(j, s.ctx, allFlags)
			if err != nil {
				t.Errorf("%s: Decode tree %s: %v", name, j, err)
				continue
			}
			t2, err := expr.Format(n2, s.ctx)
			if err != nil || t2 != t1 {
				t.Errorf("%s: text %q -> tree %s -> text %q (%v), want %q", name, s.text, j, t2, err, t1)
				continue
			}
			// Trees are compared by their Format text (t2 == t1 above), not
			// expr.Equal: a non-UTF-8 string comes back as hex data, the
			// same constant to dhcpd but another node.
			// tree -> text -> tree.
			n3, err := Decode(text(t2), s.ctx, allFlags)
			if err != nil {
				t.Errorf("%s: Decode canonical text %q: %v", name, t2, err)
				continue
			}
			j3, err := Encode(n3)
			if err != nil || string(j3) != string(j) {
				t.Errorf("%s: tree %s -> text %q -> tree %s (%v)", name, j, t2, j3, err)
			}
		}
	}
}

func TestEncodeShape(t *testing.T) {
	for _, c := range []struct {
		text string
		ctx  expr.Type
		want string
	}{
		{`(known or static) and not exists dhcp.host-name`, b,
			`{"op":"and","left":{"op":"or","left":{"call":"known"},"right":{"call":"static"}},"right":{"not":{"call":"exists","args":[{"option":"host-name"}]}}}`},
		{`substring(option agent.circuit-id, 0, 3) = 01:0a`, b,
			`{"op":"=","left":{"call":"substring","args":[{"option":"agent.circuit-id"},{"number":0},{"number":3}]},"right":{"hex":"01:0a"}}`},
		{`defined(myvar) or myvar = "x"`, b,
			`{"op":"or","left":{"call":"defined","args":[{"var":"myvar"}]},"right":{"op":"=","left":{"var":"myvar"},"right":{"string":"x"}}}`},
	} {
		got, err := Decode(text(c.text), c.ctx, Defs{})
		if err != nil {
			t.Fatalf("%q: %v", c.text, err)
		}
		j, err := Encode(got)
		if err != nil {
			t.Fatalf("%q: %v", c.text, err)
		}
		if string(j) != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.text, j, c.want)
		}
	}
}

func TestEncodeNonUTF8StringAsHex(t *testing.T) {
	j, err := Encode(&expr.Literal{Kind: expr.LitString, Bytes: []byte{0xff, 'a'}})
	if err != nil || string(j) != `{"hex":"ff:61"}` {
		t.Fatalf("got %s, %v", j, err)
	}
}

func TestEncodeRefusesBrokenTree(t *testing.T) {
	if _, err := Encode(&expr.Not{}); err == nil {
		t.Fatal("nil operand encoded")
	}
}

// errOf returns the single Error of err.
func errOf(t *testing.T, err error) Error {
	t.Helper()
	var es Errors
	if !errors.As(err, &es) || len(es) == 0 {
		t.Fatalf("error %v is not Errors", err)
	}
	return es[0]
}

func TestDecodeTypeErrorNamesPath(t *testing.T) {
	raw := `{"op":"and","left":{"call":"known"},"right":{"op":"=",
		"left":{"call":"substring","args":[{"string":"a"},{"string":"x"},{"number":1}]},
		"right":{"string":"b"}}}`
	_, err := Decode(json.RawMessage(raw), b, Defs{})
	e := errOf(t, err)
	if e.Path != "right.left.args[1]" || e.Code != "type-mismatch" {
		t.Fatalf("got %+v", e)
	}
}

func TestDecodeErrors(t *testing.T) {
	opts := resolver{"": {"host-name": true}}
	for _, c := range []struct {
		raw        string
		ctx        expr.Type
		defs       Defs
		path, code string
	}{
		{`{"number":1}`, d, Defs{}, "", "type-mismatch"},
		{`{"hex":"01"}`, n, Defs{}, "", "type-mismatch"},
		{`{"op":"=","left":{"number":1},"right":{"string":"a"}}`, b, Defs{}, "right", "type-mismatch"},
		{`{"not":{"call":"hardware"}}`, b, Defs{}, "not", "type-mismatch"},
		{`{"call":"known"}`, b, Defs{Flags: expr.Lease}, "", "no-meaning"},
		{`{"call":"concat","args":[{"string":"a"},{"call":"leased-address"}]}`, d, Defs{Flags: expr.Packet}, "args[1]", "no-meaning"},
		{`{"call":"substring","args":[{"string":"a"}]}`, d, Defs{}, "", "arity-mismatch"},
		{`{"call":"execute","args":[{"string":"x"}]}`, d, Defs{}, "", "unsupported"},
		{`{"call":"nosuch","args":[{"string":"x"}]}`, d, Defs{Funcs: map[string]int{}}, "", "unknown-function"},
		{`{"call":"f","args":[{"string":"x"}]}`, d, Defs{Funcs: map[string]int{"f": 2}}, "", "user-arity"},
		{`{"call":"lcase","args":[{"option":"nosuch"}]}`, d, Defs{Options: opts}, "args[0]", "unknown-option"},
		{`{"call":"exists","args":[{"option":"dhcp.nosuch"}]}`, b, Defs{Options: opts}, "args[0]", "unknown-option"},
		// Shape errors.
		{`[]`, b, Defs{}, "", "shape"},
		{`null`, b, Defs{}, "", "shape"},
		{`{}`, b, Defs{}, "", "shape"},
		{`{"call":"known","not":{"call":"static"}}`, b, Defs{}, "", "shape"},
		{`{"call":"known","bogus":1}`, b, Defs{}, "", "shape"},
		{`{"not":{"text":"known"}}`, b, Defs{}, "not", "shape"},
		{`{"text":"known","call":"known"}`, b, Defs{}, "", "shape"},
		{`{"op":"and","left":{"call":"known"}}`, b, Defs{}, "", "shape"},
		{`{"op":"-","left":{"number":1},"right":{"number":1}}`, n, Defs{}, "", "shape"},
		{`{"op":"xor","left":{"call":"known"},"right":{"call":"known"}}`, b, Defs{}, "", "shape"},
		{`{"call":"and","args":[{"call":"known"},{"call":"known"}]}`, b, Defs{}, "", "shape"},
		{`{"call":"option","args":[{"option":"host-name"}]}`, d, Defs{}, "", "shape"},
		{`{"call":"<string>"}`, d, Defs{}, "", "shape"},
		{`{"call":""}`, d, Defs{}, "", "shape"},
		{`{"call":"myfunc"}`, d, Defs{}, "", "shape"},
		{`{"call":"lcase","args":{"string":"a"}}`, d, Defs{}, "args", "shape"},
		{`{"number":-1}`, n, Defs{}, "", "shape"},
		{`{"number":1.5}`, n, Defs{}, "", "shape"},
		{`{"number":"1"}`, n, Defs{}, "", "shape"},
		{`{"number":99999999999999999999}`, n, Defs{}, "", "shape"},
		{`{"hex":""}`, d, Defs{}, "", "shape"},
		{`{"hex":"1:2gg"}`, d, Defs{}, "", "shape"},
		{`{"hex":"123"}`, d, Defs{}, "", "shape"},
		{`{"string":1}`, d, Defs{}, "", "shape"},
		{`{"option":"a.b.c"}`, d, Defs{}, "", "shape"},
		{`{"option":"1x"}`, d, Defs{}, "", "shape"},
		{`{"option":"bad name"}`, d, Defs{}, "", "shape"},
		{`{"var":""}`, d, Defs{}, "", "shape"},
		{`{"call":"exists","args":[{"string":"x"}]}`, b, Defs{}, "args[0]", "shape"},
		{`{"call":"defined","args":[{"string":"x"}]}`, b, Defs{}, "args[0]", "shape"},
		{`{"call":"check","args":[{"string":"other"}]}`, b, Defs{}, "args[0]", "shape"},
		{`{"call":"gethostbyname","args":[{"var":"x"}]}`, d, Defs{}, "args[0]", "shape"},
		{`{"call":"extract-int","args":[{"string":"x"},{"number":12}]}`, n, Defs{}, "args[1]", "shape"},
		// A tree that type-checks but has no dhcpd text: a number read
		// in a user function's argument is hex data.
		{`{"call":"myfunc","args":[{"number":1}]}`, d, Defs{}, "", "unrenderable"},
		// Text form.
		{`{"text":"known and"}`, b, Defs{}, "text", "syntax"},
		{`{"text":"known static"}`, b, Defs{}, "text", "syntax"},
		{`{"text":""}`, b, Defs{}, "text", "syntax"},
		{`{"text":"\"open"}`, b, Defs{}, "text", "syntax"},
		{`{"text":1}`, b, Defs{}, "text", "shape"},
		{`{"text":"hardware"}`, b, Defs{}, "text", "type-mismatch"},
		{`{"text":"option nosuch"}`, d, Defs{Options: opts}, "text", "unknown-option"},
	} {
		_, err := Decode(json.RawMessage(c.raw), c.ctx, c.defs)
		if err == nil {
			t.Errorf("%s: accepted", c.raw)
			continue
		}
		var es Errors
		if !errors.As(err, &es) || len(es) == 0 {
			t.Errorf("%s: error %v is not Errors", c.raw, err)
			continue
		}
		if e := es[0]; e.Path != c.path || e.Code != c.code || e.Message == "" {
			t.Errorf("%s: got %+v, want path %q code %q", c.raw, e, c.path, c.code)
		}
	}
}

func TestDecodeDepthLimit(t *testing.T) {
	raw := strings.Repeat(`{"not":`, expr.MaxDepth+1) + `{"call":"known"}` + strings.Repeat(`}`, expr.MaxDepth+1)
	e := errOf(t, func() error { _, err := Decode(json.RawMessage(raw), b, Defs{}); return err }())
	if e.Code != "shape" {
		t.Fatalf("got %+v", e)
	}
	// A long left associative chain is flat and allowed, as in the parser.
	chain := `{"call":"known"}`
	for range expr.MaxDepth + 10 {
		chain = `{"op":"or","left":` + chain + `,"right":{"call":"static"}}`
	}
	if _, err := Decode(json.RawMessage(chain), b, Defs{}); err != nil {
		t.Fatalf("long chain: %v", err)
	}
}

func TestDecodeDefaultSpace(t *testing.T) {
	for _, raw := range []string{`{"option":"dhcp.host-name"}`, `{"text":"option dhcp.host-name"}`, `{"option":"host-name"}`} {
		got, err := Decode(json.RawMessage(raw), d, Defs{})
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if o, ok := got.(*expr.OptionRef); !ok || o.Space != "" || o.Name != "host-name" {
			t.Errorf("%s: got %#v", raw, got)
		}
	}
}

func TestDecodeCanonicalCallNames(t *testing.T) {
	got, err := Decode(json.RawMessage(`{"call":"LCASE","args":[{"call":"Pick","args":[{"call":"Null"}]}]}`), d, Defs{})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := expr.Format(got, d); s != "lcase(pick-first-value(null))" {
		t.Fatalf("got %q", s)
	}
	// A user function keeps its spelling and is matched case-insensitively.
	got, err = Decode(json.RawMessage(`{"call":"MyFunc","args":[{"string":"a"}]}`), d, Defs{Funcs: map[string]int{"myfunc": 1}})
	if err != nil {
		t.Fatal(err)
	}
	if c := got.(*expr.Call); c.Name != "MyFunc" || c.T != expr.Any {
		t.Fatalf("got %#v", c)
	}
}

func TestErrorsMessage(t *testing.T) {
	err := Errors{{Path: "args[1]", Code: "type-mismatch", Message: "wrong type"}, {Code: "shape", Message: "bad"}}
	if got := err.Error(); got != "args[1]: wrong type; bad" {
		t.Fatalf("got %q", got)
	}
}

// resolver is an OptionResolver over a fixed set: space -> name -> known.
type resolver map[string]map[string]bool

func (r resolver) Option(space, name string) bool { return r[space][name] }

// TestDecodeNodeLimit: a tree of more than MaxNodes nodes is a shape error
// at the node past the limit; one of exactly MaxNodes nodes decodes.
func TestDecodeNodeLimit(t *testing.T) {
	tree := func(n int) json.RawMessage {
		args := strings.TrimSuffix(strings.Repeat(`{"string":"a"},`, n-1), ",")
		return json.RawMessage(`{"call":"concat","args":[` + args + `]}`)
	}
	e := errOf(t, func() error { _, err := Decode(tree(MaxNodes+1), expr.Data, Defs{}); return err }())
	if e.Code != CodeShape || e.Path != fmt.Sprintf("args[%d]", MaxNodes-1) || !strings.Contains(e.Message, "10000") {
		t.Fatalf("got %+v", e)
	}
	if _, err := Decode(tree(MaxNodes), expr.Data, Defs{}); err != nil {
		var es Errors
		if !errors.As(err, &es) || es[0].Code == CodeShape {
			t.Fatalf("MaxNodes nodes: %v", err)
		}
	}
}
