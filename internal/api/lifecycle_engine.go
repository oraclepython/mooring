package api

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// LifecycleRow is one reservation with its evaluated lifecycle state and
// the stale mark the engine stored for it.
type LifecycleRow struct {
	Host        lifecycle.Host
	Status      lifecycle.Status
	StaleMarked *time.Time
}

// clock is the engine's time; tests set nowFn.
func (s *Server) clock() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

// lifecycleRows evaluates every reservation of the applied model now.
func (s *Server) lifecycleRows(ctx context.Context) ([]LifecycleRow, error) {
	hosts, outs, set, err := s.lifecycleHosts(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.HostLifecycles(ctx)
	if err != nil {
		return nil, err
	}
	marks := make(map[string]*time.Time, len(rows))
	for _, r := range rows {
		marks[r.HostID] = r.StaleMarked
	}
	now, cfg := s.clock(), lifecycle.FromStore(set)
	out := make([]LifecycleRow, len(hosts))
	for i, h := range hosts {
		out[i] = LifecycleRow{Host: h, Status: lifecycle.Evaluate(h, cfg, outs, now), StaleMarked: marks[h.ID]}
	}
	return out, nil
}

// StaleHosts is the set of host ids marked stale; the DNS runner leaves
// their records out of the desired set.
func (s *Server) StaleHosts(ctx context.Context) (map[string]bool, error) {
	rows, err := s.store.HostLifecycles(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, r := range rows {
		if r.StaleMarked != nil {
			out[r.HostID] = true
		}
	}
	return out, nil
}

// Engine marks hosts stale or active again, notifies, and queues DNS sweeps.
type Engine struct {
	s    *Server
	kick chan struct{}
	mu   sync.Mutex // one pass at a time
	ver  int64      // settings Version seen by the previous pass
	seen bool       // ver is set

	retained time.Time // last periodic retention (engine clock); zero: none yet
}

// NewLifecycleEngine builds the engine; start it with Run.
func (s *Server) NewLifecycleEngine() *Engine {
	return &Engine{s: s, kick: make(chan struct{}, 1)}
}

// Kick wakes the engine; it never blocks and coalesces.
func (e *Engine) Kick() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// Run evaluates, then waits for a kick or the next due time, until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	for {
		wait := e.pass(ctx)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-e.kick:
			t.Stop()
		case <-t.C:
		}
	}
}

// pass is one evaluation; it returns the time to the next one.
// retain runs the lifecycle retention (notifications, outages, compaction)
// at most once per 24 h; the start-time pruneAll does the same once.
func (e *Engine) retain(ctx context.Context, now time.Time) {
	if !e.retained.IsZero() && now.Sub(e.retained) < 24*time.Hour {
		return
	}
	e.retained = now
	if days := e.s.Mooring().LeaseHistoryDays; days > 0 {
		e.s.pruneLifecycle(ctx, now.AddDate(0, 0, -days))
	}
}

func (e *Engine) pass(ctx context.Context) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.s
	if !s.watchReady.Load() {
		return lifecycle.NextDue(nil, s.clock())
	}
	if s.store == nil || !s.gate().Open {
		return lifecycle.NextDue(nil, s.clock()) // not watching: nothing is computed
	}
	e.retain(ctx, s.clock())
	rows, err := s.lifecycleRows(ctx)
	if err != nil {
		s.log.Error("lifecycle pass failed", "err_type", errType(err))
		return 10 * time.Minute
	}
	now := s.clock()
	broken := s.watchBroken.Load()
	if broken {
		e.notifyHeld(ctx, now)
	}
	held := e.brake(ctx, rows, now)
	var changed []string
	failed := false // something was not saved: try again soon
	sts := make([]lifecycle.Status, len(rows))
	for i, r := range rows {
		sts[i] = r.Status
		var ok bool
		switch {
		case r.Status.State == lifecycle.Stale && r.StaleMarked == nil:
			if broken || held[r.Host.ID] {
				continue
			}
			ok = s.markStale(ctx, r, now)
		case r.StaleMarked != nil && r.Status.State != lifecycle.Stale:
			ok = s.markActive(ctx, r)
		default:
			continue
		}
		if ok {
			changed = append(changed, r.Host.ID)
		} else {
			failed = true
		}
	}
	if len(changed) > 0 && s.hub != nil {
		s.hub.Publish(events.Event{Name: "lifecycle", Data: map[string]any{"ids": changed}})
	}
	var next time.Duration
	if broken { // no deletion on an unreliable watch record; only re-arm
		next = lifecycle.NextDue(nil, now)
	} else {
		if s.lifecycleDelete(ctx, rows) {
			failed = true
		}
		next = lifecycle.NextDue(sts, now)
	}
	if failed {
		return 10 * time.Minute
	}
	return next
}

