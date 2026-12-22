package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// eventsHeartbeat is the period of the stream's ": heartbeat" comment; a
// variable so tests can shorten it.
var eventsHeartbeat = 25 * time.Second

// handleEvents is GET /v1/events: a Server-Sent Events stream of the hub's
// events for the web UI. It ends when the client goes away, the hub drops
// the subscriber, its session is logged out, or the credential no longer
// authenticates at a heartbeat (expired session, deleted token); the last
// two first send `session-ended`.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeProblem(w, http.StatusServiceUnavailable, "", validate.Errors{{Code: "events_unavailable",
			Message: "the server has no event hub"}}, nil)
		return
	}
	var ended <-chan struct{} // nil for a bearer stream: a bearer is never logged out
	if a := requestAuth(r.Context()); a != nil && a.via == viaSession {
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			ch, remove := s.streams.add(sessionKey(c.Value))
			defer remove()
			ended = ch
		}
	}
	// Checked again after registering: a logout between the request's
	// authentication and the registration deletes the row first, so this sees it.
	if _, _, _, ok, err := s.authenticate(r, false); err != nil {
		s.fail(w, r, err)
		return
	} else if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeProblem(w, http.StatusUnauthorized, "", nil, nil)
		return
	}
	rc := http.NewResponseController(w)
	// The server's WriteTimeout must not cut a stream.
	_ = rc.SetWriteDeadline(time.Time{})
	ch, owed, cancel := s.hub.SubscribeOwed()
	defer cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, "retry: 3000\n\n"); err != nil {
		return
	}
	if rc.Flush() != nil {
		return
	}
	tick := time.NewTicker(eventsHeartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ended:
			writeSessionEnded(w, "logout")
			_ = rc.Flush()
			return
		case <-tick.C:
			_, _, _, ok, err := s.authenticate(r, false)
			if err != nil {
				if r.Context().Err() != nil {
					return
				}
				s.log.Warn("event stream: credential check failed", "err_type", errType(err))
				return
			}
			if !ok {
				writeSessionEnded(w, "invalid")
				_ = rc.Flush()
				return
			}
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
		case e, ok := <-ch:
			if !ok {
				return
			}
			// An unencodable event is left out, but the owed check still runs.
			if b, err := json.Marshal(e.Data); err == nil {
				if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Name, b); err != nil {
					return
				}
			}
			// An event is skipped only while the buffer holds many, so a receive
			// always follows it: telling the client once the buffer is empty
			// needs no timer.
			if len(ch) == 0 {
				for _, n := range owed() {
					if _, err := fmt.Fprintf(w, "event: %s\ndata: {}\n\n", n); err != nil {
						return
					}
				}
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
}

// writeSessionEnded writes the stream's last event before it ends for
// auth reasons: reason "logout" (its session was logged out) or
// "invalid" (the session expired or its token was deleted).
func writeSessionEnded(w http.ResponseWriter, reason string) {
	fmt.Fprintf(w, "event: session-ended\ndata: {\"reason\":%q}\n\n", reason)
}

// driftCurrentView is the current drift record in GET /v1/drift.
type driftCurrentView struct {
	ID         string             `json:"id"`
	Kind       string             `json:"kind"`
	DetectedAt string             `json:"detected_at"`
	Changed    []driftChangedView `json:"changed"`
	ParseError string             `json:"parse_error"`
	// DraftOverlap is filled by GET /v1/drift only; always a non-nil slice.
	DraftOverlap []driftOverlapView `json:"draft_overlap"`
}

// driftOverlapView is one stored change of the draft that the hand edit overlaps.
type driftOverlapView struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

type driftChangedView struct {
	EntityID string `json:"entity_id"`
	Field    string `json:"field"`
}

// currentDrift is the store's current drift record as a view; nil when
// there is none.
func (s *Server) currentDrift(ctx context.Context) (*driftCurrentView, error) {
	e, err := s.store.DriftCurrent(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := &driftCurrentView{ID: e.ID, Kind: string(e.Kind), DetectedAt: e.DetectedAt.UTC().Format(time.RFC3339),
		Changed: []driftChangedView{}, ParseError: e.ParseError, DraftOverlap: []driftOverlapView{}}
	for _, c := range e.Changed {
		v.Changed = append(v.Changed, driftChangedView{EntityID: c.EntityID, Field: c.Field})
	}
	return v, nil
}
