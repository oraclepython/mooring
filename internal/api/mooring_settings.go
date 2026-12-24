package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// Mooring's own settings (leg 17c2, design 4.5): GET and PATCH with If-Match
// and dry run, the host's own values and the API tokens, read-only.

// mooringState is the current settings and where each value comes from.
type mooringState struct {
	set    store.MooringSettings
	origin map[string]string
}

// moptField is one setting: its JSON name, the variable that seeds it ("" for
// none), a pointer to its field, and for the integers their range and the
// range message.
type moptField struct {
	name, env string
	ptr       func(*store.MooringSettings) any
	min, max  int
	msg       string // "": not a ranged integer
}

var moptFields = []moptField{
	{name: "impact_notes", ptr: func(v *store.MooringSettings) any { return &v.ImpactNotes }},
	{name: "page_size", ptr: func(v *store.MooringSettings) any { return &v.PageSize }},
	{name: "time_display", ptr: func(v *store.MooringSettings) any { return &v.TimeDisplay }},
	{name: "session_idle_minutes", ptr: func(v *store.MooringSettings) any { return &v.SessionIdleMinutes }, min: 5, max: 480,
		msg: "session_idle_minutes must be between 5 and 480"},
	{name: "session_max_hours", ptr: func(v *store.MooringSettings) any { return &v.SessionMaxHours }, min: 1, max: 168,
		msg: "session_max_hours must be between 1 and 168"},
	{name: "drift_safety_poll", env: "MOORING_DRIFT_SAFETY_POLL", ptr: func(v *store.MooringSettings) any { return &v.DriftSafetyPoll }},
	{name: "drift_safety_poll_seconds", env: "MOORING_DRIFT_SAFETY_POLL_S", ptr: func(v *store.MooringSettings) any { return &v.DriftSafetyPollSeconds },
		min: 60, max: 120, msg: "drift_safety_poll_seconds must be between 60 and 120"},
	{name: "restart_wait_seconds", env: "MOORING_RESTART_WAIT_S", ptr: func(v *store.MooringSettings) any { return &v.RestartWaitSeconds },
		min: 5, max: 300, msg: "restart_wait_seconds must be between 5 and 300"},
	{name: "leases_stale_minutes", ptr: func(v *store.MooringSettings) any { return &v.LeasesStaleMinutes }, min: 5, max: 120,
		msg: "leases_stale_minutes must be between 5 and 120"},
	{name: "dns_writes", env: "MOORING_DNS_WRITES", ptr: func(v *store.MooringSettings) any { return &v.DNSWrites }},
	{name: "dns_sweep_hours", env: "MOORING_DNS_SWEEP_HOURS", ptr: func(v *store.MooringSettings) any { return &v.DNSSweepHours },
		min: 1, max: 168, msg: "dns_sweep_hours must be between 1 and 168"},
	{name: "history_days", env: "MOORING_HISTORY_DAYS", ptr: func(v *store.MooringSettings) any { return &v.HistoryDays },
		min: 30, max: 3650, msg: "history_days must be between 30 and 3650"},
	{name: "lease_history_days", env: "MOORING_LEASE_HISTORY_DAYS", ptr: func(v *store.MooringSettings) any { return &v.LeaseHistoryDays },
		min: 0, max: 3650, msg: "lease_history_days must be between 0 (keep all) and 3650"},
	{name: "audit_retention_days", env: "MOORING_AUDIT_RETENTION_DAYS", ptr: func(v *store.MooringSettings) any { return &v.AuditRetentionDays },
		min: 0, max: 3650, msg: "audit_retention_days must be between 0 (keep all) and 3650"},
	{name: "audit_prune_hours", ptr: func(v *store.MooringSettings) any { return &v.AuditPruneHours }, min: 1, max: 168,
		msg: "audit_prune_hours must be between 1 and 168"},
	{name: "leases_debounce_ms", env: "MOORING_LEASES_DEBOUNCE_MS", ptr: func(v *store.MooringSettings) any { return &v.LeasesDebounceMs },
		min: 100, max: 60000, msg: "leases_debounce_ms must be between 100 and 60000"},
	{name: "leases_safety_net_seconds", env: "MOORING_LEASES_SAFETY_NET_S", ptr: func(v *store.MooringSettings) any { return &v.LeasesSafetyNetSeconds },
		min: 30, max: 3600, msg: "leases_safety_net_seconds must be between 30 and 3600"},
	{name: "deployment_days", ptr: func(v *store.MooringSettings) any { return &v.DeploymentDays }, min: 0, max: 3650,
		msg: "deployment_days must be between 0 (no normal rule) and 3650"},
	{name: "deployment_keep", ptr: func(v *store.MooringSettings) any { return &v.DeploymentKeep }, min: 0, max: 1000,
		msg: "deployment_keep must be between 0 and 1000"},
	{name: "deployment_max_months", ptr: func(v *store.MooringSettings) any { return &v.DeploymentMaxMonths }, min: 0, max: 120,
		msg: "deployment_max_months must be between 0 (no hard limit) and 120"},
}

