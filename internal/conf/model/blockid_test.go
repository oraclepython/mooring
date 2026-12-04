package model_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// blockSrc holds every block kind, one if nested in an elsif branch and one
// in an else branch, and two blocks with the same body.
const blockSrc = "if option host-name = \"a\" {\n\tdefault-lease-time 600;\n" +
	"} elsif option host-name = \"b\" {\n\tif option host-name = \"c\" {\n\t\tmax-lease-time 1;\n\t}\n" +
	"} else {\n\tswitch (option host-name) {\n\tcase \"d\":\n\t\tmax-lease-time 2;\n\t\tbreak;\n\tdefault:\n\t\tmax-lease-time 3;\n\t}\n}\n" +
	"on commit {\n\tset x = \"1\";\n}\n" +
	"on commit {\n\tset x = \"1\";\n}\n" +
	"define f(a) {\n\treturn a;\n}\n"

func blockIDs(m *model.Model) []string {
	var out []string
	for _, b := range model.Blocks(m) {
		out = append(out, model.BlockID(b.Block))
	}
	return out
}

// TestBlockIDsAssignedAtImport: every if, switch, on and define, in
// branches too, gets a well-formed ID, unique in the model, random.
func TestBlockIDsAssignedAtImport(t *testing.T) {
	m := importGroups(t, blockSrc)
	ids := blockIDs(m)
	if len(ids) != 6 {
		t.Fatalf("blocks %v", ids)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !model.ValidBlockID(id) || seen[id] {
			t.Errorf("id %q in %v", id, ids)
		}
		seen[id] = true
	}
	if again := blockIDs(importGroups(t, blockSrc)); again[0] == ids[0] {
		t.Errorf("IDs are not random: %v %v", ids, again)
	}
}

// TestBlockIDsKeptByJSONNotRenderedIgnoredByEquiv: the JSON keeps the IDs,
// the rendered text never holds one, two models differing only in their
// IDs are equivalent.
func TestBlockIDsKeptByJSONNotRenderedIgnoredByEquiv(t *testing.T) {
	m := importGroups(t, blockSrc)
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var back model.Model
	if err := back.UnmarshalJSON(b); err != nil {
		t.Fatal(err)
	}
	if strings.Join(blockIDs(&back), ",") != strings.Join(blockIDs(m), ",") {
		t.Errorf("JSON lost the IDs: %v %v", blockIDs(&back), blockIDs(m))
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range blockIDs(m) {
		if !strings.Contains(string(out), "# mooring-id: "+id+"\n") {
			t.Errorf("ID %s not rendered as a marker:\n%s", id, out)
		}
	}
	if ch, err := equiv.Diff(m, importGroups(t, blockSrc)); err != nil || len(ch) != 0 {
		t.Errorf("IDs show as a difference: %v %v", ch, err)
	}
}

// TestBlockIDsFilledOnDecode: a model JSON from before block IDs decodes
// with IDs derived from each block's place, the same on every decode.
func TestBlockIDsFilledOnDecode(t *testing.T) {
	m := importGroups(t, blockSrc)
	for _, x := range model.MooringIDs(m) {
		if model.ValidBlockID(*x.ID) {
			*x.ID = ""
		}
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
	ids := blockIDs(&x)
	if strings.Join(ids, ",") != strings.Join(blockIDs(&y), ",") || ids[3] == ids[4] {
		t.Errorf("derived IDs %v %v", ids, blockIDs(&y))
	}
	for _, id := range ids {
		if !model.ValidBlockID(id) {
			t.Errorf("derived id %q", id)
		}
	}
}

// TestBlockIDValidate: a malformed, group-form or repeated ID is refused.
func TestBlockIDValidate(t *testing.T) {
	m := importGroups(t, blockSrc)
	bs := m.Global.Body
	for _, bad := range []string{"if=zzzzzzzz-7c3e-7a10-9f2b-5d8e1c0a0000", "group=01a24152-7c3e-7a10-9f2b-5d8e1c0a0000", model.BlockID(bs[1])} {
		bs[0].(*model.If).ID = bad
		if err := m.Validate(); err == nil {
			t.Errorf("ID %q accepted", bad)
		}
	}
}

// TestCarryBlockIDs: a re-import keeps each block's ID: a define by name
// (its body changed and moved), the others by content when a block is
// inserted ahead, by path when a body changed in place; a new block gets a
// fresh ID.
func TestCarryBlockIDs(t *testing.T) {
	base := importGroups(t, blockSrc)
	b := blockIDs(base)
	live := importGroups(t, "on release {\n\tset y = \"2\";\n}\n"+
		strings.Replace(strings.Replace(blockSrc, "define f(a) {\n\treturn a;\n}\n", "", 1),
			"max-lease-time 1;", "max-lease-time 9;", 1)+
		"define f(a, b) {\n\treturn b;\n}\n")
	live.CarryIDs(base, nil)
	l := blockIDs(live)
	// live: on-release(new), if, if(nested, changed), switch, on, on, define
	if len(l) != 7 || slices.Contains(b, l[0]) || strings.Join(l[1:], ",") != strings.Join(b, ",") {
		t.Fatalf("carried %v from %v", l, b)
	}
	if err := live.Validate(); err != nil {
		t.Fatal(err)
	}
}

// TestGroupContentKeyIgnoresBlockIDs: a group holding a block is carried
// by content although the re-import drew a fresh block ID.
func TestGroupContentKeyIgnoresBlockIDs(t *testing.T) {
	src := "group {\n\tif option host-name = \"a\" {\n\t\tmax-lease-time 1;\n\t}\n}\n"
	base := importGroups(t, src)
	live := importGroups(t, "group {\n\tmax-lease-time 60;\n}\n"+src)
	live.CarryIDs(base, nil)
	if g := groupIDs(live); g[1] != groupIDs(base)[0] {
		t.Errorf("group carried %v from %v", g, groupIDs(base))
	}
	if blockIDs(live)[0] != blockIDs(base)[0] {
		t.Errorf("block carried %v from %v", blockIDs(live), blockIDs(base))
	}
}

// TestParentLabelInBlocks: an item inside a block is labelled by the
// block's ID and, inside a branch, the branch; a switch's case or default
// label by its own branch.
func TestParentLabelInBlocks(t *testing.T) {
	m := importGroups(t, blockSrc)
	iff := m.Global.Body[0].(*model.If)
	sw := iff.Else.Body[0].(*model.Switch)
	on := m.Global.Body[1].(*model.On)
	def := m.Global.Body[3].(*model.Define)
	for _, tc := range []struct {
		it   any
		want string
	}{
		{iff, "global"},
		{iff.Body[0], "block:" + iff.ID},
		{iff.Elsifs[0].Body[0], "block:" + iff.ID + "/elsif/0"},
		{sw, "block:" + iff.ID + "/else"},
		{sw.Body[0], "block:" + sw.ID + "/cases/0"},
		{sw.Body[1], "block:" + sw.ID + "/cases/0"},
		{sw.Body[2], "block:" + sw.ID + "/cases/0"},
		{sw.Body[3], "block:" + sw.ID + "/default"},
		{sw.Body[4], "block:" + sw.ID + "/default"},
		{on.Body[0], "block:" + on.ID},
		{def.Body[0], "block:" + def.ID},
	} {
		if got := model.ParentLabelOf(m, tc.it); got != tc.want {
			t.Errorf("%T: %q, want %q", tc.it, got, tc.want)
		}
	}
}
