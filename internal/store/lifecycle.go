package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/dhcpevent"
	"github.com/oraclepython/mooring/internal/store/ent/hostlifecycle"
	"github.com/oraclepython/mooring/internal/store/ent/lifecyclesetting"
	"github.com/oraclepython/mooring/internal/store/ent/notification"
	"github.com/oraclepython/mooring/internal/store/ent/outage"
	"github.com/oraclepython/mooring/internal/store/ent/predicate"
	"github.com/oraclepython/mooring/internal/store/ent/watch"
)

// lifecycleSettingsID is the fixed id of the single settings row.
const lifecycleSettingsID = "lifecycle"

// lifecycleStagedID is the fixed id of the single staged-deletion row.
const lifecycleStagedID = "staged"

// Watch is a user watch on a target.
type Watch struct {
	ID, Type, TargetKind, Target string
	Notify, Auto                 bool
	Created                      time.Time
}

// WatchQuery filters WatchList; an empty field matches any.
type WatchQuery struct{ Type, TargetKind, Target string }

func fromWatch(r *ent.Watch) Watch {
	return Watch{ID: r.ID, Type: r.Type, TargetKind: r.TargetKind, Target: r.Target,
		Notify: r.Notify, Auto: r.Auto, Created: r.Created.UTC()}
}

// WatchCreate stores w with a new ID and Created.
func (s *SQLite) WatchCreate(ctx context.Context, w Watch) (Watch, error) {
	if w.Type == "" || w.TargetKind == "" || (w.Target == "" && w.TargetKind != "all") {
		return Watch{}, errors.New("store: watch needs type, target_kind and a target")
	}
	id, err := newID()
	if err != nil {
		return Watch{}, err
	}
	r, err := s.client.Watch.Create().SetID("watch=" + id).SetType(w.Type).SetTargetKind(w.TargetKind).
		SetTarget(w.Target).SetNotify(w.Notify).SetAuto(w.Auto).SetCreated(time.Now().UTC()).Save(ctx)
	if ent.IsConstraintError(err) {
		return Watch{}, ErrDuplicate
	}
	if err != nil {
		return Watch{}, err
	}
	return fromWatch(r), nil
}

// WatchGet returns one watch.
func (s *SQLite) WatchGet(ctx context.Context, id string) (Watch, error) {
	r, err := s.client.Watch.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Watch{}, ErrNotFound
	}
	if err != nil {
		return Watch{}, err
	}
	return fromWatch(r), nil
}

