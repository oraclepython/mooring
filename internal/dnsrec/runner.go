package dnsrec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/leases"
	"github.com/oraclepython/mooring/internal/store"
)

// DNS is the part of dnsclient.Client the runner uses.
type DNS interface {
	Transfer(ctx context.Context, zone string) ([]dnsclient.Record, error)
	Query(ctx context.Context, name, typ string) ([]dnsclient.Record, error)
	Update(ctx context.Context, ch dnsclient.Change) error
}

const (
	JobSweep   = "sweep"
	JobHost    = "host"
	JobDynamic = "dynamic"
	JobRemove  = "remove"

	Grace = 60 * time.Minute

	// Finding kinds the runner adds to Plan's reasons.
	FindingWouldWrite       = "would_write"
	FindingWouldRemove      = "would_remove"
	FindingUntracked        = "untracked"
	FindingChangedMeanwhile = "changed_meanwhile"
	FindingZoneUnreachable  = "zone_unreachable"
	FindingTransferRefused  = "transfer_refused"
	FindingUpdateRefused    = "update_refused"
)

// Runner executes the stored DNS job queue while the dhcpd-ready gate is open.
type Runner struct {
	Store    store.Store
	Applied  func(ctx context.Context) (*model.Model, error)  // applied revision's model, with secrets
	GateOpen func() bool                                      // nil: always open
	Client   func(z semantic.ZoneConf, key dnsclient.Key) DNS // nil: a dnsclient.Client on z.Primary
	Writes   bool
	Port     int
	Hub      *events.Hub // may be nil
	Log      *slog.Logger
	Now      func() time.Time // nil: time.Now

	once   sync.Once
	wakeCh chan struct{}
	mu     sync.Mutex
	zones  map[string]ZoneStatus
	sweep  time.Time
}

// ZoneStatus is what the last check of one zone found.
type ZoneStatus struct {
	Name, Server string
	Mode         string // "transfer" | "per-name"
	Updates      string // "conditional" | "unconditional"
	LastCheck    time.Time
	LastError    string
}

// Status is a copy of the runner's in-memory status.
type Status struct {
	Zones     []ZoneStatus // sorted by Name
	LastSweep time.Time    // end of the last completed full sweep
}

func (r *Runner) init() { r.once.Do(func() { r.wakeCh = make(chan struct{}, 1) }) }

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

func (r *Runner) wake() {
	r.init()
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

// Enqueue stores a job and wakes the worker.
func (r *Runner) Enqueue(ctx context.Context, kind, target, actor string, notBefore time.Time) (store.DNSJob, error) {
	j, err := r.Store.DNSJobEnqueue(ctx, store.DNSJob{Kind: kind, Target: target, Actor: actor, NotBefore: notBefore})
	if err == nil {
		r.wake()
	}
	return j, err
}

// GateChanged wakes the worker when the gate opens. It never blocks.
func (r *Runner) GateChanged(open bool) {
	if open {
		r.wake()
	}
}

// Status returns a copy of the in-memory status.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Status{LastSweep: r.sweep}
	for _, z := range r.zones {
		st.Zones = append(st.Zones, z)
	}
	slices.SortFunc(st.Zones, func(a, b ZoneStatus) int { return strings.Compare(a.Name, b.Name) })
	return st
}

func (r *Runner) setZone(z ZoneStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.zones == nil {
		r.zones = map[string]ZoneStatus{}
	}
	r.zones[z.Name] = z
}

// wait blocks until a wake, ctx done, or d elapses (d <= 0: no timer).
func (r *Runner) wait(ctx context.Context, d time.Duration) {
	r.init()
	var tc <-chan time.Time
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		tc = t.C
	}
	select {
	case <-r.wakeCh:
	case <-tc:
	case <-ctx.Done():
	}
}

// Run is the worker; it returns when ctx is done.
func (r *Runner) Run(ctx context.Context) {
	r.init()
	for ctx.Err() == nil {
		if r.GateOpen != nil && !r.GateOpen() {
			r.wait(ctx, 0)
			continue
		}
		now := r.now()
		job, ok, err := r.Store.DNSJobNext(ctx, now)
		if err != nil {
			r.guard(ctx, err)
			continue
		}
		if !ok {
			jobs, err := r.Store.DNSJobs(ctx)
			if err != nil {
				r.guard(ctx, err)
				continue
			}
			var d time.Duration
			for _, j := range jobs {
				if w := j.NotBefore.Sub(now); d == 0 || w < d {
					d = max(w, time.Millisecond)
				}
			}
			r.wait(ctx, d)
			continue
		}
		if !r.execute(ctx, job) {
			r.guardWait(ctx) // store error: guard against a hot loop
		}
	}
}

