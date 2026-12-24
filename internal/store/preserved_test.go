package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func padd(t *testing.T, s *SQLite, id string, at time.Time) Preserved {
	t.Helper()
	p := Preserved{ID: id, RevisionID: "r-" + id, RenderedSHA256: "aa", Created: at}
	if err := s.PreservedAdd(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

func pids(t *testing.T, s *SQLite, limit, offset, wantTotal int) []string {
	t.Helper()
	l, total, err := s.PreservedPage(context.Background(), limit, offset)
	if err != nil {
		t.Fatal(err)
	}
	if total != wantTotal {
		t.Fatalf("total %d, want %d", total, wantTotal)
	}
	var out []string
	for _, p := range l {
		out = append(out, p.ID)
	}
	return out
}

func TestPreservedRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("x", 3600))
	for _, want := range []Preserved{
		{ID: "p1", Note: "before the move", RevisionID: "r1", DeploymentID: "d1", RenderedSHA256: "aa", ManifestSHA256: "cc", Created: at, Size: 1234},
		{ID: "p2", RevisionID: "r2", RenderedSHA256: "bb", Created: at},
	} {
		if err := s.PreservedAdd(ctx, want); err != nil {
			t.Fatal(err)
		}
		got, err := s.PreservedGet(ctx, want.ID)
		if err != nil {
			t.Fatal(err)
		}
		want.Created = want.Created.UTC()
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	if _, err := s.PreservedGet(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
}

func TestPreservedPage(t *testing.T) {
	s, _ := openTest(t)
	if got := pids(t, s, 0, 0, 0); len(got) != 0 {
		t.Fatalf("empty: %v", got)
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	padd(t, s, "b", at)
	padd(t, s, "c", at)
	padd(t, s, "a", at.Add(time.Hour))
	padd(t, s, "d", at.Add(-time.Hour))
	if got := pids(t, s, 0, 0, 4); !slices.Equal(got, []string{"a", "c", "b", "d"}) {
		t.Fatalf("all: %v", got)
	}
	if got := pids(t, s, 2, 1, 4); !slices.Equal(got, []string{"c", "b"}) {
		t.Fatalf("page: %v", got)
	}
	if got := pids(t, s, 2, 4, 4); len(got) != 0 {
		t.Fatalf("past the end: %v", got)
	}
}

func TestPreservedDelete(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	padd(t, s, "a", at)
	padd(t, s, "b", at)
	if err := s.PreservedDelete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if got := pids(t, s, 0, 0, 1); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("left: %v", got)
	}
	if err := s.PreservedDelete(ctx, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("again: %v", err)
	}
}

// TestPreservedApartFromDeployments: a preserved record is not a deployment
// and outlives the row it names.
func TestPreservedApartFromDeployments(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	d, err := s.DeploymentCreate(ctx, Deployment{RevisionID: "r1", Status: DeploymentApplied, RenderedSHA256: "aa", Started: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	want := Preserved{ID: "p1", RevisionID: "r1", DeploymentID: d.ID, RenderedSHA256: "aa", Created: time.Now().UTC()}
	if err := s.PreservedAdd(ctx, want); err != nil {
		t.Fatal(err)
	}
	if l, err := s.DeploymentList(ctx); err != nil || len(l) != 1 || l[0].ID != d.ID {
		t.Fatalf("list %+v, %v", l, err)
	}
	if err := s.client.Deployment.DeleteOneID(d.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pids(t, s, 0, 0, 1); !slices.Equal(got, []string{"p1"}) {
		t.Fatalf("after the row is gone: %v", got)
	}
}

func TestMigrate0020AddsPreserved(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 19)
	db := openRaw(t, dir)
	if _, err := db.ExecContext(ctx, `INSERT INTO deployments (id, revision_id, status, rendered_sha256, started, backup) VALUES ('d1', 'r1', 'applied', 'aa', '2026-11-29T10:00:00Z', 'b1')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 20) {
		t.Fatalf("versions %v", v)
	}
	if got, err := s.DeploymentGet(ctx, "d1"); err != nil || got.Backup != "b1" {
		t.Fatalf("row %+v, %v", got, err)
	}
	if got := pids(t, s, 0, 0, 0); len(got) != 0 {
		t.Fatalf("preserved %v", got)
	}
}
