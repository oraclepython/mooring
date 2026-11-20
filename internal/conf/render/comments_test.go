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
