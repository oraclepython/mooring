package model

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

func importFixture(t *testing.T, name string) (*Model, *ImportReport) {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/conf/" + name)
	if err != nil {
		t.Fatal(err)
	}
	m, rep, err := FromFileNoSemantic(string(b))
	if err != nil {
		t.Fatalf("FromFileNoSemantic(%s): %v", name, err)
	}
	return m, rep
}

// itemCounts counts every region and item in m by Go type name, and
// collects every value of type T it meets.
func itemCounts(m *Model) map[string]int {
	out := map[string]int{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Pointer:
			if v.IsNil() {
				return
			}
			if v.Elem().Kind() == reflect.Struct {
				out[v.Elem().Type().Name()]++
			}
			walk(v.Elem())
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Struct:
			if v.Type() == commentType || v.Type().PkgPath() != reflect.TypeFor[Model]().PkgPath() {
				return
			}
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		}
	}
	walk(reflect.ValueOf(m.Global))
	return out
}

// subnets returns every Subnet of m, in model order.
func subnets(m *Model) []*Subnet {
	var out []*Subnet
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if !v.IsNil() {
				if s, ok := v.Interface().(*Subnet); ok && v.Kind() == reflect.Pointer {
					out = append(out, s)
				}
				walk(v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Struct:
			if v.Type().PkgPath() != reflect.TypeFor[Model]().PkgPath() {
				return
			}
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		}
	}
	walk(reflect.ValueOf(m.Global))
	return out
}

func commentKinds(cs []Comment) map[CommentKind]int {
	out := map[CommentKind]int{}
	for _, c := range cs {
		out[c.Kind]++
	}
	return out
}

func TestImportNS10(t *testing.T) {
	m, rep := importFixture(t, "ns10-anon.conf")
	n := itemCounts(m)
	want := map[string]int{"Host": 70, "Subnet": 3, "Pool": 2, "Zone": 4, "Key": 1, "Verbatim": 34}
	for k, v := range want {
		if n[k] != v {
			t.Errorf("%s: got %d, want %d", k, n[k], v)
		}
	}
	if len(rep.Verbatim) != 34 || len(rep.Findings) != 34 {
		t.Errorf("report: %d verbatim, %d findings; want 34, 34", len(rep.Verbatim), len(rep.Findings))
	}
	for _, f := range rep.Findings {
		if f.Check != catalogue.CheckUnknown || f.Msg != "" || f.Keyword != "" {
			t.Errorf("report finding carries more than position and check: %+v", f)
		}
	}
	// Every Verbatim is a ddns-txt line.
	verb := 0
	var hostBefore, globalBefore int
	for _, gi := range m.Global.Body {
		switch it := gi.(type) {
		case *Param:
			globalBefore += commentKinds(it.Comments)[Before]
		case *Permit:
			globalBefore += commentKinds(it.Comments)[Before]
		case *Host:
			for _, hi := range it.Body {
				switch h := hi.(type) {
				case *Verbatim:
					verb++
					if len(h.Words) == 0 || h.Words[0] != "ddns-txt" {
						t.Errorf("verbatim item is not ddns-txt")
					}
				case *Option:
					hostBefore += commentKinds(h.Comments)[Before]
				}
			}
		}
	}
	if verb != 34 {
		t.Errorf("ddns-txt verbatim items in hosts: %d, want 34", verb)
	}
	if globalBefore != 2 || hostBefore != 2 {
		t.Errorf("before comments: %d global, %d host options; want 2, 2", globalBefore, hostBefore)
	}
	sectionSubnets, sectionLines := 0, 0
	for _, s := range subnets(m) {
		if k := commentKinds(s.Comments)[Section]; k > 0 {
			sectionSubnets++
			sectionLines += k
		}
	}
	if sectionSubnets != 2 || sectionLines != 4 {
		t.Errorf("section comments: %d subnets, %d lines; want 2, 4", sectionSubnets, sectionLines)
	}
	walkComments(m, func(c Comment) {
		if c.Kind == Free {
			t.Errorf("free comment in a Comments field")
		}
	})
	// The secret is typed.
	for _, gi := range m.Global.Body {
		if k, ok := gi.(*Key); ok {
			found := false
			for _, ki := range k.Body {
				if p, ok := ki.(*Param); ok && p.Name == "secret" {
					_, found = p.Args[0].(Secret)
				}
			}
			if !found {
				t.Error("key secret is not a Secret value")
			}
		}
	}
}

