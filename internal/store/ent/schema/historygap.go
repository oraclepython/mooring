package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// HistoryGap records that the change history may be incomplete (leg 21, B-150).
type HistoryGap struct {
	ent.Schema
}

// Annotations of HistoryGap: the table is history_gaps.
func (HistoryGap) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "history_gaps"}}
}

// Fields of HistoryGap.
func (HistoryGap) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Time("time"),
		field.String("kind"),
		field.String("deployment_id").Default(""),
		field.String("revision_id").Default(""),
		field.String("detail").Default(""),
	}
}

// Indexes of HistoryGap.
func (HistoryGap) Indexes() []ent.Index {
	return []ent.Index{index.Fields("time", "id")}
}