// WatchList lists the matching watches, oldest first.
func (s *SQLite) WatchList(ctx context.Context, q WatchQuery) ([]Watch, error) {
	var ps []predicate.Watch
	if q.Type != "" {
		ps = append(ps, watch.Type(q.Type))
	}
	if q.TargetKind != "" {
		ps = append(ps, watch.TargetKind(q.TargetKind))
	}
	if q.Target != "" {
		ps = append(ps, watch.Target(q.Target))
	}
	rows, err := s.client.Watch.Query().Where(ps...).Order(ent.Asc(watch.FieldCreated), ent.Asc(watch.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Watch, len(rows))
	for i, r := range rows {
		out[i] = fromWatch(r)
	}
	return out, nil
}

// WatchUpdate stores w's Type, TargetKind, Target and Notify.
func (s *SQLite) WatchUpdate(ctx context.Context, w Watch) (Watch, error) {
	r, err := s.client.Watch.UpdateOneID(w.ID).SetType(w.Type).SetTargetKind(w.TargetKind).
		SetTarget(w.Target).SetNotify(w.Notify).SetAuto(w.Auto).Save(ctx)
	if ent.IsNotFound(err) {
		return Watch{}, ErrNotFound
	}
	if ent.IsConstraintError(err) {
		return Watch{}, ErrDuplicate
	}
	if err != nil {
		return Watch{}, err
	}
	return fromWatch(r), nil
}

// WatchDelete deletes one watch.
func (s *SQLite) WatchDelete(ctx context.Context, id string) error {
	err := s.client.Watch.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

// WatchDeleteTarget deletes every watch on the target and returns them.
func (s *SQLite) WatchDeleteTarget(ctx context.Context, kind, target string) ([]Watch, error) {
	var out []Watch
	err := s.tx(ctx, func(tx *ent.Tx) error {
		rows, err := tx.Watch.Query().Where(watch.TargetKind(kind), watch.Target(target)).
			Order(ent.Asc(watch.FieldCreated), ent.Asc(watch.FieldID)).All(ctx)
		if err != nil {
			return err
		}
		out = make([]Watch, len(rows))
		for i, r := range rows {
			out[i] = fromWatch(r)
		}
		_, err = tx.Watch.Delete().Where(watch.TargetKind(kind), watch.Target(target)).Exec(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// HostLifecycle is the tracking state of one host.
type HostLifecycle struct {
	HostID       string
	TrackedSince time.Time
	LastSeen     *time.Time
	LastMAC      string
	StaleMarked  *time.Time
}

func fromHostLifecycle(r *ent.HostLifecycle) HostLifecycle {
	return HostLifecycle{HostID: r.ID, TrackedSince: r.TrackedSince.UTC(), LastSeen: utcPtr(r.LastSeen),
		LastMAC: r.LastMAC, StaleMarked: utcPtr(r.StaleMarked)}
}

// HostLifecycleEnsure inserts the host's row when absent; an existing row is returned unchanged.
func (s *SQLite) HostLifecycleEnsure(ctx context.Context, hostID string, since time.Time) (HostLifecycle, error) {
	var out HostLifecycle
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		out, err = hostEnsureTx(ctx, tx, hostID, since)
		return err
	})
	return out, err
}

func hostEnsureTx(ctx context.Context, tx *ent.Tx, hostID string, since time.Time) (HostLifecycle, error) {
	r, err := tx.HostLifecycle.Get(ctx, hostID)
	if ent.IsNotFound(err) {
		r, err = tx.HostLifecycle.Create().SetID(hostID).SetTrackedSince(since.UTC()).Save(ctx)
	}
	if err != nil {
		return HostLifecycle{}, err
	}
	return fromHostLifecycle(r), nil
}

// HostLifecycleRetrack restarts tracking: TrackedSince = since, LastSeen cleared.
// StaleMarked stays: the engine clears it, so the DNS records are restored (#261).
func (s *SQLite) HostLifecycleRetrack(ctx context.Context, hostID string, since time.Time) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		n, err := tx.HostLifecycle.Update().Where(hostlifecycle.ID(hostID)).SetTrackedSince(since.UTC()).
			ClearLastSeen().Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return tx.HostLifecycle.Create().SetID(hostID).SetTrackedSince(since.UTC()).Exec(ctx)
		}
		return nil
	})
}

// HostSeen records a sighting; the row is created (TrackedSince = at) when absent.
// LastSeen and LastMAC only move forward; moved reports whether they did.
func (s *SQLite) HostSeen(ctx context.Context, hostID string, at time.Time, mac string) (bool, error) {
	var moved bool
	err := s.tx(ctx, func(tx *ent.Tx) error {
		at = at.UTC()
		r, err := tx.HostLifecycle.Get(ctx, hostID)
		if ent.IsNotFound(err) {
			moved = true
			return tx.HostLifecycle.Create().SetID(hostID).SetTrackedSince(at).SetLastSeen(at).SetLastMAC(mac).Exec(ctx)
		}
		if err != nil {
			return err
		}
		if r.LastSeen != nil && !at.After(*r.LastSeen) {
			return nil
		}
		moved = true
		return r.Update().SetLastSeen(at).SetLastMAC(mac).Exec(ctx)
	})
	return moved, err
}

// HostMarkStale sets or (nil) clears the stale mark.
func (s *SQLite) HostMarkStale(ctx context.Context, hostID string, at *time.Time) error {
	return s.tx(ctx, func(tx *ent.Tx) error { return hostMarkTx(ctx, tx, hostID, at) })
}

