package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/lifecycle"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// Host lifecycle settings (leg 15e): GET and PATCH with If-Match, dry run,
// effect, history and notification.

// RegisterLifecycleSettings registers the host-lifecycle settings routes.
func (s *Server) RegisterLifecycleSettings() {
	s.HandleFunc("GET /v1/settings/lifecycle", s.handleLifecycleSettingsGet)
	s.HandleFunc("PATCH /v1/settings/lifecycle", s.handleLifecycleSettingsPatch)
}

// lifecycleSettings reads the stored settings (the defaults when none).
func (s *Server) lifecycleSettings(ctx context.Context) (store.LifecycleSettings, error) {
	if s.store == nil {
		return store.DefaultLifecycleSettings(), nil
	}
	return s.store.LifecycleSettingsGet(ctx)
}

// EffectItem is one host a settings change affects; State is its state under
// the new settings.
type EffectItem struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	IPs      []string `json:"ips"`
	LastSeen *string  `json:"last_seen"`
	State    string   `json:"state"`
}

// Effect is what a settings change does to the hosts: the hosts that become
// stale and the hosts that become delete-eligible.
type Effect struct {
	Stale  []EffectItem `json:"stale"`
	Delete []EffectItem `json:"delete"`
}

// lifecycleHosts is the applied model's reservations joined with the
// lifecycle rows and the dhcpack host watches (Tracked), plus the outages
// and the settings.
func (s *Server) lifecycleHosts(ctx context.Context) ([]lifecycle.Host, []lifecycle.Interval, store.LifecycleSettings, error) {
	var none store.LifecycleSettings
	set, err := s.store.LifecycleSettingsGet(ctx)
	if err != nil {
		return nil, nil, none, err
	}
	m, err := s.appliedModel(ctx)
	if err != nil {
		return nil, nil, none, err
	}
	rows, err := s.store.HostLifecycles(ctx)
	if err != nil {
		return nil, nil, none, err
	}
	byID := make(map[string]store.HostLifecycle, len(rows))
	for _, r := range rows {
		byID[r.HostID] = r
	}
	ws, err := s.store.WatchList(ctx, store.WatchQuery{Type: "dhcpack", TargetKind: "host"})
	if err != nil {
		return nil, nil, none, err
	}
	watch := make(map[string]store.Watch, len(ws))
	for _, w := range ws {
		watch[w.Target] = w
	}
	var hosts []lifecycle.Host
	for _, r := range semantic.Reservations(m) {
		h := lifecycle.Host{ID: r.ID, Name: r.Name, MAC: r.MAC, IPs: r.Addresses}
		if w, ok := watch[r.ID]; ok {
			h.Tracked, h.TrackedSince = true, w.Created
		}
		if row, ok := byID[r.ID]; ok {
			h.TrackedSince, h.LastSeen, h.LastMAC = row.TrackedSince, row.LastSeen, row.LastMAC
		}
		hosts = append(hosts, h)
	}
	os, err := s.store.Outages(ctx, time.Time{})
	if err != nil {
		return nil, nil, none, err
	}
	outs := make([]lifecycle.Interval, len(os))
	for i, o := range os {
		outs[i] = lifecycle.Interval{Start: o.Start, End: o.End}
	}
	return hosts, outs, set, nil
}

