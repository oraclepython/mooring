package history_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/history"
	"github.com/oraclepython/mooring/internal/store"
)

func load(t *testing.T, src string) *model.Model {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	return m
}

// pair loads two sources and carries the ids of before into after.
func pair(t *testing.T, a, b string) (*model.Model, *model.Model) {
	t.Helper()
	before, after := load(t, a), load(t, b)
	model.MooringIDs(before) // ids are assigned by CarryIDs
	before.CarryIDs(nil, nil)
	after.CarryIDs(before, nil)
	return before, after
}

const base = `default-lease-time 600;
subnet 10.0.0.0 netmask 255.255.255.0 {
  option routers 10.0.0.1;
  host web01 { hardware ethernet aa:bb:cc:00:00:01; fixed-address 10.0.0.5; }
  host db01 { hardware ethernet aa:bb:cc:00:00:02; fixed-address 10.0.0.6; }
}
`

func compute(t *testing.T, a, b string) []store.HistoryEntry {
	t.Helper()
	before, after := pair(t, a, b)
	es, err := history.Compute(history.Input{Before: before, After: after})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestHostRenameReIP(t *testing.T) {
	a := base
	b := strings.NewReplacer("web01", "web02", "10.0.0.5", "10.0.0.7").Replace(base)
	before, after := pair(t, a, b)
	// a rename changes the host's identity key, so the id is carried by hand
	for _, x := range model.MooringIDs(before) {
		if h, ok := x.Item.(*model.Host); ok && h.Name == "web01" {
			for _, y := range model.MooringIDs(after) {
				if g, ok := y.Item.(*model.Host); ok && g.Name == "web02" {
					*y.ID = *x.ID
				}
			}
		}
	}
	es, err := history.Compute(history.Input{Before: before, After: after})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		t.Logf("entry %s %s %s %v", e.Kind, e.Action, e.Name, e.IPs)
		for _, c := range e.Changes {
			t.Logf("  %s %q %q -> %q", c.Kind, c.Path, c.Before, c.After)
		}
	}
	if len(es) != 1 {
		t.Fatalf("entries = %d, want 1", len(es))
	}
	e := es[0]
	var wantID string
	for _, x := range model.MooringIDs(before) {
		if h, ok := x.Item.(*model.Host); ok && h.Name == "web01" {
			wantID = *x.ID
		}
	}
	if e.Action != "changed" || e.Kind != "host" || e.Entity != wantID || e.Name != "web02" ||
		!reflect.DeepEqual(e.IPs, []string{"10.0.0.7"}) || e.MAC != "aa:bb:cc:00:00:01" {
		t.Fatalf("entry = %+v", e)
	}
	var all strings.Builder
	for _, c := range e.Changes {
		all.WriteString(c.Path + "|" + c.Before + "|" + c.After + "\n")
	}
	// the rename is a removed Host(web01) + added Host(web02) (texts "host
	// web01" / "host web02"), then the field changes under the After anchor.
	if len(e.Changes) < 3 || e.Changes[0].Kind != "removed" || e.Changes[1].Kind != "added" {
		t.Fatalf("changes = %+v", e.Changes)
	}
	var field bool
	for _, c := range e.Changes[2:] {
		if c.Kind == "changed" && strings.Contains(c.Before, "10.0.0.5") && strings.Contains(c.After, "10.0.0.7") &&
			strings.HasPrefix(c.Path, e.Changes[1].Path+"/") {
			field = true
		}
	}
	if !field {
		t.Errorf("no re-IP field change: %+v", e.Changes)
	}
	if !strings.Contains(all.String(), "web01") || !strings.Contains(all.String(), "web02") {
		t.Errorf("rename not mentioned:\n%s", all.String())
	}
}

