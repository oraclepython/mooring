//go:build local

package ns10

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// TestLocalLive runs the ns10 checks on the newest live dhcpd.conf copy in
// the gitignored template/ and logs only counts per check kind: never a
// name, an address or a line of the file.
func TestLocalLive(t *testing.T) {
	all, _ := filepath.Glob("../../../template/live/dhcpd.*.conf")
	var files []string
	for _, f := range all {
		if !strings.Contains(f, ".sanitized") {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		t.Skip("no live copy")
	}
	slices.Sort(files)
	src, err := os.ReadFile(files[len(files)-1])
	if err != nil {
		t.Fatal(err)
	}
	prof, err := os.ReadFile("../../../testdata/conf/ns10-anon-pairs.profile.json")
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := model.FromFile(string(src))
	if err != nil {
		t.Fatalf("import failed: %T", err)
	}
	m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(prof)}
	fs, err := Check(m)
	if err != nil {
		t.Fatalf("check failed: %T", err)
	}
	got := map[string]int{}
	for _, f := range fs {
		k := string(f.Check)
		if k != "ns10-twin-alone" {
			k += " " + f.ID[strings.LastIndex(f.ID, " ")+1:]
		}
		got[k]++
	}
	for _, k := range slices.Sorted(func(y func(string) bool) {
		for k := range got {
			if !y(k) {
				return
			}
		}
	}) {
		t.Logf("%s: %d", k, got[k])
	}
	t.Logf("total findings: %d", len(fs))
}
