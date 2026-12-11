package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// DNSFinding is one thing the DNS reconciliation found wrong.
type DNSFinding struct {
	ent.Schema
}

// Annotations of DNSFinding: the table is dns_findings.
func (DNSFinding) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "dns_findings"}}
}

// Fields of DNSFinding.
func (DNSFinding) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("zone"),
		field.String("name"),
		field.String("type"),
		field.String("value"),
		field.String("kind"),
		field.String("detail").Default(""),
		field.String("host_id").Default(""),
		field.Time("first_seen"),
		field.Time("last_seen"),
		field.Time("resolved_at").Optional().Nillable(),
	}
}

// Indexes of DNSFinding.
func (DNSFinding) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("zone", "name", "type", "value", "kind").Unique(),
		index.Fields("last_seen", "id"),
		index.Fields("kind"),
		index.Fields("resolved_at"),
	}
}