func TestImportFeatures(t *testing.T) {
	m, rep := importFixture(t, "features.conf")
	if len(rep.Verbatim) != 0 || len(rep.Findings) != 0 {
		t.Errorf("report not empty: %+v", rep)
	}
	n := itemCounts(m)
	for _, k := range []string{"SharedNetwork", "Subnet", "Pool", "Group", "Host", "Class", "Subclass",
		"Key", "Zone", "FailoverPeer", "If", "Elsif", "Else", "On", "Option", "Param", "Permit", "Range",
		"Hardware", "FixedAddress", "ClassExpr", "Log", "Set", "FreeComment"} {
		if n[k] == 0 {
			t.Errorf("no %s imported", k)
		}
	}
	kinds := map[CommentKind]int{}
	walkComments(m, func(c Comment) { kinds[c.Kind]++ })
	for _, k := range []CommentKind{Before, Inline, Trailing, Section, Interior} {
		if kinds[k] == 0 {
			t.Errorf("no %s comment anchored", k)
		}
	}
	if kinds[Free] != 0 {
		t.Errorf("free comments must be FreeComment items, got %d in Comments", kinds[Free])
	}
	// The Allman header comment of class "multi" and subnet 203.0.113.0 is
	// the block's inline comment.
	for _, gi := range m.Global.Body {
		switch it := gi.(type) {
		case *Class:
			if it.Name == "multi" && commentKinds(it.Comments)[Inline] != 1 {
				t.Errorf("class multi comments: %+v", it.Comments)
			}
		case *Subnet:
			if commentKinds(it.Comments)[Inline] != 1 {
				t.Errorf("subnet header comment not inline: %+v", it.Comments)
			}
		case *Host:
			// "# Section: hosts" precedes alpha (192.0.2.10), which is in
			// 192.0.2.0/24 inside shared-network "s".
			if commentKinds(it.Comments)[Section] != 0 {
				t.Errorf("section comment left on host %s", it.Name)
			}
		}
	}
	var sec int
	for _, s := range subnets(m) {
		if s.Network.String() == "192.0.2.0" {
			sec = commentKinds(s.Comments)[Section]
		}
	}
	if sec != 3 {
		t.Errorf("section comments on 192.0.2.0: %d, want 3", sec)
	}
	// Free groups: the header line, "# before beta", "# end of file".
	free := 0
	for _, gi := range m.Global.Body {
		if _, ok := gi.(*FreeComment); ok {
			free++
		}
	}
	if free != 3 {
		t.Errorf("free comment groups: %d, want 3", free)
	}
}

func TestImportExecutable(t *testing.T) {
	src := `define f(a, b) {
	return concat(a, b);
}
class "k" { match option vendor-class-identifier; }
switch (option host-name) {
case "a": log(info, "a"); break;
default:
	set y = "z";
}
`
	m, _, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	n := itemCounts(m)
	for k, v := range map[string]int{"Define": 1, "Return": 1, "Switch": 1, "Case": 1, "SwitchDefault": 1, "Log": 1, "Break": 1, "Set": 1} {
		if n[k] != v {
			t.Errorf("%s: got %d, want %d", k, n[k], v)
		}
	}
	d := m.Global.Body[0].(*Define)
	if d.Name != "f" || strings.Join(d.Params, ",") != "a,b" {
		t.Errorf("define: %q %q", d.Name, d.Params)
	}
	sw := m.Global.Body[2].(*Switch)
	if sw.Expr.Pos() != (pos.Pos{}) {
		t.Error("switch expression keeps a position")
	}
}

func refusedAt(t *testing.T, src string, line int) error {
	t.Helper()
	m, rep, err := FromFileNoSemantic(src)
	var pe *pos.Error
	if !errors.As(err, &pe) {
		t.Fatalf("want *pos.Error, got %v (model %v, report %v)", err, m, rep)
	}
	if pe.Pos.Line != line {
		t.Errorf("refused at line %d, want %d", pe.Pos.Line, line)
	}
	return err
}

func TestImportRefusesRejects(t *testing.T) {
	refusedAt(t, "host h { authoritative; }\n", 1)
	// An unknown statement dhcpd cannot read as an expression.
	refusedAt(t, "authoritative;\nfoo bar baz;\n", 2)
	// An unknown block.
	refusedAt(t, "\nfoo { }\n", 2)
	// A no-effect statement: Mooring does not accept what it reports.
	refusedAt(t, "host h {\n\tdefault-lease-time 600;\n\tfixed-address 192.0.2.1;\n\trange 192.0.2.1 192.0.2.2;\n}\n", 4)
	// The parser's own errors pass through.
	refusedAt(t, "host h {\n", 1)
	// split above 256 (server/confpars.c:1107).
	refusedAt(t, "failover peer \"p\" {\n\tsplit 257;\n}\n", 2)
}

