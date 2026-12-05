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
// events for the web UI. It ends when the client goes away or the hub drops
// the subscriber.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeProblem(w, http.StatusServiceUnavailable, "", validate.Errors{{Code: "events_unavailable",
			Message: "the server has no event hub"}}, nil)
		return
	}
	rc := http.NewResponseController(w)
	// The server's WriteTimeout must not cut a stream.
	_ = rc.SetWriteDeadline(time.Time{})
	ch, cancel := s.hub.Subscribe()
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
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
		case e, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(e.Data)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Name, b); err != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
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
