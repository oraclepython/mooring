package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/oraclepython/mooring/internal/store"
)

// Notifications API (leg 15e): list with paging, mark one or all read.

func notificationView(n store.Notification) map[string]any {
	var detail any
	if len(n.Detail) > 0 {
		detail = json.RawMessage(n.Detail)
	}
	return map[string]any{"id": n.ID, "type": n.Type, "severity": n.Severity, "title": n.Title,
		"entity": n.Entity, "detail": detail, "time": fmtTime(n.Time), "read_at": optTime(n.ReadAt)}
}

func (s *Server) handleNotificationsList(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	limit, ok := s.parseLimit(w, r)
	if !ok {
		return
	}
	switch qv.Get("unread") {
	case "", "0", "false", "1", "true":
	default:
		s.fail(w, r, badRequest("unread", "invalid_value", "unread must be 1, true, 0 or false"))
		return
	}
	q := store.NotificationQuery{Unread: qv.Get("unread") == "1" || qv.Get("unread") == "true",
		Type: qv.Get("type"), Limit: limit, After: qv.Get("next")}
	if q.After != "" && !store.ValidNotificationCursor(q.After) {
		s.fail(w, r, badRequest("next", "invalid_cursor", "next is not a cursor returned as next"))
		return
	}
	offset, err := parseCursorOffset(r, "next")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q.Offset = offset
	rows, next, unread, err := s.store.Notifications(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]map[string]any, len(rows))
	for i, n := range rows {
		items[i] = notificationView(n)
	}
	total, err := s.store.NotificationsCount(r.Context(), q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next, "unread": unread, "page": cursorPage(total, next, q.Offset, q.Limit)})
}

func (s *Server) handleNotificationRead(w http.ResponseWriter, r *http.Request) {
	err := s.store.NotificationRead(r.Context(), r.PathValue("id"), s.clock())
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, dnsProblem(http.StatusNotFound, "not_found", "no such notification"))
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleNotificationsReadAll(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.NotificationReadAll(r.Context(), s.clock())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marked": n})
}
