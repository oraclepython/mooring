package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// DriftEvent is one recorded live-file check result.
type DriftEvent struct {
	ent.Schema
}

// Annotations of DriftEvent: the table is drift_events.
func (DriftEvent) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "drift_events"}}
}

// Fields of DriftEvent.
func (DriftEvent) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Time("detected_at"),
		field.Enum("kind").Values("clear", "reformatted", "unparseable", "drift"),
		field.String("live_sha256"),
		field.Uint64("inode"),
		field.String("base_revision"),
		field.JSON("diff", json.RawMessage{}).Optional(),
		field.JSON("changed", []DriftChange{}).Optional(),
		field.String("parse_error").Default(""),
		field.Time("resolved_at").Optional().Nillable(),
		field.Enum("resolved_by").Values("reconcile", "deployment", "edit-back").Optional().Nillable(),
	}
}

// Indexes of DriftEvent.
func (DriftEvent) Indexes() []ent.Index {
	return []ent.Index{index.Fields("detected_at")}
}

// DriftChange is one entity field a drift changed (mirrors store.DriftChange).
type DriftChange struct {
	EntityID string `json:"entity_id"`
	Field    string `json:"field"`
}
