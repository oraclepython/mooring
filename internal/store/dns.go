package store

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/dnsfinding"
	"github.com/oraclepython/mooring/internal/store/ent/dnsjob"
	"github.com/oraclepython/mooring/internal/store/ent/dnsowned"
	"github.com/oraclepython/mooring/internal/store/ent/predicate"
)

func fromDNSJob(r *ent.DNSJob) DNSJob {
	return DNSJob{ID: r.ID, Kind: r.Kind, Target: r.Target, Actor: r.Actor, LastError: r.LastError,
		NotBefore: r.NotBefore.UTC(), Created: r.Created.UTC(), Attempts: r.Attempts, Rev: r.Rev}
}

func fromDNSFinding(r *ent.DNSFinding) DNSFinding {
	f := DNSFinding{ID: r.ID, Zone: r.Zone, Name: r.Name, Type: r.Type, Value: r.Value, Kind: r.Kind,
		Detail: r.Detail, HostID: r.HostID, FirstSeen: r.FirstSeen.UTC(), LastSeen: r.LastSeen.UTC()}
	if r.ResolvedAt != nil {
		t := r.ResolvedAt.UTC()
		f.ResolvedAt = &t
	}
	return f
}

// DNSJobEnqueue stores j, merging into the row of the same Kind and Target.
func (s *SQLite) DNSJobEnqueue(ctx context.Context, j DNSJob) (DNSJob, error) {
	var out DNSJob
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		out, err = dnsJobEnqueueTx(ctx, tx, j)
		return err
	})
	return out, err
}

func dnsJobEnqueueTx(ctx context.Context, tx *ent.Tx, j DNSJob) (DNSJob, error) {
	nb := j.NotBefore.UTC()
	r, err := tx.DNSJob.Query().Where(dnsjob.Kind(j.Kind), dnsjob.Target(j.Target)).Only(ctx)
	switch {
	case err == nil:
		u := r.Update().AddRev(1)
		if nb.Before(r.NotBefore) {
			u = u.SetNotBefore(nb)
		}
		if r, err = u.Save(ctx); err != nil {
			return DNSJob{}, err
		}
	case ent.IsNotFound(err):
		id, e := newID()
		if e != nil {
			return DNSJob{}, e
		}
		r, err = tx.DNSJob.Create().SetID("dns-job=" + id).SetKind(j.Kind).SetTarget(j.Target).
			SetActor(j.Actor).SetNotBefore(nb).SetCreated(time.Now().UTC()).Save(ctx)
		if err != nil {
			return DNSJob{}, err
		}
	default:
		return DNSJob{}, err
	}
	return fromDNSJob(r), nil
}