func TestImportSecretNotInErrors(t *testing.T) {
	const secret = "c2VjcmV0c2VjcmV0"
	for _, src := range []string{
		"key k {\n\talgorithm hmac-sha256;\n\tsecret " + secret + ";\n}\nhost h { authoritative; }\n",
		"key k {\n\talgorithm hmac-sha256;\n\tsecret " + secret + " !!;\n}\n",
		"key k {\n\tsecret " + secret + ";\n}\nhost h { fixed-address " + secret + "/!; }\n",
	} {
		_, _, err := FromFileNoSemantic(src)
		if err == nil {
			t.Fatalf("no error for %q", src)
		}
		if strings.Contains(err.Error(), secret[:8]) {
			t.Errorf("error carries the secret: %v", err)
		}
	}
}

// TestImportCorpus: every leg-2/3/4 corpus fixture the checker accepts with
// no finding imports.
func TestImportCorpus(t *testing.T) {
	n := 0
	for _, fx := range catalogue.Corpus() {
		if !catalogue.MooringAccepts(fx) {
			continue
		}
		n++
		_, _, err := FromFileNoSemantic(fx.Text)
		if err != nil {
			t.Errorf("%s: %v", fx.Name, err)
		}
	}
	if n < 100 {
		t.Errorf("only %d accepted corpus fixtures", n)
	}
}

// With no semantic Analyzer registered, import refuses instead of
// skipping Mooring's own checks (controller ruling 6).
func TestImportNoAnalyzer(t *testing.T) {
	saved := analyzer
	t.Cleanup(func() { analyzer = saved })
	analyzer = nil
	if _, _, err := FromFile("subnet 192.0.2.0 netmask 255.255.255.0 { }\n"); !errors.Is(err, ErrNoSemantic) {
		t.Fatalf("err %v, want ErrNoSemantic", err)
	}
	analyzer = &Analyzer{Analyze: func(*Model) ([]SemanticFinding, error) { return nil, nil },
		DhcpdRefuses: func(CheckID) bool { return false }}
	if _, rep, err := FromFile("subnet 192.0.2.0 netmask 255.255.255.0 { }\n"); err != nil || rep.Semantic != nil {
		t.Fatalf("with an analyzer: err %v", err)
	}
}

// TestSectionGroupBeforeHostComments: a top-level comment group whose first
// line is only "#" characters, closed by a blank line right above a host
// that has before comments of its own, is that host's section group (the
// renderer writes a section and a head host's before comments so); without
// before comments on the host it stays a free group (leg-1 §5).
func TestSectionGroupBeforeHostComments(t *testing.T) {
	const net = "subnet 10.0.0.0 netmask 255.255.255.0\n{\n}\n\n"
	const host = "host a\n{\n\tfixed-address 10.0.0.5;\n}\n"
	m, _, err := FromFileNoSemantic(net + "####\n# S\n\n# note\n" + host)
	if err != nil {
		t.Fatal(err)
	}
	sn, h := m.Global.Body[0].(*Subnet), m.Global.Body[len(m.Global.Body)-1].(*Host)
	if want := []Comment{{"####", Section}, {"# S", Section}}; !reflect.DeepEqual(sn.Comments, want) {
		t.Errorf("subnet comments %v, want %v", sn.Comments, want)
	}
	if want := []Comment{{"# note", Before}}; !reflect.DeepEqual(h.Comments, want) {
		t.Errorf("host comments %v, want %v", h.Comments, want)
	}
	if len(m.Global.Body) != 2 {
		t.Errorf("body has %d items, want 2 (no free group)", len(m.Global.Body))
	}

	m, _, err = FromFileNoSemantic(net + "####\n# S\n\n" + host)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Global.Body[1].(*FreeComment); !ok || len(m.Global.Body[0].(*Subnet).Comments) != 0 {
		t.Errorf("group above a host without before comments: body %T, subnet comments %v", m.Global.Body[1], m.Global.Body[0].(*Subnet).Comments)
	}
}

