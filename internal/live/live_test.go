package live_test

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	_ "github.com/oraclepython/mooring/internal/conf/semantic" // the import analyzer
	"github.com/oraclepython/mooring/internal/live"
)

const src = "# about the key\nkey k {\n\talgorithm hmac-sha256;\n\tsecret c2VjcmV0MQ==;\n}\noption domain-name \"a.example\";\n"

func base(t *testing.T) *model.Model {
	t.Helper()
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestSemanticallyEqual: layout is not a difference; a comment, a value and
// a secret are, and a file that does not import is an error.
func TestSemanticallyEqual(t *testing.T) {
	for _, c := range []struct {
		name, live string
		equal      bool
	}{
		{"same", src, true},
		{"re-indented", strings.ReplaceAll(src, "\n\t", "\n        "), true},
		{"comment", strings.Replace(src, "about the key", "about a key", 1), false},
		{"value", strings.Replace(src, "a.example", "b.example", 1), false},
		{"secret", strings.Replace(src, "c2VjcmV0MQ==", "c2VjcmV0Mg==", 1), false},
	} {
		eq, err := live.SemanticallyEqual(base(t), []byte(c.live))
		if err != nil || eq != c.equal {
			t.Errorf("%s: equal %v, %v; want %v", c.name, eq, err, c.equal)
		}
	}
	if eq, err := live.SemanticallyEqual(base(t), []byte("this is { not dhcpd")); err == nil || eq {
		t.Errorf("unparseable: equal %v, err %v", eq, err)
	}
}
