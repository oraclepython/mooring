package api

import (
	"context"
	"errors"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// autoActor is the actor of history entries mooring writes by itself.
const autoActor = "mooring"

// autoTrack gives the host a lifecycle row and, when withWatch, an automatic
// dhcpack watch with its history entry. An existing watch is left alone.
func (s *Server) autoTrack(ctx context.Context, id string, now time.Time, withWatch bool) error {
	if _, err := s.store.HostLifecycleEnsure(ctx, id, now); err != nil {
		return err
	}
	if !withWatch {
		return nil
	}
	w, err := s.store.WatchCreate(ctx, store.Watch{Type: "dhcpack", TargetKind: "host", Target: id, Notify: false, Auto: true})
	if errors.Is(err, store.ErrDuplicate) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.watchHistory(ctx, w, "created", "automatic", autoActor); err != nil {
		s.log.Error("watch history not recorded", "err_type", errType(err))
	}
	return nil
}

// lifecycleApplied is the OnApplied hook (ruling 15e-9): hosts new in After
// are tracked; hosts gone from After lose their watches and lifecycle row.
// Errors go to the hook runner, which logs them; the deployment stands.
func (s *Server) lifecycleApplied(ctx context.Context, a draft.Applied) error {
	if s.store == nil {
		return nil
	}
	// The hook runs under the pipeline lock: seed from a.After, never via appliedModel.
	if set, err := s.store.LifecycleSettingsGet(ctx); err == nil && !set.Seeded && a.After != nil && !s.noAutoSeed {
		if err := s.seedModel(ctx, a.After, set); err != nil {
			s.log.Error("lifecycle seeding failed", "err_type", errType(err))
		}
	}
	if a.Before == nil || a.After == nil {
		return nil // no Before: the seeding above covers the first import
	}
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	was := map[string]bool{}
	for _, r := range semantic.Reservations(a.Before) {
		was[r.ID] = true
	}
	is := map[string]bool{}
	var errs []error
	for _, r := range semantic.Reservations(a.After) {
		is[r.ID] = true
		if was[r.ID] {
			continue
		}
		if err := s.autoTrack(ctx, r.ID, now, set.TrackingNewReservations); err != nil {
			errs = append(errs, err)
		}
	}
	for id := range was {
		if is[id] {
			continue
		}
		ws, err := s.store.WatchDeleteTarget(ctx, "host", id)
		errs = append(errs, err, s.store.HostLifecycleDelete(ctx, id))
		for _, w := range ws {
			by := "manual"
			if w.Auto {
				by = "automatic"
			}
			errs = append(errs, s.watchHistory(ctx, w, "deleted", by, autoActor))
		}
	}
	s.kick()
	return errors.Join(errs...)
}

// LifecycleSeed tracks every reservation of the applied model once: when the
// settings are not yet seeded, each host gets a lifecycle row and an
// automatic watch, then seeded is set. A host untracked later is never
// re-tracked by a restart. A host that fails is logged and skipped; with no
// applied model yet nothing happens and seeded stays false.
func (s *Server) LifecycleSeed(ctx context.Context) error {
	if s.store == nil {
		return nil
	}
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		return err
	}
	if set.Seeded {
		return nil
	}
	m, err := s.appliedModel(ctx)
	if errors.Is(err, store.ErrNotFound) || (err == nil && m == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.seedModel(ctx, m, set)
}

// autoSeed is the import's trigger of LifecycleSeed.
func (s *Server) autoSeed(ctx context.Context) error {
	if s.noAutoSeed {
		return nil
	}
	return s.LifecycleSeed(ctx)
}

// seedModel tracks the reservations of m; set is the unseeded settings.
func (s *Server) seedModel(ctx context.Context, m *model.Model, set store.LifecycleSettings) error {
	now := time.Now()
	for _, r := range semantic.Reservations(m) {
		if err := s.autoTrack(ctx, r.ID, now, true); err != nil {
			s.log.Error("lifecycle seeding: host not tracked", "err_type", errType(err))
		}
	}
	set.Seeded = true
	if _, err := s.store.LifecycleSettingsPut(ctx, set, set.Version); errors.Is(err, store.ErrStale) {
		if set, err = s.store.LifecycleSettingsGet(ctx); err != nil {
			return err
		}
		if set.Seeded {
			return nil
		}
		set.Seeded = true
		_, err = s.store.LifecycleSettingsPut(ctx, set, set.Version)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	s.kick()
	return nil
}
