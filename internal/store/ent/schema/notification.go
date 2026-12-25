package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

var (
	_ = json.RawMessage{}
	_ = index.Fields
)

// Notification is one notification for the operator.
type Notification struct {
	ent.Schema
}

// Annotations of Notification: the table is mooring_notifications (DBOS
// owns the name notifications in the same database).
func (Notification) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "mooring_notifications"}}
}

// Fields of Notification.
func (Notification) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("type"),
		field.String("severity").Default("info"),
		field.String("title"),
		field.String("entity").Default(""),
		field.JSON("detail", json.RawMessage{}).Optional(),
		field.Time("time"),
		field.Time("read_at").Optional().Nillable(),
	}
}

// Indexes of Notification.
func (Notification) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("time", "id"),
		index.Fields("type", "time"),
		index.Fields("read_at"),
	}
}
