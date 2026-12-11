package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// HistoryEntry is one entity's change in one applied change (design §7).
type HistoryEntry struct {
	ent.Schema
}

// Annotations of HistoryEntry: the table is history_entries.
func (HistoryEntry) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "history_entries"}}
}

// Fields of HistoryEntry.
func (HistoryEntry) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Time("time"),
		field.String("deployment_id").Default(""),
		field.String("revision_id").Default(""),
		field.String("cause"),
		field.String("by"),
		field.String("actor").Default(""),
		field.String("via").Default(""),
		field.String("entity"),
		field.String("kind"),
		field.String("name").Default(""),
		field.JSON("ips", []string{}),
		field.String("mac").Default(""),
		field.String("action"),
		field.JSON("changes", []map[string]string{}),
		field.JSON("before", json.RawMessage{}).Optional(),
		field.JSON("after", json.RawMessage{}).Optional(),
		field.String("reason").Default(""),
	}
}

// Indexes of HistoryEntry.
func (HistoryEntry) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("time", "id"),
		index.Fields("entity"),
		index.Fields("deployment_id"),
	}
}
