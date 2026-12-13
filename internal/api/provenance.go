package api

import (
	"context"

	"github.com/oraclepython/mooring/internal/store"
)

// lastChangeView is the provenance of an entity (design G10): its newest history entry
// as {revision, cause, at}, or nil when it has none (never applied, or pruned).
func lastChangeView(e store.HistoryEntry) map[string]any {
	return map[string]any{"revision": e.RevisionID, "cause": e.Cause, "at": fmtTime(e.Time)}
}

// lastChanges maps each of ids to its last-change view; ids without history are absent.
// A missing store or a failed read gives an empty map: provenance never fails a read.
func (s *Server) lastChanges(ctx context.Context, ids []string) map[string]any {
	out := map[string]any{}
	if s.store == nil || len(ids) == 0 {
		return out
	}
	es, err := s.store.LatestHistory(ctx, ids)
	if err != nil {
		s.log.Warn("last change unavailable", "err_type", errType(err))
		return out
	}
	for id, e := range es {
		out[id] = lastChangeView(e)
	}
	return out
}

// withLastChange sets v["last_change"] to the view of entity id, or nil.
func (s *Server) withLastChange(ctx context.Context, v map[string]any, id string) {
	if lc, ok := s.lastChanges(ctx, []string{id})[id]; ok {
		v["last_change"] = lc
		return
	}
	v["last_change"] = nil
}
