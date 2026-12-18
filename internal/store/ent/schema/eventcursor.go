package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

// EventCursor remembers the spool epoch and the seq of the last helper event
// stored (one row, id "helper").
type EventCursor struct {
	ent.Schema
}

// Annotations of EventCursor: the table is event_cursors.
func (EventCursor) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "event_cursors"}}
}

// Fields of EventCursor.
func (EventCursor) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Uint64("after"),
		field.String("epoch").Default(""), // spool epoch of the helper that issued "after" (leg 20); "" = from before leg 20
		field.Time("updated_at"),
	}
}
