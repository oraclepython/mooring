package draft

import (
	"context"
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

// NewFindings returns the Error findings of next whose ID is not among the
// IDs of base: the errors a change introduces (R24). Each renames pair maps
// Host(old) to Host(new) in the base IDs before comparing, so renaming a host
// never makes its pre-existing findings count as new.
func NewFindings(base, next []model.SemanticFinding, renames map[string]string) []model.SemanticFinding {
	seen := baseIDs(base, renames)
	var out []model.SemanticFinding
	for _, f := range next {
		if f.Severity == model.SeverityError && !seen[f.ID] {
			out = append(out, f)
		}
	}
	return out
}

// split returns next's Warning findings and its Error findings that the base
// already had (after renames).
func split(base, next []model.SemanticFinding, renames map[string]string) (warn, pre []model.SemanticFinding) {
	seen := baseIDs(base, renames)
	for _, f := range next {
		switch {
		case f.Severity == model.SeverityWarning:
			warn = append(warn, f)
		case seen[f.ID]:
			pre = append(pre, f)
		}
	}
	return warn, pre
}

// baseIDs is the set of base finding IDs with renames applied.
func baseIDs(base []model.SemanticFinding, renames map[string]string) map[string]bool {
	r := renamer(renames)
	seen := make(map[string]bool, len(base))
	for _, f := range base {
		seen[r.Replace(f.ID)] = true
	}
	return seen
}

// baseFindings returns the semantic findings of revision id, computing them
// once per ID: revisions are immutable. The caller holds p.mu.
func (p *Pipeline) baseFindings(ctx context.Context, id string) ([]model.SemanticFinding, error) {
	if f, ok := p.base[id]; ok {
		return f, nil
	}
	rev, err := p.Store.Revision(ctx, id)
	if err != nil {
		return nil, err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		return nil, fmt.Errorf("draft: decode base: %w", err)
	}
	f, err := semantic.Analyze(m)
	if err != nil {
		return nil, fmt.Errorf("draft: analyze base: %w", err)
	}
	if p.base == nil {
		p.base = map[string][]model.SemanticFinding{}
	}
	p.base[id] = f
	return f, nil
}
