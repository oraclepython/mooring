package ns10

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func modelWith(t *testing.T, doc string) *model.Model {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(base)
	if err != nil {
		t.Fatal(err)
	}
	if doc != "" {
		m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(doc)}
	}
	return m
}

func TestEffects(t *testing.T) {
	b := modelWith(t, `{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.20-192.168.30.150"},"192.168.10.0_24":{"static_range":"192.168.10.2-192.168.10.9"}}}`)
	// The head is the base with other data: the subnets keep their ids.
	h := *b
	h.Profiles = map[string]json.RawMessage{Name: json.RawMessage(`{"subnets":{"192.168.30.0_24":{"static_range":"192.168.30.2-192.168.30.19","reservation_range":"192.168.30.20-192.168.30.140"},"192.168.40.0_24":{"static_range":"192.168.40.2-192.168.40.9"}}}`)}
	got := nsProfile{}.Effects(b, &h)
	type k struct{ s, key, kind string }
	var ks []k
	for _, e := range got {
		ks = append(ks, k{e.Subject, e.Key, e.Kind})
	}
	exp := []k{
		{"subnet 192.168.10.0/24", "static_range", "removed"},
		{"subnet 192.168.30.0/24", "reservation_range", "changed"},
		{"subnet 192.168.40.0/24", "static_range", "added"},
	}
	if !slices.Equal(ks, exp) {
		t.Errorf("effects %v, want %v", ks, exp)
	}
	if got[1].Old != "192.168.30.20-192.168.30.150" || got[1].New != "192.168.30.20-192.168.30.140" {
		t.Errorf("old/new %+v", got[1])
	}
}

func TestOrphanOrderStable(t *testing.T) {
	m := modelWith(t, `{"subnets":{"10.3.0.0_24":{},"10.1.0.0_24":{},"10.2.0.0_24":{}}}`)
	ids := func() []string {
		fs, err := Check(m)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range fs {
			if f.Check == CheckOrphan {
				out = append(out, f.ID)
			}
		}
		return out
	}
	a := ids()
	if len(a) != 3 || !slices.IsSorted(a) {
		t.Fatalf("orphans %v", a)
	}
	for range 20 {
		if !slices.Equal(a, ids()) {
			t.Fatal("orphan order varies")
		}
	}
}
