package store

import (
	"context"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/preserved"
)

// PreservedAdd stores p under the caller's ID.
func (s *SQLite) PreservedAdd(ctx context.Context, p Preserved) error {
	return s.client.Preserved.Create().SetID(p.ID).SetNote(p.Note).SetRevisionID(p.RevisionID).
		SetDeploymentID(p.DeploymentID).SetRenderedSha256(p.RenderedSHA256).SetManifestSha256(p.ManifestSHA256).
		SetCreated(p.Created.UTC()).SetSize(p.Size).Exec(ctx)
}

// PreservedGet returns one preserved record.
func (s *SQLite) PreservedGet(ctx context.Context, id string) (Preserved, error) {
	r, err := s.client.Preserved.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Preserved{}, ErrNotFound
	}
	if err != nil {
		return Preserved{}, err
	}
	return preservedFromEnt(r), nil
}

// PreservedPage lists one window of the preserved records, newest first, with
// the total.
func (s *SQLite) PreservedPage(ctx context.Context, limit, offset int) ([]Preserved, int, error) {
	query := s.client.Preserved.Query()
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	query.Order(ent.Desc(preserved.FieldCreated), ent.Desc(preserved.FieldID)).Offset(offset)
	if limit > 0 {
		query.Limit(limit)
	}
	rs, err := query.All(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]Preserved, len(rs))
	for i, r := range rs {
		out[i] = preservedFromEnt(r)
	}
	return out, total, nil
}

// PreservedDelete removes one preserved record.
func (s *SQLite) PreservedDelete(ctx context.Context, id string) error {
	err := s.client.Preserved.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

func preservedFromEnt(r *ent.Preserved) Preserved {
	return Preserved{ID: r.ID, Note: r.Note, RevisionID: r.RevisionID, DeploymentID: r.DeploymentID,
		RenderedSHA256: r.RenderedSha256, ManifestSHA256: r.ManifestSha256,
		Created: r.Created.UTC(), Size: r.Size}
}
