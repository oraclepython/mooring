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

// findingKey identifies a finding across analyses.
func findingKey(f model.SemanticFinding) string {
	return string(f.Check) + "\x00" + f.Path + "\x00" + f.Msg
}

// attributeFindings sets Step on fs: it replays the batch in body on the head
// revision and analyses after every step. A finding belongs to the first step
// after which it is present until the end. It never fails: without an answer
// the findings keep no step. fs must be the caller's own copy.
func (s *Server) attributeFindings(ctx context.Context, headID string, body []byte, fs []model.SemanticFinding) {
	if len(fs) == 0 || headID == "" {
		return
	}
	defer func() { // a panic in the replay never changes the answer; it is logged by type only
		if r := recover(); r != nil {
			s.log.Error("batch findings: replay panicked", "type", fmt.Sprintf("%T", r))
		}
	}()
	plan, _, err := s.planBatch(ctx, body)
	if err != nil || len(plan) > maxAttributedSteps {
		return
	}
	m, pre, err := s.pipeline.Revision(ctx, headID)
	if err != nil {
		return
	}
	before := make(map[string]bool, len(pre))
	for _, f := range pre {
		before[findingKey(f)] = true
	}
	first := map[string]int{}
	for _, f := range fs {
		if k := findingKey(f); !before[k] {
			first[k] = -1 // tracked, not present yet
		}
	}
	if len(first) == 0 {
		return
	}
	start := time.Now()
	for k, p := range plan {
		if ctx.Err() != nil || time.Since(start) >= attributionBudget {
			return
		}
		if p.edit(m) != nil {
			return
		}
		cur, err := s.pipeline.Analyze(m)
		if err != nil {
			return
		}
		present := make(map[string]bool, len(cur))
		for _, f := range cur {
			present[findingKey(f)] = true
		}
		for key, at := range first {
			switch {
			case !present[key]:
				first[key] = -1
			case at < 0:
				first[key] = k
			}
		}
	}
	for i := range fs {
		if at, ok := first[findingKey(fs[i])]; ok && at >= 0 {
			step := at
			fs[i].Step = &step
		}
	}
}

// attributeRefusal returns err with the steps named on the findings of a
// refusal. The refusal may be shared, so a copy carries them.
func (s *Server) attributeRefusal(ctx context.Context, err error, headID string, body []byte) error {
	var ref *draft.Refusal
	if !errors.As(err, &ref) || len(ref.Findings) == 0 {
		return err
	}
	c := *ref
	c.Findings = slices.Clone(ref.Findings)
	s.attributeFindings(ctx, headID, body, c.Findings)
	return &c
}
