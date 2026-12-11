package api

import (
	"context"
	"encoding/json"

	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

// Notify stores a notification and publishes it on the GUI stream. A store
// error is logged at ERROR and never fails the caller.
func (s *Server) Notify(ctx context.Context, typ, severity, title, entity string, detail any) {
	n := store.Notification{Type: typ, Severity: severity, Title: title, Entity: entity}
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			s.log.Error("notification detail not encodable", "type", typ, "err_type", errType(err))
		} else {
			n.Detail = b
		}
	}
	if s.store == nil {
		return
	}
	got, err := s.store.NotificationAdd(ctx, n)
	if err != nil {
		s.log.Error("notification not stored", "type", typ, "err_type", errType(err))
		return
	}
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "notification", Data: map[string]any{
			"id": got.ID, "type": got.Type, "severity": got.Severity, "title": got.Title,
			"entity": got.Entity, "time": fmtTime(got.Time)}})
	}
}