// lifecycleEffect is the effect of replacing before with after, now.
func (s *Server) lifecycleEffect(ctx context.Context, before, after store.LifecycleSettings) (Effect, error) {
	hosts, outs, _, err := s.lifecycleHosts(ctx)
	if err != nil {
		return Effect{}, err
	}
	now := s.clock()
	st, del := lifecycle.Effect(hosts, lifecycle.FromStore(before), lifecycle.FromStore(after), outs, now)
	byID := make(map[string]lifecycle.Host, len(hosts))
	for _, h := range hosts {
		byID[h.ID] = h
	}
	items := func(ids []string) []EffectItem {
		out := []EffectItem{}
		for _, id := range ids {
			h := byID[id]
			it := EffectItem{ID: id, Name: h.Name, IPs: h.IPs, State: lifecycle.Evaluate(h, lifecycle.FromStore(after), outs, now).State}
			if it.IPs == nil {
				it.IPs = []string{}
			}
			if h.LastSeen != nil {
				ls := h.LastSeen.UTC().Format(time.RFC3339)
				it.LastSeen = &ls
			}
			out = append(out, it)
		}
		slices.SortFunc(out, func(a, b EffectItem) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
		})
		return out
	}
	return Effect{Stale: items(st), Delete: items(del)}, nil
}

// lifecycleSettingsView is the seven API fields.
func lifecycleSettingsView(v store.LifecycleSettings) map[string]any {
	return map[string]any{
		"tracking_new_reservations": v.TrackingNewReservations,
		"stale_enabled":             v.StaleEnabled,
		"stale_after_days":          v.StaleAfterDays,
		"delete_enabled":            v.DeleteEnabled,
		"delete_after_days":         v.DeleteAfterDays,
		"dynamic_cleanup_enabled":   v.DynamicCleanupEnabled,
		"dynamic_grace_minutes":     v.DynamicGraceMinutes,
	}
}

func lifecycleSettingsETag(v int64) string { return `"` + strconv.FormatInt(v, 10) + `"` }

func (s *Server) handleLifecycleSettingsGet(w http.ResponseWriter, r *http.Request) {
	set, err := s.lifecycleSettings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m := lifecycleSettingsView(set)
	w.Header().Set("ETag", lifecycleSettingsETag(set.Version))
	writeJSON(w, http.StatusOK, m)
}

type lifecycleSettingsPatch struct {
	TrackingNewReservations *bool `json:"tracking_new_reservations"`
	StaleEnabled            *bool `json:"stale_enabled"`
	StaleAfterDays          *int  `json:"stale_after_days"`
	DeleteEnabled           *bool `json:"delete_enabled"`
	DeleteAfterDays         *int  `json:"delete_after_days"`
	DynamicCleanupEnabled   *bool `json:"dynamic_cleanup_enabled"`
	DynamicGraceMinutes     *int  `json:"dynamic_grace_minutes"`
}

func (p lifecycleSettingsPatch) apply(v store.LifecycleSettings) store.LifecycleSettings {
	if p.TrackingNewReservations != nil {
		v.TrackingNewReservations = *p.TrackingNewReservations
	}
	if p.StaleEnabled != nil {
		v.StaleEnabled = *p.StaleEnabled
	}
	if p.StaleAfterDays != nil {
		v.StaleAfterDays = *p.StaleAfterDays
	}
	if p.DeleteEnabled != nil {
		v.DeleteEnabled = *p.DeleteEnabled
	}
	if p.DeleteAfterDays != nil {
		v.DeleteAfterDays = *p.DeleteAfterDays
	}
	if p.DynamicCleanupEnabled != nil {
		v.DynamicCleanupEnabled = *p.DynamicCleanupEnabled
	}
	if p.DynamicGraceMinutes != nil {
		v.DynamicGraceMinutes = *p.DynamicGraceMinutes
	}
	return v
}

// validateLifecycleSettings checks the merged settings; one error per bad field.
func validateLifecycleSettings(v store.LifecycleSettings) error {
	var errs validate.Errors
	bad := func(path, msg string) {
		errs = append(errs, validate.FieldError{Path: path, Code: "invalid_setting", Message: msg})
	}
	if v.StaleAfterDays < 1 || v.StaleAfterDays > 365 {
		bad("stale_after_days", "stale_after_days must be between 1 and 365")
	}
	switch {
	case v.DeleteAfterDays > 3650:
		bad("delete_after_days", "delete_after_days must be at most 3650")
	case v.DeleteAfterDays <= v.StaleAfterDays:
		bad("delete_after_days", fmt.Sprintf("delete_after_days must be greater than stale_after_days (%d)", v.StaleAfterDays))
	}
	if v.DynamicGraceMinutes < 5 || v.DynamicGraceMinutes > 1440 {
		bad("dynamic_grace_minutes", "dynamic_grace_minutes must be between 5 and 1440")
	}
	if v.DeleteEnabled && !v.StaleEnabled {
		bad("delete_enabled", "delete_enabled needs stale_enabled")
	}
	if len(errs) == 0 {
		return nil
	}
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: errs}
}

func (s *Server) handleLifecycleSettingsPatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var p lifecycleSettingsPatch
	if err := decodeStrict(raw, &p); err != nil {
		s.fail(w, r, err)
		return
	}
	dry := false
	switch r.URL.Query().Get("dry_run") {
	case "", "false", "0":
	case "true", "1":
		dry = true
	default:
		s.fail(w, r, validate.Errors{{Path: "dry_run", Code: "invalid_value", Message: "dry_run is true, 1, false or 0"}})
		return
	}
	before, err := s.lifecycleSettings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v, perr := strconv.ParseInt(strings.Trim(tag, `"`), 10, 64); perr != nil || v != before.Version {
		s.fail(w, r, draft.ErrPrecondition)
		return
	}
	after := p.apply(before)
	if err := validateLifecycleSettings(after); err != nil {
		s.fail(w, r, err)
		return
	}
	b0, a0 := before, after
	b0.Version, b0.UpdatedAt, a0.Version, a0.UpdatedAt = 0, time.Time{}, 0, time.Time{}
	if b0 == a0 {
		// Nothing changes: no version bump, history entry or notification.
		w.Header().Set("ETag", lifecycleSettingsETag(before.Version))
		writeJSON(w, http.StatusOK, map[string]any{
			"settings": lifecycleSettingsView(before),
			"effect":   Effect{Stale: []EffectItem{}, Delete: []EffectItem{}},
		})
		return
	}
	eff, err := s.lifecycleEffect(ctx, before, after)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	saved := after
	if !dry {
		if saved, err = s.store.LifecycleSettingsPut(ctx, after, before.Version); err != nil {
			if errors.Is(err, store.ErrStale) {
				err = draft.ErrPrecondition
			}
			s.fail(w, r, err)
			return
		}
		s.lifecycleSettingsChanged(r, before, saved, eff)
	}
	out := map[string]any{"settings": lifecycleSettingsView(saved), "effect": eff}
	w.Header().Set("ETag", lifecycleSettingsETag(saved.Version))
	writeJSON(w, http.StatusOK, out)
}

// lifecycleSettingsChanged records the history entry, the notification, the
// GUI event and the engine kick of a stored change. A failure is logged and
// does not undo the change.
func (s *Server) lifecycleSettingsChanged(r *http.Request, before, after store.LifecycleSettings, eff Effect) {
	ctx := r.Context()
	b, _ := json.Marshal(lifecycleSettingsView(before))
	a, _ := json.Marshal(lifecycleSettingsView(after))
	id, err := uuid.NewV7()
	if err == nil {
		actor, via := draft.ActorOf(ctx)
		err = s.store.RecordHistory(ctx, []store.HistoryEntry{{ID: id.String(), Cause: "lifecycle", By: "manual",
			Actor: actor, Via: via, Entity: "settings=lifecycle", Kind: "lifecycle-settings", Name: "lifecycle settings",
			Action: "changed", Time: time.Now().UTC(), Before: b, After: a}})
	}
	if err != nil {
		s.log.Error("lifecycle settings history not recorded", "err_type", errType(err))
	}
	s.Notify(ctx, "lifecycle-settings-changed", "info", "Lifecycle settings changed", "settings=lifecycle", eff)
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "lifecycle-settings", Data: map[string]any{"version": after.Version}})
	}
	s.kick()
}
