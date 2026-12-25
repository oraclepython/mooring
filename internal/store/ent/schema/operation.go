package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Operation is one operation: a finished batch, or work that is followed
// until it ends.
type Operation struct {
	ent.Schema
}

// Annotations of Operation: the table is operations.
func (Operation) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "operations"}}
}

// Fields of Operation.
func (Operation) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("kind"),
		field.String("status"),
		field.String("idem_key").Optional().Nillable().Unique(),
		field.String("body_sha256").Default(""),
		field.String("etag").Default(""),
		field.JSON("result", json.RawMessage{}).Optional(),
		field.Time("created_at"),
		field.String("subject").Default(""),
		field.Time("finished_at").Optional().Nillable(),
	}
}

// Indexes of Operation.
func (Operation) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at"),
		index.Fields("kind", "subject"),
	}
}
