// Package schema holds the ent schema of the Mooring store.
package schema

import (
	"context"
	"errors"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ErrAppendOnly is returned by any attempt to update or delete a revision.
var ErrAppendOnly = errors.New("store: revisions are append-only")

// Revision is one immutable snapshot of the configuration model.
type Revision struct {
	ent.Schema
}

// Fields of Revision. Every field is immutable: revisions are append-only.
func (Revision) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("parent_id").Optional().Immutable(),
		field.Text("model").Immutable(),
		field.Int("model_version").Immutable(),
		field.String("rendered_sha256").Immutable(),
		field.Time("created_at").Immutable(),
		field.Enum("cause").Values("import", "draft", "rollback", "reconcile").Immutable(),
		field.String("summary").Default("").Immutable(),
	}
}

// Indexes of Revision.
func (Revision) Indexes() []ent.Index {
	return []ent.Index{index.Fields("created_at")}
}

// Hooks of Revision: refuse every mutation except create.
func (Revision) Hooks() []ent.Hook {
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
				if !m.Op().Is(ent.OpCreate) {
					return nil, ErrAppendOnly
				}
				return next.Mutate(ctx, m)
			})
		},
	}
}
