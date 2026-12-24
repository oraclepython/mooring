package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Preserved is the record of a preserved copy of a deployment (leg 27). No
// retention rule reads it.
type Preserved struct {
	ent.Schema
}

// Annotations of Preserved: the table is preserved.
func (Preserved) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "preserved"}}
}

// Fields of Preserved.
func (Preserved) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("note").Default("").Immutable(),
		field.String("revision_id").Immutable(),
		field.String("deployment_id").Default("").Immutable(),
		field.String("rendered_sha256").Immutable(),
		field.String("manifest_sha256").Immutable(),
		field.Time("created").Immutable(),
		field.Int64("size").Default(0).Immutable(),
	}
}

// Indexes of Preserved.
func (Preserved) Indexes() []ent.Index {
	return []ent.Index{index.Fields("created", "id")}
}
