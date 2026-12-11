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

// LifecycleSetting is the single row of lifecycle settings.
type LifecycleSetting struct {
	ent.Schema
}

// Annotations of LifecycleSetting: the table is lifecycle_settings.
func (LifecycleSetting) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "lifecycle_settings"}}
}

// Fields of LifecycleSetting.
func (LifecycleSetting) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Bool("tracking_new_reservations").Default(true),
		field.Bool("stale_enabled").Default(true),
		field.Int("stale_after_days").Default(14),
		field.Bool("delete_enabled").Default(false),
		field.Int("delete_after_days").Default(90),
		field.Bool("dynamic_cleanup_enabled").Default(true),
		field.Int("dynamic_grace_minutes").Default(60),
		field.Bool("seeded").Default(false),
		field.Int64("version").Default(0),
		field.Time("updated_at"),
	}
}

// Indexes of LifecycleSetting.
func (LifecycleSetting) Indexes() []ent.Index {
	return []ent.Index{}
}
