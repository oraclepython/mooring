package api

// A transition with DNS jobs is an operation "dns-records": it stays running
// until its jobs ended and then says what was done with the records.

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"sync"
	"uuid"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// The actions of a dns-records operation.
const (
	recordsRemove  = "remove"
	recordsRestore = "restore"
)

// noneWantedReason ends a restore of a host that is to have no records.
const noneWantedReason = "DNS records not restored: the applied configuration has none for this host"

// namedLeft is how many left records a text names.
const namedLeft = 3

// Transitions saves a host transition and follows its DNS jobs to their end.
type Transitions interface {
	Begin(kind, id string, save durable.Save) error
	Again(kind, id string, n int, save durable.Save) error
}

// dnsOperations is the Server's part in the dns-records operations.
type dnsOperations struct {
	transitions Transitions   // nil: transitions are saved without an operation
	store       *store.SQLite // set with transitions
	waitHook    func()        // tests: between Wait's read and its wait

	mu     sync.Mutex
	ended  chan struct{}            // closed and replaced when a job ended; nil: nobody waits
	closed map[string]closedRecords // by operation id, until published
}

// closedRecords is what DNSRecordsClose left for DNSRecordsClosed.
type closedRecords struct {
	hostID string
	n      *store.Notification
}

// SetTransitions makes every transition with DNS jobs an operation saved
// through t; st is the store t writes to. Call it before serving.
func (s *Server) SetTransitions(t Transitions, st *store.SQLite) {
	s.dnsOps.transitions, s.dnsOps.store = t, st
}

// jobsSignal is closed at the next DNSJobEnded.
func (s *Server) jobsSignal() <-chan struct{} {
	o := &s.dnsOps
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended == nil {
		o.ended = make(chan struct{})
	}
	return o.ended
}

// DNSJobEnded wakes every waiting operation; it never blocks.
func (s *Server) DNSJobEnded() {
	o := &s.dnsOps
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended != nil {
		close(o.ended)
		o.ended = nil
	}
}