func hostMarkTx(ctx context.Context, tx *ent.Tx, hostID string, at *time.Time) error {
	u := tx.HostLifecycle.Update().Where(hostlifecycle.ID(hostID))
	if at == nil {
		u = u.ClearStaleMarked()
	} else {
		u = u.SetStaleMarked(at.UTC())
	}
	n, err := u.Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// HostLifecycles lists every tracked host by id.
func (s *SQLite) HostLifecycles(ctx context.Context) ([]HostLifecycle, error) {
	rows, err := s.client.HostLifecycle.Query().Order(ent.Asc(hostlifecycle.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HostLifecycle, len(rows))
	for i, r := range rows {
		out[i] = fromHostLifecycle(r)
	}
	return out, nil
}

// HostLifecycleDelete removes the host's row; no error if absent.
func (s *SQLite) HostLifecycleDelete(ctx context.Context, hostID string) error {
	_, err := s.client.HostLifecycle.Delete().Where(hostlifecycle.ID(hostID)).Exec(ctx)
	return err
}

// Outage is a period when the DHCP event feed was not watched; End nil while it lasts.
type Outage struct {
	ID     string
	Start  time.Time
	End    *time.Time
	Reason string
}

func fromOutage(r *ent.Outage) Outage {
	return Outage{ID: r.ID, Start: r.Start.UTC(), End: utcPtr(r.End), Reason: r.Reason}
}

// OutageOpen opens an outage; a no-op while one is open.
func (s *SQLite) OutageOpen(ctx context.Context, start time.Time, reason string) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		open, err := tx.Outage.Query().Where(outage.EndIsNil()).Exist(ctx)
		if err != nil || open {
			return err
		}
		id, err := newID()
		if err != nil {
			return err
		}
		return tx.Outage.Create().SetID(id).SetStart(start.UTC()).SetReason(reason).Exec(ctx)
	})
}

