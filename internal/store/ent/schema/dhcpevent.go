package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// DhcpEvent is one event received from the helper's stream. The id is the
// helper's event id, so a re-delivery is ignored.
type DhcpEvent struct {
	ent.Schema
}

// Annotations of DhcpEvent: the table is dhcp_events.
func (DhcpEvent) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "dhcp_events"}}
}

// Fields of DhcpEvent.
func (DhcpEvent) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Uint64("seq"),
		field.String("type"),
		field.Time("time"),
		field.String("source").Default(""),
		field.String("ip").Default(""),
		field.String("mac").Default(""),
		field.String("name").Default(""),
		field.String("line").Default(""),
		field.JSON("detail", json.RawMessage{}).Optional(),
		field.Time("received_at"),
	}
}

// Indexes of DhcpEvent.
func (DhcpEvent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("time", "id"),
		index.Fields("type", "time"),
		index.Fields("ip"),
	}
}
