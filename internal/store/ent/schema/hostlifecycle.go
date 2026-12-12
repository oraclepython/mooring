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

// HostLifecycle is the lifecycle tracking row of one host.
type HostLifecycle struct {
	ent.Schema
}

// Annotations of HostLifecycle: the table is host_lifecycle.
func (HostLifecycle) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "host_lifecycle"}}
}

// Fields of HostLifecycle.
func (HostLifecycle) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Time("tracked_since"),
		field.Time("last_seen").Optional().Nillable(),
		field.String("last_mac").Default(""),
		field.Time("stale_marked").Optional().Nillable(),
	}
}

// Indexes of HostLifecycle.
func (HostLifecycle) Indexes() []ent.Index {
	return []ent.Index{}
}
