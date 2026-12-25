package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterHistory registers the change-history routes.
func (s *Server) RegisterHistory() {
	s.HandleFunc("GET /v1/history", s.handleHistoryList)
	s.HandleFunc("GET /v1/history/{id}", s.handleHistoryGet)
	s.HandleFunc("POST /v1/history/{id}/restore", s.handleHistoryRestore)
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
		if v != "deploy" && v != "restore" && v != "reconcile" && v != "dns" && v != "lifecycle" && v != "settings" {
			s.fail(w, r, badRequest("cause", "invalid_cause", "cause must be deploy, restore, reconcile, dns, lifecycle or settings"))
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
	offset, err := parseCursorOffset(r, "before")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q.Offset = offset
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
	total, err := s.store.HistoryCount(r.Context(), q)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	gs, err := s.store.HistoryGaps(r.Context(), 50)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	gaps := make([]map[string]any, len(gs))
	for i, g := range gs {
		gaps[i] = historyGapView(g)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next, "page": cursorPage(total, next, q.Offset, q.Limit),
		"gaps": gaps, "backfilling": s.historyBackfilling.Load()})
}

func historyGapView(g store.HistoryGap) map[string]any {
	return map[string]any{"id": g.ID, "time": fmtTime(g.Time), "kind": g.Kind,
		"deployment_id": g.DeploymentID, "revision_id": g.RevisionID, "detail": g.Detail}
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

// pruneHistory deletes the change history older than the history_days setting. A
// failure is logged, never returned. A zero history_days prunes nothing.
func (s *Server) pruneHistory(ctx context.Context) {
	days := s.Mooring().HistoryDays
	if days <= 0 {
		return
	}
	n, err := s.store.PruneHistory(ctx, time.Now().AddDate(0, 0, -days))
	if err != nil {
		s.log.Error("change history retention failed", "err_type", errType(err))
		return
	}
	if n > 0 {
		s.log.Info("change history pruned", "deleted", n, "retention_days", days)
		return
	}
	s.log.Debug("change history pruned", "deleted", n, "retention_days", days)
}

// restoreWritable lists the fields of a reservation a restore may send back (comments are read-only on reservation writes, so a restore never carries them; the answer lists them in not_restored, leg 21).
var restoreWritable = []string{"name", "hardware", "client_id", "ddns_hostname", "fixed_addresses", "options", "statements", "parent"}

// snapshotComments decodes a host snapshot's comments; nil when absent or not a list.
func snapshotComments(v json.RawMessage) []string {
	var cs []string
	if json.Unmarshal(v, &cs) != nil {
		return nil
	}
	return cs
}

func restoreRefusal(status int, code, msg string) *draft.Refusal {
	return &draft.Refusal{Status: status, Errors: validate.Errors{{Code: code, Message: msg}}}
}

// bufWriter buffers an answer so the restore can adjust it.
type bufWriter struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (b *bufWriter) Header() http.Header { return b.h }
func (b *bufWriter) WriteHeader(c int) {
	if b.code == 0 {
		b.code = c
	}
}
func (b *bufWriter) Write(p []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	return b.buf.Write(p)
}

// handleHistoryRestore restores a deleted or changed reservation from the
// history as an ordinary draft write: it builds the body of POST (deleted) or
// PATCH (changed) /v1/reservations and delegates to that route.
func (s *Server) handleHistoryRestore(w http.ResponseWriter, r *http.Request) {
	e, err := s.store.GetHistory(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, restoreRefusal(http.StatusNotFound, "not_found", "no such history entry"))
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	if e.Kind != "host" || e.Action == "created" {
		s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", "only a deleted or changed reservation can be restored"))
		return
	}
	var before map[string]json.RawMessage
	if len(e.Before) == 0 || json.Unmarshal(e.Before, &before) != nil || before == nil {
		s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", "the entry holds no earlier values"))
		return
	}
	if bytes.Contains(e.Before, []byte(model.Redacted)) {
		s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", "the reservation holds a masked value that a restore cannot write back"))
		return
	}
	badParent := func() bool {
		pv, ok := before["parent"]
		if !ok {
			return false
		}
		_, errs := parseParent(pv)
		return len(errs) > 0
	}
	const blockMsg = "the reservation was in a block a restore cannot name; move it by hand"
	d, err := s.store.Draft(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	head, _, err := s.pipeline.Revision(r.Context(), d.HeadID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	var (
		method, path string
		out          = map[string]json.RawMessage{}
		newID        bool
		notRestored  bool
	)
	if e.Action == "deleted" {
		method, path = http.MethodPost, "/v1/reservations"
		if o, ok := before["other"]; ok && string(o) != "null" && string(o) != "[]" {
			s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", "the reservation holds statements Mooring cannot write back"))
			return
		}
		if badParent() {
			s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", blockMsg))
			return
		}
		for _, k := range restoreWritable {
			if v, ok := before[k]; ok {
				out[k] = v
			}
		}
		if _, has := before["comments"]; has && len(snapshotComments(before["comments"])) > 0 {
			notRestored = true
		}
		if v, ok := before["id"]; ok {
			var id string
			if json.Unmarshal(v, &id) == nil && model.IDTaken(head, id) {
				newID = true
			} else {
				out["id"] = v
			}
		}
	} else {
		method, path = http.MethodPatch, "/v1/reservations/"+e.Entity
		var cur map[string]json.RawMessage
		if v, err := hostResource(e.Entity)(head); err != nil {
			s.fail(w, r, err)
			return
		} else if b, err := json.Marshal(v); err != nil || json.Unmarshal(b, &cur) != nil {
			s.fail(w, r, errors.New("restore: encode current host"))
			return
		}
		if _, ok := cur["name"]; !ok {
			s.fail(w, r, restoreRefusal(http.StatusConflict, "entity_gone", "the reservation no longer exists; restore its deletion entry instead"))
			return
		}
		for _, k := range restoreWritable {
			bv, ok := before[k]
			if ok && !jsonEqual(bv, cur[k]) {
				out[k] = bv
			}
		}
		if _, ok := out["parent"]; ok && badParent() {
			s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", blockMsg))
			return
		}
		_, has := before["comments"]
		commentsDiffer := has && !slices.Equal(snapshotComments(before["comments"]), snapshotComments(cur["comments"]))
		if len(out) == 0 {
			msg := "the reservation already has these values"
			if commentsDiffer {
				msg = "only the comments differ, and a restore does not bring comments back; edit them under Comments"
			}
			s.fail(w, r, restoreRefusal(http.StatusUnprocessableEntity, "restore_unsupported", msg))
			return
		}
		if commentsDiffer {
			notRestored = true
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var rt *writeRoute
	for i := range writeRoutes {
		if writeRoutes[i].method == method && (writeRoutes[i].pattern == "/v1/reservations" || writeRoutes[i].pattern == "/v1/reservations/{id}") &&
			(method == http.MethodPost) == (writeRoutes[i].pattern == "/v1/reservations") {
			rt = &writeRoutes[i]
		}
	}
	if rt == nil {
		s.fail(w, r, errors.New("restore: no reservation write route"))
		return
	}
	r2 := r.Clone(r.Context())
	r2.Method = method
	u := *r.URL
	u.Path, u.RawPath = path, ""
	r2.URL = &u
	r2.SetPathValue("id", e.Entity)
	r2.Body = io.NopCloser(bytes.NewReader(b))
	r2.ContentLength = int64(len(b))
	r2.Header = r.Header.Clone()
	r2.Header.Set("Content-Type", "application/json")
	bw := &bufWriter{h: http.Header{}}
	s.writeHandler(*rt)(bw, r2)
	if bw.code == 0 {
		bw.code = http.StatusOK
	}
	body := bw.buf.Bytes()
	if (newID || notRestored) && bw.code/100 == 2 {
		var m map[string]any
		if json.Unmarshal(body, &m) == nil {
			if newID {
				m["new_id"] = true
			}
			if notRestored {
				m["not_restored"] = []string{"comments"}
			}
			if nb, err := json.Marshal(m); err == nil {
				body = nb
				bw.h.Del("Content-Length")
			}
		}
	}
	for k, v := range bw.h {
		w.Header()[k] = v
	}
	w.WriteHeader(bw.code)
	_, _ = w.Write(body)
}

// jsonEqual compares two JSON values by meaning; a missing value is null.
func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if len(a) > 0 && json.Unmarshal(a, &x) != nil {
		return false
	}
	if len(b) > 0 && json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}
