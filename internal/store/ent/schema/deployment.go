package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Deployment is one run of the deployment pipeline: the revision it
// installed, how it ended, the backup it made and dhcpd's first problem
// lines, secret-masked.
type Deployment struct {
	ent.Schema
}

// Fields of Deployment.
func (Deployment) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("revision_id").NotEmpty().Immutable(),
		field.Enum("status").Values("running", "applied", "failed", "restored", "restore_failed", "interrupted"),
		field.String("rendered_sha256").Immutable(),
		// backup is the backup file's name in the config folder (and in
		// <data>/backups), empty when none was made.
		field.String("backup").Default(""),
		// record_only: the revision was recorded without installing (its
		// rendering equalled the base's); no file, backup or restart.
		field.Bool("record_only").Default(false),
		// problems are the first problem lines of dhcpd's output or of
		// the failed step, secret-masked; NULL when there are none.
		field.Strings("problems").Optional(),
		field.Time("started").Immutable(),
		field.Time("finished").Optional().Nillable(),
	}
}

// Indexes of Deployment.
func (Deployment) Indexes() []ent.Index {
	return []ent.Index{index.Fields("started")}
}
