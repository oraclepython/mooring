package draft

import (
	"slices"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const refEffSrc = "key k1 { algorithm hmac-sha256; secret QUFBQQ==; }\nomapi-key k1;\n" +
	"zone z.example. { primary 127.0.0.1; key k1; }\n" +
	"failover peer \"fp\" { primary; address 192.0.2.1; port 647; peer address 192.0.2.2; peer port 647; max-response-delay 60; max-unacked-updates 10; mclt 3600; split 128; load balance max seconds 3; }\n" +
	"class \"c\" { match if substring (option vendor-class-identifier, 0, 4) = \"Cisc\"; }\nsubclass \"c\" \"x\";\n" +
	"shared-network sn { failover peer \"fp\"; subnet 10.0.0.0 netmask 255.255.255.0 { pool { failover peer \"fp\"; allow members of \"c\"; range 10.0.0.100 10.0.0.150; } } }\n"

// twin parses src twice and gives the second model the first one's ids.
func twin(t *testing.T) (base, head *model.Model) {
	t.Helper()
	var ms [2]*model.Model
	for i := range ms {
		m, _, err := model.FromFileNoSemantic(refEffSrc)
		if err != nil {
			t.Fatal(err)
		}
		ms[i] = m
	}
	a, b := model.MooringIDs(ms[0]), model.MooringIDs(ms[1])
	if len(a) != len(b) {
		t.Fatal("different entities")
	}
	for i := range a {
		*b[i].ID = *a[i].ID
	}
	return ms[0], ms[1]
}

func TestReferenceEffects(t *testing.T) {
	base, head := twin(t)
	if got := ReferenceEffects(base, head); got != nil {
		t.Fatalf("no rename: %v", got)
	}
	for _, x := range model.MooringIDs(head) {
		switch n := x.Item.(type) {
		case *model.Key:
			n.Name = "k2"
		case *model.Class:
			n.Name = "c2"
		case *model.FailoverPeer:
			n.Name = "fp2"
		}
	}
	rewrite(head)
	var got []string
	for _, e := range ReferenceEffects(base, head) {
		if e.Kind != EffectReference {
			t.Errorf("kind %q", e.Kind)
		}
		got = append(got, e.Key+"|"+e.Old+"|"+e.New)
	}
	slices.Sort(got)
	want := []string{"class|c|c2", "failover peer|fp|fp2", "failover peer|fp|fp2", "key|k1|k2", "omapi-key|k1|k2", "permit|c|c2"}
	if !slices.Equal(got, want) {
		t.Errorf("effects %v, want %v", got, want)
	}
	// A reference effect replaces a plain changed effect of the same subject and key.
	merged := WithReferences([]Effect{{Subject: "s", Key: "k", Kind: EffectChanged}, {Subject: "s", Key: "other", Kind: EffectChanged}},
		[]Effect{{Subject: "s", Key: "k", Kind: EffectReference}})
	if len(merged) != 2 || merged[0].Key != "other" || merged[1].Kind != EffectReference {
		t.Errorf("merged %v", merged)
	}
}

// rewrite points every holder of head at the new names.
func rewrite(head *model.Model) {
	to := map[string]string{"k1": "k2", "c": "c2", "fp": "fp2"}
	for _, h := range holders(head) {
		switch n := h.item.(type) {
		case *model.Zone:
			for _, zi := range n.Body {
				if p, ok := zi.(*model.Param); ok && p.Name == "key" {
					p.Args = []model.Value{model.Text(to[h.name])}
				}
			}
		case *model.Subclass:
			n.Class = model.Text(to[h.name])
		case *model.Param:
			n.Args = []model.Value{model.Text(to[h.name])}
		case *model.Permit:
			n.Args = []model.Value{model.Text(to[h.name])}
		}
	}
}