// notifyHeld says (at most once a day) that the watch record is broken and
// nothing goes stale or is deleted until a restart fixes it.
func (e *Engine) notifyHeld(ctx context.Context, now time.Time) {
	s := e.s
	if last, ok, err := s.store.NotificationLatest(ctx, "lifecycle-held"); err != nil || (ok && now.Sub(last.Time) < 24*time.Hour) {
		return
	}
	s.Notify(ctx, "lifecycle-held", "error",
		"lifecycle held: Mooring could not record when it was not watching; restart Mooring after fixing the store", "", nil)
}

// hostHistory builds the history entry of a stale mark or its clearing.
func (s *Server) hostHistory(h lifecycle.Host, reason string) (store.HistoryEntry, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return store.HistoryEntry{}, err
	}
	return store.HistoryEntry{ID: id.String(), Cause: "lifecycle", By: "automatic", Actor: autoActor,
		Entity: h.ID, Kind: "reservation", Name: h.Name, IPs: h.IPs, MAC: h.MAC, Action: "changed", Reason: reason,
		Time: s.clock().UTC()}, nil
}

func (s *Server) markStale(ctx context.Context, r LifecycleRow, now time.Time) bool {
	const failed = "host not marked stale"
	days := int(r.Status.Age / (24 * time.Hour))
	zones := s.transitionZones(ctx, r.Host.ID)
	reason := fmt.Sprintf("stale: not seen for %d days", days)
	title := fmt.Sprintf("%s not seen for %d days", r.Host.Name, days)
	if len(zones) > 0 {
		reason += " — DNS records are being removed"
		title += ": its DNS records are being removed"
	}
	h, err := s.hostHistory(r.Host, reason)
	if err != nil {
		s.log.Error(failed, "err_type", errType(err))
		return false
	}
	n := s.newNotification("host-stale", "warning", title, r.Host.ID,
		map[string]any{"host_id": r.Host.ID, "host": r.Host.Name, "days": days, "reason": lifecycle.Reason(r.Host, days)})
	return s.applyTransition(ctx, store.HostTransition{HostID: r.Host.ID, Since: r.Host.TrackedSince, StaleAt: &now,
		History: []store.HistoryEntry{h}, Notification: &n}, zones,
		markedState(recordsRemove, r.Host), failed)
}

func (s *Server) markActive(ctx context.Context, r LifecycleRow) bool {
	const failed = "stale mark not cleared"
	// tracked anew: the mark is older than the tracking it now belongs to
	retracked := r.Host.Tracked && r.Host.LastSeen == nil && r.StaleMarked != nil && r.StaleMarked.Before(r.Host.TrackedSince)
	active := r.Status.State == lifecycle.Active || retracked
	zones := s.transitionZones(ctx, r.Host.ID)
	reason, title := "untracked", r.Host.Name+" is active again"
	switch {
	case retracked:
		reason = "tracked again"
	case active:
		reason = "seen again"
	}
	if len(zones) > 0 {
		reason += " — DNS records are being restored"
		title += ": its DNS records are being restored"
	}
	h, err := s.hostHistory(r.Host, reason)
	if err != nil {
		s.log.Error(failed, "err_type", errType(err))
		return false
	}
	t := store.HostTransition{HostID: r.Host.ID, History: []store.HistoryEntry{h}}
	if active {
		t.Notification = new(s.newNotification("host-active-again", "info", title,
			r.Host.ID, map[string]any{"host_id": r.Host.ID, "host": r.Host.Name}))
	}
	return s.applyTransition(ctx, t, zones, markedState(recordsRestore, r.Host), failed)
}

