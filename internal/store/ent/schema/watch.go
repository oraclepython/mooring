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

// Watch is a user watch on a target.
type Watch struct {
	ent.Schema
}

// Annotations of Watch: the table is watches.
func (Watch) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "watches"}}
}

// Fields of Watch.
func (Watch) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("type"),
		field.String("target_kind"),
		field.String("target"),
		field.Bool("notify").Default(true),
		field.Bool("auto").Default(false),
		field.Time("created"),
	}
}

// Indexes of Watch.
func (Watch) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("type", "target_kind", "target").Unique(),
		index.Fields("target_kind", "target"),
	}
}
