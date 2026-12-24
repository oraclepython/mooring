package draft

import (
	"fmt"
	"strings"
	"testing"
)

// benchPair is a text of n lines and one of m lines that differs from it in
// changes lines spread evenly over the shorter of the two.
func benchPair(n, m, changes int) (string, string) {
	var a, b strings.Builder
	for i := range n {
		fmt.Fprintf(&a, "  option domain-name \"host%d.example\";\n", i)
	}
	step := min(n, m) / changes
	for i := range m {
		if i%step == step/2 && i/step < changes {
			fmt.Fprintf(&b, "  option domain-name \"new%d.example\";\n", i)
		} else {
			fmt.Fprintf(&b, "  option domain-name \"host%d.example\";\n", i)
		}
	}
	return a.String(), b.String()
}

func BenchmarkLineDiff(b *testing.B) {
	for _, c := range []struct{ n, m, changes int }{{700, 700, 5}, {700, 480, 325}, {5000, 5000, 50}} {
		b.Run(fmt.Sprintf("%dx%d_%d", c.n, c.m, c.changes), func(b *testing.B) {
			x, y := benchPair(c.n, c.m, c.changes)
			b.ReportAllocs()
			for b.Loop() {
				LineDiff(x, y)
			}
		})
	}
}
