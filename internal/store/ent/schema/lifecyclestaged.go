package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

// LifecycleStaged is the single row of a lifecycle deletion staged in the draft.
type LifecycleStaged struct {
	ent.Schema
}

// Annotations of LifecycleStaged: the table is lifecycle_staged.
func (LifecycleStaged) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "lifecycle_staged"}}
}

// Fields of LifecycleStaged.
func (LifecycleStaged) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("etag"),
		field.JSON("ids", []string{}),
		field.JSON("names", []string{}),
		field.JSON("reasons", map[string]string{}),
		field.Int("days"),
		field.Time("staged_at"),
	}
}