// transitionZones lists the zones a transition of the host must sweep; none
// without DNS.
func (s *Server) transitionZones(ctx context.Context, id string) []string {
	if s.dns == nil {
		return nil
	}
	return s.hostZones(ctx, id)
}

// applyTransition adds the sweeps of zones to t and saves it whole, with jobs
// as an operation that is followed to the end of its DNS work. Only then is
// the notification published and the DNS worker woken.
func (s *Server) applyTransition(ctx context.Context, t store.HostTransition, zones []string, records store.DNSRecordsState, failed string) bool {
	for _, z := range zones {
		t.DNSJobs = append(t.DNSJobs, store.DNSJob{Kind: dnsrec.JobSweep, Target: z, Actor: "mooring", NotBefore: s.clock()})
	}
	var n *store.Notification
	var err error
	if s.dnsOps.transitions != nil && len(t.DNSJobs) > 0 {
		n, err = s.followTransition(t, records)
	} else {
		n, err = s.store.HostTransitionApply(ctx, t)
	}
	if err != nil {
		s.log.Error(failed, "err_type", errType(err))
		return false
	}
	if n != nil {
		s.publishNotification(*n)
	}
	if len(t.DNSJobs) > 0 {
		s.dns.Wake()
	}
	// The transition cancelled a running operation of the host: its waiter must notice.
	s.DNSJobEnded()
	return true
}

// hostZones lists the zones that hold records of the host (the zones that
// change when the host joins or leaves the desired set). When they cannot be
// computed it returns the full sweep, target "".
func (s *Server) hostZones(ctx context.Context, id string) []string {
	unknown := func(err error) []string {
		s.log.Error("dns zones of the host unknown, a full sweep is queued", "err_type", errType(err))
		return []string{""}
	}
	m, err := s.appliedModel(ctx)
	if err != nil {
		return unknown(err)
	}
	desired, _, err := semantic.DNSDesired(m)
	if err != nil {
		return unknown(err)
	}
	var without []semantic.DesiredRecord
	for _, d := range desired {
		if d.HostID != id {
			without = append(without, d)
		}
	}
	return dnsrec.ZonesChanged(desired, without)
}

// brake is the stale brake (ruling 15e-16): when more than half of the
// tracked hosts, and more than three, would go stale in this pass, none do
// and an error notification (at most one a day) says so. The first pass
// after the settings changed is not braked: a deliberate change applies.
func (e *Engine) brake(ctx context.Context, rows []LifecycleRow, now time.Time) map[string]bool {
	s := e.s
	var ids, names []string
	tracked := 0
	for _, r := range rows {
		if r.Host.Tracked {
			tracked++
		}
		if r.Status.State == lifecycle.Stale && r.StaleMarked == nil {
			ids, names = append(ids, r.Host.ID), append(names, r.Host.Name)
		}
	}
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil { // fail closed: without the settings Version the brake cannot be skipped
		s.log.Error("lifecycle stale brake: settings unreadable, newly stale hosts held", "err_type", errType(err), "count", len(ids))
		held := make(map[string]bool, len(ids))
		for _, id := range ids {
			held[id] = true
		}
		return held
	}
	changed := e.seen && set.Version != e.ver
	e.ver, e.seen = set.Version, true
	n := len(ids)
	if changed || n <= 3 || n <= tracked/2 {
		return nil
	}
	title := fmt.Sprintf("%d of %d reservations would go stale at once: held, check the clock and last-seen data", n, tracked)
	s.log.Warn("lifecycle stale brake: hosts held", "count", n, "tracked", tracked)
	if last, ok, err := s.store.NotificationLatest(ctx, "lifecycle-stale-held"); err == nil && (!ok || now.Sub(last.Time) >= 24*time.Hour) {
		s.Notify(ctx, "lifecycle-stale-held", "error", title, "", map[string]any{"ids": ids, "names": names})
	}
	held := make(map[string]bool, n)
	for _, id := range ids {
		held[id] = true
	}
	return held
}
