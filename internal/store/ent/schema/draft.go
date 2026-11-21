package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// Draft is the single pending-changes row: the base revision and the head.
type Draft struct {
	ent.Schema
}

// Fields of Draft. The table holds at most one row, with ID 1.
func (Draft) Fields() []ent.Field {
	return []ent.Field{
		field.Int("id").Range(1, 1).Immutable(),
		field.String("base_revision_id"),
		field.String("head_revision_id"),
	}
}

// Edges of Draft: foreign keys to its base and head revisions.
func (Draft) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("base", Revision.Type).Field("base_revision_id").Unique().Required(),
		edge.To("head", Revision.Type).Field("head_revision_id").Unique().Required(),
	}
}
