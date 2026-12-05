package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// Token is an API bearer token, stored only as the SHA-256 of its plaintext.
type Token struct {
	ent.Schema
}

// Fields of Token.
func (Token) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Bytes("hash").Unique().NotEmpty().Immutable(),
		field.Time("created_at").Immutable(),
		field.String("scope").Default(""),
	}
}
