package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// DNSJob is one queued unit of DNS work. One row per kind and target; a
// running job is still the row, and finishing deletes it.
type DNSJob struct {
	ent.Schema
}

// Annotations of DNSJob: the table is dns_jobs.
func (DNSJob) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "dns_jobs"}}
}

// Fields of DNSJob.
func (DNSJob) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("kind"),
		field.String("target").Default(""),
		field.String("actor").Default(""),
		field.Time("not_before"),
		field.Time("created"),
		field.Int("attempts").Default(0),
		field.Int("rev").Default(0),
		field.String("last_error").Default(""),
	}
}

// Indexes of DNSJob.
func (DNSJob) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("not_before"),
		index.Fields("kind", "target").Unique(),
	}
}
