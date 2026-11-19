package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/cst"
)

// TestLiveRoundTrip checks the round trip on the gitignored live copies of
// ns10's dhcpd.conf. It never reports file content: the raw file holds the
// TSIG secret.
func TestLiveRoundTrip(t *testing.T) {
	paths, _ := filepath.Glob("../../../template/live/*.conf")
	if len(paths) == 0 {
		t.Skip("no live file in template/live")
	}
	for _, path := range paths {
		name := filepath.Base(path)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		src := string(b)
		f, err := Parse(src)
		if err != nil {
			// Parse errors carry a position only, never source text.
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := cst.Print(f); got != src {
			off := firstDiff(got, src)
			line := 1 + strings.Count(src[:min(off, len(src))], "\n")
			t.Errorf("%s", fmt.Sprintf("%s: first difference at byte %d (line %d)", name, off, line))
		}
		if msg := exactlyOnce(src, f); msg != "" {
			t.Errorf("%s: exactly-once check failed", name)
		}
	}
}

func firstDiff(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}