// TestSectionGroupOnlyAtFixedPoint (D6): a hashes-first free group above a
// host with before comments is a section group only where the renderer
// would put it back: the host is its subnet's first top-level host and the
// subnet gets no other section group. Otherwise it stays free.
func TestSectionGroupOnlyAtFixedPoint(t *testing.T) {
	const s = "subnet 10.0.0.0 netmask 255.255.255.0\n{\n}\n\nsubnet 10.0.1.0 netmask 255.255.255.0\n{\n}\n\n"
	host := func(n, a string) string { return "host " + n + "\n{\n\tfixed-address " + a + ";\n}\n\n" }
	for name, src := range map[string]string{
		// Not the head: host a is the subnet's first host.
		"not head": s + "####\n# WIRED\n" + host("a", "10.0.0.9") + host("b", "10.0.0.10") + "####\n# P\n\n# hp\n" + host("p", "10.0.0.5"),
		// The head, but the subnet gets another section group too.
		"second section": s + "####\n# P\n\n# hp\n" + host("q", "10.0.1.9") + "####\n# A\n" + host("r", "10.0.1.5"),
	} {
		m, _, err := FromFileNoSemantic(src)
		if err != nil {
			t.Fatal(err)
		}
		var free int
		for _, it := range m.Global.Body {
			if fc, ok := it.(*FreeComment); ok && fc.Lines[1] == "# P" {
				free++
			}
		}
		for _, a := range CommentAnchors(m) {
			if a.Text == "# P" && a.Kind != Free {
				t.Errorf("%s: # P is %s at %s, want free", name, a.Kind, a.Path)
			}
		}
		if free != 1 {
			t.Errorf("%s: %d free # P groups, want 1", name, free)
		}
	}
}

const markerHostID = "host=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"

