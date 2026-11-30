package model_test

import (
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
		if strings.Contains(string(out), id) {
			t.Errorf("ID %s rendered:\n%s", id, out)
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
	for _, g := range model.Groups(m) {
		g.Group.ID = ""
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
}

// TestGroupIDValidate: a malformed or repeated ID is refused.
func TestGroupIDValidate(t *testing.T) {
	m := importGroups(t, groupSrc)
	gs := model.Groups(m)
	gs[0].Group.ID = "G-0000000z"
	if err := m.Validate(); err == nil {
		t.Error("malformed ID accepted")
	}
	gs[0].Group.ID = gs[1].Group.ID
	if err := m.Validate(); err == nil {
		t.Error("repeated ID accepted")
	}
}

// TestCarryGroupIDs: a re-imported model takes the base's ID for each group
// at the same anchor path; a new group keeps an ID of its own, unique.
func TestCarryGroupIDs(t *testing.T) {
	base := importGroups(t, groupSrc)
	live := importGroups(t, groupSrc+"group {\n\tmax-lease-time 60;\n}\n")
	live.CarryGroupIDs(base)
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
	live.CarryGroupIDs(base)
	if err := live.Validate(); err != nil {
		t.Errorf("collision kept: %v %v", groupIDs(live), err)
	}
}
