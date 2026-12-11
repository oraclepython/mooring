package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// DNSOwned is a DNS record Mooring manages. The id is
// zone|name|type|value.
type DNSOwned struct {
	ent.Schema
}

// Annotations of DNSOwned: the table is dns_owned.
func (DNSOwned) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "dns_owned"}}
}

// Fields of DNSOwned.
func (DNSOwned) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("zone"),
		field.String("name"),
		field.String("type"),
		field.String("value"),
		field.String("host_id").Default(""),
	}
}

// Indexes of DNSOwned.
func (DNSOwned) Indexes() []ent.Index {
	return []ent.Index{index.Fields("zone")}
}