// followTransition saves t with its operation and returns t's notification as
// stored.
func (s *Server) followTransition(t store.HostTransition, records store.DNSRecordsState) (*store.Notification, error) {
	result, err := json.Marshal(records)
	if err != nil {
		return nil, err
	}
	op := store.Operation{ID: uuid.NewV7().String(), Subject: t.HostID, CreatedAt: s.clock().UTC(), Result: result}
	var n *store.Notification
	err = s.dnsOps.transitions.Begin(durable.KindHostDNS, op.ID, func(ctx context.Context, tx store.SQLTx) (err error) {
		n, err = s.dnsOps.store.HostTransitionIn(ctx, tx, t, op)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.publishOperation(op.ID, store.OperationDNSRecords, store.OperationRunning, "")
	return n, nil
}

// markedState is what an operation keeps of its host as it is at the mark.
func markedState(action string, h lifecycle.Host) store.DNSRecordsState {
	return store.DNSRecordsState{Action: action, Host: h.Name, IPs: h.IPs, MAC: h.MAC}
}

func recordsState(op store.Operation) (st store.DNSRecordsState, err error) {
	if err := json.Unmarshal(op.Result, &st); err != nil {
		return st, fmt.Errorf("records state: %w", err)
	}
	return st, nil
}

// DNSRecordsWait returns nil when none of the DNS jobs of the operation id is
// left, or the operation is not running. It waits for DNSJobEnded.
func (s *Server) DNSRecordsWait(ctx context.Context, id string) error {
	return s.waitJobs(ctx, id, func(op store.Operation) ([]string, error) {
		st, err := recordsState(op)
		return st.Jobs, err
	})
}

// waitJobs is DNSRecordsWait for the jobs that jobsOf reads in the operation.
func (s *Server) waitJobs(ctx context.Context, id string, jobsOf func(store.Operation) ([]string, error)) error {
	for {
		// Taken before the reads: a job that ends after them closes it.
		ended := s.jobsSignal()
		op, err := s.dnsOps.store.OperationGet(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if op.Status != store.OperationRunning {
			return nil
		}
		jobs, err := jobsOf(op)
		if err != nil {
			return err
		}
		left, err := s.dnsOps.store.DNSJobsLeft(ctx, jobs)
		if err != nil || left == 0 {
			return err
		}
		if s.dnsOps.waitHook != nil {
			s.dnsOps.waitHook()
		}
		select {
		case <-ended:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// DNSRecordsClose writes the outcome of the operation id in tx: the history
// entry, and a notification when records are left. It writes nothing for an
// operation that is not running. It may run again for one id.
func (s *Server) DNSRecordsClose(ctx context.Context, tx store.SQLTx, id string) error {
	op, err := s.dnsOps.store.OperationGetIn(ctx, tx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.takeClosed(id)
		return nil
	}
	if err != nil {
		return err
	}
	if op.Status != store.OperationRunning {
		// Done: an earlier run committed, what it left is still to publish.
		// Anything else: an earlier run was rolled back.
		if op.Status != store.OperationDone {
			s.takeClosed(id)
		}
		return nil
	}
	s.takeClosed(id)
	st, err := recordsState(op)
	if err != nil {
		return err
	}
	var wanted []store.DNSWanted
	if st.Action == recordsRestore {
		if wanted, err = s.wantedRecords(ctx, op.Subject); err != nil {
			return err
		}
	}
	var left []string
	var reason, title string
	if st.Action == recordsRestore && len(wanted) == 0 {
		reason = noneWantedReason
	} else {
		if left, err = s.dnsOps.store.DNSRecordsLeftIn(ctx, tx, st.Action, op.Subject, wanted); err != nil {
			return err
		}
		reason, title = outcomeTexts(st, left)
	}
	h, err := s.hostHistory(lifecycle.Host{ID: op.Subject, Name: st.Host, IPs: st.IPs, MAC: st.MAC}, reason)
	if err != nil {
		return err
	}
	var n *store.Notification
	if title != "" {
		n = new(s.newNotification("host-dns-left", "warning", title, op.Subject,
			map[string]any{"host_id": op.Subject, "host": st.Host, "left": left}))
	}
	added, closed, err := s.dnsOps.store.CloseDNSRecordsIn(ctx, tx, id, s.clock(), left, h, n)
	if err != nil || !closed {
		return err
	}
	o := &s.dnsOps
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed == nil {
		o.closed = map[string]closedRecords{}
	}
	o.closed[id] = closedRecords{op.Subject, added}
	return nil
}

// wantedRecords are the records the applied configuration wants for the host.
func (s *Server) wantedRecords(ctx context.Context, hostID string) ([]store.DNSWanted, error) {
	m, err := s.appliedModelUnlocked(ctx)
	if err != nil {
		return nil, err
	}
	desired, _, err := semantic.DNSDesired(m)
	if err != nil {
		return nil, err
	}
	var out []store.DNSWanted
	for _, d := range desired {
		if d.HostID == hostID {
			out = append(out, store.DNSWanted{Zone: d.Zone, Name: d.Record.Name, Type: d.Record.Type, Value: d.Record.Value})
		}
	}
	return out, nil
}

// appliedModelUnlocked is appliedModel read from the store, without the
// pipeline: the pipeline's lock is held across draft writes, which wait for the
// write lock that the caller's transaction holds. Plain reads do not.
func (s *Server) appliedModelUnlocked(ctx context.Context) (*model.Model, error) {
	if s.appliedFn != nil {
		return s.appliedFn(ctx)
	}
	d, err := s.store.Draft(ctx)
	if err != nil {
		return nil, err
	}
	m, err := s.revisionModel(ctx, d.BaseID)
	if err != nil {
		return nil, fmt.Errorf("applied model: %w", err)
	}
	return m, nil
}

// revisionModel is the model of the revision id, read from the store.
func (s *Server) revisionModel(ctx context.Context, id string) (*model.Model, error) {
	rev, err := s.store.Revision(ctx, id)
	if err != nil {
		return nil, err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		return nil, err
	}
	return m, nil
}

// outcomeTexts is the history reason of a close and, when records are left,
// the notification's title.
func outcomeTexts(st store.DNSRecordsState, left []string) (reason, title string) {
	done, not := "removed", "left"
	// A restore also follows a host that only became untracked: it was not seen.
	subject := st.Host + " is stale, but "
	if st.Action == recordsRestore {
		done, not = "restored", "missing"
		subject = st.Host + ": "
	}
	k := len(left)
	if k == 0 {
		return "DNS records " + done, ""
	}
	named := strings.Join(left[:min(k, namedLeft)], "; ")
	if k > namedLeft {
		named += "; …"
	}
	verb := "are"
	if k == 1 {
		verb = "is"
	}
	return fmt.Sprintf("DNS records not all %s, %d %s: %s", done, k, not, named),
		fmt.Sprintf("%s%d of its DNS records %s %s", subject, k, verb, not)
}

// takeClosed removes and returns what the close of id left.
func (s *Server) takeClosed(id string) (closedRecords, bool) {
	o := &s.dnsOps
	o.mu.Lock()
	defer o.mu.Unlock()
	c, ok := o.closed[id]
	delete(o.closed, id)
	return c, ok
}

// DNSRecordsClosed tells of the committed close of the operation id: its
// notification, and that the host's history changed.
func (s *Server) DNSRecordsClosed(id string) {
	c, ok := s.takeClosed(id)
	if !ok {
		return
	}
	if c.n != nil {
		s.publishNotification(*c.n)
	}
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "lifecycle", Data: map[string]any{"ids": []string{c.hostID}}})
	}
	s.publishOperation(id, store.OperationDNSRecords, store.OperationDone, "")
}
