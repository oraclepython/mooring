package store

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/lease"
	"github.com/oraclepython/mooring/internal/store/ent/leasehistory"
	"github.com/oraclepython/mooring/internal/store/ent/leasesync"
)

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func fromLease(l *ent.Lease) LeaseRow {
	return LeaseRow{ID: l.ID, Address: l.Address, ClientKey: l.ClientKey, SubnetID: l.SubnetID,
		Statements: l.Statements, Starts: l.Starts, Ends: l.Ends, Cltt: l.Cltt,
		FirstSeen: l.FirstSeen, LastSeen: l.LastSeen}
}

func fromHistory(l *ent.LeaseHistory) LeaseRow {
	return LeaseRow{ID: l.ID, Address: l.Address, ClientKey: l.ClientKey, SubnetID: l.SubnetID,
		Statements: l.Statements, Starts: l.Starts, Ends: l.Ends, Cltt: l.Cltt,
		FirstSeen: l.FirstSeen, LastSeen: l.LastSeen, EndedAt: &l.EndedAt, EndState: l.EndState}
}

// addrLess orders dotted IPv4 strings numerically; anything unparsable sorts
// after, by text.
func addrLess(a, b LeaseRow) int {
	pa, ea := netip.ParseAddr(a.Address)
	pb, eb := netip.ParseAddr(b.Address)
	switch {
	case ea == nil && eb == nil:
		if c := pa.Compare(pb); c != 0 {
			return c
		}
	case ea == nil:
		return -1
	case eb == nil:
		return 1
	}
	if c := compareStr(a.Address, b.Address); c != 0 {
		return c
	}
	return compareStr(a.ID, b.ID)
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// LeasesApply replaces the leases, appends the ended bindings to the history,
// records sync and prunes old history, in one transaction.
func (s *SQLite) LeasesApply(ctx context.Context, sync LeaseSync, current, ended []LeaseRow, pruneBefore time.Time) (int, error) {
	pruned := 0
	err := s.tx(ctx, func(tx *ent.Tx) error {
		if _, err := tx.Lease.Delete().Exec(ctx); err != nil {
			return err
		}
		if len(current) > 0 {
			bulk := make([]*ent.LeaseCreate, len(current))
			for i, r := range current {
				bulk[i] = tx.Lease.Create().SetID(r.ID).SetAddress(r.Address).SetClientKey(r.ClientKey).
					SetSubnetID(r.SubnetID).SetStatements(nonNil(r.Statements)).
					SetNillableStarts(utcPtr(r.Starts)).SetNillableEnds(utcPtr(r.Ends)).SetNillableCltt(utcPtr(r.Cltt)).
					SetFirstSeen(r.FirstSeen.UTC()).SetLastSeen(r.LastSeen.UTC())
			}
			if err := tx.Lease.CreateBulk(bulk...).Exec(ctx); err != nil {
				return err
			}
		}
		for _, r := range ended {
			var at time.Time
			if r.EndedAt != nil {
				at = r.EndedAt.UTC()
			}
			if err := tx.LeaseHistory.Create().SetID(r.ID).SetAddress(r.Address).SetClientKey(r.ClientKey).
				SetSubnetID(r.SubnetID).SetStatements(nonNil(r.Statements)).
				SetNillableStarts(utcPtr(r.Starts)).SetNillableEnds(utcPtr(r.Ends)).SetNillableCltt(utcPtr(r.Cltt)).
				SetFirstSeen(r.FirstSeen.UTC()).SetLastSeen(r.LastSeen.UTC()).
				SetEndedAt(at).SetEndState(r.EndState).Exec(ctx); err != nil {
				return err
			}
		}
		if err := tx.LeaseSync.Create().SetAt(sync.At.UTC()).SetReadAt(sync.ReadAt.UTC()).SetInode(sync.Inode).
			SetSize(sync.Size).SetMtime(sync.MTime.UTC()).SetNillableDhcpdStartedAt(utcPtr(sync.DhcpdStartedAt)).
			SetAuthoringByteOrder(sync.AuthoringByteOrder).SetServerDuid(sync.ServerDUID).SetCounts(nonNil(sync.Counts)).
			SetFindings(nonNil(sync.Findings)).Exec(ctx); err != nil {
			return err
		}
		if !pruneBefore.IsZero() {
			n, err := tx.LeaseHistory.Delete().Where(leasehistory.EndedAtLT(pruneBefore.UTC())).Exec(ctx)
			if err != nil {
				return err
			}
			pruned = n
			if err := pruneSyncs(ctx, tx, pruneBefore); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return pruned, nil
}

// Leases lists the current leases ordered by numeric address.
func (s *SQLite) Leases(ctx context.Context, subnetID string) ([]LeaseRow, error) {
	q := s.client.Lease.Query()
	if subnetID != "" {
		q = q.Where(lease.SubnetID(subnetID))
	}
	ls, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LeaseRow, len(ls))
	for i, l := range ls {
		out[i] = fromLease(l)
	}
	slices.SortFunc(out, addrLess)
	return out, nil
}

// LeaseGet returns a lease from the current table or else the history.
func (s *SQLite) LeaseGet(ctx context.Context, id string) (LeaseRow, bool, error) {
	l, err := s.client.Lease.Get(ctx, id)
	if err == nil {
		return fromLease(l), false, nil
	}
	if !ent.IsNotFound(err) {
		return LeaseRow{}, false, err
	}
	h, err := s.client.LeaseHistory.Get(ctx, id)
	if ent.IsNotFound(err) {
		return LeaseRow{}, false, ErrNotFound
	}
	if err != nil {
		return LeaseRow{}, false, err
	}
	return fromHistory(h), true, nil
}

// LeaseHistory lists the ended leases since a time, newest first.
func (s *SQLite) LeaseHistory(ctx context.Context, subnetID string, since time.Time) ([]LeaseRow, error) {
	q := s.client.LeaseHistory.Query()
	if subnetID != "" {
		q = q.Where(leasehistory.SubnetID(subnetID))
	}
	if !since.IsZero() {
		q = q.Where(leasehistory.EndedAtGTE(since.UTC()))
	}
	hs, err := q.Order(ent.Desc(leasehistory.FieldEndedAt), ent.Asc(leasehistory.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LeaseRow, len(hs))
	for i, h := range hs {
		out[i] = fromHistory(h)
	}
	return out, nil
}

// LeaseSyncLatest returns the newest sync record.
func (s *SQLite) LeaseSyncLatest(ctx context.Context) (LeaseSync, bool, error) {
	r, err := s.client.LeaseSync.Query().Order(ent.Desc(leasesync.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return LeaseSync{}, false, nil
	}
	if err != nil {
		return LeaseSync{}, false, err
	}
	return LeaseSync{ID: r.ID, At: r.At, ReadAt: r.ReadAt, MTime: r.Mtime, Inode: r.Inode, Size: r.Size,
		DhcpdStartedAt: r.DhcpdStartedAt, AuthoringByteOrder: r.AuthoringByteOrder, ServerDUID: r.ServerDuid,
		Counts: r.Counts, Findings: r.Findings}, true, nil
}

// pruneSyncs deletes the lease_sync rows read before before, never the
// latest one: L-stale and the last-sync time rest on it.
func pruneSyncs(ctx context.Context, tx *ent.Tx, before time.Time) error {
	latest, err := tx.LeaseSync.Query().Order(ent.Desc(leasesync.FieldID)).FirstID(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.LeaseSync.Delete().Where(leasesync.ReadAtLT(before.UTC()), leasesync.IDNEQ(latest)).Exec(ctx)
	return err
}

// LeaseHistoryPrune deletes the history rows ended before before, and the
// lease_sync rows read before it (the latest one is kept). It returns the
// number of history rows.
func (s *SQLite) LeaseHistoryPrune(ctx context.Context, before time.Time) (int, error) {
	var n int
	err := s.tx(ctx, func(tx *ent.Tx) error {
		var err error
		if n, err = tx.LeaseHistory.Delete().Where(leasehistory.EndedAtLT(before.UTC())).Exec(ctx); err != nil {
			return err
		}
		return pruneSyncs(ctx, tx, before)
	})
	return n, err
}

// LeasesSetSubnets sets subnet_id on the named current leases.
func (s *SQLite) LeasesSetSubnets(ctx context.Context, subnetByLease map[string]string) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		for id, sub := range subnetByLease {
			if _, err := tx.Lease.Update().Where(lease.ID(id)).SetSubnetID(sub).Save(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}
