package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// AuditLog is one audited request: never a body or a value.
type AuditLog struct {
	ent.Schema
}

// Annotations of AuditLog: the table is named audit_log.
func (AuditLog) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "audit_log"}}
}

// Fields of AuditLog.
func (AuditLog) Fields() []ent.Field {
	return []ent.Field{
		field.Time("time").Immutable(),
		field.String("token_id").Default("").Immutable(),
		field.String("method").Immutable(),
		field.String("path").Immutable(),
		field.Int("status").Immutable(),
		// live_sha256 is the hex SHA-256 of the live file a request read
		// (adopt), empty for every other request; never the file's content.
		field.String("live_sha256").Default("").Immutable(),
		// count is how many requests the row stands for (1, or the size of an
		// unauthenticated aggregate); remotes is the distinct remote count of
		// an aggregate, 0 otherwise.
		field.Int("count").Default(1).Immutable(),
		field.Int("remotes").Default(0).Immutable(),
		// via is how the request authenticated: "bearer", "session", or
		// empty for an unauthenticated aggregate row.
		field.String("via").Default("").Immutable(),
	}
}

// Indexes of AuditLog.
func (AuditLog) Indexes() []ent.Index {
	return []ent.Index{index.Fields("time")}
}
