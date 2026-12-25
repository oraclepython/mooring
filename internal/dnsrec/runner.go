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
	Writes   func() bool                                      // whether DNS writes are on, read at each use; nil: off
	Port     int
	Hub      *events.Hub // may be nil
	Log      *slog.Logger
	Now      func() time.Time // nil: time.Now
	// Settings reads the lifecycle settings (dynamic grace and clean-up); nil: the defaults.
	Settings func(ctx context.Context) (store.LifecycleSettings, error)
	// Exclude returns the ids of hosts whose records are not desired (stale hosts); nil: none.
	Exclude func(ctx context.Context) (map[string]bool, error)
	// Ended is called after a job's row was deleted; nil: nothing; it must not block.
	Ended func()

	once   sync.Once
	wakeCh chan struct{}
	mu     sync.Mutex
	zones  map[string]ZoneStatus
	sweep  time.Time
	uncond map[string]bool // zones whose server refuses prerequisites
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

// dynSettings is the dynamic grace and clean-up switch, read from the stored
// lifecycle settings (the defaults when Settings is nil).
func (r *Runner) dynSettings(ctx context.Context) (time.Duration, bool, error) {
	s := store.DefaultLifecycleSettings()
	if r.Settings != nil {
		var err error
		if s, err = r.Settings(ctx); err != nil {
			return 0, false, err
		}
	}
	return time.Duration(s.DynamicGraceMinutes) * time.Minute, s.DynamicCleanupEnabled, nil
}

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

// Wake makes the worker look for due jobs. It never blocks.
func (r *Runner) Wake() {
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
		r.Wake()
	}
	return j, err
}