func TestImportMarker(t *testing.T) {
	m, _, err := FromFileNoSemantic("host a {\n  # mooring-id: " + markerHostID + "\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	h := m.Global.Body[0].(*Host)
	if h.ID != markerHostID {
		t.Errorf("id = %q", h.ID)
	}
	for _, c := range h.Comments {
		if strings.Contains(c.Text, "mooring-id") {
			t.Errorf("marker kept as comment %+v", c)
		}
	}
}

func TestImportMarkerEmptyBlockAndDuplicate(t *testing.T) {
	src := "host a {\n  # mooring-id: " + markerHostID + "\n}\nhost b {\n  # mooring-id: " + markerHostID + "\n}\n"
	m, _, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	a, b := m.Global.Body[0].(*Host), m.Global.Body[1].(*Host)
	if a.ID != markerHostID || b.ID == markerHostID || b.ID == "" {
		t.Errorf("ids %q %q", a.ID, b.ID)
	}
}

func TestImportMarkerWrongKindIgnored(t *testing.T) {
	id := "subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"
	m, _, err := FromFileNoSemantic("host a {\n  # mooring-id: " + id + "\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	h := m.Global.Body[0].(*Host)
	if k, ok := ParseID(h.ID); !ok || k != KindHost || h.ID == markerHostID {
		t.Errorf("id = %q", h.ID)
	}
}

func idCodes(rep *ImportReport) []string {
	var out []string
	for _, f := range rep.IDs {
		out = append(out, f.Code)
	}
	return out
}

func TestImportMarkerNotFirst(t *testing.T) {
	m, rep, err := FromFileNoSemantic("host a {\n  # note\n  # mooring-id: " + markerHostID + "\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	h := m.Global.Body[0].(*Host)
	if h.ID == markerHostID || h.ID == "" {
		t.Errorf("id = %q", h.ID)
	}
	if got := idCodes(rep); !reflect.DeepEqual(got, []string{"W-id-misplaced", "W-id-missing"}) {
		t.Errorf("findings %v", got)
	}
	as := CommentAnchors(m)
	if len(as) != 1 || as[0].Comment.Text != "# note" {
		t.Errorf("comments %+v", as)
	}
}

func TestImportMarkerOutside(t *testing.T) {
	m, rep, err := FromFileNoSemantic("# mooring-id: " + markerHostID + "\n\nhost a {\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := idCodes(rep); !reflect.DeepEqual(got, []string{"W-id-misplaced", "W-id-missing"}) {
		t.Errorf("findings %v", got)
	}
	for _, it := range m.Global.Body {
		if fc, ok := it.(*FreeComment); ok {
			t.Errorf("free comment kept %+v", fc)
		}
	}
}

func TestImportMarkerInElse(t *testing.T) {
	ifID := "if=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b78"
	src := "if option host-name = \"a\" {\n  # mooring-id: " + ifID + "\n  max-lease-time 60;\n} else {\n  # mooring-id: if=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b79\n  max-lease-time 30;\n}\n"
	m, rep, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := idCodes(rep); len(got) != 1 || got[0] != "W-id-misplaced" {
		t.Errorf("findings %v", got)
	}
	if id := m.Global.Body[0].(*If).ID; id != ifID {
		t.Errorf("if id = %q", id)
	}
}

// TestImportMarkerAfterLabel: a block right after case or default labels
// keeps the id of its marker (issue #214), and one without a marker is
// reported at its own keyword, not at the label.
func TestImportMarkerAfterLabel(t *testing.T) {
	swID := "switch=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"
	ifID := "if=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b78"
	for _, label := range []string{`case "a":`, `case "a" :`, "default:", "default :", "case \"a\":\n  case \"b\":\n  default:"} {
		head := "switch (option host-name) {\n  # mooring-id: " + swID + "\n  " + label + "\n  "
		m, rep, err := FromFileNoSemantic(head + "if known {\n    # mooring-id: " + ifID + "\n    break;\n  }\n}\n")
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if got := idCodes(rep); len(got) != 0 {
			t.Errorf("%s: findings %v", label, got)
		}
		body := m.Global.Body[0].(*Switch).Body
		if id := body[len(body)-1].(*If).ID; id != ifID || !rep.Marked[ifID] {
			t.Errorf("%s: if id = %q, marked %v", label, id, rep.Marked)
		}

		_, rep, err = FromFileNoSemantic(head + "if known {\n    break;\n  }\n}\n")
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if got := idCodes(rep); !reflect.DeepEqual(got, []string{"W-id-missing"}) {
			t.Errorf("%s: findings without a marker %v", label, got)
		} else if want := strings.Count(head, "\n") + 1; rep.IDs[0].Pos.Line != want {
			t.Errorf("%s: missing finding at line %d, want %d", label, rep.IDs[0].Pos.Line, want)
		}
	}
}

func TestImportDuplicateMarker(t *testing.T) {
	src := "host a {\n  # mooring-id: " + markerHostID + "\n}\nhost b {\n  # mooring-id: " + markerHostID + "\n}\n"
	m, rep, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	a, b := m.Global.Body[0].(*Host), m.Global.Body[1].(*Host)
	if a.ID != markerHostID || b.ID == markerHostID || b.ID == "" {
		t.Errorf("ids %q %q", a.ID, b.ID)
	}
	if got := idCodes(rep); !reflect.DeepEqual(got, []string{"W-id-duplicate", "W-id-missing"}) {
		t.Errorf("findings %v", got)
	}
	if len(rep.IDs) == 2 && rep.IDs[1].ID != b.ID {
		t.Errorf("missing finding id %q", rep.IDs[1].ID)
	}
}

func TestImportMarkerWrongKind(t *testing.T) {
	id := "subnet=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"
	m, rep, err := FromFileNoSemantic("host a {\n  # mooring-id: " + id + "\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := idCodes(rep); !reflect.DeepEqual(got, []string{"W-id-malformed", "W-id-missing"}) {
		t.Errorf("findings %v", got)
	}
	if h := m.Global.Body[0].(*Host); len(h.Comments) != 0 {
		t.Errorf("comments %+v", h.Comments)
	}
}

func TestImportNoMarkers(t *testing.T) {
	m, rep, err := FromFileNoSemantic("host a {\n  hardware ethernet 02:00:00:00:00:01;\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.IDs) != 0 || len(rep.Marked) != 0 || m.Global.Body[0].(*Host).ID == "" {
		t.Errorf("ids %+v marked %v", rep.IDs, rep.Marked)
	}
}

func TestImportSomeMarkers(t *testing.T) {
	src := "host a {\n  # mooring-id: " + markerHostID + "\n}\nhost b {\n  hardware ethernet 02:00:00:00:00:02;\n}\n"
	_, rep, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := idCodes(rep); !reflect.DeepEqual(got, []string{"W-id-missing"}) {
		t.Errorf("findings %v", got)
	}
	if len(rep.Marked) != 1 || !rep.Marked[markerHostID] {
		t.Errorf("marked %v", rep.Marked)
	}
}

// TestImportParamExpr: the spec §1 probe, which dhcpd -t accepts, imports
// as a Param holding the expression and no arguments.
func TestImportParamExpr(t *testing.T) {
	src := `ddns-hostname = concat("h-", binary-to-ascii(16, 8, "-", substring(hardware, 1, 6)));` + "\n"
	m, _, err := FromFileNoSemantic(src)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(m.Global.Body) != 1 {
		t.Fatalf("body: %d items", len(m.Global.Body))
	}
	p, ok := m.Global.Body[0].(*Param)
	if !ok || p.Name != "ddns-hostname" || p.Expr == nil || len(p.Args) != 0 {
		t.Fatalf("got %#v", m.Global.Body[0])
	}
	if s, err := expr.Format(p.Expr, expr.Data); err != nil || !strings.HasPrefix(s, `concat("h-", `) {
		t.Errorf("expression %q, %v", s, err)
	}
}
