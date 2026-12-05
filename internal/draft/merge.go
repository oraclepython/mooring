package draft

import (
	"context"
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

// MergeStep is one operation to replay. Entity is the id of the entity it
// targets ("" = the global scope; a create carries its new id — R7).
type MergeStep struct {
	Edit   func(*model.Model) error
	Entity string
}

// MergeSteps builds fresh steps; the engine calls it once per model it
// replays onto (an edit may hold state, so edits are never reused).
type MergeSteps func() (draft, batch []MergeStep, err error)

// Overlap is one reason the work overlaps the drift.
type Overlap struct {
	Batch  bool   // the step is in the batch (else in the draft)
	Index  int    // index within draft or batch steps; -1 for a semantic finding no step targets
	Reason string // "targets <entity id>, which dhcpd.conf changed" | "refused on the live file: <msg>" | "<check> on <entity id or path>: <message>"
}

// MergeResult is the outcome of a trial merge.
type MergeResult struct {
	Overlaps []Overlap // empty = no overlap
}

// TrialMerge imports live, replays the draft's then the batch's steps onto
// it and reports every overlap with the drift (changed: the drift's
// entities). It reads the draft (store) and never writes.
func (p *Pipeline) TrialMerge(ctx context.Context, live []byte, changed []store.DriftChange, steps MergeSteps) (MergeResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, err := p.Store.Draft(ctx)
	if err != nil {
		return MergeResult{}, err
	}
	res, _, err := p.trialMerge(ctx, d, live, changed, steps)
	return res, err
}

// trialMerge is TrialMerge for draft d, under the pipeline's lock; it also
// returns the imported live model.
func (p *Pipeline) trialMerge(ctx context.Context, d store.Draft, live []byte, changed []store.DriftChange, steps MergeSteps) (MergeResult, *model.Model, error) {
	base, err := p.snapshot(ctx, d.BaseID)
	if err != nil {
		return MergeResult{}, nil, err
	}
	head, err := p.snapshot(ctx, d.HeadID)
	if err != nil {
		return MergeResult{}, nil, err
	}
	lm, _, err := p.importLive(base, live)
	if err != nil {
		return MergeResult{}, nil, err
	}
	liveJSON, err := lm.MarshalJSON()
	if err != nil {
		return MergeResult{}, nil, fmt.Errorf("draft: encode live: %w", err)
	}
	merged, err := decodeModel(liveJSON)
	if err != nil {
		return MergeResult{}, nil, err
	}
	ds, bs, err := steps()
	if err != nil {
		return MergeResult{}, nil, err
	}
	var out []Overlap
	replayed := true
replay:
	for _, grp := range []struct {
		steps []MergeStep
		batch bool
	}{{ds, false}, {bs, true}} {
		for i, s := range grp.steps {
			if err := s.Edit(merged); err != nil {
				out = append(out, Overlap{Batch: grp.batch, Index: i, Reason: "refused on the live file: " + err.Error()})
				replayed = false
				break replay
			}
		}
	}
	hit := make(map[string]bool, len(changed))
	for _, c := range changed {
		hit[c.EntityID] = true
	}
	for _, grp := range []struct {
		steps []MergeStep
		batch bool
	}{{ds, false}, {bs, true}} {
		for i, s := range grp.steps {
			if hit[s.Entity] {
				who := s.Entity
				if who == "" {
					who = "the global scope"
				}
				out = append(out, Overlap{Batch: grp.batch, Index: i, Reason: "targets " + who + ", which dhcpd.conf changed"})
			}
		}
	}
	if replayed {
		sem, err := p.semanticOverlaps(head, liveJSON, merged, ds, bs, steps)
		if err != nil {
			return MergeResult{}, nil, err
		}
		out = append(out, sem...)
	}
	return MergeResult{Overlaps: out}, lm, nil
}

// semanticOverlaps is the Error findings of the merged result that the draft
// head with the batch alone and the imported live file alone do not have.
func (p *Pipeline) semanticOverlaps(head *snapshot, liveJSON []byte, merged *model.Model, ds, bs []MergeStep, steps MergeSteps) ([]Overlap, error) {
	lc, err := decodeModel(liveJSON)
	if err != nil {
		return nil, err
	}
	_, liveF, err := p.analyze(lc)
	if err != nil {
		return nil, err
	}
	hb, err := decodeModel(head.json)
	if err != nil {
		return nil, err
	}
	_, bs2, err := steps()
	if err != nil {
		return nil, err
	}
	for _, s := range bs2 {
		if err := s.Edit(hb); err != nil {
			return nil, nil // the normal batch path refuses it
		}
	}
	_, hbF, err := p.analyze(hb)
	if err != nil {
		return nil, err
	}
	_, mF, err := p.analyze(merged)
	if err != nil {
		return nil, err
	}
	var out []Overlap
	for _, f := range NewFindings(append(hbF, liveF...), mF, nil) {
		o := Overlap{Index: -1}
		find := func(list []MergeStep, batch bool) bool {
			for i, s := range list {
				if f.EntityID != "" && s.Entity == f.EntityID {
					o.Batch, o.Index = batch, i
					return true
				}
			}
			return false
		}
		if !find(bs, true) {
			find(ds, false)
		}
		who := f.EntityID
		if who == "" {
			who = f.Path
		}
		o.Reason = fmt.Sprintf("%s on %s: %s", f.Check, who, f.Msg)
		out = append(out, o)
	}
	return out, nil
}

func decodeModel(js []byte) (*model.Model, error) {
	m := new(model.Model)
	if err := m.UnmarshalJSON(js); err != nil {
		return nil, fmt.Errorf("draft: decode model: %w", err)
	}
	return m, nil
}