// GateChanged wakes the worker when the gate opens. It never blocks.
func (r *Runner) GateChanged(open bool) {
	if open {
		r.Wake()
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

// pruneZones forgets the status of every zone not in keep.
func (r *Runner) pruneZones(keep []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for n := range r.zones {
		if !slices.Contains(keep, n) {
			delete(r.zones, n)
		}
	}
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

type outcome struct {
	actions, findings int
	guarded           bool // the mass-removal guard held back removals
}

// execute runs one job; it returns false when the job could not be marked.
func (r *Runner) execute(ctx context.Context, job store.DNSJob) bool {
	var out outcome
	var err error
	switch job.Kind {
	case JobSweep:
		out, err = r.sweepJob(ctx, job.Target)
	case JobDynamic:
		out, err = r.sweepJob(ctx, "")
	case JobHost:
		out, err = r.hostJob(ctx, job.Target)
	case JobRemove:
		out, err = r.removeJob(ctx, job)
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
		if e := r.Store.DNSJobDone(bctx, job.ID, job.Rev); e != nil {
			marked = false
			r.log().Error("dns job done not stored", "job", job.ID, "error", e.Error())
		} else if r.Ended != nil {
			r.Ended()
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
	// The mass-removal guard looks at the model, not at what stale hosts leave.
	modelEmpty := len(desired) == 0
	if desired, err = r.withoutExcluded(ctx, desired); err != nil {
		return out, err
	}
	now := r.now()
	ls, err := r.loadLeases(ctx, now)
	if err != nil {
		return out, err
	}
	reserved := semantic.FixedAddresses(m)
	var failed []string
	guarded := false
	zones := semantic.DNSZones(m)
	names := []string{}
	for _, z := range zones {
		names = append(names, z.Name)
	}
	for _, z := range zones {
		if target != "" && z.Name != target {
			continue
		}
		o, zerr := r.sweepZone(ctx, m, z, desired, modelEmpty, reserved, ls, now)
		guarded = guarded || o.guarded
		out.actions += o.actions
		out.findings += o.findings
		if zerr != nil {
			failed = append(failed, z.Name+": "+zerr.Error())
			if ctx.Err() == nil { // shutting down: the job stays queued
				r.zoneError(z, zerr, now)
			}
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	if guarded {
		r.log().Warn("dns sweep: no removals executed, the applied config yields no DNS records")
	}
	if target == "" {
		if err := r.Store.DNSFindingsResolveZonesExcept(ctx, names, now); err != nil {
			return out, err
		}
		r.pruneZones(names)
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

// zoneError puts a failed check in the zone's status, whatever failed. It
// stores no finding: the store may be what fails.
func (r *Runner) zoneError(z semantic.ZoneConf, err error, now time.Time) {
	r.mu.Lock()
	st, ok := r.zones[z.Name]
	r.mu.Unlock()
	if !ok {
		st = ZoneStatus{Name: z.Name, Mode: "transfer", Updates: r.updatesMode(z.Name)}
	}
	st.Server, st.LastCheck, st.LastError = z.Primary, now, err.Error()
	r.setZone(st)
}

// client returns the DNS client for a zone.
func (r *Runner) client(m *model.Model, z semantic.ZoneConf) (DNS, error) {
	key, err := ZoneKey(m, z.KeyName)
	if err != nil {
		return nil, err
	}
	if r.Client != nil {
		return r.Client(z, key), nil
	}
	return &dnsclient.Client{Server: z.Primary, Port: r.Port, Key: key, Timeout: 10 * time.Second}, nil
}

func (r *Runner) isUncond(zone string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.uncond[zone]
}

func (r *Runner) setUncond(zone string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.uncond == nil {
		r.uncond = map[string]bool{}
	}
	r.uncond[zone] = true
}

func (r *Runner) updatesMode(zone string) string {
	if r.isUncond(zone) {
		return "unconditional"
	}
	return "conditional"
}

// queryNames is the union of Query answers for the given names and types.
func queryNames(ctx context.Context, c DNS, pairs []nt) ([]dnsclient.Record, error) {
	var out []dnsclient.Record
	seen := map[nt]bool{}
	for _, p := range pairs {
		if seen[p] {
			continue
		}
		seen[p] = true
		rs, err := c.Query(ctx, p.name, p.typ)
		if err != nil {
			return nil, err
		}
		out = append(out, rs...)
	}
	return out, nil
}

func (r *Runner) zonePairs(desired []semantic.DesiredRecord, owned []store.DNSOwned) []nt {
	var ps []nt
	for _, d := range desired {
		ps = append(ps, nt{d.Record.Name, d.Record.Type})
	}
	for _, o := range owned {
		ps = append(ps, nt{o.Name, o.Type})
	}
	return ps
}

func (r *Runner) sweepZone(ctx context.Context, m *model.Model, z semantic.ZoneConf, all []semantic.DesiredRecord, modelEmpty bool, reserved []string, ls []Lease, now time.Time) (outcome, error) {
	var out outcome
	c, err := r.client(m, z)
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
	t := &tally{removed: map[string]bool{}}
	perName := false
	obs, err := c.Transfer(ctx, z.Name)
	if errors.Is(err, dnsclient.ErrTransferRefused) {
		perName = true
		f, e := r.Store.DNSFindingUpsert(ctx, store.DNSFinding{Zone: z.Name, Name: z.Name, Kind: FindingTransferRefused,
			Detail: "zone transfer refused; checking per name", FirstSeen: now, LastSeen: now})
		if e != nil {
			return out, e
		}
		t.keep = append(t.keep, f.ID)
		t.findings++
		obs, err = queryNames(ctx, c, r.zonePairs(desired, stored))
	}
	if err != nil {
		r.zoneFail(ctx, z, FindingZoneUnreachable, err, now)
		return out, err
	}
	owned := make([]Owned, len(stored))
	for i, o := range stored {
		owned[i] = Owned(o)
	}
	grace, cleanup, err := r.dynSettings(ctx)
	if err != nil {
		return out, err
	}
	zr := &zrun{c: c, zone: z.Name, in: PlanInput{Zone: z.Name, Desired: desired, Owned: owned, Observed: obs, Leases: ls, Now: now, Grace: grace, DynamicCleanup: cleanup, Reserved: reserved, PerName: perName}}
	zr.noRemove = modelEmpty && len(stored) > 0
	out.guarded = zr.noRemove
	actions := Plan(zr.in)
	out.actions = len(actions)
	for _, a := range actions {
		if err := r.act(ctx, zr, a, now, false, t); err != nil {
			out.findings += t.findings
			return out, err
		}
	}
	out.findings += t.findings
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	if err := r.Store.DNSFindingsResolveExcept(bctx, z.Name, t.keep, now); err != nil {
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
		if !have[k] && !t.removed[k] && seen[k] {
			set = append(set, o)
		}
	}
	if err := r.Store.DNSOwnedSet(bctx, z.Name, set); err != nil {
		return out, err
	}
	mode := "transfer"
	if perName {
		mode = "per-name"
	}
	r.setZone(ZoneStatus{Name: z.Name, Server: z.Primary, Mode: mode, Updates: r.updatesMode(z.Name), LastCheck: now})
	return out, nil
}

// hostJob re-checks one host's names only; it never shrinks a zone's sets.
func (r *Runner) hostJob(ctx context.Context, target string) (outcome, error) {
	var out outcome
	m, err := r.Applied(ctx)
	if err != nil {
		return out, err
	}
	desired, untracked, err := semantic.DNSDesired(m)
	if err != nil {
		return out, err
	}
	if desired, err = r.withoutExcluded(ctx, desired); err != nil {
		return out, err
	}
	now := r.now()
	var mine []semantic.DesiredRecord
	for _, d := range desired {
		if d.HostID == target {
			mine = append(mine, d)
		}
	}
	if len(mine) == 0 {
		for _, u := range untracked {
			if u.HostID == target {
				if _, err := r.Store.DNSFindingUpsert(ctx, store.DNSFinding{Name: u.Name, Kind: FindingUntracked, Detail: u.Reason, HostID: u.HostID, FirstSeen: now, LastSeen: now}); err != nil {
					return out, err
				}
				out.findings++
			}
		}
		return out, nil
	}
	ls, err := r.loadLeases(ctx, now)
	if err != nil {
		return out, err
	}
	reserved := semantic.FixedAddresses(m)
	var failed []string
	for _, z := range semantic.DNSZones(m) {
		var zd []semantic.DesiredRecord
		for _, d := range mine {
			if d.Zone == z.Name {
				zd = append(zd, d)
			}
		}
		if len(zd) == 0 {
			continue
		}
		o, zerr := r.hostZone(ctx, m, z, zd, target, reserved, ls, now)
		out.actions += o.actions
		out.findings += o.findings
		if zerr != nil {
			failed = append(failed, z.Name+": "+zerr.Error())
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	if len(failed) > 0 {
		return out, fmt.Errorf("%d zone(s) failed: %s", len(failed), strings.Join(failed, "; "))
	}
	return out, nil
}

func (r *Runner) hostZone(ctx context.Context, m *model.Model, z semantic.ZoneConf, zd []semantic.DesiredRecord, target string, reserved []string, ls []Lease, now time.Time) (outcome, error) {
	var out outcome
	c, err := r.client(m, z)
	if err != nil {
		return out, err
	}
	stored, err := r.Store.DNSOwned(ctx, z.Name)
	if err != nil {
		return out, err
	}
	var owned []Owned
	var mineOwned []store.DNSOwned
	for _, o := range stored {
		if o.HostID == target {
			owned = append(owned, Owned(o))
			mineOwned = append(mineOwned, o)
		}
	}
	pairs := r.zonePairs(zd, mineOwned)
	obs, err := queryNames(ctx, c, pairs)
	if err != nil {
		return out, err
	}
	grace, cleanup, err := r.dynSettings(ctx)
	if err != nil {
		return out, err
	}
	zr := &zrun{c: c, zone: z.Name, in: PlanInput{Zone: z.Name, Desired: zd, Owned: owned, Observed: obs, Leases: ls, Now: now, Grace: grace, DynamicCleanup: cleanup, Reserved: reserved, PerName: true}}
	actions := Plan(zr.in)
	out.actions = len(actions)
	t := &tally{removed: map[string]bool{}}
	for _, a := range actions {
		if err := r.act(ctx, zr, a, now, false, t); err != nil {
			out.findings += t.findings
			return out, err
		}
	}
	out.findings += t.findings
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	open, err := r.Store.DNSFindings(bctx, store.DNSFindingQuery{Zone: z.Name, Open: true, Limit: 1000})
	if err != nil {
		return out, err
	}
	checked := map[nt]bool{}
	for _, p := range pairs {
		checked[p] = true
	}
	for _, f := range open {
		if f.HostID == target && checked[nt{f.Name, f.Type}] && !slices.Contains(t.keep, f.ID) {
			if err := r.Store.DNSFindingResolve(bctx, f.ID, now); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// removeJob deletes the record of an unattributed / dynamic_mismatch / dynamic_leftover finding
// on Dan's request.
func (r *Runner) removeJob(ctx context.Context, job store.DNSJob) (outcome, error) {
	var out outcome
	f, err := r.Store.DNSFindingGet(ctx, job.Target)
	if errors.Is(err, store.ErrNotFound) {
		r.log().Warn("dns remove: finding gone", "job", job.ID, "finding", job.Target)
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if (f.Kind != ReasonUnattributed && f.Kind != ReasonDynMismatch && f.Kind != ReasonDynLeftoverKept) || !HostRecord(f.Zone, f.Name) {
		r.log().Warn("dns remove: finding not removable", "finding", f.ID, "kind", f.Kind, "name", f.Name)
		return out, nil
	}
	if !r.writesOn() {
		r.log().Warn("dns remove: writes are off", "finding", f.ID)
		return out, nil
	}
	m, err := r.Applied(ctx)
	if err != nil {
		return out, err
	}
	var zc *semantic.ZoneConf
	for _, z := range semantic.DNSZones(m) {
		if z.Name == f.Zone {
			zc = &z
		}
	}
	if zc == nil {
		r.log().Warn("dns remove: zone no longer configured", "finding", f.ID, "zone", f.Zone)
		return out, nil
	}
	c, err := r.client(m, *zc)
	if err != nil {
		return out, err
	}
	out.actions = 1
	rec := dnsclient.Record{Name: f.Name, Type: f.Type, Value: f.Value}
	absent := func(ctx context.Context) (bool, error) {
		rs, err := c.Query(ctx, rec.Name, rec.Type)
		if err != nil {
			return false, err
		}
		return !slices.ContainsFunc(rs, func(x dnsclient.Record) bool { return x.Value == rec.Value }), nil
	}
	// RFC 2136 section 2.4.2: the prerequisite is the whole RRset as it is now.
	cur, err := c.Query(ctx, rec.Name, rec.Type)
	if err != nil {
		return out, err
	}
	if !slices.ContainsFunc(cur, func(x dnsclient.Record) bool { return x.Value == rec.Value }) {
		bctx, cancel := bookkeeping(ctx)
		defer cancel()
		return out, r.Store.DNSFindingResolve(bctx, f.ID, r.now())
	}
	err = r.update(ctx, c, f.Zone, dnsclient.Change{Zone: f.Zone, Present: cur, Delete: []dnsclient.Record{rec}}, absent)
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	now := r.now()
	switch {
	case err == nil:
		if err := r.Store.DNSFindingResolve(bctx, f.ID, now); err != nil {
			return out, err
		}
		a := Action{Kind: KindRemove, Reason: "removed_by_user", Old: &rec}
		if err := r.history(bctx, a, f, now, "manual", job.Actor); err != nil {
			r.log().Error("dns history not recorded", "finding", f.ID, "error", err.Error())
		}
	case errors.Is(err, dnsclient.ErrPrereq):
		gone, e := absent(ctx)
		if e != nil {
			return out, e
		}
		if gone {
			return out, r.Store.DNSFindingResolve(bctx, f.ID, now)
		}
		r.log().Warn("dns record changed meanwhile", "zone", f.Zone, "record", desc(rec))
		_, e = r.Store.DNSFindingUpsert(bctx, store.DNSFinding{Zone: f.Zone, Name: rec.Name, Type: rec.Type, Value: rec.Value, HostID: f.HostID,
			Kind: FindingChangedMeanwhile, Detail: changedDetail(rec), FirstSeen: now, LastSeen: now})
		out.findings++
		return out, e
	default:
		return out, err
	}
	return out, nil
}

func changedDetail(rec dnsclient.Record) string {
	return "dhcpd or someone changed " + rec.Type + " " + rec.Name + " meanwhile; not overwritten"
}

// zrun is one zone's client and the inputs its plan was made from.
type zrun struct {
	c        DNS
	zone     string
	in       PlanInput // in.Observed is the zone view, kept current after every update
	noRemove bool      // mass-removal guard: execute no remove action
}

// rrset is the view's RRset at name+type, one entry per value.
func (zr *zrun) rrset(name, typ string) []dnsclient.Record {
	var out []dnsclient.Record
	for _, o := range zr.in.Observed {
		if o.Name == name && o.Type == typ && !slices.ContainsFunc(out, func(x dnsclient.Record) bool { return x.Value == o.Value }) {
			out = append(out, o)
		}
	}
	return out
}

// prereq sets the prerequisite of ch for rec's name+type from the view,
// computed at execution time (RFC 2136 section 2.4.2: a value-dependent
// prerequisite names the whole RRset): Absent when the view has none, else
// Present with every value.
func (zr *zrun) prereq(ch *dnsclient.Change, rec dnsclient.Record) {
	ch.Absent, ch.Present = nil, nil
	if set := zr.rrset(rec.Name, rec.Type); len(set) > 0 {
		ch.Present = set
	} else {
		ch.Absent = []dnsclient.Record{rec}
	}
}

// apply folds an accepted change into the view.
func (zr *zrun) apply(ch dnsclient.Change) {
	var kept []dnsclient.Record
	for _, o := range zr.in.Observed {
		if !slices.ContainsFunc(ch.Delete, func(d dnsclient.Record) bool { return d.Name == o.Name && d.Type == o.Type && d.Value == o.Value }) {
			kept = append(kept, o)
		}
	}
	zr.in.Observed = append(kept, ch.Add...)
}

// tally collects what a zone's actions left behind.
type tally struct {
	keep     []string
	findings int
	removed  map[string]bool
}

var errNoEffect = errors.New("unconditional update did not take effect")

// update sends ch. When the server does not support prerequisites it retries
// without them and checks with verify that the change took effect; the zone
// then stays unconditional.
func (r *Runner) update(ctx context.Context, c DNS, zone string, ch dnsclient.Change, verify func(context.Context) (bool, error)) error {
	if !r.isUncond(zone) {
		err := c.Update(ctx, ch)
		if !errors.Is(err, dnsclient.ErrUnsupported) {
			return err
		}
		r.setUncond(zone)
	}
	ch.Absent, ch.Present = nil, nil
	if err := c.Update(ctx, ch); err != nil {
		return err
	}
	ok, err := verify(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errNoEffect
	}
	return nil
}

func recKey(r dnsclient.Record) string { return r.Name + "|" + r.Type + "|" + r.Value }

func desc(r dnsclient.Record) string { return r.Type + " " + r.Name + " → " + r.Value }

// act executes one action and records its findings in t. A store error (or a
// failed re-query after a refused prerequisite) is returned.
func (r *Runner) act(ctx context.Context, zr *zrun, a Action, now time.Time, retried bool, t *tally) error {
	zone := zr.zone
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
	save := func(f store.DNSFinding) (store.DNSFinding, error) {
		s, err := r.Store.DNSFindingUpsert(ctx, f)
		if err == nil {
			t.keep = append(t.keep, s.ID)
			t.findings++
		}
		return s, err
	}

	if a.Kind == KindReport {
		f.Detail = a.Reason + ": " + desc(*a.Old) + mac
		_, err := save(f)
		return err
	}
	if !r.writesOn() || (zr.noRemove && a.Kind == KindRemove) {
		switch a.Kind {
		case KindRemove:
			f.Kind, f.Detail = FindingWouldRemove, "would remove "+desc(*a.Old)
			if zr.noRemove {
				f.Detail = "not removed: the applied config yields no DNS records (DDNS off or no zones?)"
			}
		default:
			f.Kind, f.Detail = FindingWouldWrite, "would write "+desc(*a.New)
			f.Name, f.Type, f.Value = a.New.Name, a.New.Type, a.New.Value
			if a.Kind == KindOverwrite {
				f.Detail += " (now " + a.Old.Value + ")"
			}
		}
		_, err := save(f)
		return err
	}

	ch := dnsclient.Change{Zone: zone}
	switch a.Kind {
	case KindWrite:
		ch.Add = []dnsclient.Record{*a.New}
		// a.Present is not used for the prerequisite: it is computed from
		// the zone view at execution time (zrun.prereq).
		zr.prereq(&ch, *a.New)
		f.Name, f.Type, f.Value = a.New.Name, a.New.Type, a.New.Value
		f.Detail = "wrote " + desc(*a.New)
	case KindOverwrite:
		ch.Delete, ch.Add = []dnsclient.Record{*a.Old}, []dnsclient.Record{*a.New}
		zr.prereq(&ch, *a.Old)
		f.Name, f.Type, f.Value = a.New.Name, a.New.Type, a.New.Value
		f.Detail = "overwrote " + desc(*a.New) + " (was " + a.Old.Value + ")"
	case KindRemove:
		ch.Delete = []dnsclient.Record{*a.Old}
		zr.prereq(&ch, *a.Old)
		f.Detail = "removed " + desc(*a.Old)
	default:
		return fmt.Errorf("unknown action kind %q", a.Kind)
	}
	f.Detail += mac
	verify := func(ctx context.Context) (bool, error) {
		rs, err := zr.c.Query(ctx, rec.Name, rec.Type)
		if err != nil {
			return false, err
		}
		has := func(v string) bool {
			return slices.ContainsFunc(rs, func(x dnsclient.Record) bool { return x.Value == v })
		}
		if a.Kind == KindRemove {
			return !has(a.Old.Value), nil
		}
		return has(a.New.Value), nil
	}
	err := r.update(ctx, zr.c, zone, ch, verify)
	bctx, cancel := bookkeeping(ctx)
	defer cancel()
	save = func(f store.DNSFinding) (store.DNSFinding, error) {
		s, err := r.Store.DNSFindingUpsert(bctx, f)
		if err == nil {
			t.keep = append(t.keep, s.ID)
			t.findings++
		}
		return s, err
	}
	if errors.Is(err, dnsclient.ErrPrereq) {
		if !retried {
			return r.retryPrereq(ctx, zr, a, rec, now, t)
		}
		r.log().Warn("dns record changed meanwhile", "zone", zone, "record", desc(*rec))
		f.Kind, f.Detail = FindingChangedMeanwhile, changedDetail(*rec)
		_, e := save(f)
		return e
	}
	if err != nil && !errors.Is(err, dnsclient.ErrUnsupported) && !errors.Is(err, dnsclient.ErrUpdateRefused) &&
		!errors.Is(err, dnsclient.ErrTSIG) && !errors.Is(err, errNoEffect) {
		return err // network or timeout: the zone stops and the job retries with back-off
	}
	if err != nil {
		r.log().Warn("dns update refused", "zone", zone, "record", desc(*rec), "error", err.Error())
		f.Kind, f.Detail = FindingUpdateRefused, err.Error()
		_, e := save(f)
		return e
	}
	zr.apply(ch)
	s, err := save(f)
	if err != nil {
		return err
	}
	if a.Kind == KindRemove && a.Old != nil {
		t.removed[recKey(*a.Old)] = true
	}
	if err := r.history(bctx, a, s, now, "automatic", "mooring"); err != nil {
		r.log().Error("dns history not recorded", "zone", zone, "record", desc(*rec), "error", err.Error())
		s.Detail += "; history not recorded: " + err.Error()
		if _, e := r.Store.DNSFindingUpsert(bctx, s); e != nil {
			r.log().Error("dns finding not stored", "zone", zone, "error", e.Error())
		}
	}
	return nil
}

// retryPrereq re-reads the names of a refused action, plans the zone again and
// executes, once, the new actions for those names. Never a blind overwrite.
func (r *Runner) retryPrereq(ctx context.Context, zr *zrun, a Action, rec *dnsclient.Record, now time.Time, t *tally) error {
	pairs := []nt{{rec.Name, rec.Type}}
	if a.Old != nil {
		pairs = append(pairs, nt{a.Old.Name, a.Old.Type})
	}
	fresh, err := queryNames(ctx, zr.c, pairs)
	if err != nil {
		return err
	}
	kept := zr.in.Observed[:0:0]
	for _, o := range zr.in.Observed {
		if !slices.Contains(pairs, nt{o.Name, o.Type}) {
			kept = append(kept, o)
		}
	}
	zr.in.Observed = append(kept, fresh...)
	for _, na := range Plan(zr.in) {
		n := na.New
		if n == nil {
			n = na.Old
		}
		if n.Name == rec.Name && n.Type == rec.Type {
			if err := r.act(ctx, zr, na, now, true, t); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) history(ctx context.Context, a Action, f store.DNSFinding, now time.Time, by, actor string) error {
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
	e := store.HistoryEntry{ID: id.String(), Time: now, Cause: "dns", By: by, Actor: actor,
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

// withoutExcluded drops the desired records of excluded (stale) hosts.
func (r *Runner) withoutExcluded(ctx context.Context, desired []semantic.DesiredRecord) ([]semantic.DesiredRecord, error) {
	if r.Exclude == nil {
		return desired, nil
	}
	ex, err := r.Exclude(ctx)
	if err != nil || len(ex) == 0 {
		return desired, err
	}
	out := make([]semantic.DesiredRecord, 0, len(desired))
	for _, d := range desired {
		if !ex[d.HostID] {
			out = append(out, d)
		}
	}
	return out, nil
}

// writesOn reports whether DNS writes are on right now.
func (r *Runner) writesOn() bool { return r.Writes != nil && r.Writes() }