// bookkeeping returns a context that outlives shutdown, for the stores that
// must follow a DNS call that already happened.
func bookkeeping(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

func (r *Runner) guard(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	r.log().Error("dns runner store error", "error", err.Error())
	r.guardWait(ctx)
}

// guardWait waits for a wake, ctx or one minute; a wake already pending
// (it predates the failure) is dropped first.
func (r *Runner) guardWait(ctx context.Context) {
	r.init()
	select {
	case <-r.wakeCh:
	default:
	}
	r.wait(ctx, time.Minute)
}

type outcome struct{ actions, findings int }

// execute runs one job; it returns false when the job could not be marked.
func (r *Runner) execute(ctx context.Context, job store.DNSJob) bool {
	var out outcome
	var err error
	switch job.Kind {
	case JobSweep:
		out, err = r.sweepJob(ctx, job.Target)
	case JobDynamic:
		out, err = r.sweepJob(ctx, "")
	default:
		err = errors.New("not implemented")
	}
	if err != nil && ctx.Err() != nil {
		return true // shutting down: the job stays queued
	}
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	now := r.now()
	marked := true
	if err == nil {
		if e := r.Store.DNSJobDone(bctx, job.ID); e != nil {
			marked = false
			r.log().Error("dns job done not stored", "job", job.ID, "error", e.Error())
		}
	} else {
		backoff := time.Duration(1<<min(job.Attempts, 6)) * time.Minute
		backoff = min(backoff, 60*time.Minute)
		r.log().Warn("dns job failed", "job", job.ID, "kind", job.Kind, "target", job.Target, "attempt", job.Attempts+1, "error", err.Error())
		if e := r.Store.DNSJobFailed(bctx, job.ID, err.Error(), now.Add(backoff)); e != nil {
			marked = false
			r.log().Error("dns job failure not stored", "job", job.ID, "error", e.Error())
		}
	}
	if r.Hub != nil {
		r.Hub.Publish(events.Event{Name: "dns", Data: map[string]any{"zone": job.Target, "actions": out.actions, "findings": out.findings}})
	}
	return marked
}

// reservedA is every desired A value of the applied model.
func reservedA(desired []semantic.DesiredRecord) []string {
	var out []string
	for _, d := range desired {
		if d.Record.Type == "A" && !slices.Contains(out, d.Record.Value) {
			out = append(out, d.Record.Value)
		}
	}
	return out
}

func (r *Runner) loadLeases(ctx context.Context, now time.Time) ([]Lease, error) {
	rows, err := r.Store.Leases(ctx, "")
	if err != nil {
		return nil, err
	}
	hist, err := r.Store.LeaseHistory(ctx, "", now.Add(-7*24*time.Hour))
	if err != nil {
		return nil, err
	}
	var out []Lease
	for _, row := range rows {
		l, ok := leaseOf(row)
		if !ok {
			continue
		}
		var st string
		var sts []leases.Statement
		_ = json.Unmarshal(row.Statements, &sts)
		for _, s := range sts {
			if s.Keyword == "binding state" {
				st = s.Value
			}
		}
		l.Active = st == "active" && (row.Ends == nil || row.Ends.After(now))
		out = append(out, l)
	}
	for _, row := range hist {
		l, ok := leaseOf(row)
		if !ok {
			continue
		}
		if row.EndedAt != nil {
			l.EndedAt = *row.EndedAt
		}
		out = append(out, l)
	}
	return out, nil
}

func leaseOf(row store.LeaseRow) (Lease, bool) {
	var sts []leases.Statement
	if err := json.Unmarshal(row.Statements, &sts); err != nil {
		return Lease{}, false
	}
	l := Lease{Address: row.Address}
	for _, s := range sts {
		switch s.Keyword {
		case "client-hostname":
			l.Name = strings.Trim(s.Value, `"`)
		case "hardware":
			if f := strings.Fields(s.Value); len(f) > 0 {
				l.MAC = f[len(f)-1]
			}
		}
	}
	return l, true
}

func (r *Runner) sweepJob(ctx context.Context, target string) (outcome, error) {
	var out outcome
	m, err := r.Applied(ctx)
	if err != nil {
		return out, err
	}
	desired, untracked, err := semantic.DNSDesired(m)
	if err != nil {
		return out, err
	}
	now := r.now()
	ls, err := r.loadLeases(ctx, now)
	if err != nil {
		return out, err
	}
	reserved := reservedA(desired)
	var failed []string
	for _, z := range semantic.DNSZones(m) {
		if target != "" && z.Name != target {
			continue
		}
		o, zerr := r.sweepZone(ctx, m, z, desired, reserved, ls, now)
		out.actions += o.actions
		out.findings += o.findings
		if zerr != nil {
			failed = append(failed, z.Name+": "+zerr.Error())
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	if target == "" {
		var keep []string
		for _, u := range untracked {
			f, err := r.Store.DNSFindingUpsert(ctx, store.DNSFinding{Name: u.Name, Kind: FindingUntracked, Detail: u.Reason, HostID: u.HostID, FirstSeen: now, LastSeen: now})
			if err != nil {
				return out, err
			}
			keep = append(keep, f.ID)
			out.findings++
		}
		if err := r.Store.DNSFindingsResolveExcept(ctx, "", keep, now); err != nil {
			return out, err
		}
		if len(failed) == 0 {
			r.mu.Lock()
			r.sweep = now
			r.mu.Unlock()
		}
	}
	if len(failed) > 0 {
		return out, fmt.Errorf("%d zone(s) failed: %s", len(failed), strings.Join(failed, "; "))
	}
	return out, nil
}

func (r *Runner) zoneFail(ctx context.Context, z semantic.ZoneConf, kind string, err error, now time.Time) {
	r.setZone(ZoneStatus{Name: z.Name, Server: z.Primary, Mode: "transfer", Updates: "conditional", LastCheck: now, LastError: err.Error()})
	if _, e := r.Store.DNSFindingUpsert(ctx, store.DNSFinding{Zone: z.Name, Name: z.Name, Kind: kind, Detail: err.Error(), FirstSeen: now, LastSeen: now}); e != nil {
		r.log().Error("dns finding not stored", "zone", z.Name, "error", e.Error())
	}
}

func (r *Runner) sweepZone(ctx context.Context, m *model.Model, z semantic.ZoneConf, all []semantic.DesiredRecord, reserved []string, ls []Lease, now time.Time) (outcome, error) {
	var out outcome
	key, err := ZoneKey(m, z.KeyName)
	if err != nil {
		r.zoneFail(ctx, z, FindingZoneUnreachable, err, now)
		return out, err
	}
	var c DNS
	if r.Client != nil {
		c = r.Client(z, key)
	} else {
		c = &dnsclient.Client{Server: z.Primary, Port: r.Port, Key: key, Timeout: 10 * time.Second}
	}
	obs, err := c.Transfer(ctx, z.Name)
	if err != nil {
		r.zoneFail(ctx, z, FindingZoneUnreachable, err, now)
		return out, err
	}
	var desired []semantic.DesiredRecord
	for _, d := range all {
		if d.Zone == z.Name {
			desired = append(desired, d)
		}
	}
	stored, err := r.Store.DNSOwned(ctx, z.Name)
	if err != nil {
		return out, err
	}
	owned := make([]Owned, len(stored))
	for i, o := range stored {
		owned[i] = Owned(o)
	}
	actions := Plan(PlanInput{Zone: z.Name, Desired: desired, Owned: owned, Observed: obs, Leases: ls, Now: now, Grace: Grace, Reserved: reserved})
	out.actions = len(actions)
	var keep []string
	removed := map[string]bool{}
	for _, a := range actions {
		id, ok, err := r.act(ctx, c, z.Name, a, now)
		if err != nil {
			return out, err
		}
		if id != "" {
			keep = append(keep, id)
			out.findings++
		}
		if ok && a.Kind == KindRemove && a.Old != nil {
			removed[recKey(*a.Old)] = true
		}
	}
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	if err := r.Store.DNSFindingsResolveExcept(bctx, z.Name, keep, now); err != nil {
		return out, err
	}
	var set []store.DNSOwned
	have := map[string]bool{}
	for _, d := range desired {
		set = append(set, store.DNSOwned{Zone: z.Name, Name: d.Record.Name, Type: d.Record.Type, Value: d.Record.Value, HostID: d.HostID})
		have[recKey(d.Record)] = true
	}
	seen := map[string]bool{}
	for _, o := range obs {
		seen[recKey(o)] = true
	}
	for _, o := range stored {
		k := recKey(dnsclient.Record{Name: o.Name, Type: o.Type, Value: o.Value})
		// a record no longer in the zone needs no further tracking
		if !have[k] && !removed[k] && seen[k] {
			set = append(set, o)
		}
	}
	if err := r.Store.DNSOwnedSet(bctx, z.Name, set); err != nil {
		return out, err
	}
	r.setZone(ZoneStatus{Name: z.Name, Server: z.Primary, Mode: "transfer", Updates: "conditional", LastCheck: now})
	return out, nil
}

func recKey(r dnsclient.Record) string { return r.Name + "|" + r.Type + "|" + r.Value }

func desc(r dnsclient.Record) string { return r.Type + " " + r.Name + " → " + r.Value }

// act executes one action; it returns the id of the finding to keep ("" when
// none) and whether a DNS write succeeded. A store error is returned.
func (r *Runner) act(ctx context.Context, c DNS, zone string, a Action, now time.Time) (string, bool, error) {
	f := store.DNSFinding{Zone: zone, HostID: a.HostID, Kind: a.Reason, FirstSeen: now, LastSeen: now}
	rec := a.Old
	if rec == nil {
		rec = a.New
	}
	f.Name, f.Type, f.Value = rec.Name, rec.Type, rec.Value
	mac := ""
	if a.Reason == ReasonReservedName && a.MAC != "" {
		mac = " (MAC " + a.MAC + ")"
	}
	save := func(f store.DNSFinding) (store.DNSFinding, error) { return r.Store.DNSFindingUpsert(ctx, f) }

	if a.Kind == KindReport {
		f.Detail = a.Reason + ": " + desc(*a.Old) + mac
		s, err := save(f)
		return s.ID, false, err
	}
	if !r.Writes {
		switch a.Kind {
		case KindRemove:
			f.Kind, f.Detail = FindingWouldRemove, "would remove "+desc(*a.Old)
		default:
			f.Kind, f.Detail = FindingWouldWrite, "would write "+desc(*a.New)
			f.Name, f.Type, f.Value = a.New.Name, a.New.Type, a.New.Value
			if a.Kind == KindOverwrite {
				f.Detail += " (now " + a.Old.Value + ")"
			}
		}
		s, err := save(f)
		return s.ID, false, err
	}

	ch := dnsclient.Change{Zone: zone}
	switch a.Kind {
	case KindWrite:
		ch.Add = []dnsclient.Record{*a.New}
		if len(a.Present) == 0 {
			ch.Absent = []dnsclient.Record{*a.New}
		} else {
			ch.Present = a.Present
		}
		f.Name, f.Type, f.Value = a.New.Name, a.New.Type, a.New.Value
		f.Detail = "wrote " + desc(*a.New)
	case KindOverwrite:
		ch.Present, ch.Delete, ch.Add = []dnsclient.Record{*a.Old}, []dnsclient.Record{*a.Old}, []dnsclient.Record{*a.New}
		f.Name, f.Type, f.Value = a.New.Name, a.New.Type, a.New.Value
		f.Detail = "overwrote " + desc(*a.New) + " (was " + a.Old.Value + ")"
	case KindRemove:
		ch.Present, ch.Delete = []dnsclient.Record{*a.Old}, []dnsclient.Record{*a.Old}
		f.Detail = "removed " + desc(*a.Old)
	default:
		return "", false, fmt.Errorf("unknown action kind %q", a.Kind)
	}
	f.Detail += mac
	err := c.Update(ctx, ch)
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	save = func(f store.DNSFinding) (store.DNSFinding, error) { return r.Store.DNSFindingUpsert(bctx, f) }
	if err != nil {
		r.log().Warn("dns update refused", "zone", zone, "record", desc(*rec), "error", err.Error())
		f.Kind, f.Detail = FindingUpdateRefused, err.Error()
		s, e := save(f)
		return s.ID, false, e
	}
	s, err := save(f)
	if err != nil {
		return "", true, err
	}
	if err := r.history(bctx, a, s, now); err != nil {
		r.log().Error("dns history not recorded", "zone", zone, "record", desc(*rec), "error", err.Error())
		s.Detail += "; history not recorded: " + err.Error()
		if s2, e := save(s); e == nil {
			s = s2
		}
	}
	return s.ID, true, nil
}

func (r *Runner) history(ctx context.Context, a Action, f store.DNSFinding, now time.Time) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	rec := a.New
	action := "created"
	switch a.Kind {
	case KindOverwrite:
		action = "changed"
	case KindRemove:
		action, rec = "deleted", a.Old
	}
	e := store.HistoryEntry{ID: id.String(), Time: now, Cause: "dns", By: "automatic", Actor: "mooring",
		Entity: a.HostID, Kind: "dns-a", Name: rec.Name, Action: action, Reason: a.Reason}
	if e.Entity == "" {
		e.Entity = f.ID
	}
	if rec.Type == "PTR" {
		e.Kind = "dns-ptr"
		if ip, ok := ptrAddress(rec.Name); ok {
			e.IPs = []string{ip}
		}
	} else {
		e.IPs = []string{rec.Value}
	}
	if a.Old != nil {
		e.Before = recJSON(*a.Old)
	}
	if a.Kind != KindRemove && a.New != nil {
		e.After = recJSON(*a.New)
	}
	return r.Store.RecordHistory(ctx, []store.HistoryEntry{e})
}

func recJSON(r dnsclient.Record) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"name": r.Name, "type": r.Type, "value": r.Value, "ttl": r.TTL})
	return b
}
