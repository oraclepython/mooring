package store

import (
	"context"
	"testing"
)

func TestMigrate0021RetentionDefaults(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 20)
	db := openRaw(t, dir)
	if _, err := db.ExecContext(ctx, `INSERT INTO mooring_settings (id, version, updated_at) VALUES ('mooring', 4, '2026-12-20T10:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.MooringSettingsGet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 4 || got.DeploymentDays != 30 || got.DeploymentKeep != 10 || got.DeploymentMaxMonths != 6 {
		t.Errorf("migrated settings: version %d, days %d, keep %d, max months %d; want 4, 30, 10, 6",
			got.Version, got.DeploymentDays, got.DeploymentKeep, got.DeploymentMaxMonths)
	}
}
