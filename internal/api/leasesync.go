package api

import (
	"encoding/json"
	"net/netip"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/leases"
	"github.com/oraclepython/mooring/internal/store"
)

// snapshotCounts is what one snapshot changed in the leases table.
type snapshotCounts struct {
	Added  int `json:"added"`
	Kept   int `json:"kept"`
	Ended  int `json:"ended"`
	Pruned int `json:"pruned"`
}

// leaseActive: the file's lease is active at readAt.
func leaseActive(l leases.Lease, readAt time.Time) bool {
	if l.State() != "active" {
		return false
	}
	end, never, ok := l.Ends()
	return never || (ok && end.After(readAt))
}

// leaseClientKey is the client key of a file lease.
func leaseClientKey(l leases.Lease) string {
	if u := l.UID(); u != "" {
		return "uid:" + u
	}
	if hw := l.Hardware(); hw != "" {
		typ, mac, _ := cutSpace(hw)
		return "hw:" + typ + ":" + mac
	}
	return "addr:" + l.Address.String()
}

func cutSpace(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// rowLease is the statements of a stored row, as a lease.
func rowLease(r store.LeaseRow) leases.Lease {
	l := leases.Lease{}
	_ = json.Unmarshal(r.Statements, &l.Statements)
	if a, err := netip.ParseAddr(r.Address); err == nil {
		l.Address = a
	}
	return l
}

// sameClient: the stored row and the file lease are the same client on the
// same address: the same non-empty uid or hardware (a lease with neither is
// keyed by its address, so two such match).
func sameClient(prev leases.Lease, file leases.Lease) bool {
	if prev.Address != file.Address {
		return false
	}
	pu, pw := prev.UID(), prev.Hardware()
	if pu == "" && pw == "" {
		return file.UID() == "" && file.Hardware() == ""
	}
	return (pu != "" && pu == file.UID()) || (pw != "" && pw == file.Hardware())
}

func timePtr(t time.Time, ok bool) *time.Time {
	if !ok {
		return nil
	}
	return &t
}

func rowOf(id string, first, now time.Time, l leases.Lease, subnetOf func(netip.Addr) string) store.LeaseRow {
	st, sok := l.Starts()
	cl, cok := l.Cltt()
	end, never, eok := l.Ends()
	b, _ := json.Marshal(l.Statements)
	return store.LeaseRow{ID: id, Address: l.Address.String(), ClientKey: leaseClientKey(l), SubnetID: subnetOf(l.Address),
		Statements: b, Starts: timePtr(st, sok), Ends: timePtr(end, eok && !never), Cltt: timePtr(cl, cok),
		FirstSeen: first, LastSeen: now}
}

// planSnapshot compares the leases table (prev) with the leases of a read
// of the file at readAt and returns the new table, the rows that ended and
// the counts. Pure.
func planSnapshot(now, readAt time.Time, prev []store.LeaseRow, file []leases.Lease, subnetOf func(netip.Addr) string) (current, ended []store.LeaseRow, counts snapshotCounts) {
	byAddr := map[netip.Addr]leases.Lease{}
	for _, l := range file {
		byAddr[l.Address] = l
	}
	matched := map[netip.Addr]bool{}
	for _, p := range prev {
		pl := rowLease(p)
		f, in := byAddr[pl.Address]
		if in && sameClient(pl, f) && leaseActive(f, readAt) {
			current = append(current, rowOf(p.ID, p.FirstSeen, now, f, subnetOf))
			matched[f.Address] = true
			counts.Kept++
			continue
		}
		p.EndedAt = &now
		switch {
		case !in:
			p.EndState = "gone"
		case !sameClient(pl, f):
			p.EndState = "replaced"
		case f.State() == "active":
			p.EndState = "expired"
		case f.State() == "":
			p.EndState = "unknown"
		default:
			p.EndState = f.State()
		}
		ended = append(ended, p)
		counts.Ended++
	}
	for _, l := range file {
		if matched[l.Address] || !leaseActive(l, readAt) {
			continue
		}
		current = append(current, rowOf(model.NewLeaseID(), now, now, l, subnetOf))
		counts.Added++
	}
	return current, ended, counts
}

// planSnapshotT is planSnapshot, except that a truncated snapshot changes no
// lease.
func planSnapshotT(now, readAt time.Time, prev []store.LeaseRow, file []leases.Lease, subnetOf func(netip.Addr) string, truncated bool) ([]store.LeaseRow, []store.LeaseRow, snapshotCounts) {
	if truncated {
		return prev, nil, snapshotCounts{Kept: len(prev)}
	}
	return planSnapshot(now, readAt, prev, file, subnetOf)
}
