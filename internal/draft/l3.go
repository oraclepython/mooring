package draft

import (
	"context"
	"errors"
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/store"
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

// snapshot is a decoded revision: its stored JSON, the model and its
// semantic findings. Revisions are immutable, so it is computed once per ID.
type snapshot struct {
	json     []byte
	model    *model.Model
	findings []model.SemanticFinding
}

// Revision returns the decoded model of revision id and its semantic
// findings, from the pipeline's cache (for effects and draft views). The
// model is a deep copy decoded from the cached JSON, so callers may modify
// it without touching the cache.
func (p *Pipeline) Revision(ctx context.Context, id string) (*model.Model, []model.SemanticFinding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.snapshot(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(s.json); err != nil {
		return nil, nil, fmt.Errorf("draft: decode revision: %w", err)
	}
	return m, s.findings, nil
}

// Retain drops every cached revision except d's base and head (for the
// draft's reset or any other change of base).
func (p *Pipeline) Retain(d store.Draft) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.retain(d)
}

// Reset (ErrDeploymentRunning while a Deploy runs) sets the draft head back to the base under the pipeline's lock
// (ErrNoPrecondition for an empty ifMatch, ErrPrecondition when it is not
// the head's ETag) and keeps only the base and head cached.
func (p *Pipeline) Reset(ctx context.Context, ifMatch string) (store.Draft, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deploying.Load() {
		return store.Draft{}, ErrDeploymentRunning
	}
	if ifMatch == "" {
		return store.Draft{}, ErrNoPrecondition
	}
	if len(ifMatch) < 3 || ifMatch[0] != '"' || ifMatch[len(ifMatch)-1] != '"' {
		return store.Draft{}, ErrPrecondition
	}
	d, err := p.Store.Reset(ctx, ifMatch[1:len(ifMatch)-1])
	if errors.Is(err, store.ErrStale) {
		return store.Draft{}, ErrPrecondition
	}
	if err != nil {
		return store.Draft{}, err
	}
	p.retain(d)
	return d, nil
}

// retain is Retain with p.mu held.
func (p *Pipeline) retain(d store.Draft) {
	for id := range p.snaps {
		if id != d.BaseID && id != d.HeadID {
			delete(p.snaps, id)
		}
	}
}

// snapshot returns the cached snapshot of revision id, loading and analysing
// it on first use. The caller holds p.mu.
func (p *Pipeline) snapshot(ctx context.Context, id string) (*snapshot, error) {
	if s, ok := p.snaps[id]; ok {
		return s, nil
	}
	rev, err := p.Store.Revision(ctx, id)
	if err != nil {
		return nil, err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		return nil, fmt.Errorf("draft: decode revision: %w", err)
	}
	f, err := semantic.Analyze(m)
	if err != nil {
		return nil, fmt.Errorf("draft: analyze revision: %w", err)
	}
	if p.snaps == nil {
		p.snaps = map[string]*snapshot{}
	}
	s := &snapshot{json: rev.Model, model: m, findings: f}
	p.snaps[id] = s
	return s, nil
}
