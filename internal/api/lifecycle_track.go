package api

import (
	"context"
	"errors"
	"time"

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
	return s.watchHistory(ctx, w, "created", "automatic", autoActor)
}

// lifecycleApplied is the OnApplied hook (ruling 15e-9): hosts new in After
// are tracked; hosts gone from After lose their watches and lifecycle row.
// Errors go to the hook runner, which logs them; the deployment stands.
func (s *Server) lifecycleApplied(ctx context.Context, a draft.Applied) error {
	if s.store == nil || a.Before == nil || a.After == nil {
		return nil // no Before: seeding covers the first import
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
	changed := false
	for _, r := range semantic.Reservations(a.After) {
		is[r.ID] = true
		if was[r.ID] {
			continue
		}
		if err := s.autoTrack(ctx, r.ID, now, set.TrackingNewReservations); err != nil {
			errs = append(errs, err)
		}
		changed = true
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
		changed = true
	}
	if changed {
		s.kick()
	}
	return errors.Join(errs...)
}

// LifecycleSeed tracks every reservation of the applied model once: when the
// settings are not yet seeded, each host gets a lifecycle row and an
// automatic watch, then seeded is set. A host untracked later is never
// re-tracked by a restart.
func (s *Server) LifecycleSeed(ctx context.Context) error {
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		return err
	}
	if set.Seeded {
		return nil
	}
	m, err := s.appliedModel(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, r := range semantic.Reservations(m) {
		if err := s.autoTrack(ctx, r.ID, now, true); err != nil {
			return err
		}
	}
	set.Seeded = true
	if _, err := s.store.LifecycleSettingsPut(ctx, set, set.Version); err != nil {
		return err
	}
	s.kick()
	return nil
}
