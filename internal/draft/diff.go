package draft

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// renderFn renders a model; a variable so tests can force the fallback.
var renderFn = render.Render

// secretPlaceholder replaces secrets when the masked model cannot be
// rendered: valid base64, and not any real secret.
const secretPlaceholder = "UkVEQUNURUQ="

// renderMasked renders m with every secret masked, for display only. When
// the renderer refuses the masked model it renders a copy whose secrets are
// the fixed placeholder; masked reports that case. The real secret is never
// rendered.
func renderMasked(m *model.Model) (out string, masked bool, err error) {
	mm, err := m.Masked()
	if err != nil {
		return "", false, err
	}
	if b, err := renderFn(mm); err == nil {
		return string(b), false, nil
	}
	j, err := mm.MarshalJSON()
	if err != nil {
		return "", false, err
	}
	j = []byte(strings.ReplaceAll(string(j), `"`+model.Redacted+`"`, `"`+secretPlaceholder+`"`))
	cp := new(model.Model)
	if err := cp.UnmarshalJSON(j); err != nil {
		return "", false, err
	}
	b, err := renderFn(cp)
	return string(b), true, err
}

// TextDiff returns a unified diff of the secret-masked renders of base and
// head, or "" when they are equal. It is for display and never written. When
// the masked model needs the placeholder secret to render, the header says
// "secret masked".
func TextDiff(base, head *model.Model) (string, error) {
	a, am, err := renderMasked(base)
	if err != nil {
		return "", fmt.Errorf("draft: render base: %w", err)
	}
	b, bm, err := renderMasked(head)
	if err != nil {
		return "", fmt.Errorf("draft: render head: %w", err)
	}
	if a == b {
		return "", nil
	}
	hdr := "--- base\n+++ head\n"
	if am || bm {
		hdr = "--- base (secret masked)\n+++ head (secret masked)\n"
	}
	return hdr + unified(lines(a), lines(b), 3), nil
}

// SemanticDiff returns equiv.Diff of the masked models: the semantic
// changes from base to head, without secrets.
func SemanticDiff(base, head *model.Model) ([]equiv.Change, error) {
	a, err := base.Masked()
	if err != nil {
		return nil, err
	}
	b, err := head.Masked()
	if err != nil {
		return nil, err
	}
	return equiv.Diff(a, b)
}

func lines(s string) []string {
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// op is one line of an edit script: ' ' kept, '-' removed, '+' added.
type op struct {
	c    byte
	text string
}

// Line is one line of a line difference: Op is ' ' (in both texts), '-' (in
// the first only) or '+' (in the second only). Old and New are its 1-based
// numbers in the two texts, 0 where it is not in that one.
type Line struct {
	Op       byte
	Old, New int
	Text     string
}

// LineDiff returns every line of a and of b, in order, as the edit script
// from a to b. An empty text has no lines. The result is never nil.
func LineDiff(a, b string) []Line {
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return lines(s)
	}
	ops := script(split(a), split(b))
	out := make([]Line, len(ops))
	old, now := 0, 0
	for k, o := range ops {
		out[k] = Line{Op: o.c, Text: o.text}
		if o.c != '+' {
			old++
			out[k].Old = old
		}
		if o.c != '-' {
			now++
			out[k].New = now
		}
	}
	return out
}

// maxCells bounds the table of script (rows times columns).
const maxCells = 25_000_000

// script is the edit script of a to b (LCS based). The common prefix is
// taken as it is; when the rest is above maxCells the common suffix is too,
// and when it still is, the middle is removed whole and added whole.
func script(a, b []string) []op {
	var ops []op
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		ops = append(ops, op{' ', a[0]})
		a, b = a[1:], b[1:]
	}
	var suffix []string
	if len(a)*len(b) > maxCells {
		k := 0
		for k < len(a) && k < len(b) && a[len(a)-1-k] == b[len(b)-1-k] {
			k++
		}
		suffix = a[len(a)-k:]
		a, b = a[:len(a)-k], b[:len(b)-k]
	}
	if len(a)*len(b) > maxCells {
		for _, t := range a {
			ops = append(ops, op{'-', t})
		}
		for _, t := range b {
			ops = append(ops, op{'+', t})
		}
	} else {
		ops = appendLCS(ops, a, b)
	}
	for _, t := range suffix {
		ops = append(ops, op{' ', t})
	}
	return ops
}

// appendLCS appends the longest-common-subsequence script of a to b to ops.
func appendLCS(ops []op, a, b []string) []op {
	n, m := len(a), len(b)
	// The walk below only asks, where two lines differ, whether adding b's is
	// at least as good as removing a's: one bit a cell and two rows of lengths,
	// not a table of lengths (BenchmarkLineDiff, 5,000 lines: 102 MB to 3 MB).
	add := make([]uint64, (n*m+63)/64)
	row, below := make([]int32, m+1), make([]int32, m+1)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if row[j+1] >= below[j] {
				c := i*m + j
				add[c/64] |= 1 << (c % 64)
			}
			if a[i] == b[j] {
				row[j] = below[j+1] + 1
			} else {
				row[j] = max(below[j], row[j+1])
			}
		}
		row, below = below, row
	}
	i, j := 0, 0
	for i < n || j < m {
		c := i*m + j
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i++
			j++
		case j < m && (i == n || add[c/64]&(1<<(c%64)) != 0):
			ops = append(ops, op{'+', b[j]})
			j++
		default:
			ops = append(ops, op{'-', a[i]})
			i++
		}
	}
	return ops
}

// unified returns the hunks of the line diff of a to b with ctx lines of
// context.
func unified(a, b []string, ctx int) string {
	ops := script(a, b)
	// Mark the ops within ctx of a change, then emit runs of them.
	keep := make([]bool, len(ops))
	for k, o := range ops {
		if o.c != ' ' {
			for x := max(0, k-ctx); x <= min(len(ops)-1, k+ctx); x++ {
				keep[x] = true
			}
		}
	}
	var sb strings.Builder
	ai, bi := 1, 1 // 1-based line numbers of the next op in a and b
	for k := 0; k < len(ops); {
		if !keep[k] {
			if ops[k].c != '+' {
				ai++
			}
			if ops[k].c != '-' {
				bi++
			}
			k++
			continue
		}
		end, na, nb := k, 0, 0
		for end < len(ops) && keep[end] {
			if ops[end].c != '+' {
				na++
			}
			if ops[end].c != '-' {
				nb++
			}
			end++
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", ai, na, bi, nb)
		for _, o := range ops[k:end] {
			sb.WriteByte(o.c)
			sb.WriteString(o.text)
			sb.WriteByte('\n')
		}
		ai += na
		bi += nb
		k = end
	}
	return sb.String()
}
