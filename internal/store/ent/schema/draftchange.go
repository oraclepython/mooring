package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

// DraftChange is one accepted change in the draft, in sequence order.
type DraftChange struct {
	ent.Schema
}

// Fields of DraftChange.
func (DraftChange) Fields() []ent.Field {
	return []ent.Field{
		field.Int("seq").Unique().Positive(),
		field.String("method"),
		field.String("path"),
		field.String("summary").Default(""),
		field.String("result").Default(""),
		field.String("revision_id"),
		// renames maps the old to the new names of the hosts the change
		// renamed; NULL when it renamed none.
		field.JSON("renames", map[string]string{}).Optional(),
		// body is the effective request body, verbatim (key secrets
		// included); "" for a write without one; NULL for rows that predate
		// stored operations. Only DraftOps reads it.
		field.Text("body").Optional().Nillable(),
		// ops are a batch change's ordered requests; NULL otherwise.
		field.JSON("ops", []Op{}).Optional(),
	}
}

// Edges of DraftChange: the revision the change produced.
func (DraftChange) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("revision", Revision.Type).Field("revision_id").Unique().Required(),
	}
}

// Op is one stored request of a draft change (mirrors store.Op).
type Op struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}
