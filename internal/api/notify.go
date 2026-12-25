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
	n := s.newNotification(typ, severity, title, entity, detail)
	if s.store == nil {
		return
	}
	got, err := s.store.NotificationAdd(ctx, n)
	if err != nil {
		s.log.Error("notification not stored", "type", typ, "err_type", errType(err))
		return
	}
	s.publishNotification(got)
}

// newNotification builds the notification to store; a detail that cannot be
// encoded is logged and left out.
func (s *Server) newNotification(typ, severity, title, entity string, detail any) store.Notification {
	n := store.Notification{Type: typ, Severity: severity, Title: title, Entity: entity}
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			s.log.Error("notification detail not encodable", "type", typ, "err_type", errType(err))
		} else {
			n.Detail = b
		}
	}
	return n
}

// publishNotification publishes a stored notification on the GUI stream.
func (s *Server) publishNotification(n store.Notification) {
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "notification", Data: notificationView(n)})
	}
}
