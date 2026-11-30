package api

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// Unauthenticated requests are not audited one row each: a flood of them
// must not grow the database without bound. They are counted in memory and
// written as one aggregate row per flush (once a minute in RunAudit and once
// on shutdown).
const (
	// AuditAggregateMethod is the method of an aggregate row.
	AuditAggregateMethod = "*"
	// AuditAggregatePath is the path of an aggregate row.
	AuditAggregatePath = "unauthenticated"
	// auditFlushEvery is the interval of the aggregate flush.
	auditFlushEvery = time.Minute
	// auditPruneEvery is the interval of the retention sweep.
	auditPruneEvery = 24 * time.Hour
	// auditOpTimeout bounds each flush and prune: they outlive a stop
	// (context.WithoutCancel) but a stuck database cannot hold it.
	auditOpTimeout = 5 * time.Second
	// maxRemotes caps the distinct remote addresses kept in memory per
	// window; further new remotes are counted one each (an upper bound).
	maxRemotes = 4096
)

// unauthAgg is the window of unauthenticated requests not yet written.
type unauthAgg struct {
	mu      sync.Mutex
	first   time.Time
	count   int
	remotes map[string]struct{}
	over    int
}

// noteUnauthenticated counts r in the current window. It writes nothing.
func (s *Server) noteUnauthenticated(r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a := &s.unauth
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.count == 0 {
		a.first = time.Now()
		a.remotes = map[string]struct{}{}
		a.over = 0
	}
	a.count++
	if _, seen := a.remotes[host]; !seen {
		if len(a.remotes) < maxRemotes {
			a.remotes[host] = struct{}{}
		} else {
			a.over++
		}
	}
}

// boundedAudit is the context of one flush or prune: not cancelled with
// ctx, ended after auditOpTimeout.
func boundedAudit(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), auditOpTimeout)
}

// FlushAudit writes the aggregate row of the unauthenticated requests
// counted since the last flush, if any, and logs it once, within
// auditOpTimeout even when ctx has ended. A write failure is counted and
// logged like any audit failure, and the window is dropped.
func (s *Server) FlushAudit(ctx context.Context) {
	a := &s.unauth
	a.mu.Lock()
	count, remotes, first := a.count, len(a.remotes)+a.over, a.first
	a.count, a.remotes, a.over = 0, nil, 0
	a.mu.Unlock()
	if count == 0 {
		return
	}
	e := store.AuditEntry{Time: first.UTC(), Method: AuditAggregateMethod, Path: AuditAggregatePath,
		Status: http.StatusUnauthorized, Count: count, Remotes: remotes}
	ctx, cancel := boundedAudit(ctx)
	defer cancel()
	if err := s.store.Audit(ctx, e); err != nil {
		s.auditFailures.Add(1)
		s.log.Error("audit failed", "path", AuditAggregatePath, "err_type", errType(err))
		return
	}
	s.log.Warn("unauthenticated requests refused", "count", count, "remotes", remotes)
}

// RunAudit runs the audit housekeeping until ctx ends: it flushes the
// unauthenticated aggregate every minute and once more on return, and, when
// retentionDays > 0, deletes audit rows older than that many days at start
// and then daily (within auditOpTimeout, a failure logged; the store
// deletes in batches). Nothing but audit rows is ever deleted.
func (s *Server) RunAudit(ctx context.Context, retentionDays int) {
	prune := func() {
		if retentionDays <= 0 {
			return
		}
		cut := time.Now().AddDate(0, 0, -retentionDays)
		pctx, cancel := boundedAudit(ctx)
		defer cancel()
		n, err := s.store.AuditPrune(pctx, cut)
		if err != nil {
			s.log.Error("audit retention failed", "err_type", errType(err))
			return
		}
		if n > 0 {
			s.log.Info("audit rows pruned", "deleted", n, "retention_days", retentionDays)
		}
	}
	prune()
	flush := time.NewTicker(auditFlushEvery)
	defer flush.Stop()
	sweep := time.NewTicker(auditPruneEvery)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			s.FlushAudit(ctx)
			return
		case <-flush.C:
			s.FlushAudit(ctx)
		case <-sweep.C:
			prune()
		}
	}
}