// envMooring is the defaults overlaid with the variables of cfg.EnvSet, and
// the names of the settings whose value was clamped into its range.
func (s *Server) envMooring() (store.MooringSettings, []string) {
	v := store.DefaultMooringSettings()
	c, set := s.cfg, s.cfg.EnvSet
	if set["MOORING_RESTART_WAIT_S"] {
		v.RestartWaitSeconds = int(c.RestartWait / time.Second)
		if c.RestartWait == 0 {
			v.RestartWaitSeconds = 30
		}
	}
	if set["MOORING_DRIFT_SAFETY_POLL_S"] && c.DriftSafetyPollSeconds > 0 {
		v.DriftSafetyPollSeconds = c.DriftSafetyPollSeconds
	}
	if set["MOORING_DRIFT_SAFETY_POLL"] {
		v.DriftSafetyPoll = c.DriftSafetyPoll > 0
	}
	if set["MOORING_DNS_WRITES"] {
		v.DNSWrites = c.DNSWrites
	}
	if set["MOORING_DNS_SWEEP_HOURS"] {
		v.DNSSweepHours = c.DNSSweepHours
	}
	if set["MOORING_LEASES_DEBOUNCE_MS"] {
		v.LeasesDebounceMs = c.LeasesDebounceMs
	}
	if set["MOORING_LEASES_SAFETY_NET_S"] {
		v.LeasesSafetyNetSeconds = c.LeasesSafetyNetS
	}
	if set["MOORING_HISTORY_DAYS"] {
		v.HistoryDays = c.HistoryDays
	}
	if set["MOORING_LEASE_HISTORY_DAYS"] {
		v.LeaseHistoryDays = c.LeaseHistoryDays
	}
	if set["MOORING_AUDIT_RETENTION_DAYS"] {
		v.AuditRetentionDays = c.AuditRetentionDays
	}
	var clamped []string
	for _, f := range moptFields {
		if f.msg == "" || !set[f.env] {
			continue
		}
		p := f.ptr(&v).(*int)
		if n := min(max(*p, f.min), f.max); n != *p {
			*p = n
			clamped = append(clamped, f.name)
		}
	}
	return v, clamped
}

// envMooringSettings is the settings a store without a row starts from.
func (s *Server) envMooringSettings() store.MooringSettings {
	v, _ := s.envMooring()
	return v
}

func moptOrigin(all string) map[string]string {
	m := make(map[string]string, len(moptFields))
	for _, f := range moptFields {
		m[f.name] = all
	}
	return m
}

// LoadMooringSettings reads the stored settings (the environment's and the
// defaults when none are stored) and makes them current.
func (s *Server) LoadMooringSettings(ctx context.Context) error {
	st := &mooringState{set: store.DefaultMooringSettings()}
	if s.store != nil {
		var err error
		if st.set, err = s.store.MooringSettingsGet(ctx); err != nil {
			return err
		}
	}
	env, clamped := s.envMooring()
	if st.set.Version == 0 {
		st.set = env
		st.origin = moptOrigin("default")
		for _, f := range moptFields {
			if f.env != "" && s.cfg.EnvSet[f.env] {
				st.origin[f.name] = "environment"
			}
		}
	} else {
		st.origin = moptOrigin("saved")
	}
	for _, f := range moptFields {
		if f.env == "" || !s.cfg.EnvSet[f.env] {
			continue
		}
		if slices.Contains(clamped, f.name) {
			s.log.Warn(f.env+" is out of range; clamped", "setting", f.name, "value", fieldValue(f, &env))
		}
		if st.set.Version > 0 && fieldValue(f, &env) != fieldValue(f, &st.set) {
			s.log.Warn(f.env+" is ignored: the saved Mooring setting is used", "setting", f.name)
		}
	}
	s.mopts.Store(st)
	return nil
}

func fieldValue(f moptField, v *store.MooringSettings) any {
	switch p := f.ptr(v).(type) {
	case *int:
		return *p
	case *bool:
		return *p
	case *string:
		return *p
	}
	return nil
}

// Mooring returns the current Mooring settings.
func (s *Server) Mooring() store.MooringSettings {
	if st := s.mopts.Load(); st != nil {
		return st.set
	}
	return s.envMooringSettings()
}

