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

// MooringSetting is the single row of Mooring's own settings.
type MooringSetting struct {
	ent.Schema
}

// Annotations of MooringSetting: the table is mooring_settings.
func (MooringSetting) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "mooring_settings"}}
}

// Fields of MooringSetting.
func (MooringSetting) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Bool("impact_notes").Default(true),
		field.Int("page_size").Default(25),
		field.String("time_display").Default("local"),
		field.Int("session_idle_minutes").Default(30),
		field.Int("session_max_hours").Default(12),
		field.Bool("drift_safety_poll").Default(true),
		field.Int("drift_safety_poll_seconds").Default(60),
		field.Int("restart_wait_seconds").Default(30),
		field.Int("leases_stale_minutes").Default(12),
		field.Bool("dns_writes").Default(false),
		field.Int("dns_sweep_hours").Default(24),
		field.Int("history_days").Default(180),
		field.Int("lease_history_days").Default(90),
		field.Int("audit_retention_days").Default(365),
		field.Int("audit_prune_hours").Default(24),
		field.Int("leases_debounce_ms").Default(2000),
		field.Int("leases_safety_net_seconds").Default(300),
		field.Int("deployment_days").Default(30),
		field.Int("deployment_keep").Default(10),
		field.Int("deployment_max_months").Default(6),
		field.Int64("version").Default(0),
		field.Time("updated_at"),
	}
}

// Indexes of MooringSetting.
func (MooringSetting) Indexes() []ent.Index {
	return []ent.Index{}
}
