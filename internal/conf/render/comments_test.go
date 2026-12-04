package render_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// anchorKeys returns the sorted multiset of (path, kind, text) of m.
func anchorKeys(m *model.Model) []string {
	var out []string
	for _, a := range model.CommentAnchors(m) {
		out = append(out, a.Path+" | "+a.Kind.String()+" | "+a.Text)
	}
	slices.Sort(out)
	return out
}

func reimport(t *testing.T, m *model.Model) *model.Model {
	t.Helper()
	m2, _, err := model.FromFile(string(mustRender(t, m)))
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	return m2
}

// TestCommentRoundTrip: the comments of each fixture keep text, kind and
// anchor through render and re-import.
func TestCommentRoundTrip(t *testing.T) {
	for _, name := range append([]string{"crlf.conf"}, fixtures...) {
		t.Run(name, func(t *testing.T) {
			m, _ := importFixture(t, name)
			before := anchorKeys(m)
			if len(before) == 0 {
				t.Fatal("fixture has no comments")
			}
			if diff := cmpKeys(before, anchorKeys(reimport(t, m))); diff != "" {
				t.Error(diff)
			}
		})
	}
}

func cmpKeys(want, got []string) string {
	if slices.Equal(want, got) {
		return ""
	}
	var b strings.Builder
	for _, w := range want {
		if i := slices.Index(got, w); i < 0 {
			b.WriteString("lost:  " + w + "\n")
		} else {
			got = slices.Delete(got, i, i+1)
		}
	}
	for _, g := range got {
		b.WriteString("extra: " + g + "\n")
	}
	return b.String()
}

const everyKind = `# free one

# before the option
option domain-name "x.example"; # inline option
default-lease-time # interior
	600;

# before subnet
subnet 10.0.0.0 netmask 255.255.255.0 # inline subnet
{
	range 10.0.0.10 10.0.0.20;
	# trailing subnet
} # after brace

########
# section heading
host a
{
	fixed-address 10.0.0.5;
}

# free two

# free three
`

// TestCommentKinds: one source with every comment kind round-trips.
func TestCommentKinds(t *testing.T) {
	m, _, err := model.FromFile(everyKind)
	if err != nil {
		t.Fatal(err)
	}
	before := anchorKeys(m)
	kinds := map[string]bool{}
	for _, a := range model.CommentAnchors(m) {
		kinds[a.Kind.String()] = true
	}
	for _, k := range []string{"before", "inline", "free", "section", "interior"} {
		if !kinds[k] {
			t.Errorf("source gave no %s comment: %v", k, before)
		}
	}
	if diff := cmpKeys(before, anchorKeys(reimport(t, m))); diff != "" {
		t.Error(diff)
	}
}

const sectionSrc = `subnet 10.0.0.0 netmask 255.255.255.0
{
}

########
# Section heading
host a
{
	fixed-address 10.0.0.5;
}
host b
{
	fixed-address 10.0.0.6;
}
`

// TestSectionFollowsFirstHost: with the subnet's first host moved to the
// end of the file, the section comment is written before the new first
// host and is anchored to the same subnet again.
func TestSectionFollowsFirstHost(t *testing.T) {
	m, _, err := model.FromFile(sectionSrc)
	if err != nil {
		t.Fatal(err)
	}
	b := m.Global.Body
	m.Global.Body = []model.GlobalItem{b[0], b[2], b[1]} // subnet, b, a
	out := string(mustRender(t, m))
	if i, j, k := strings.Index(out, "########"), strings.Index(out, "host b"), strings.Index(out, "host a"); !(i >= 0 && i < j && j < k) {
		t.Errorf("section comment not above the first host in file order:\n%s", out)
	}
	if diff := cmpKeys(anchorKeys(m), anchorKeys(reimport(t, m))); diff != "" {
		t.Error(diff)
	}
}

// TestLabelComments: a before comment on the first label of a run
// round-trips; any other comment on a Case or SwitchDefault is refused,
// as it would come back on another statement.
func TestLabelComments(t *testing.T) {
	const src = "switch (option host-name)\n{\n\t# before case\n\tcase \"a\":\n\t\tbreak;\n\t# before default\n\tdefault:\n\t\tbreak;\n}\n"
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmpKeys(anchorKeys(m), anchorKeys(reimport(t, m))); diff != "" {
		t.Error(diff)
	}
	sw := m.Global.Body[0].(*model.Switch)
	for _, k := range []model.CommentKind{model.Inline, model.Trailing, model.Interior, model.Section} {
		for _, lbl := range []model.SwitchItem{sw.Body[0], sw.Body[2]} {
			switch l := lbl.(type) {
			case *model.Case:
				l.Comments = []model.Comment{{Text: "# c", Kind: k}}
			case *model.SwitchDefault:
				l.Comments = []model.Comment{{Text: "# c", Kind: k}}
			}
			if _, err := renderErr(m); err == nil {
				t.Errorf("%T with a %s comment rendered", lbl, k)
			}
		}
	}
}

func renderErr(m *model.Model) ([]byte, error) { return render.Render(m) }