// OutageClose closes the open outage at max(end, Start); a no-op when none is open.
func (s *SQLite) OutageClose(ctx context.Context, end time.Time) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		rows, err := tx.Outage.Query().Where(outage.EndIsNil()).All(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			e := end.UTC()
			if e.Before(r.Start) {
				e = r.Start
			}
			if err := r.Update().SetEnd(e).Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

// OutageAdd stores a closed outage; end <= start stores nothing.
func (s *SQLite) OutageAdd(ctx context.Context, start, end time.Time, reason string) error {
	if !end.After(start) {
		return nil
	}
	id, err := newID()
	if err != nil {
		return err
	}
	return s.client.Outage.Create().SetID(id).SetStart(start.UTC()).SetEnd(end.UTC()).SetReason(reason).Exec(ctx)
}

// Outages lists the outages still open or ending after since, by start.
func (s *SQLite) Outages(ctx context.Context, since time.Time) ([]Outage, error) {
	rows, err := s.client.Outage.Query().Where(outage.Or(outage.EndIsNil(), outage.EndGT(since.UTC()))).
		Order(ent.Asc(outage.FieldStart), ent.Asc(outage.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Outage, len(rows))
	for i, r := range rows {
		out[i] = fromOutage(r)
	}
	return out, nil
}

// LastWatched is the later of the newest event's receipt and the newest outage end.
func (s *SQLite) LastWatched(ctx context.Context) (time.Time, bool, error) {
	var best time.Time
	var ok bool
	ev, err := s.client.DhcpEvent.Query().Order(ent.Desc(dhcpevent.FieldReceivedAt)).First(ctx)
	switch {
	case err == nil:
		best, ok = ev.ReceivedAt.UTC(), true
	case !ent.IsNotFound(err):
		return time.Time{}, false, err
	}
	o, err := s.client.Outage.Query().Where(outage.EndNotNil()).Order(ent.Desc(outage.FieldEnd)).First(ctx)
	switch {
	case err == nil:
		if e := o.End.UTC(); !ok || e.After(best) {
			best, ok = e, true
		}
	case !ent.IsNotFound(err):
		return time.Time{}, false, err
	}
	return best, ok, nil
}

// OutagePrune deletes the closed outages that ended before before.
func (s *SQLite) OutagePrune(ctx context.Context, before time.Time) (int, error) {
	return s.client.Outage.Delete().Where(outage.EndNotNil(), outage.EndLT(before.UTC())).Exec(ctx)
}

// OutageCompact merges consecutive closed outages that ended before before when the
// watched gap between them is under a day: [first start, last end], reason "compacted".
// Merging only adds unwatched time, under a day per merge. It returns the number of rows removed.
func (s *SQLite) OutageCompact(ctx context.Context, before time.Time) (int, error) {
	removed := 0
	err := s.tx(ctx, func(tx *ent.Tx) error {
		removed = 0
		rows, err := tx.Outage.Query().Where(outage.EndNotNil(), outage.EndLT(before.UTC())).
			Order(ent.Asc(outage.FieldStart)).All(ctx)
		if err != nil {
			return err
		}
		var groups [][]*ent.Outage
		var groupEnd time.Time
		for _, r := range rows {
			if n := len(groups); n > 0 && r.Start.Sub(groupEnd) < 24*time.Hour {
				groups[n-1] = append(groups[n-1], r)
				if r.End.After(groupEnd) {
					groupEnd = *r.End
				}
			} else {
				groups = append(groups, []*ent.Outage{r})
				groupEnd = *r.End
			}
		}
		for _, g := range groups {
			if len(g) < 2 {
				continue
			}
			start, end := g[0].Start, *g[0].End
			for _, r := range g[1:] {
				if r.Start.Before(start) {
					start = r.Start
				}
				if r.End.After(end) {
					end = *r.End
				}
			}
			if err := g[0].Update().SetStart(start.UTC()).SetEnd(end.UTC()).SetReason("compacted").Exec(ctx); err != nil {
				return err
			}
			for _, r := range g[1:] {
				if err := tx.Outage.DeleteOne(r).Exec(ctx); err != nil {
					return err
				}
				removed++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}

// LifecycleStaged is a lifecycle deletion staged in the draft whose
// deployment has not run yet; it survives a restart.
type LifecycleStaged struct {
	ETag       string
	IDs, Names []string
	Reasons    map[string]string
	Days       int
	StagedAt   time.Time
}

// LifecycleStagedGet returns the staged deletion; false when none is stored.
func (s *SQLite) LifecycleStagedGet(ctx context.Context) (LifecycleStaged, bool, error) {
	r, err := s.client.LifecycleStaged.Get(ctx, lifecycleStagedID)
	if ent.IsNotFound(err) {
		return LifecycleStaged{}, false, nil
	}
	if err != nil {
		return LifecycleStaged{}, false, err
	}
	return LifecycleStaged{ETag: r.Etag, IDs: r.Ids, Names: r.Names, Reasons: r.Reasons,
		Days: r.Days, StagedAt: r.StagedAt.UTC()}, true, nil
}

// LifecycleStagedPut creates or replaces the single staged-deletion row.
func (s *SQLite) LifecycleStagedPut(ctx context.Context, in LifecycleStaged) error {
	return s.tx(ctx, func(tx *ent.Tx) error { return stagedPutTx(ctx, tx, in) })
}

func stagedPutTx(ctx context.Context, tx *ent.Tx, in LifecycleStaged) error {
	ids, names, reasons := in.IDs, in.Names, in.Reasons
	if ids == nil {
		ids = []string{}
	}
	if names == nil {
		names = []string{}
	}
	if reasons == nil {
		reasons = map[string]string{}
	}
	if _, err := tx.LifecycleStaged.Delete().Exec(ctx); err != nil {
		return err
	}
	return tx.LifecycleStaged.Create().SetID(lifecycleStagedID).SetEtag(in.ETag).SetIds(ids).
		SetNames(names).SetReasons(reasons).SetDays(in.Days).SetStagedAt(in.StagedAt.UTC()).Exec(ctx)
}

// LifecycleStagedClear deletes the staged-deletion row; none is not an error.
func (s *SQLite) LifecycleStagedClear(ctx context.Context) error {
	_, err := s.client.LifecycleStaged.Delete().Exec(ctx)
	return err
}

// LifecycleSettings are the host-lifecycle settings (one row).
type LifecycleSettings struct {
	TrackingNewReservations, StaleEnabled bool
	StaleAfterDays                        int
	DeleteEnabled                         bool
	DeleteAfterDays                       int
	DynamicCleanupEnabled                 bool
	DynamicGraceMinutes                   int
	Seeded                                bool
	Version                               int64
	UpdatedAt                             time.Time
}

// DefaultLifecycleSettings are the settings of a store without a row.
func DefaultLifecycleSettings() LifecycleSettings {
	return LifecycleSettings{TrackingNewReservations: true, StaleEnabled: true, StaleAfterDays: 14,
		DeleteEnabled: false, DeleteAfterDays: 90, DynamicCleanupEnabled: true, DynamicGraceMinutes: 60}
}

func fromLifecycleSetting(r *ent.LifecycleSetting) LifecycleSettings {
	return LifecycleSettings{TrackingNewReservations: r.TrackingNewReservations, StaleEnabled: r.StaleEnabled,
		StaleAfterDays: r.StaleAfterDays, DeleteEnabled: r.DeleteEnabled, DeleteAfterDays: r.DeleteAfterDays,
		DynamicCleanupEnabled: r.DynamicCleanupEnabled, DynamicGraceMinutes: r.DynamicGraceMinutes,
		Seeded: r.Seeded, Version: r.Version, UpdatedAt: r.UpdatedAt.UTC()}
}

// LifecycleSettingsGet returns the stored settings, the defaults when none.
func (s *SQLite) LifecycleSettingsGet(ctx context.Context) (LifecycleSettings, error) {
	r, err := s.client.LifecycleSetting.Get(ctx, lifecycleSettingsID)
	if ent.IsNotFound(err) {
		return DefaultLifecycleSettings(), nil
	}
	if err != nil {
		return LifecycleSettings{}, err
	}
	return fromLifecycleSetting(r), nil
}

// LifecycleSettingsPut stores in as version ifVersion+1; ErrStale unless the stored Version is ifVersion.
func (s *SQLite) LifecycleSettingsPut(ctx context.Context, in LifecycleSettings, ifVersion int64) (LifecycleSettings, error) {
	var out LifecycleSettings
	err := s.tx(ctx, func(tx *ent.Tx) error {
		now := time.Now().UTC()
		r, err := tx.LifecycleSetting.Query().Where(lifecyclesetting.ID(lifecycleSettingsID)).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			if ifVersion != 0 {
				return ErrStale
			}
			r, err = tx.LifecycleSetting.Create().SetID(lifecycleSettingsID).
				SetTrackingNewReservations(in.TrackingNewReservations).SetStaleEnabled(in.StaleEnabled).
				SetStaleAfterDays(in.StaleAfterDays).SetDeleteEnabled(in.DeleteEnabled).
				SetDeleteAfterDays(in.DeleteAfterDays).SetDynamicCleanupEnabled(in.DynamicCleanupEnabled).
				SetDynamicGraceMinutes(in.DynamicGraceMinutes).SetSeeded(in.Seeded).SetVersion(1).
				SetUpdatedAt(now).Save(ctx)
		case err != nil:
			return err
		default:
			if r.Version != ifVersion {
				return ErrStale
			}
			r, err = r.Update().
				SetTrackingNewReservations(in.TrackingNewReservations).SetStaleEnabled(in.StaleEnabled).
				SetStaleAfterDays(in.StaleAfterDays).SetDeleteEnabled(in.DeleteEnabled).
				SetDeleteAfterDays(in.DeleteAfterDays).SetDynamicCleanupEnabled(in.DynamicCleanupEnabled).
				SetDynamicGraceMinutes(in.DynamicGraceMinutes).SetSeeded(in.Seeded).SetVersion(ifVersion + 1).
				SetUpdatedAt(now).Save(ctx)
		}
		if err != nil {
			return err
		}
		out = fromLifecycleSetting(r)
		return nil
	})
	if err != nil {
		return LifecycleSettings{}, err
	}
	return out, nil
}

// Notification is one operator notification.
type Notification struct {
	ID, Type, Severity, Title, Entity string
	Detail                            json.RawMessage
	Time                              time.Time
	ReadAt                            *time.Time
}

// NotificationQuery filters Notifications; After is the opaque cursor of the previous page.
type NotificationQuery struct {
	Unread bool
	Type   string
	Limit  int
	After  string
	Offset int // rows skipped after filter and order; 0: none
}

func fromNotification(r *ent.Notification) Notification {
	return Notification{ID: r.ID, Type: r.Type, Severity: r.Severity, Title: r.Title, Entity: r.Entity,
		Detail: r.Detail, Time: r.Time.UTC(), ReadAt: utcPtr(r.ReadAt)}
}

// NotificationAdd stores n with a new ID; Time is now when zero.
func (s *SQLite) NotificationAdd(ctx context.Context, n Notification) (Notification, error) {
	var out Notification
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		out, err = notificationAddTx(ctx, tx, n)
		return err
	})
	if err != nil {
		return Notification{}, err
	}
	return out, nil
}

// NotificationAddIn is NotificationAdd in the caller's transaction.
func (s *SQLite) NotificationAddIn(ctx context.Context, tx SQLTx, n Notification) (Notification, error) {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return Notification{}, err
	}
	return notificationAddTx(ctx, etx, n)
}

func notificationAddTx(ctx context.Context, tx *ent.Tx, n Notification) (Notification, error) {
	id, err := newID()
	if err != nil {
		return Notification{}, err
	}
	if n.Time.IsZero() {
		n.Time = time.Now()
	}
	if n.Severity == "" {
		n.Severity = "info"
	}
	c := tx.Notification.Create().SetID("notification=" + id).SetType(n.Type).SetSeverity(n.Severity).
		SetTitle(n.Title).SetEntity(n.Entity).SetTime(n.Time.UTC())
	if len(n.Detail) > 0 {
		c.SetDetail(n.Detail)
	}
	r, err := c.Save(ctx)
	if err != nil {
		return Notification{}, err
	}
	return fromNotification(r), nil
}

func encodeNotificationCursor(n Notification) string {
	return base64.RawURLEncoding.EncodeToString([]byte(n.Time.UTC().Format(time.RFC3339Nano) + "|" + n.ID))
}

func decodeNotificationCursor(c string) (time.Time, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("store: bad notification cursor")
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok {
		return time.Time{}, "", fmt.Errorf("store: bad notification cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("store: bad notification cursor")
	}
	return t, id, nil
}

// notificationPreds is the filter of q without its cursor.
func notificationPreds(q NotificationQuery) []predicate.Notification {
	var ps []predicate.Notification
	if q.Unread {
		ps = append(ps, notification.ReadAtIsNil())
	}
	if q.Type != "" {
		ps = append(ps, notification.Type(q.Type))
	}
	return ps
}

// NotificationsCount counts the rows the query matches, ignoring its cursor and limit.
func (s *SQLite) NotificationsCount(ctx context.Context, q NotificationQuery) (int, error) {
	return s.client.Notification.Query().Where(notificationPreds(q)...).Count(ctx)
}

// Notifications lists notifications newest first (Time desc, ID desc). next is the cursor of the
// following page, "" at the end; unread counts every unread notification.
func (s *SQLite) Notifications(ctx context.Context, q NotificationQuery) ([]Notification, string, int, error) {
	limit := q.Limit
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 1000 {
		return nil, "", 0, fmt.Errorf("store: notification limit %d outside 1..1000", q.Limit)
	}
	ps := notificationPreds(q)
	if q.After != "" {
		t, id, err := decodeNotificationCursor(q.After)
		if err != nil {
			return nil, "", 0, err
		}
		ps = append(ps, notification.Or(notification.TimeLT(t), notification.And(notification.TimeEQ(t), notification.IDLT(id))))
	}
	rows, err := s.client.Notification.Query().Where(ps...).
		Order(ent.Desc(notification.FieldTime), ent.Desc(notification.FieldID)).Offset(q.Offset).Limit(limit + 1).All(ctx)
	if err != nil {
		return nil, "", 0, err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = encodeNotificationCursor(fromNotification(rows[limit-1]))
	}
	out := make([]Notification, len(rows))
	for i, r := range rows {
		out[i] = fromNotification(r)
	}
	unread, err := s.client.Notification.Query().Where(notification.ReadAtIsNil()).Count(ctx)
	if err != nil {
		return nil, "", 0, err
	}
	return out, next, unread, nil
}

// NotificationRead marks one notification read at at; an already read one is unchanged.
func (s *SQLite) NotificationRead(ctx context.Context, id string, at time.Time) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		r, err := tx.Notification.Get(ctx, id)
		if ent.IsNotFound(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if r.ReadAt != nil {
			return nil
		}
		return r.Update().SetReadAt(at.UTC()).Exec(ctx)
	})
}

// NotificationReadAll marks every unread notification read and returns how many.
func (s *SQLite) NotificationReadAll(ctx context.Context, at time.Time) (int, error) {
	return s.client.Notification.Update().Where(notification.ReadAtIsNil()).SetReadAt(at.UTC()).Save(ctx)
}

// NotificationLatest returns the newest notification of typ.
func (s *SQLite) NotificationLatest(ctx context.Context, typ string) (Notification, bool, error) {
	r, err := s.client.Notification.Query().Where(notification.Type(typ)).
		Order(ent.Desc(notification.FieldTime), ent.Desc(notification.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return Notification{}, false, nil
	}
	if err != nil {
		return Notification{}, false, err
	}
	return fromNotification(r), true, nil
}

// NotificationPrune deletes the notifications older than before.
func (s *SQLite) NotificationPrune(ctx context.Context, before time.Time) (int, error) {
	return s.client.Notification.Delete().Where(notification.TimeLT(before.UTC())).Exec(ctx)
}

// ValidNotificationCursor reports whether c is a cursor Notifications returned as next.
func ValidNotificationCursor(c string) bool {
	_, _, err := decodeNotificationCursor(c)
	return err == nil
}