func TestHostRenameMACChange(t *testing.T) {
	b := strings.NewReplacer("web01", "web02", "aa:bb:cc:00:00:01", "aa:bb:cc:00:00:09").Replace(base)
	before, after := pair(t, base, b)
	for _, x := range model.MooringIDs(before) {
		if h, ok := x.Item.(*model.Host); ok && h.Name == "web01" {
			for _, y := range model.MooringIDs(after) {
				if g, ok := y.Item.(*model.Host); ok && g.Name == "web02" {
					*y.ID = *x.ID
				}
			}
		}
	}
	es, err := history.Compute(history.Input{Before: before, After: after})
	if err != nil || len(es) != 1 {
		t.Fatalf("%v %+v", err, es)
	}
	var ok bool
	for _, c := range es[0].Changes {
		if c.Kind == "changed" && strings.Contains(c.Before, "aa:bb:cc:00:00:01") && strings.Contains(c.After, "aa:bb:cc:00:00:09") {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("no MAC field change: %+v", es[0].Changes)
	}
}

func TestHostDeleted(t *testing.T) {
	b := strings.Replace(base, "  host db01 { hardware ethernet aa:bb:cc:00:00:02; fixed-address 10.0.0.6; }\n", "", 1)
	es := compute(t, base, b)
	if len(es) != 1 {
		t.Fatalf("entries = %d: %+v", len(es), es)
	}
	e := es[0]
	if e.Action != "deleted" || e.Name != "db01" || !reflect.DeepEqual(e.IPs, []string{"10.0.0.6"}) || e.After != nil || e.Before == nil {
		t.Fatalf("entry = %+v", e)
	}
	if !strings.Contains(string(e.Before), "db01") {
		t.Fatalf("before = %s", e.Before)
	}
}

func TestHostCreated(t *testing.T) {
	b := base[:len(base)-2] + "  host app01 { hardware ethernet aa:bb:cc:00:00:03; fixed-address 10.0.0.8; }\n}\n"
	es := compute(t, base, b)
	if len(es) != 1 {
		t.Fatalf("entries = %d: %+v", len(es), es)
	}
	e := es[0]
	if e.Action != "created" || e.Name != "app01" || e.Before != nil || e.After == nil || e.Kind != "host" {
		t.Fatalf("entry = %+v", e)
	}
}

func TestHostMovedIntoGroup(t *testing.T) {
	b := `default-lease-time 600;
subnet 10.0.0.0 netmask 255.255.255.0 {
  option routers 10.0.0.1;
  group g1 {
    host web01 { hardware ethernet aa:bb:cc:00:00:01; fixed-address 10.0.0.5; }
  }
  host db01 { hardware ethernet aa:bb:cc:00:00:02; fixed-address 10.0.0.6; }
}
`
	es := compute(t, base, b)
	var web, group *store.HistoryEntry
	for i, e := range es {
		t.Logf("entry %s %s %s", e.Kind, e.Action, e.Name)
		switch {
		case e.Kind == "host" && e.Name == "web01":
			web = &es[i]
		case e.Kind == "group":
			group = &es[i]
		}
		if e.Action == "deleted" {
			t.Errorf("unexpected deleted entry %+v", e)
		}
	}
	if web == nil || web.Action != "changed" {
		t.Fatalf("web01 entry = %+v", web)
	}
	// into a new group, equiv reports the group as added (not the host inside
	// it), so the host has only the removed change; a pure move adds no field
	// changes.
	if len(web.Changes) != 1 || web.Changes[0].Kind != "removed" {
		t.Fatalf("a pure move must add no field changes: %+v", web.Changes)
	}
	if group == nil || group.Action != "created" {
		t.Fatalf("group entry = %+v", group)
	}
}

func TestSubnetOptionChanged(t *testing.T) {
	es := compute(t, base, strings.Replace(base, "option routers 10.0.0.1", "option routers 10.0.0.2", 1))
	if len(es) != 1 || es[0].Kind != "subnet" || es[0].Name != "10.0.0.0_24" || es[0].Action != "changed" {
		t.Fatalf("entries = %+v", es)
	}
}

func TestKeySecretMasked(t *testing.T) {
	k := func(s string) string { return "key k { algorithm hmac-md5; secret " + s + "; }\n" + base }
	before, after := pair(t, k("c2VjcmV0MQ=="), k("c2VjcmV0Mg=="))
	es, err := history.Compute(history.Input{Before: before, After: after, Secrets: []string{"c2VjcmV0MQ==", "c2VjcmV0Mg=="}})
	if err != nil {
		t.Fatal(err)
	}
	var key bool
	for _, e := range es {
		if e.Kind == "key" && e.Action == "changed" && e.Name == "k" {
			key = true
		}
	}
	if !key {
		t.Fatalf("no key entry: %+v", es)
	}
	j, _ := json.Marshal(es)
	for _, s := range []string{fmt.Sprintf("%#v", es), string(j)} {
		for _, sec := range []string{"c2VjcmV0MQ==", "c2VjcmV0Mg=="} {
			if strings.Contains(s, sec) {
				t.Fatalf("secret %s leaked", sec)
			}
		}
	}
}

func TestGlobalChange(t *testing.T) {
	es := compute(t, base, strings.Replace(base, "default-lease-time 600", "default-lease-time 700", 1))
	if len(es) != 1 || es[0].Entity != "global" || es[0].Kind != "global" || es[0].Action != "changed" || len(es[0].Changes) == 0 {
		t.Fatalf("entries = %+v", es)
	}
}

func TestNoChange(t *testing.T) {
	if es := compute(t, base, base); len(es) != 0 {
		t.Fatalf("entries = %+v", es)
	}
}

func TestSnapshotFunc(t *testing.T) {
	b := strings.NewReplacer("10.0.0.5", "10.0.0.7", "option routers 10.0.0.1", "option routers 10.0.0.2").Replace(base)
	before, after := pair(t, base, b)
	var called []string
	hostIDs := map[string]bool{}
	for _, m := range []*model.Model{before, after} {
		for _, x := range model.MooringIDs(m) {
			if _, ok := x.Item.(*model.Host); ok {
				hostIDs[*x.ID] = true
			}
		}
	}
	es, err := history.Compute(history.Input{Before: before, After: after, Snapshot: func(_ *model.Model, id string) (json.RawMessage, error) {
		called = append(called, id)
		return json.RawMessage(`{"snap":"` + id + `"}`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 {
		t.Fatalf("entries = %+v", es)
	}
	for _, id := range called {
		if !hostIDs[id] {
			t.Errorf("snapshot called with non-host id %s", id)
		}
	}
	for _, e := range es {
		switch e.Kind {
		case "host":
			if string(e.Before) != `{"snap":"`+e.Entity+`"}` || string(e.After) != string(e.Before) {
				t.Errorf("host snapshots = %s / %s", e.Before, e.After)
			}
		case "subnet":
			if strings.Contains(string(e.After), `"snap"`) || len(e.After) == 0 {
				t.Errorf("subnet after = %s", e.After)
			}
		}
	}
}

func TestDeterministic(t *testing.T) {
	b := strings.NewReplacer("web01", "web02", "option routers 10.0.0.1", "option routers 10.0.0.2", "default-lease-time 600", "default-lease-time 9").Replace(base)
	before, after := pair(t, base, b)
	in := history.Input{Before: before, After: after}
	x, err1 := history.Compute(in)
	y, err2 := history.Compute(in)
	if err1 != nil || err2 != nil || !reflect.DeepEqual(x, y) || len(x) == 0 {
		t.Fatalf("not deterministic: %v %v", err1, err2)
	}
}

func TestHostMovedIntoNewGroupReIP(t *testing.T) {
	b := `default-lease-time 600;
subnet 10.0.0.0 netmask 255.255.255.0 {
  option routers 10.0.0.1;
  group g1 {
    host web01 { hardware ethernet aa:bb:cc:00:00:01; fixed-address 10.0.0.7; }
  }
  host db01 { hardware ethernet aa:bb:cc:00:00:02; fixed-address 10.0.0.6; }
}
`
	es := compute(t, base, b)
	for _, e := range es {
		if e.Kind != "host" || e.Name != "web01" {
			continue
		}
		for _, c := range e.Changes {
			if c.Kind == "changed" && strings.Contains(c.Before, "10.0.0.5") && strings.Contains(c.After, "10.0.0.7") {
				return
			}
		}
		t.Fatalf("no re-IP field change: %+v", e.Changes)
	}
	t.Fatalf("no web01 entry: %+v", es)
}

func TestHostMovedIntoExistingGroup(t *testing.T) {
	a := `subnet 10.0.0.0 netmask 255.255.255.0 {
  group g1 { option routers 10.0.0.1; }
  host web01 { hardware ethernet aa:bb:cc:00:00:01; fixed-address 10.0.0.5; }
}
`
	b := `subnet 10.0.0.0 netmask 255.255.255.0 {
  group g1 { option routers 10.0.0.1;
    host web01 { hardware ethernet aa:bb:cc:00:00:01; fixed-address 10.0.0.5; }
  }
}
`
	es := compute(t, a, b)
	var changed bool
	for _, e := range es {
		if e.Name == "web01" {
			if e.Action != "changed" {
				t.Errorf("web01 action = %s", e.Action)
			}
			changed = true
		}
	}
	if !changed {
		t.Fatalf("no web01 entry: %+v", es)
	}
}

// TestSnapshotFuncSecretMasked: a secret in the Snapshot func's output is
// masked and the stored snapshot is still valid JSON.
func TestSnapshotFuncSecretMasked(t *testing.T) {
	const sec = "c2VjcmV0MQ=="
	b := strings.Replace(base, "10.0.0.5", "10.0.0.7", 1)
	before, after := pair(t, base, b)
	es, err := history.Compute(history.Input{Before: before, After: after, Secrets: []string{sec}, Snapshot: func(_ *model.Model, id string) (json.RawMessage, error) {
		return json.RawMessage(`{"id":"` + id + `","key":{"secret":"` + sec + `"}}`), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if e.Kind != "host" {
			continue
		}
		for _, raw := range []json.RawMessage{e.Before, e.After} {
			n++
			if strings.Contains(string(raw), sec) || !json.Valid(raw) {
				t.Fatalf("snapshot %s", raw)
			}
		}
	}
	if n == 0 {
		t.Fatal("no host snapshots")
	}
}
