package draft

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// secretPlaceholder replaces secrets when the masked model cannot be
// rendered: valid base64, and not any real secret.
// renderFn renders a model; a variable so tests can force the fallback.
var renderFn = render.Render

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

// unified returns the hunks of the line diff of a to b with ctx lines of
// context (LCS based; configs are small).
func unified(a, b []string, ctx int) string {
	n, m := len(a), len(b)
	l := make([][]int32, n+1)
	for i := range l {
		l[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				l[i][j] = l[i+1][j+1] + 1
			} else {
				l[i][j] = max(l[i+1][j], l[i][j+1])
			}
		}
	}
	var ops []op
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i++
			j++
		case j < m && (i == n || l[i][j+1] >= l[i+1][j]):
			ops = append(ops, op{'+', b[j]})
			j++
		default:
			ops = append(ops, op{'-', a[i]})
			i++
		}
	}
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
