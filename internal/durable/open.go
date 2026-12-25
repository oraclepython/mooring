package durable

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// OpenWorkflow is one DBOS workflow that has not ended.
type OpenWorkflow struct {
	ID           string // "<operation>" or "<operation>.<n>"
	Operation    string
	Kind         string // the workflow's name: "operation", KindHostDNS, KindChangeSet, KindDeployment, or unknown
	Status       string // DBOS's word
	Started      time.Time
	OtherVersion bool // of another workflowVersion: DBOS never runs it here
	NotFollowed  bool // of a kind that is not followed
}

// Open lists the workflows that have not ended, oldest first.
func (r *Runner) Open() ([]OpenWorkflow, error) {
	// Without the output DBOS reads no error text either.
	list, err := dbos.ListWorkflows(r.dbos,
		dbos.WithFilterStatus(dbos.WorkflowStatusPending, dbos.WorkflowStatusEnqueued, dbos.WorkflowStatusDelayed,
			dbos.WorkflowStatusSuspended, dbos.WorkflowStatusMaxRecoveryAttemptsExceeded),
		dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
	if err != nil {
		return nil, fmt.Errorf("list open workflows: %w", err)
	}
	open := make([]OpenWorkflow, len(list))
	for i, w := range list {
		open[i] = OpenWorkflow{
			ID: w.ID, Operation: operationID(w.ID), Kind: w.Name, Status: string(w.Status), Started: w.CreatedAt.UTC(),
			OtherVersion: w.ApplicationVersion != workflowVersion,
			NotFollowed:  w.Name != operationName && r.kinds[w.Name] == nil,
		}
	}
	slices.SortFunc(open, func(a, b OpenWorkflow) int {
		return cmp.Or(a.Started.Compare(b.Started), cmp.Compare(a.ID, b.ID))
	})
	return open, nil
}