// OnMooringSettings registers f to run, in registration order and
// synchronously, after every stored change of the settings; hooks must not
// block.
func (s *Server) OnMooringSettings(f func(store.MooringSettings)) {
	s.moptsMu.Lock()
	s.moptsHooks = append(s.moptsHooks, f)
	s.moptsMu.Unlock()
}

func (s *Server) moptState() *mooringState {
	if st := s.mopts.Load(); st != nil {
		return st
	}
	return &mooringState{set: s.envMooringSettings(), origin: moptOrigin("default")}
}

// RegisterMooringSettings registers the Mooring settings, host values and
// token routes.
func (s *Server) RegisterMooringSettings() {
	s.HandleFunc("GET /v1/settings/mooring", s.handleMooringGet)
	s.HandleFunc("PATCH /v1/settings/mooring", s.handleMooringPatch)
	s.HandleFunc("GET /v1/settings/host", s.handleHostSettings)
	s.HandleFunc("GET /v1/tokens", s.handleTokens)
}

func mooringView(v store.MooringSettings) map[string]any {
	m := make(map[string]any, len(moptFields))
	for _, f := range moptFields {
		m[f.name] = fieldValue(f, &v)
	}
	return m
}

func mooringBody(v store.MooringSettings, origin map[string]string, warnings []string) map[string]any {
	if warnings == nil {
		warnings = []string{}
	}
	return map[string]any{"settings": mooringView(v), "origin": origin, "version": v.Version, "warnings": warnings}
}

func (s *Server) handleMooringGet(w http.ResponseWriter, _ *http.Request) {
	st := s.moptState()
	b := mooringBody(st.set, st.origin, nil)
	delete(b, "warnings")
	w.Header().Set("ETag", lifecycleSettingsETag(st.set.Version))
	writeJSON(w, http.StatusOK, b)
}

// applyMooringPatch merges the body into v: unknown fields and wrong types are
// invalid_body.
func applyMooringPatch(raw []byte, v store.MooringSettings) (store.MooringSettings, error) {
	var m map[string]json.RawMessage
	if err := decodeStrict(raw, &m); err != nil {
		return v, err
	}
	for k, rv := range m {
		i := slices.IndexFunc(moptFields, func(f moptField) bool { return f.name == k })
		if i < 0 {
			return v, badBody("body")
		}
		if string(rv) == "null" {
			continue
		}
		if err := decodeStrict(rv, moptFields[i].ptr(&v)); err != nil {
			return v, err
		}
	}
	return v, nil
}

// validateMooringSettings checks the merged settings; one error per bad field.
func validateMooringSettings(v store.MooringSettings) error {
	var errs validate.Errors
	bad := func(path, msg string) {
		errs = append(errs, validate.FieldError{Path: path, Code: "invalid_setting", Message: msg})
	}
	if !slices.Contains([]int{10, 25, 50, 100, 200}, v.PageSize) {
		bad("page_size", "page_size must be 10, 25, 50, 100 or 200")
	}
	if v.TimeDisplay != "local" && v.TimeDisplay != "utc" {
		bad("time_display", "time_display must be local or utc")
	}
	for _, f := range moptFields {
		if f.msg == "" {
			continue
		}
		if n := *f.ptr(&v).(*int); n < f.min || n > f.max {
			bad(f.name, f.msg)
		}
	}
	if v.SessionMaxHours >= 1 && v.SessionMaxHours <= 168 && v.SessionMaxHours*60 < v.SessionIdleMinutes {
		bad("session_max_hours", "session_max_hours must be at least session_idle_minutes")
	}
	if len(errs) == 0 {
		return nil
	}
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: errs}
}

const dnsWritesWarning = "DNS writes on: Mooring will add and remove records in the zones it manages."

