package draft

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// numbered is the lines l1..ln, with the given 1-based lines replaced.
func numbered(n int, repl map[int]string) string {
	var sb strings.Builder
	for i := 1; i <= n; i++ {
		if v, ok := repl[i]; ok {
			sb.WriteString(v + "\n")
		} else {
			fmt.Fprintf(&sb, "l%d\n", i)
		}
	}
	return sb.String()
}

// TestUnifiedPinned pins unified's output, byte for byte, across the split
// of the edit script into its own function.
func TestUnifiedPinned(t *testing.T) {
	for _, tc := range []struct{ name, a, b, want string }{
		{"middle", numbered(9, nil), numbered(9, map[int]string{5: "x"}),
			"@@ -2,7 +2,7 @@\n l2\n l3\n l4\n+x\n-l5\n l6\n l7\n l8\n"},
		{"both ends", numbered(9, nil), numbered(9, map[int]string{1: "x", 9: "y"}),
			"@@ -1,4 +1,4 @@\n+x\n-l1\n l2\n l3\n l4\n@@ -6,4 +6,4 @@\n l6\n l7\n l8\n+y\n-l9\n"},
		{"far apart", numbered(30, nil), numbered(30, map[int]string{8: "x\nx2", 22: "y"}),
			"@@ -5,7 +5,8 @@\n l5\n l6\n l7\n+x\n+x2\n-l8\n l9\n l10\n l11\n@@ -19,7 +20,7 @@\n l19\n l20\n l21\n+y\n-l22\n l23\n l24\n l25\n"},
	} {
		if got := unified(lines(tc.a), lines(tc.b), 3); got != tc.want {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

// sides rebuilds both texts' lines from d and checks the line numbers.
func sides(t *testing.T, d []Line) (a, b []string) {
	t.Helper()
	for _, l := range d {
		wantOld, wantNew := 0, 0
		if l.Op != '+' {
			a = append(a, l.Text)
			wantOld = len(a)
		}
		if l.Op != '-' {
			b = append(b, l.Text)
			wantNew = len(b)
		}
		if l.Old != wantOld || l.New != wantNew {
			t.Fatalf("line %+v: want old %d new %d", l, wantOld, wantNew)
		}
	}
	return a, b
}

// textLines is the lines of s; an empty text has none.
func textLines(s string) []string {
	if s == "" {
		return nil
	}
	return lines(s)
}

func TestLineDiff(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		want       []Line
	}{
		{"equal", "a\nb\n", "a\nb\n", []Line{{' ', 1, 1, "a"}, {' ', 2, 2, "b"}}},
		{"one changed", "a\nb\nc\n", "a\nx\nc\n", []Line{{' ', 1, 1, "a"}, {'+', 0, 2, "x"}, {'-', 2, 0, "b"}, {' ', 3, 3, "c"}}},
		{"added at the start", "b\n", "a\nb\n", []Line{{'+', 0, 1, "a"}, {' ', 1, 2, "b"}}},
		{"removed at the end", "a\nb\n", "a\n", []Line{{' ', 1, 1, "a"}, {'-', 2, 0, "b"}}},
		{"both empty", "", "", []Line{}},
		{"a empty", "", "a\n", []Line{{'+', 0, 1, "a"}}},
		{"b empty", "a\n", "", []Line{{'-', 1, 0, "a"}}},
		{"one empty line", "\n", "", []Line{{'-', 1, 0, ""}}},
		{"no final newline", "a\nb", "a\nc", []Line{{' ', 1, 1, "a"}, {'+', 0, 2, "c"}, {'-', 2, 0, "b"}}},
	} {
		got := LineDiff(tc.a, tc.b)
		if got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %+v", tc.name, got)
		}
		a, b := sides(t, got)
		if !slices.Equal(a, textLines(tc.a)) || !slices.Equal(b, textLines(tc.b)) {
			t.Errorf("%s: rebuilt %q and %q", tc.name, a, b)
		}
	}
}

// many is n lines, each prefix and its number.
func many(prefix string, n int) string {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "%s%d\n", prefix, i)
	}
	return sb.String()
}

// TestLineDiffTooLarge: past the table's limit the middle is every line of a
// removed, then every line of b added.
func TestLineDiffTooLarge(t *testing.T) {
	a, b := "head\n"+many("a", 6000)+"tail\n", "head\n"+many("b", 6000)+"tail\n"
	d := LineDiff(a, b)
	if len(d) != 12002 || d[0].Op != ' ' || d[12001].Op != ' ' {
		t.Fatalf("%d lines", len(d))
	}
	for i, l := range d[1:12001] {
		if i < 6000 && l.Op != '-' || i >= 6000 && l.Op != '+' {
			t.Fatalf("line %d: %c", i+1, l.Op)
		}
	}
	ga, gb := sides(t, d)
	if !slices.Equal(ga, lines(a)) || !slices.Equal(gb, lines(b)) {
		t.Error("the texts are not rebuilt")
	}
}

// TestLineDiffSkipsCommonSuffix: a large pair that only differs near its
// start is still compared line by line.
func TestLineDiffSkipsCommonSuffix(t *testing.T) {
	a := many("l", 6000)
	b := "new\n" + strings.Replace(a, "l3\n", "x\n", 1)
	changed := 0
	for _, l := range LineDiff(a, b) {
		if l.Op != ' ' {
			changed++
		}
	}
	if changed != 3 {
		t.Errorf("%d changed lines, want 3", changed)
	}
}

func TestLineDiffFast(t *testing.T) {
	repl := map[int]string{}
	for i := 1; i <= 50; i++ {
		repl[i*100-1] = "x"
	}
	b := numbered(5000, repl)
	a := numbered(5000, nil)
	start := time.Now()
	d := LineDiff(a, b)
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v", took)
	}
	if len(d) != 5050 {
		t.Errorf("%d lines, want 5050", len(d))
	}
}
