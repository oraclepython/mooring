package draft

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const sameNameSrc = "key k1 {\n\talgorithm hmac-sha256;\n\tsecret AAAA;\n}\n" +
	"class \"c; d\" {\n\tmatch hardware;\n}\n" +
	"failover peer \"fp\" {\n\tprimary;\n\taddress 10.0.0.1;\n\tpeer address 10.0.0.2;\n}\n" +
	"zone z.example. {\n\tprimary 10.0.0.1;\n}\n" +
	"host Host { hardware ethernet 02:00:00:00:00:01; }\n"

func TestNameIDsSameNameIsEdit(t *testing.T) {
	m, _, err := model.FromFileNoSemantic(sameNameSrc)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, x := range model.MooringIDs(m) {
		switch n := x.Item.(type) {
		case *model.Host:
			ids["host"] = n.ID
		case *model.Key:
			ids["key"] = n.ID
		case *model.Class:
			ids["class"] = n.ID
		case *model.FailoverPeer:
			ids["peer"] = n.ID
		case *model.Zone:
			ids["zone"] = n.ID
		}
	}
	h, k, c, p, z := ids["host"], ids["key"], ids["class"], ids["peer"], ids["zone"]
	for _, tc := range []struct{ in, want string }{
		{"rename reservation " + h + " to Host", "edit reservation Host"},
		{"rename key " + k + " to k1", "edit key k1"},
		{"rename class " + c + " to c; d", "edit class c; d"},
		{"rename failover peer " + p + " to fp", "edit failover peer fp"},
		{"rename reservation " + h + " to host", "rename reservation Host to host"},
		{"rename reservation " + h + " to Host2", "rename reservation Host to Host2"},
		{"rename reservation " + h + " to Host; move to group=x", "edit reservation Host; move to group=x"},
		{"rename key " + k + " to k1; rename reservation " + h + " to b; rename failover peer " + p + " to fp",
			"edit key k1; rename reservation Host to b; edit failover peer fp"},
		// Other entities have no rename summary to fold.
		{"rename zone " + z + " to z.example.", "rename zone z.example. to z.example."},
	} {
		if got := nameIDs(tc.in, m, m); got != tc.want {
			t.Errorf("nameIDs(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Only the name before the change counts.
	in := "rename reservation " + h + " to Host"
	if got := nameIDs(in, nil, m); got != "rename reservation Host to Host" {
		t.Errorf("without before: %q", got)
	}
}
