package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Session is a web session opened with an API token, stored only as the
// SHA-256 of its cookie value. It ends with its token.
type Session struct {
	ent.Schema
}

// Fields of Session.
func (Session) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Bytes("hash").Unique().NotEmpty().Immutable(),
		field.String("token_id").NotEmpty(),
		field.Time("created_at").Immutable(),
		field.Time("last_seen"),
	}
}

// Indexes of Session.
func (Session) Indexes() []ent.Index {
	return []ent.Index{index.Fields("token_id")}
}