// TestLabelBeforeDrift: a before comment on the statement after a label, or
// on a second label, is refused; the stable one is accepted.
func TestLabelBeforeDrift(t *testing.T) {
	const src = "switch (option host-name)\n{\n\tcase \"a\":\n\t\tbreak;\n}\n"
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	sw := m.Global.Body[0].(*model.Switch)
	sw.Body[1].(*model.Break).Comments = []model.Comment{{Text: "# c", Kind: model.Before}}
	if _, err := render.Render(m); err == nil {
		t.Error("before comment after a label rendered")
	}
	sw.Body[1].(*model.Break).Comments = nil
	sw.Body = []model.SwitchItem{&model.SwitchDefault{}, &model.SwitchDefault{Comments: []model.Comment{{Text: "# c", Kind: model.Before}}}}
	if _, err := render.Render(m); err == nil {
		t.Error("before comment on a second label rendered")
	}
}

// holders returns, by a short name, the comment holders of the ns10 fixture
// model m that TestPlacedCommentsRoundTrip writes to, with the positions
// each takes: the first host of a subnet (host001, its section's head) and
// a middle one (host005), their fixed-address and an option, a global
// option, a subnet, a pool, a zone, a key and a key statement.
func holders(t *testing.T, m *model.Model) map[string]struct {
	cs    *[]model.Comment
	kinds []model.CommentKind
} {
	t.Helper()
	type h = struct {
		cs    *[]model.Comment
		kinds []model.CommentKind
	}
	block := []model.CommentKind{model.Before, model.Inline, model.Trailing}
	line := []model.CommentKind{model.Before, model.Inline, model.Interior}
	out := map[string]h{}
	for _, it := range m.Global.Body {
		switch n := it.(type) {
		case *model.Host:
			if n.Name != "host001" && n.Name != "host005" {
				continue
			}
			out[n.Name] = h{&n.Comments, block}
			for _, hi := range n.Body {
				switch x := hi.(type) {
				case *model.FixedAddress:
					out[n.Name+"/fixed-address"] = h{&x.Comments, line}
				case *model.Option:
					if x.Name == "host-name" {
						out[n.Name+"/option"] = h{&x.Comments, line}
					}
				}
			}
		case *model.Option:
			if n.Name == "ntp-servers" {
				out["global/option"] = h{&n.Comments, line}
			}
		case *model.Subnet:
			if n.Network == addr("192.168.30.0") {
				out["subnet"] = h{&n.Comments, append(slices.Clone(block), model.Section)}
				for _, si := range n.Body {
					if p, ok := si.(*model.Pool); ok {
						out["pool"] = h{&p.Comments, block}
					}
				}
			}
		case *model.Zone:
			if _, ok := out["zone"]; !ok {
				out["zone"] = h{&n.Comments, block}
			}
		case *model.Key:
			out["key"] = h{&n.Comments, block}
			out["key/statement"] = h{&n.Body[0].(*model.Param).Comments, []model.CommentKind{model.Before, model.Inline}}
		}
	}
	if len(out) != 12 {
		t.Fatalf("fixture holders: %d, want 12", len(out))
	}
	return out
}

// TestPlacedCommentsRoundTrip: a comment of every position added to the
// ns10 fixture, on the first and on a middle host of a subnet and on each
// other kind of region and line, re-reads at the same anchor and kind. The
// leg 6a repro is a before comment on host001, the head of a section.
func TestPlacedCommentsRoundTrip(t *testing.T) {
	m0, _ := importFixture(t, "ns10-anon.conf")
	for name, h := range holders(t, m0) {
		for _, k := range h.kinds {
			t.Run(name+"/"+k.String(), func(t *testing.T) {
				m, _ := importFixture(t, "ns10-anon.conf")
				hs := holders(t, m)
				*hs[name].cs = append(*hs[name].cs, model.Comment{Text: "# added", Kind: k})
				if diff := cmpKeys(anchorKeys(m), anchorKeys(reimport(t, m))); diff != "" {
					t.Errorf("re-read differently:\n%s", diff)
				}
			})
		}
	}
	t.Run("global/free", func(t *testing.T) {
		m, _ := importFixture(t, "ns10-anon.conf")
		m.Global.Body = append(m.Global.Body, &model.FreeComment{Lines: []string{"# added"}})
		if diff := cmpKeys(anchorKeys(m), anchorKeys(reimport(t, m))); diff != "" {
			t.Errorf("re-read differently:\n%s", diff)
		}
	})
}

// TestFreeDividerAboveHostRoundTrips (D6): a divider group closed by a blank
// line above a host with before comments, where it cannot be that host's
// section, stays free and renders byte-identical to its source.
func TestFreeDividerAboveHostRoundTrips(t *testing.T) {
	const src = `subnet 10.0.0.0 netmask 255.255.255.0
{
}

####
# WIRED
host a
{
	fixed-address 10.0.0.9;
}

host b
{
	fixed-address 10.0.0.10;
}

####
# Printers

# hp
host p
{
	fixed-address 10.0.0.5;
}
`
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(render.StripMarkers(mustRender(t, m))); got != src {
		t.Errorf("render:\n%s\nwant:\n%s", got, src)
	}
}