func (s *Server) handleMooringPatch(w http.ResponseWriter, r *http.Request) {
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
	dry := false
	switch r.URL.Query().Get("dry_run") {
	case "", "false", "0":
	case "true", "1":
		dry = true
	default:
		s.fail(w, r, validate.Errors{{Path: "dry_run", Code: "invalid_value", Message: "dry_run is true, 1, false or 0"}})
		return
	}
	before := s.moptState().set
	after, err := applyMooringPatch(raw, before)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if v, perr := strconv.ParseInt(strings.Trim(tag, `"`), 10, 64); perr != nil || v != before.Version {
		s.fail(w, r, draft.ErrPrecondition)
		return
	}
	if err := validateMooringSettings(after); err != nil {
		s.fail(w, r, err)
		return
	}
	var warnings []string
	if after.DNSWrites && !before.DNSWrites {
		warnings = append(warnings, dnsWritesWarning)
	}
	saved := after
	// A patch that changes nothing stores nothing: no new version, history
	// entry, notification or timer reset.
	if !dry && after != before {
		if s.store == nil {
			s.fail(w, r, errors.New("no store"))
			return
		}
		if saved, err = s.store.MooringSettingsPut(ctx, after, before.Version); err != nil {
			if errors.Is(err, store.ErrStale) {
				err = draft.ErrPrecondition
			}
			s.fail(w, r, err)
			return
		}
		s.mopts.Store(&mooringState{set: saved, origin: moptOrigin("saved")})
		s.moptsMu.Lock()
		hooks := slices.Clone(s.moptsHooks)
		s.moptsMu.Unlock()
		for _, h := range hooks {
			h(saved)
		}
		s.mooringSettingsChanged(r, before, saved)
	}
	w.Header().Set("ETag", lifecycleSettingsETag(saved.Version))
	origin := moptOrigin("saved")
	if after == before {
		origin = s.moptState().origin
	}
	writeJSON(w, http.StatusOK, mooringBody(saved, origin, warnings))
}

// mooringSettingsChanged records the history entry, the notification and the
// GUI event of a stored change. A failure is logged and does not undo it.
func (s *Server) mooringSettingsChanged(r *http.Request, before, after store.MooringSettings) {
	ctx := r.Context()
	b, _ := json.Marshal(mooringView(before))
	a, _ := json.Marshal(mooringView(after))
	id, err := uuid.NewV7()
	if err == nil {
		actor, via := draft.ActorOf(ctx)
		err = s.store.RecordHistory(ctx, []store.HistoryEntry{{ID: id.String(), Cause: "settings", By: "manual",
			Actor: actor, Via: via, Entity: "settings=mooring", Kind: "mooring-settings", Name: "Mooring settings",
			Action: "changed", Time: time.Now().UTC(), Before: b, After: a}})
	}
	if err != nil {
		s.log.Error("Mooring settings history not recorded", "err_type", errType(err))
	}
	changed := []string{}
	for _, f := range moptFields {
		if fieldValue(f, &before) != fieldValue(f, &after) {
			changed = append(changed, f.name)
		}
	}
	s.Notify(ctx, "mooring-settings-changed", "info", "Mooring settings changed", "settings=mooring", changed)
	if s.hub != nil {
		s.hub.Publish(events.Event{Name: "mooring-settings", Data: map[string]any{"version": after.Version}})
	}
}

type hostSetting struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
	Env   string `json:"env"`
}

func (s *Server) handleHostSettings(w http.ResponseWriter, _ *http.Request) {
	c := s.cfg
	str := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	list := func(v []string) []string {
		if v == nil {
			return []string{}
		}
		return v
	}
	secs := func(d time.Duration) int { return int(d / time.Second) }
	proxies := []string{}
	for _, p := range c.TrustedProxies {
		proxies = append(proxies, p.String())
	}
	var prof any
	if c.Profile != nil {
		prof = c.Profile.Name()
	}
	items := []hostSetting{
		{"listen", str(c.Listen), "MOORING_LISTEN"}, {"data_dir", str(c.DataDir), "MOORING_DATA"},
		{"config_file", str(c.LiveFile), "MOORING_CONFIG"}, {"helper_socket", str(c.HelperSocket), "MOORING_HELPER_SOCKET"},
		{"helper_events_socket", str(c.HelperEventsSocket), "MOORING_HELPER_EVENTS_SOCKET"},
		{"leases_socket", str(c.LeasesSocket), "MOORING_LEASES_SOCKET"},
		{"tls_hosts", list(c.TLSHosts), "MOORING_TLS_HOSTS"}, {"allowed_origins", list(c.AllowedOrigins), "MOORING_ALLOWED_ORIGINS"},
		{"trusted_proxies", proxies, "MOORING_TRUSTED_PROXIES"}, {"profile", prof, "MOORING_PROFILE"},
		{"dns_port", c.DNSPort, "MOORING_DNS_PORT"}, {"helper_timeout_seconds", secs(c.HelperTimeout), "MOORING_HELPER_TIMEOUT_S"},
		{"ready_settle_seconds", secs(c.ReadySettle), "MOORING_READY_SETTLE_S"}, {"target_stop_seconds", secs(c.TargetStop), "MOORING_TARGET_STOP_S"},
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	toks, err := s.store.TokenList(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cur, _ := draft.ActorOf(r.Context())
	items := make([]map[string]any, 0, len(toks))
	for _, t := range toks {
		items = append(items, map[string]any{"id": t.ID, "scope": t.Scope,
			"created_at": t.CreatedAt.UTC().Format(time.RFC3339), "current": t.ID == cur})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