// DNSJobNext returns the earliest due job.
func (s *SQLite) DNSJobNext(ctx context.Context, now time.Time) (DNSJob, bool, error) {
	r, err := s.client.DNSJob.Query().Where(dnsjob.NotBeforeLTE(now.UTC())).
		Order(ent.Asc(dnsjob.FieldNotBefore), ent.Asc(dnsjob.FieldCreated), ent.Asc(dnsjob.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return DNSJob{}, false, nil
	}
	if err != nil {
		return DNSJob{}, false, err
	}
	return fromDNSJob(r), true, nil
}

// DNSJobDone deletes the job if no newer trigger merged since it was read
// (rev); otherwise the row stays and is made due now.
func (s *SQLite) DNSJobDone(ctx context.Context, id string, rev int) error {
	n, err := s.client.DNSJob.Delete().Where(dnsjob.ID(id), dnsjob.Rev(rev)).Exec(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	n, err = s.client.DNSJob.Update().Where(dnsjob.ID(id)).SetNotBefore(time.Now().UTC()).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DNSJobFailed counts a failed attempt and schedules the retry.
func (s *SQLite) DNSJobFailed(ctx context.Context, id, lastErr string, retryAt time.Time) error {
	n, err := s.client.DNSJob.Update().Where(dnsjob.ID(id)).AddAttempts(1).
		SetLastError(lastErr).SetNotBefore(retryAt.UTC()).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DNSJobs lists all jobs.
func (s *SQLite) DNSJobs(ctx context.Context) ([]DNSJob, error) {
	rows, err := s.client.DNSJob.Query().
		Order(ent.Asc(dnsjob.FieldNotBefore), ent.Asc(dnsjob.FieldCreated), ent.Asc(dnsjob.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DNSJob, len(rows))
	for i, r := range rows {
		out[i] = fromDNSJob(r)
	}
	return out, nil
}

// DNSFindingUpsert stores f by its key and reopens a resolved finding.
func (s *SQLite) DNSFindingUpsert(ctx context.Context, f DNSFinding) (DNSFinding, error) {
	var out DNSFinding
	err := s.tx(ctx, func(tx *ent.Tx) error {
		seen := f.LastSeen.UTC()
		r, err := tx.DNSFinding.Query().Where(dnsfinding.Zone(f.Zone), dnsfinding.Name(f.Name),
			dnsfinding.Type(f.Type), dnsfinding.Value(f.Value), dnsfinding.Kind(f.Kind)).Only(ctx)
		switch {
		case err == nil:
			r, err = r.Update().SetLastSeen(seen).SetDetail(f.Detail).SetHostID(f.HostID).ClearResolvedAt().Save(ctx)
			if err != nil {
				return err
			}
		case ent.IsNotFound(err):
			id, e := newID()
			if e != nil {
				return e
			}
			first := seen
			if !f.FirstSeen.IsZero() {
				first = f.FirstSeen.UTC()
			}
			r, err = tx.DNSFinding.Create().SetID("dns-finding=" + id).SetZone(f.Zone).SetName(f.Name).
				SetType(f.Type).SetValue(f.Value).SetKind(f.Kind).SetDetail(f.Detail).SetHostID(f.HostID).
				SetFirstSeen(first).SetLastSeen(seen).Save(ctx)
			if err != nil {
				return err
			}
		default:
			return err
		}
		out = fromDNSFinding(r)
		return nil
	})
	return out, err
}

// DNSFindingsResolveExcept resolves the zone's open findings not in keep.
func (s *SQLite) DNSFindingsResolveExcept(ctx context.Context, zone string, keep []string, at time.Time) error {
	ps := []predicate.DNSFinding{dnsfinding.Zone(zone), dnsfinding.ResolvedAtIsNil()}
	if len(keep) > 0 {
		ps = append(ps, dnsfinding.IDNotIn(keep...))
	}
	return s.client.DNSFinding.Update().Where(ps...).SetResolvedAt(at.UTC()).Exec(ctx)
}

// DNSFindingsResolveZonesExcept resolves open findings of zones not in zones (zone "" is never touched).
func (s *SQLite) DNSFindingsResolveZonesExcept(ctx context.Context, zones []string, at time.Time) error {
	ps := []predicate.DNSFinding{dnsfinding.ZoneNEQ(""), dnsfinding.ResolvedAtIsNil()}
	if len(zones) > 0 {
		ps = append(ps, dnsfinding.ZoneNotIn(zones...))
	}
	return s.client.DNSFinding.Update().Where(ps...).SetResolvedAt(at.UTC()).Exec(ctx)
}

// DNSFindingResolve resolves one finding; an unknown id is not an error.
func (s *SQLite) DNSFindingResolve(ctx context.Context, id string, at time.Time) error {
	return s.client.DNSFinding.Update().Where(dnsfinding.ID(id), dnsfinding.ResolvedAtIsNil()).SetResolvedAt(at.UTC()).Exec(ctx)
}

// dnsFindingPreds is the filter of q without its cursor.
func dnsFindingPreds(q DNSFindingQuery) []predicate.DNSFinding {
	var ps []predicate.DNSFinding
	if q.Kind != "" {
		ps = append(ps, dnsfinding.Kind(q.Kind))
	}
	if q.Zone != "" {
		ps = append(ps, dnsfinding.Zone(q.Zone))
	}
	if q.HostID != "" {
		ps = append(ps, dnsfinding.HostID(q.HostID))
	}
	if q.Open {
		ps = append(ps, dnsfinding.ResolvedAtIsNil())
	}
	return ps
}

// DNSFindingsCount counts the rows the query matches, ignoring its cursor and limit.
func (s *SQLite) DNSFindingsCount(ctx context.Context, q DNSFindingQuery) (int, error) {
	return s.client.DNSFinding.Query().Where(dnsFindingPreds(q)...).Count(ctx)
}

// DNSFindings lists findings newest first.
func (s *SQLite) DNSFindings(ctx context.Context, q DNSFindingQuery) ([]DNSFinding, error) {
	if q.Limit < 1 || q.Limit > 1000 {
		return nil, fmt.Errorf("store: finding limit %d outside 1..1000", q.Limit)
	}
	ps := dnsFindingPreds(q)
	if !q.BeforeTime.IsZero() {
		bt := q.BeforeTime.UTC()
		ps = append(ps, dnsfinding.Or(dnsfinding.LastSeenLT(bt), dnsfinding.And(dnsfinding.LastSeenEQ(bt), dnsfinding.IDLT(q.BeforeID))))
	}
	rows, err := s.client.DNSFinding.Query().Where(ps...).
		Order(ent.Desc(dnsfinding.FieldLastSeen), ent.Desc(dnsfinding.FieldID)).Offset(q.Offset).Limit(q.Limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DNSFinding, len(rows))
	for i, r := range rows {
		out[i] = fromDNSFinding(r)
	}
	return out, nil
}

// DNSFindingGet returns one finding.
func (s *SQLite) DNSFindingGet(ctx context.Context, id string) (DNSFinding, error) {
	r, err := s.client.DNSFinding.Get(ctx, id)
	if ent.IsNotFound(err) {
		return DNSFinding{}, ErrNotFound
	}
	if err != nil {
		return DNSFinding{}, err
	}
	return fromDNSFinding(r), nil
}

// DNSOwnedSet replaces the zone's owned records with rs.
func (s *SQLite) DNSOwnedSet(ctx context.Context, zone string, rs []DNSOwned) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		if _, err := tx.DNSOwned.Delete().Where(dnsowned.Zone(zone)).Exec(ctx); err != nil {
			return err
		}
		seen := map[string]bool{}
		var cs []*ent.DNSOwnedCreate
		for _, r := range rs {
			id := zone + "|" + r.Name + "|" + r.Type + "|" + r.Value
			if seen[id] {
				continue
			}
			seen[id] = true
			cs = append(cs, tx.DNSOwned.Create().SetID(id).SetZone(zone).SetName(r.Name).
				SetType(r.Type).SetValue(r.Value).SetHostID(r.HostID))
		}
		return tx.DNSOwned.CreateBulk(cs...).Exec(ctx)
	})
}

// DNSOwned lists the zone's owned records.
func (s *SQLite) DNSOwned(ctx context.Context, zone string) ([]DNSOwned, error) {
	rows, err := s.client.DNSOwned.Query().Where(dnsowned.Zone(zone)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DNSOwned, len(rows))
	for i, r := range rows {
		out[i] = DNSOwned{Zone: r.Zone, Name: r.Name, Type: r.Type, Value: r.Value, HostID: r.HostID}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.Value < b.Value
	})
	return out, nil
}
