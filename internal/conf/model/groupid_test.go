package model_test

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

const groupSrc = "group {\n\tdefault-lease-time 600;\n\thost a {\n\t\thardware ethernet 00:00:00:00:00:01;\n\t}\n}\n" +
	"group {\n\tdefault-lease-time 600;\n\thost b {\n\t\thardware ethernet 00:00:00:00:00:02;\n\t}\n}\n" +
	"group \"named\" {\n\tgroup {\n\t\tmax-lease-time 900;\n\t}\n}\n"

func importGroups(t *testing.T, src string) *model.Model {
	t.Helper()
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func groupIDs(m *model.Model) []string {
	var out []string
	for _, g := range model.Groups(m) {
		out = append(out, g.Group.ID)
	}
	return out
}

// TestGroupIDsAssignedAtImport: every group gets a well-formed ID, unique
// in the model, even two anonymous groups with the same body.
func TestGroupIDsAssignedAtImport(t *testing.T) {
	m := importGroups(t, groupSrc)
	ids := groupIDs(m)
	if len(ids) != 4 {
		t.Fatalf("groups %v", ids)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !model.ValidGroupID(id) || seen[id] {
			t.Errorf("id %q in %v", id, ids)
		}
		seen[id] = true
	}
	if again := groupIDs(importGroups(t, groupSrc)); again[0] == ids[0] {
		t.Errorf("IDs are not random: %v %v", ids, again)
	}
}

// TestGroupIDsKeptByJSONNotRenderedIgnoredByEquiv: the JSON keeps the IDs,
// the rendered text never holds one, and two models differing only in their
// IDs are equivalent.
func TestGroupIDsKeptByJSONNotRenderedIgnoredByEquiv(t *testing.T) {
	m := importGroups(t, groupSrc)
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var back model.Model
	if err := back.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	if strings.Join(groupIDs(&back), ",") != strings.Join(groupIDs(m), ",") {
		t.Errorf("JSON lost the IDs: %v %v", groupIDs(&back), groupIDs(m))
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range groupIDs(m) {
		if !strings.Contains(string(out), "# mooring-id: "+id+"\n") {
			t.Errorf("ID %s not rendered as a marker:\n%s", id, out)
		}
	}
	other := importGroups(t, groupSrc)
	if ch, err := equiv.Diff(m, other); err != nil || len(ch) != 0 {
		t.Errorf("IDs show as a difference: %v %v", ch, err)
	}
}

// TestGroupIDsFilledOnDecode: a model JSON from before group IDs decodes
// with IDs derived from each group's place, the same on every decode.
func TestGroupIDsFilledOnDecode(t *testing.T) {
	m := importGroups(t, groupSrc)
	for _, x := range model.MooringIDs(m) {
		*x.ID = ""
	}
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"id"`) {
		t.Fatalf("empty ID stored: %s", b)
	}
	var x, y model.Model
	if err := x.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	if err := y.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	ids := groupIDs(&x)
	if strings.Join(ids, ",") != strings.Join(groupIDs(&y), ",") || ids[0] == ids[1] {
		t.Errorf("derived IDs %v %v", ids, groupIDs(&y))
	}
	for _, id := range ids {
		if !model.ValidGroupID(id) {
			t.Errorf("derived id %q", id)
		}
	}
	if ids[0] != "group=d4f95b5c-7d51-8ed6-af91-a44d8e1a2bf9" {
		t.Errorf("derived ID of the first group %q, want the pinned group=d4f95b5c-7d51-8ed6-af91-a44d8e1a2bf9", ids[0])
	}
}

// TestGroupIDValidate: a malformed or repeated ID is refused.
func TestGroupIDValidate(t *testing.T) {
	m := importGroups(t, groupSrc)
	gs := model.Groups(m)
	gs[0].Group.ID = "G=0000000z"
	if err := m.Validate(); err == nil {
		t.Error("malformed ID accepted")
	}
	gs[0].Group.ID = gs[1].Group.ID
	if err := m.Validate(); err == nil {
		t.Error("repeated ID accepted")
	}
}

// TestCarryIDs: a re-imported model takes the base's ID for each group
// at the same anchor path; a new group keeps an ID of its own, unique.
func TestCarryIDs(t *testing.T) {
	base := importGroups(t, groupSrc)
	live := importGroups(t, groupSrc+"group {\n\tmax-lease-time 60;\n}\n")
	live.CarryIDs(base, nil)
	b, l := groupIDs(base), groupIDs(live)
	if strings.Join(l[:2], ",") != strings.Join(b[:2], ",") {
		t.Errorf("carried %v from %v", l, b)
	}
	if l[2] != b[2] || l[3] != b[3] {
		t.Errorf("nested and named not carried: %v from %v", l, b)
	}
	if err := live.Validate(); err != nil || l[4] == "" || l[4] == b[0] {
		t.Errorf("new group %v: %v", l, err)
	}
	// A new group whose random ID collides with a carried one gets another.
	live = importGroups(t, groupSrc+"group {\n\tmax-lease-time 60;\n}\n")
	model.Groups(live)[4].Group.ID = b[0]
	live.CarryIDs(base, nil)
	if err := live.Validate(); err != nil {
		t.Errorf("collision kept: %v %v", groupIDs(live), err)
	}
}

// TestCarryIDsFollowContent: a group inserted before an existing
// anonymous group does not shift the IDs: each body keeps its ID, nested
// groups included; the inserted group gets a new one.
func TestCarryIDsFollowContent(t *testing.T) {
	src := "group {\n\tdefault-lease-time 600;\n\tgroup {\n\t\tmax-lease-time 1;\n\t}\n}\n" +
		"group {\n\tdefault-lease-time 700;\n}\ngroup \"n\" {\n\tgroup {\n\t\tmax-lease-time 2;\n\t}\n}\n"
	base := importGroups(t, src)
	live := importGroups(t, "group {\n\tmax-lease-time 60;\n}\n"+src)
	live.CarryIDs(base, nil)
	b, l := groupIDs(base), groupIDs(live)
	if len(l) != 6 || strings.Join(l[1:], ",") != strings.Join(b, ",") || slices.Contains(b, l[0]) {
		t.Fatalf("carried %v from %v", l, b)
	}
	if err := live.Validate(); err != nil {
		t.Fatal(err)
	}
}

// TestParentLabel: the request-form name of each region kind, and the
// region holding an item.
func TestParentLabel(t *testing.T) {
	m := importGroups(t, "shared-network sn {\n\tsubnet 10.0.0.0 netmask 255.255.255.0 {\n\t\thost h {\n\t\t\thardware ethernet 00:00:00:00:00:01;\n\t\t}\n\t}\n}\n"+
		"subnet 10.1.0.0 netmask 255.255.0.0 {\n}\ngroup {\n\tgroup {\n\t}\n}\n")
	sn := m.Global.Body[0].(*model.SharedNetwork)
	sub := sn.Body[0].(*model.Subnet)
	g := m.Global.Body[2].(*model.Group)
	for _, tc := range []struct {
		it   any
		want string
	}{
		{sn, "global"},
		{sub, "shared-network:sn"},
		{sub.Body[0], "subnet:10.0.0.0_24"},
		{g.Body[0], "group:" + g.ID},
	} {
		if got := model.ParentLabel(model.ParentOf(m, tc.it)); got != tc.want {
			t.Errorf("%T: %q, want %q", tc.it, got, tc.want)
		}
	}
	if got := model.SubnetKey(m.Global.Body[1].(*model.Subnet)); got != "10.1.0.0_16" {
		t.Errorf("key %q", got)
	}
	odd := &model.Subnet{Network: netip.MustParseAddr("10.1.0.0"), Netmask: netip.MustParseAddr("255.0.255.0")}
	if got := model.SubnetKey(odd); got != "10.1.0.0_255.0.255.0" {
		t.Errorf("non-contiguous key %q", got)
	}
}
