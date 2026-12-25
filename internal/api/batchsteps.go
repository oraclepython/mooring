package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
)

// maxAttributedSteps bounds the replay: it analyses the model once per step.
const maxAttributedSteps = 200

// attributionBudget is the longest the replay may take: the answer waits for
// it, and the server's WriteTimeout is one minute. A variable for the tests.
var attributionBudget = 3 * time.Second

// attributeAt is attributeFindings on the revision headID. It takes the
// pipeline's lock, so a Save must not call it.
func (s *Server) attributeAt(ctx context.Context, headID string, ops []batchOp, fs []model.SemanticFinding) {
	if len(fs) == 0 || headID == "" {
		return
	}
	m, pre, err := s.pipeline.Revision(ctx, headID)
	if err != nil {
		s.noStep("replay_failed", len(ops))
		return
	}
	s.attributeFindings(ctx, m, pre, ops, fs)
}

// attributeFindings sets Step on fs: it replays the batch ops on m, a copy of
// the head that it changes (pre are its findings), and analyses after every step. A finding belongs to the first step
// after which it is present until the end. It never fails: without an answer
// the findings keep no step. fs must be the caller's own copy.
func (s *Server) attributeFindings(ctx context.Context, m *model.Model, pre []model.SemanticFinding, ops []batchOp, fs []model.SemanticFinding) {
	if len(fs) == 0 {
		return
	}
	defer func() { // a panic in the replay never changes the answer; it is logged by type only
		if r := recover(); r != nil {
			s.log.Error("batch findings: replay panicked", "type", fmt.Sprintf("%T", r))
		}
	}()
	plan, _, err := s.planBatch(ctx, ops)
	if err != nil {
		s.noStep("replay_failed", len(plan))
		return
	}
	if len(plan) > maxAttributedSteps {
		s.noStep("too_many_steps", len(plan))
		return
	}
	// A finding is recognised by its ID under the final host names.
	preIDs := draft.FindingIDs(pre, nil)
	if !slices.ContainsFunc(fs, func(f model.SemanticFinding) bool { return !preIDs[f.ID] }) {
		return
	}
	headNames := draft.HostNames(m)
	start := time.Now()
	sets := make([][]model.SemanticFinding, 0, len(plan))
	names := make([]map[string]string, 0, len(plan))
	for _, p := range plan {
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) >= attributionBudget {
			s.noStep("time_budget", len(plan))
			return
		}
		if p.edit(m) != nil {
			s.noStep("replay_failed", len(plan))
			return
		}
		cur, err := s.pipeline.Analyze(m)
		if err != nil {
			s.noStep("replay_failed", len(plan))
			return
		}
		sets = append(sets, cur)
		names = append(names, draft.HostNames(m))
	}
	if len(sets) == 0 {
		return
	}
	last := len(sets) - 1
	before := draft.FindingIDs(pre, draft.RenamesOf(headNames, names[last]))
	stepIDs := make([]map[string]bool, len(sets))
	for k := range sets {
		stepIDs[k] = draft.FindingIDs(sets[k], draft.RenamesOf(names[k], names[last]))
	}
	for i := range fs {
		id := fs[i].ID
		if before[id] || !stepIDs[last][id] {
			continue
		}
		k := last
		for k > 0 && stepIDs[k-1][id] {
			k--
		}
		step := k
		fs[i].Step = &step
	}
}

// noStep logs why a batch's findings carry no step: the reason only.
func (s *Server) noStep(reason string, steps int) {
	s.log.Info("batch findings carry no step", "reason", reason, "steps", steps)
}

// attributeRefusal returns err with the steps named on the findings of a
// refusal. The refusal may be shared, so a copy carries them.
func (s *Server) attributeRefusal(ctx context.Context, err error, headID string, ops []batchOp) error {
	var ref *draft.Refusal
	if !errors.As(err, &ref) || len(ref.Findings) == 0 {
		return err
	}
	c := *ref
	c.Findings = slices.Clone(ref.Findings)
	s.attributeAt(ctx, headID, ops, c.Findings)
	return &c
}
