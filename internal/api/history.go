package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterHistory registers the change-history routes.
func (s *Server) RegisterHistory() {
	s.HandleFunc("GET /v1/history", s.handleHistoryList)
	s.HandleFunc("GET /v1/history/{id}", s.handleHistoryGet)
}

func historyView(e store.HistoryEntry) map[string]any {
	ips := e.IPs
	if ips == nil {
		ips = []string{}
	}
	changes := make([]map[string]any, len(e.Changes))
	for i, c := range e.Changes {
		changes[i] = map[string]any{"path": c.Path, "kind": c.Kind, "before": c.Before, "after": c.After}
	}
	var before, after any
	if len(e.Before) > 0 {
		before = e.Before
	}
	if len(e.After) > 0 {
		after = e.After
	}
	return map[string]any{
		"id": e.ID, "time": fmtTime(e.Time), "deployment_id": e.DeploymentID, "revision_id": e.RevisionID,
		"cause": e.Cause, "by": e.By, "actor": e.Actor, "via": e.Via, "entity": e.Entity, "kind": e.Kind,
		"name": e.Name, "ips": ips, "mac": e.MAC, "action": e.Action, "changes": changes,
		"before": before, "after": after, "reason": e.Reason,
	}
}

func (s *Server) handleHistoryList(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	q := store.HistoryQuery{Q: qv.Get("q"), Entity: qv.Get("entity"), DeploymentID: qv.Get("deployment"), Limit: 100}
	if v := qv.Get("by"); v != "" {
		if v != "manual" && v != "automatic" {
			s.fail(w, r, badRequest("by", "invalid_by", "by must be manual or automatic"))
			return
		}
		q.By = v
	}
	if v := qv.Get("cause"); v != "" {
		if v != "deploy" && v != "restore" && v != "reconcile" {
			s.fail(w, r, badRequest("cause", "invalid_cause", "cause must be deploy, restore or reconcile"))
			return
		}
		q.Cause = v
	}
	for _, f := range []struct {
		name string
		to   *time.Time
	}{{"since", &q.Since}, {"until", &q.Until}} {
		if v := qv.Get(f.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				s.fail(w, r, badRequest(f.name, "invalid_"+f.name, f.name+" must be an RFC 3339 time"))
				return
			}
			*f.to = t
		}
	}
	if v := qv.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			s.fail(w, r, badRequest("limit", "invalid_range", "limit must be 1..500"))
			return
		}
		q.Limit = n
	}
	if v := qv.Get("before"); v != "" {
		t, id, err := decodeDhcpCursor(v)
		if err != nil {
			s.fail(w, r, badRequest("before", "invalid_cursor", "before is not a cursor returned as next"))
			return
		}
		q.BeforeTime, q.BeforeID = t, id
	}
	rows, err := s.store.ListHistory(r.Context(), q)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	items := make([]map[string]any, len(rows))
	for i, e := range rows {
		items[i] = historyView(e)
	}
	next := ""
	if len(rows) == q.Limit {
		last := rows[len(rows)-1]
		next = encodeDhcpCursor(last.Time, last.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

func (s *Server) handleHistoryGet(w http.ResponseWriter, r *http.Request) {
	e, err := s.store.GetHistory(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, &draft.Refusal{Status: http.StatusNotFound,
			Errors: validate.Errors{{Code: "not_found", Message: "no such history entry"}}})
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, historyView(e))
}

// pruneHistory deletes the change history older than Config.HistoryDays. A
// failure is logged, never returned. A zero HistoryDays (a Config built
// without LoadConfig) prunes nothing.
func (s *Server) pruneHistory(ctx context.Context) {
	if s.cfg.HistoryDays <= 0 {
		return
	}
	n, err := s.store.PruneHistory(ctx, time.Now().AddDate(0, 0, -s.cfg.HistoryDays))
	if err != nil {
		s.log.Error("change history retention failed", "err_type", errType(err))
		return
	}
	if n > 0 {
		s.log.Info("change history pruned", "deleted", n, "retention_days", s.cfg.HistoryDays)
		return
	}
	s.log.Debug("change history pruned", "deleted", n, "retention_days", s.cfg.HistoryDays)
}
