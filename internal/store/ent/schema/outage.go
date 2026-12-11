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

// Outage is a period when the DHCP event feed was not watched.
type Outage struct {
	ent.Schema
}

// Annotations of Outage: the table is outages.
func (Outage) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "outages"}}
}

// Fields of Outage.
func (Outage) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Time("start"),
		field.Time("end").Optional().Nillable(),
		field.String("reason").Default(""),
	}
}

// Indexes of Outage.
func (Outage) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("start"),
		index.Fields("end"),
	}
}
