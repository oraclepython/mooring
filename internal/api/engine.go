package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

const (
	// engineGrace is how long an ended or missing operation, or one without a
	// workflow, may be so before it is a problem: DBOS marks a workflow's end
	// after the operation's, and recovery takes a moment after a start.
	engineGrace     = time.Minute
	engineListMax   = 100
	engineNoticeMax = 20
	engineNotice    = "engine-leftovers"

	problemOtherVersion = "other_version"
	problemNotFollowed  = "not_followed_kind"
	problemSuspended    = "suspended"
	problemRecovery     = "recovery_used_up"
	problemGone         = "operation_gone"
	problemEnded        = "operation_ended"
	problemNoWorkflow   = "no_workflow"
)

var engineMessages = map[string]string{
	problemOtherVersion: "This work belongs to another version of Mooring, so this one will not run it.",
	problemNotFollowed:  "Nothing in this Mooring takes care of this kind of work.",
	problemSuspended:    "DBOS has suspended this work; it does not go on by itself.",
	problemRecovery:     "DBOS tried to take this work up again too often and has given up.",
	problemGone:         "DBOS still has this work open, but Mooring has no operation for it.",
	problemEnded:        "DBOS still has this work open, but the operation has ended.",
	problemNoWorkflow:   "The operation is still running, but nothing in DBOS follows it.",
}

// workflowLister lists DBOS's open workflows (durable.Runner).
type workflowLister interface {
	Open() ([]durable.OpenWorkflow, error)
}

// SetEngine gives what lists DBOS's open workflows; call it before serving. nil: none.
func (s *Server) SetEngine(e workflowLister) {
	s.engine = e
}

type engineWorkflow struct {
	ID             string    `json:"id"`
	Operation      string    `json:"operation"`
	OperationKnown bool      `json:"operation_known"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	Started        time.Time `json:"started"`
}

type engineProblem struct {
	Code           string    `json:"code"`
	Message        string    `json:"message"`
	Workflow       string    `json:"workflow,omitempty"`
	Operation      string    `json:"operation"`
	OperationKnown bool      `json:"operation_known"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status,omitempty"`
	Since          time.Time `json:"since"`
}

// engineError is the failure to read DBOS, not the store.
type engineError struct{ err error }

func (e engineError) Error() string { return "DBOS could not be read" }

var errNoEngine = errors.New("no engine")

// engineKind is a workflow's name in Mooring's words.
func engineKind(name string) string {
	switch name {
	case "operation":
		return store.OperationBatch
	case durable.KindHostDNS:
		return store.OperationDNSRecords
	case durable.KindChangeSet:
		return store.OperationChangeSet
	case durable.KindDeployment:
		return store.OperationDeployment
	}
	return "other"
}

func engineStatus(word string) string {
	if word == "MAX_RECOVERY_ATTEMPTS_EXCEEDED" {
		return problemRecovery
	}
	return strings.ToLower(word)
}

// engineState is what DBOS has open and what does not fit the operations. A
// problem counts only if a second look right after finds it too: the
// operations and DBOS's workflows are not read at one moment.
func (s *Server) engineState(ctx context.Context) ([]engineWorkflow, []engineProblem, error) {
	open, problems, err := s.engineLook(ctx)
	if err != nil || len(problems) == 0 {
		return open, problems, err
	}
	open, again, err := s.engineLook(ctx)
	if err != nil {
		return nil, nil, err
	}
	same := func(a engineProblem) bool {
		return !slices.ContainsFunc(again, func(b engineProblem) bool {
			return a.Code == b.Code && a.Workflow == b.Workflow && a.Operation == b.Operation
		})
	}
	return open, slices.DeleteFunc(problems, same), nil
}

