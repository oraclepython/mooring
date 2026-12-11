package history

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskJSONOverlappingSecrets(t *testing.T) {
	in := `{"a":"xx abcdef yy","b":"abc"}`
	for _, secrets := range [][]string{{"abc", "abcdef"}, {"abcdef", "abc"}} {
		out := maskJSON(in, secrets)
		if !json.Valid([]byte(out)) || strings.Contains(out, "def") || strings.Contains(out, "abc") {
			t.Fatalf("%v: %s", secrets, out)
		}
	}
}
