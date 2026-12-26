package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/dhcpsub"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// The DHCP events (leg 15b-2): the helper's event stream is stored by
// dhcpsub; these routes list it, and the dhcpd-ready gate feeds the dhcpd
// block of GET /v1/drift.

// dhcpEventTypes are the event types the type filter accepts.
var dhcpEventTypes = map[string]bool{
	"dhcpack": true, "dhcprelease": true, "decline": true, "abandoned": true, "no-free-leases": true,
	"ddns-update": true, "ddns-failure": true, "dhcpd-started": true, "dhcpd-config-error": true,
	"dhcpd-died": true, "gap": true, "stream-hung": true,
}

// RegisterDhcpEvents registers the DHCP event routes.
func (s *Server) RegisterDhcpEvents() {
	s.HandleFunc("GET /v1/dhcp-events", s.handleDhcpEventsList)
	s.HandleFunc("GET /v1/dhcp-events/{id}", s.handleDhcpEventGet)
	s.HandleFunc("GET /v1/log", s.handleLog)
	s.HandleFunc("GET /v1/instance", s.handleInstance)
}

// SetEventSources sets the gate and the subscriber behind the dhcpd block and
// the event list; either may be nil (no events socket).
func (s *Server) SetEventSources(g *dhcpgate.Gate, sub *dhcpsub.Subscriber) {
	s.gateState, s.subStatus = nil, nil
	if g != nil {
		s.gateState = g.State
	}
	if sub != nil {
		s.subStatus = sub.Status
	}
}

// DhcpdEvent is the events subscriber's OnEvent for the dhcpd block: a stored
// dhcpd-started changes loaded_at, so SSE clients re-read it (leg 21), after
// the hash of the file it loaded is stored. It runs in the subscriber's
// goroutine, hence the time limit.
func (s *Server) DhcpdEvent(e dhcpevent.Event) {
	if e.Type == dhcpevent.Started {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.NoteLoadedFile(ctx)
		s.publishDhcpd()
		s.LookAgain()
	}
}

// StreamHungEvent is the events subscriber's OnEvent for a hung helper stream:
// the helper repaired it, but the hang must still be seen, so it is notified,
// once a day. Same goroutine and time limit as DhcpdEvent.
func (s *Server) StreamHungEvent(e dhcpevent.Event) {
	if e.Type != dhcpevent.StreamHung {
		return
	}
	var d struct {
		Stream string `json:"stream"`
		Last   any    `json:"last"`
		Found  any    `json:"found"`
	}
	_ = json.Unmarshal(e.Detail, &d) // unreadable: the log title
	what := "the dhcpd log"
	if d.Stream == dhcpevent.SourceDocker {
		what = "the Docker events"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.notifyDaily(ctx, s.clock(), "dhcp-stream-hung", "warning", "the helper had stopped receiving "+what+"; it reopened the stream",
		"stream-hung", map[string]any{"stream": d.Stream, "last": d.Last, "found": d.Found})
}

// GateChanged is the gate's OnChange: it publishes the gate state to the GUI
// stream and tells it to re-read the drift view. It runs under the gate's
// operation lock and so calls no gate operation. An opening gate also asks
// mooring-leases to read.
func (s *Server) GateChanged(st dhcpgate.State) {
	s.LifecycleGate(st)
	if s.dns != nil {
		s.dns.GateChanged(st.Open)
	}
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "dhcpd-gate", Data: map[string]any{
			"open": st.Open, "reason": string(st.Reason), "since": fmtTime(st.Since)}})
	}
	s.publishDhcpd()
	if st.Open {
		s.nudgeLeases("gate-open")
	}
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// gate is the gate's state; without an events socket it is closed,
// events-unavailable.
func (s *Server) gate() dhcpgate.State {
	if s.gateState == nil {
		return dhcpgate.State{Reason: dhcpgate.EventsUnavailable}
	}
	return s.gateState()
}

func (s *Server) subscriberView() map[string]any {
	if s.subStatus == nil {
		return map[string]any{"connected": false, "since": "", "last_event_at": "", "last_error": "events socket not configured"}
	}
	st := s.subStatus()
	return map[string]any{"connected": st.Connected, "since": fmtTime(st.Since), "last_event_at": fmtTime(st.LastEventAt), "last_error": st.LastError}
}

func dhcpEventView(e store.DhcpEvent) map[string]any {
	detail := e.Detail
	if len(detail) == 0 {
		detail = json.RawMessage("{}")
	}
	return map[string]any{
		"seq": e.Seq, "id": e.ID, "type": e.Type, "time": fmtTime(e.Time), "source": e.Source,
		"ip": e.IP, "mac": e.MAC, "name": e.Name, "line": e.Line, "detail": detail, "received_at": fmtTime(e.ReceivedAt),
	}
}

func (s *Server) handleDhcpEventsList(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	q := store.DhcpEventQuery{IP: qv.Get("ip"), MAC: strings.ToLower(strings.TrimSpace(qv.Get("mac"))), Limit: 100}
	for _, t := range qv["type"] {
		if !dhcpEventTypes[t] {
			s.fail(w, r, badRequest("type", "invalid_type", "type is not a known DHCP event type"))
			return
		}
		q.Types = append(q.Types, t)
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
		if err != nil || n < 1 || n > 1000 {
			s.fail(w, r, badRequest("limit", "invalid_range", "limit must be 1..1000"))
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
	rows, err := s.store.DhcpEvents(r.Context(), q)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	items := make([]map[string]any, len(rows))
	for i, e := range rows {
		items[i] = dhcpEventView(e)
	}
	next := ""
	if len(rows) == q.Limit {
		last := rows[len(rows)-1]
		next = encodeDhcpCursor(last.Time, last.ID)
	}
	total, err := s.store.DhcpEventsCount(r.Context(), q)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next, "page": cursorPage(total, next, q.Offset, q.Limit), "subscriber": s.subscriberView()})
}

func encodeDhcpCursor(t time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeDhcpCursor(c string) (time.Time, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", err
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok || id == "" {
		return time.Time{}, "", errors.New("cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, id, err
}

func (s *Server) handleDhcpEventGet(w http.ResponseWriter, r *http.Request) {
	e, err := s.store.DhcpEventGet(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dhcpEventView(e))
}

// pruneDhcpEvents deletes the DHCP events older than before. A failure is
// logged, never returned: retention must not fail the request that triggers it.
func (s *Server) pruneDhcpEvents(ctx context.Context, before time.Time) {
	days := s.Mooring().LeaseHistoryDays
	n, err := s.store.DhcpEventsPrune(ctx, before)
	if err != nil {
		s.log.Error("dhcp events retention failed", "err_type", errType(err))
		return
	}
	if n > 0 {
		s.log.Info("dhcp events pruned", "deleted", n, "retention_days", days)
		return
	}
	s.log.Debug("dhcp events pruned", "deleted", n, "retention_days", days)
}

// dhcpdStarted is the latest stored dhcpd-started event at or after the
// container's StartedAt; false if there is none.
func (s *Server) dhcpdStarted(ctx context.Context, st *helperproto.TargetStatus) (store.DhcpEvent, bool) {
	if st == nil {
		return store.DhcpEvent{}, false
	}
	started, err := time.Parse(time.RFC3339Nano, st.StartedAt)
	if err != nil {
		return store.DhcpEvent{}, false
	}
	e, ok, err := s.store.DhcpEventLatest(ctx, "dhcpd-started", started)
	if err != nil {
		s.log.Error("dhcpd loaded_at not read", "err_type", errType(err))
		return store.DhcpEvent{}, false
	}
	return e, ok
}
