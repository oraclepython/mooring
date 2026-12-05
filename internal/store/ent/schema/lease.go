package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Lease is one current binding mirrored from dhcpd.leases. Only the API
// writes it.
type Lease struct {
	ent.Schema
}

// Fields of Lease.
func (Lease) Fields() []ent.Field {
	return leaseFields()
}

// Indexes of Lease.
func (Lease) Indexes() []ent.Index {
	return []ent.Index{index.Fields("address"), index.Fields("subnet_id")}
}

// LeaseHistory is a binding that has ended, kept for a limited time.
type LeaseHistory struct {
	ent.Schema
}

// Annotations of LeaseHistory: the table is lease_history.
func (LeaseHistory) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "lease_history"}}
}

// Fields of LeaseHistory.
func (LeaseHistory) Fields() []ent.Field {
	return append(leaseFields(),
		field.Time("ended_at"),
		field.String("end_state"),
	)
}

// Indexes of LeaseHistory.
func (LeaseHistory) Indexes() []ent.Index {
	return []ent.Index{index.Fields("ended_at"), index.Fields("subnet_id"), index.Fields("address")}
}

func leaseFields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("address"),
		field.String("client_key"),
		field.String("subnet_id").Default(""),
		field.Bytes("statements"),
		field.Time("starts").Optional().Nillable(),
		field.Time("ends").Optional().Nillable(),
		field.Time("cltt").Optional().Nillable(),
		field.Time("first_seen"),
		field.Time("last_seen"),
	}
}

// LeaseSync records one read of dhcpd.leases.
type LeaseSync struct {
	ent.Schema
}

// Annotations of LeaseSync: the table is lease_sync.
func (LeaseSync) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "lease_sync"}}
}

// Fields of LeaseSync.
func (LeaseSync) Fields() []ent.Field {
	return []ent.Field{
		field.Time("at"),
		field.Time("read_at"),
		field.Uint64("inode"),
		field.Int64("size"),
		field.Time("mtime"),
		field.Time("dhcpd_started_at").Optional().Nillable(),
		field.String("authoring_byte_order").Default(""),
		field.String("server_duid").Default(""),
		field.Bytes("counts"),
		field.Bytes("findings"),
	}
}

// Indexes of LeaseSync.
func (LeaseSync) Indexes() []ent.Index {
	return []ent.Index{index.Fields("read_at")}
}
