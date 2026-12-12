package api

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
)

// Host lifecycle read API (leg 15e): the list with counts and the read-only
// lifecycle field of a reservation.

// RegisterLifecycle registers the lifecycle list and the notifications routes.
func (s *Server) RegisterLifecycle() {
	s.HandleFunc("GET /v1/lifecycle", s.handleLifecycleList)
	s.HandleFunc("GET /v1/notifications", s.handleNotificationsList)
	s.HandleFunc("POST /v1/notifications/read", s.handleNotificationsReadAll)
	s.HandleFunc("POST /v1/notifications/{id}/read", s.handleNotificationRead)
}

var lifecycleStates = []string{lifecycle.Active, lifecycle.Stale, lifecycle.NotTracked, lifecycle.NeverSeen}

func optTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return fmtTime(*t)
}

// lifecycleView is the lifecycle part of a row (the reservation field).
func lifecycleView(r LifecycleRow, watchID string, deleteEnabled bool) map[string]any {
	staleAt := r.Status.StaleAt
	if r.Status.State == lifecycle.Stale && r.StaleMarked != nil {
		staleAt = r.StaleMarked
	}
	var deleteAt *time.Time
	if deleteEnabled {
		deleteAt = r.Status.DeleteAt
	}
	var wid any
	if watchID != "" {
		wid = watchID
	}
	var lastMAC any
	if r.Host.LastMAC != "" {
		lastMAC = r.Host.LastMAC
	}
	return map[string]any{"tracked": r.Host.Tracked, "last_seen": optTime(r.Host.LastSeen), "last_mac": lastMAC,
		"state": r.Status.State, "stale_at": optTime(staleAt), "delete_at": optTime(deleteAt), "watch_id": wid}
}

// lifecycleViews evaluates every applied reservation: its rows, the tracking
// watch ids (by host id) and whether deletion is on.
func (s *Server) lifecycleViews(r *http.Request) ([]LifecycleRow, map[string]string, bool, error) {
	ctx := r.Context()
	rows, err := s.lifecycleRows(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	ws, err := s.store.WatchList(ctx, store.WatchQuery{Type: "dhcpack", TargetKind: "host"})
	if err != nil {
		return nil, nil, false, err
	}
	wid := make(map[string]string, len(ws))
	for _, w := range ws {
		wid[w.Target] = w.ID
	}
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	return rows, wid, set.DeleteEnabled, nil
}

// hostLifecycle is the lifecycle field of reservation id; nil when the
// applied model has no such host (a draft-only host).
func (s *Server) hostLifecycle(r *http.Request, id string) (any, error) {
	if s.store == nil {
		return nil, nil
	}
	rows, wid, del, err := s.lifecycleViews(r)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Host.ID == id {
			return lifecycleView(row, wid[id], del), nil
		}
	}
	return nil, nil
}

func (s *Server) handleLifecycleList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	qv := r.URL.Query()
	state, q, sortBy := qv.Get("state"), strings.ToLower(qv.Get("q")), qv.Get("sort")
	if state != "" && !slices.Contains(lifecycleStates, state) {
		s.fail(w, r, badRequest("state", "invalid_state", "state must be active, stale, not_tracked or never_seen"))
		return
	}
	if sortBy == "" {
		sortBy = "name"
	}
	if !slices.Contains([]string{"name", "last_seen", "delete_at"}, sortBy) {
		s.fail(w, r, badRequest("sort", "invalid_sort", "sort must be name, last_seen or delete_at"))
		return
	}
	rows, wid, del, err := s.lifecycleViews(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	counts := map[string]int{}
	for _, st := range lifecycleStates {
		counts[st] = 0
	}
	var keep []LifecycleRow
	for _, row := range rows {
		h := row.Host
		if q != "" && !strings.Contains(strings.ToLower(h.Name), q) && !strings.Contains(strings.ToLower(h.MAC), q) &&
			!slices.ContainsFunc(h.IPs, func(ip string) bool { return strings.Contains(strings.ToLower(ip), q) }) {
			continue
		}
		counts[row.Status.State]++
		if state == "" || row.Status.State == state {
			keep = append(keep, row)
		}
	}
	// Ascending, nulls last; ties by name, then id.
	byTime := func(a, b *time.Time) int {
		switch {
		case a == nil && b == nil:
			return 0
		case a == nil:
			return 1
		case b == nil:
			return -1
		}
		return a.Compare(*b)
	}
	slices.SortFunc(keep, func(a, b LifecycleRow) int {
		var c int
		switch sortBy {
		case "last_seen":
			c = byTime(a.Host.LastSeen, b.Host.LastSeen)
		case "delete_at":
			da, db := a.Status.DeleteAt, b.Status.DeleteAt
			if !del {
				da, db = nil, nil
			}
			c = byTime(da, db)
		}
		return cmp.Or(c, strings.Compare(a.Host.Name, b.Host.Name), strings.Compare(a.Host.ID, b.Host.ID))
	})
	items := make([]map[string]any, len(keep))
	for i, row := range keep {
		v := lifecycleView(row, wid[row.Host.ID], del)
		ips := row.Host.IPs
		if ips == nil {
			ips = []string{}
		}
		v["id"], v["name"], v["ips"], v["mac"] = row.Host.ID, row.Host.Name, ips, row.Host.MAC
		items[i] = v
	}
	items, page := applyPage(items, pg)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "counts": counts, "page": page})
}

// parseLimit reads limit (1..1000); ok is false after answering 400.
func (s *Server) parseLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return 100, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 1000 {
		s.fail(w, r, badRequest("limit", "invalid_range", "limit must be 1..1000"))
		return 0, false
	}
	return n, true
}