// engineLook compares the operations with DBOS's open workflows once.
func (s *Server) engineLook(ctx context.Context) ([]engineWorkflow, []engineProblem, error) {
	if s.engine == nil {
		return nil, nil, engineError{errNoEngine}
	}
	// The operations first: a running one has its workflow by then.
	running, _, err := s.store.OperationPage(ctx, store.OperationQuery{Status: store.OperationRunning})
	if err != nil {
		return nil, nil, err
	}
	list, err := s.engine.Open()
	if err != nil {
		return nil, nil, engineError{err}
	}
	byID := make(map[string]store.Operation, len(running))
	for _, op := range running {
		byID[op.ID] = op
	}
	now := s.clock()
	overdue := func(since time.Time) bool {
		from := since
		if s.started.After(from) {
			from = s.started
		}
		return now.Sub(from) > engineGrace
	}
	open, problems := []engineWorkflow{}, []engineProblem{}
	followed := map[string]bool{}
	for _, w := range list {
		followed[w.Operation] = true
		op, known := byID[w.Operation]
		if !known {
			op, err = s.store.OperationGet(ctx, w.Operation)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, nil, err
			}
			known = err == nil
		}
		item := engineWorkflow{ID: w.ID, Operation: w.Operation, OperationKnown: known, Kind: engineKind(w.Kind),
			Status: engineStatus(w.Status), Started: w.Started.UTC()}
		// The end of an operation is told just before DBOS marks the
		// workflow's: until it is overdue, such a workflow is not open work.
		ending := known && op.Status != store.OperationRunning
		if known && op.Status == store.OperationNeedsAttention {
			continue
		}
		code, since := "", item.Started
		switch {
		case w.OtherVersion:
			code = problemOtherVersion
		case w.NotFollowed:
			code = problemNotFollowed
		case item.Status == problemSuspended:
			code = problemSuspended
		case item.Status == problemRecovery:
			code = problemRecovery
		case !known:
			if overdue(since) {
				code = problemGone
			}
		case op.Status != store.OperationRunning:
			if op.FinishedAt != nil {
				since = op.FinishedAt.UTC()
			}
			if overdue(since) {
				code = problemEnded
			}
		}
		if code != "" || !ending {
			open = append(open, item)
		}
		if code != "" {
			problems = append(problems, engineProblem{Code: code, Message: engineMessages[code], Workflow: w.ID,
				Operation: w.Operation, OperationKnown: known, Kind: item.Kind, Status: item.Status, Since: since})
		}
	}
	// Oldest first; the page is newest first.
	for _, op := range slices.Backward(running) {
		if followed[op.ID] || !overdue(op.CreatedAt) {
			continue
		}
		problems = append(problems, engineProblem{Code: problemNoWorkflow, Message: engineMessages[problemNoWorkflow],
			Operation: op.ID, OperationKnown: true, Kind: op.Kind, Since: op.CreatedAt.UTC()})
	}
	return open, problems, nil
}

// handleEngine is GET /v1/engine: what DBOS has open or left over.
func (s *Server) handleEngine(w http.ResponseWriter, r *http.Request) {
	open, problems, err := s.engineState(r.Context())
	if ee, ok := errors.AsType[engineError](err); ok {
		s.log.Error("DBOS could not be read", "err_type", errType(ee.err))
		writeProblem(w, http.StatusServiceUnavailable, "", validate.Errors{{Code: "engine_unavailable",
			Message: "DBOS could not be read, so it is not known whether anything is left over"}}, nil)
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"checked": s.clock().UTC(),
		"open": open[:min(len(open), engineListMax)], "open_total": len(open),
		"problems": problems[:min(len(problems), engineListMax)], "problems_total": len(problems)})
}

// leftover is one problem as the notification names it.
type leftover struct {
	Code      string `json:"code"`
	Operation string `json:"operation"`
	Workflow  string `json:"workflow,omitempty"`
}

type leftovers struct {
	Problems []leftover `json:"problems"`
	Total    int        `json:"total"`
}

// CheckEngine raises a notification when work is left over in DBOS, unless the
// last one named the same.
func (s *Server) CheckEngine(ctx context.Context) {
	_, problems, err := s.engineState(ctx)
	if ee, ok := errors.AsType[engineError](err); ok {
		err = ee.err
	}
	if err != nil {
		s.log.Error("the check for work left over in DBOS failed", "err_type", errType(err))
		return
	}
	if len(problems) == 0 {
		return
	}
	d := leftovers{Total: len(problems)}
	for _, p := range problems {
		d.Problems = append(d.Problems, leftover{p.Code, p.Operation, p.Workflow})
	}
	slices.SortFunc(d.Problems, func(a, b leftover) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.Workflow, b.Workflow), cmp.Compare(a.Operation, b.Operation))
	})
	d.Problems = d.Problems[:min(len(d.Problems), engineNoticeMax)]
	last, ok, err := s.store.NotificationLatest(ctx, engineNotice)
	if err != nil {
		s.log.Error("notification state unreadable", "type", engineNotice, "err_type", errType(err))
		return
	}
	var before leftovers
	if ok && json.Unmarshal(last.Detail, &before) == nil && before.Total == d.Total && slices.Equal(before.Problems, d.Problems) {
		return
	}
	s.Notify(ctx, engineNotice, "warning", "Work is left over in DBOS", "", d)
}
