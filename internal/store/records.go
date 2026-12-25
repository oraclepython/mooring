package store

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/dnsfinding"
	"github.com/oraclepython/mooring/internal/store/ent/dnsjob"
	"github.com/oraclepython/mooring/internal/store/ent/dnsowned"
	"github.com/oraclepython/mooring/internal/store/ent/operation"
)

// DNSRecordsState is the Result of a dns-records operation.
type DNSRecordsState struct {
	Action string   `json:"action"` // "remove" or "restore"
	Host   string   `json:"host"`   // the host's name
	Jobs   []string `json:"jobs"`
	Left   []string `json:"left,omitempty"` // set by the close
	IPs    []string `json:"ips,omitempty"`  // the host's addresses at the mark
	MAC    string   `json:"mac,omitempty"`
}

// DNSWanted is a record the applied configuration wants.
type DNSWanted struct{ Zone, Name, Type, Value string }

// HostTransitionIn is HostTransitionApply in the caller's transaction, with op
// written as running. op.Result is the DNSRecordsState without Jobs, to which
// the ids of the enqueued or merged DNS jobs are added; op.Kind and op.Status
// are set here. A running dns-records operation of the same subject is
// cancelled. On an error the caller must roll back.
func (s *SQLite) HostTransitionIn(ctx context.Context, tx SQLTx, t HostTransition, op Operation) (*Notification, error) {
	var st DNSRecordsState
	if err := json.Unmarshal(op.Result, &st); err != nil {
		return nil, fmt.Errorf("store: records state: %w", err)
	}
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := cancelRunningTx(ctx, etx, op.Subject, op.CreatedAt); err != nil {
		return nil, err
	}
	n, ids, err := hostTransitionTx(ctx, etx, t)
	if err != nil {
		return nil, err
	}
	st.Jobs = ids
	if op.Result, err = json.Marshal(st); err != nil {
		return nil, err
	}
	op.Kind, op.Status, op.FinishedAt = OperationDNSRecords, OperationRunning, nil
	if err := operationAddTx(ctx, etx, op); err != nil {
		return nil, err
	}
	return n, nil
}

// cancelRunningTx cancels the running dns-records operation of subject.
func cancelRunningTx(ctx context.Context, tx *ent.Tx, subject string, at time.Time) error {
	return tx.Operation.Update().
		Where(operation.Kind(OperationDNSRecords), operation.Subject(subject), operation.Status(OperationRunning)).
		SetStatus(OperationCancelled).SetFinishedAt(at.UTC()).Exec(ctx)
}

// DNSJobsLeft implements Store.
func (s *SQLite) DNSJobsLeft(ctx context.Context, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return s.client.DNSJob.Query().Where(dnsjob.IDIn(ids...)).Count(ctx)
}

// DNSRecordsLeftIn describes, sorted, the records of the host that action
// ("remove" or "restore") has not dealt with: for remove those still owned, for
// restore those of wanted with an open finding about writing them. remove
// takes no notice of wanted.
func (s *SQLite) DNSRecordsLeftIn(ctx context.Context, tx SQLTx, action, hostID string, wanted []DNSWanted) ([]string, error) {
	var first string
	switch action {
	case "remove":
		first = "would_remove"
	case "restore":
		first = "would_write"
	default:
		return nil, fmt.Errorf("store: unknown records action %q", action)
	}
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	findings, err := etx.DNSFinding.Query().
		Where(dnsfinding.HostID(hostID), dnsfinding.ResolvedAtIsNil(),
			dnsfinding.KindIn(first, "update_refused", "changed_meanwhile")).
		Order(ent.Desc(dnsfinding.FieldLastSeen), ent.Desc(dnsfinding.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	if action == "restore" {
		for _, f := range findings {
			if slices.Contains(wanted, DNSWanted{Zone: f.Zone, Name: f.Name, Type: f.Type, Value: f.Value}) {
				out = append(out, recordText(f.Type, f.Name, f.Value, f.Detail))
			}
		}
	} else {
		owned, err := etx.DNSOwned.Query().Where(dnsowned.HostID(hostID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range owned {
			var detail string
			// The newest finding of this record, if it has one.
			if i := slices.IndexFunc(findings, func(f *ent.DNSFinding) bool {
				return f.Zone == r.Zone && f.Name == r.Name && f.Type == r.Type && f.Value == r.Value
			}); i >= 0 {
				detail = findings[i].Detail
			}
			out = append(out, recordText(r.Type, r.Name, r.Value, detail))
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// recordText describes a record, with what a finding says of it.
func recordText(typ, name, value, detail string) string {
	s := typ + " " + name + " → " + value
	if detail != "" {
		s += ": " + detail
	}
	return s
}

// DNSJobsFor implements Store.
func (s *SQLite) DNSJobsFor(ctx context.Context, kind string, targets []string) ([]string, error) {
	// The queue has one row per kind and target: it is filtered here, so any
	// number of targets will do.
	jobs, err := s.client.DNSJob.Query().Where(dnsjob.Kind(kind)).
		Order(ent.Asc(dnsjob.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{"": true}
	for _, t := range targets {
		wanted[t] = true
	}
	var out []string
	for _, j := range jobs {
		if wanted[j.Target] {
			out = append(out, j.ID)
		}
	}
	return out, nil
}

// DNSRecordsOpenIn describes, sorted, those of the records that an open
// finding says are not done.
func (s *SQLite) DNSRecordsOpenIn(ctx context.Context, tx SQLTx, records []DNSWanted) ([]string, error) {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	// The records are matched here, so any number of them will do.
	findings, err := etx.DNSFinding.Query().
		Where(dnsfinding.ResolvedAtIsNil(),
			dnsfinding.KindIn("would_write", "would_remove", "update_refused", "changed_meanwhile")).
		Order(ent.Desc(dnsfinding.FieldLastSeen), ent.Desc(dnsfinding.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	open := make(map[DNSWanted]bool, len(records))
	for _, r := range records {
		open[r] = true
	}
	var out []string
	for _, f := range findings {
		r := DNSWanted{Zone: f.Zone, Name: f.Name, Type: f.Type, Value: f.Value}
		if open[r] {
			delete(open, r) // the newest finding of a record speaks for it
			out = append(out, recordText(f.Type, f.Name, f.Value, f.Detail))
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// CloseDNSRecordsIn ends a running dns-records operation in the caller's
// transaction: done at at, with left in its result, the history entry h and
// the notification n (nil: none), and reports true. For any other operation it
// writes nothing and reports false. On an error the caller must roll back.
func (s *SQLite) CloseDNSRecordsIn(ctx context.Context, tx SQLTx, id string, at time.Time, left []string, h HistoryEntry, n *Notification) (*Notification, bool, error) {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return nil, false, err
	}
	r, err := etx.Operation.Query().
		Where(operation.ID(id), operation.Kind(OperationDNSRecords), operation.Status(OperationRunning)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var st DNSRecordsState
	if err := json.Unmarshal(r.Result, &st); err != nil {
		return nil, false, fmt.Errorf("store: records state: %w", err)
	}
	st.Left = left
	res, err := json.Marshal(st)
	if err != nil {
		return nil, false, err
	}
	if err := r.Update().SetStatus(OperationDone).SetFinishedAt(at.UTC()).SetResult(res).Exec(ctx); err != nil {
		return nil, false, err
	}
	if err := recordHistoryTx(ctx, etx, []HistoryEntry{h}); err != nil {
		return nil, false, err
	}
	if n == nil {
		return nil, true, nil
	}
	added, err := notificationAddTx(ctx, etx, *n)
	if err != nil {
		return nil, false, err
	}
	return new(added), true, nil
}
