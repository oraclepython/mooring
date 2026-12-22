package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// Watches (leg 15e): a record-and-notify rule on a host event type and a
// target. A dhcpack watch on a host is what tracks the host.

var (
	// watchTypes are the host event types a watch may name (ruling 15e-1).
	watchTypes = []string{"dhcpack", "dhcprelease", "decline", "abandoned", "no-free-leases", "ddns-update", "ddns-failure"}
	// watchKinds are the target kinds.
	watchKinds = []string{"host", "ip", "mac", "subnet", "all"}
)

// RegisterWatches registers the watch routes.
func (s *Server) RegisterWatches() {
	s.HandleFunc("GET /v1/watches", s.handleWatchList)
	s.HandleFunc("POST /v1/watches", s.handleWatchCreate)
	s.HandleFunc("GET /v1/watches/{id}", s.handleWatchGet)
	s.HandleFunc("PATCH /v1/watches/{id}", s.handleWatchPatch)
	s.HandleFunc("DELETE /v1/watches/{id}", s.handleWatchDelete)
}

func watchView(w store.Watch) map[string]any {
	return map[string]any{"id": w.ID, "type": w.Type, "target_kind": w.TargetKind, "target": w.Target,
		"notify": w.Notify, "auto": w.Auto, "created": fmtTime(w.Created)}
}

func watchName(w store.Watch) string {
	return strings.TrimSpace(w.Type + " " + w.TargetKind + " " + w.Target)
}

// tracksHost reports whether w is a watch that tracks a host.
func tracksHost(w store.Watch) bool { return w.Type == "dhcpack" && w.TargetKind == "host" }

// normMAC returns the canonical lower-case colon form of a MAC written with
// ":" or "-" separators.
func normMAC(s string) (string, bool) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' })
	if len(parts) != 6 || strings.Count(s, ":")+strings.Count(s, "-") != 5 {
		return "", false
	}
	for i, p := range parts {
		if len(p) != 2 {
			return "", false
		}
		for _, c := range strings.ToLower(p) {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return "", false
			}
		}
		parts[i] = strings.ToLower(p)
	}
	return strings.Join(parts, ":"), true
}

// checkWatch validates a watch's type, kind and target against the applied
// model and returns the normalised target.
func (s *Server) checkWatch(ctx context.Context, typ, kind, target string) (string, error) {
	if typ == "gap" || strings.HasPrefix(typ, "dhcpd-") {
		return "", dnsProblem(http.StatusUnprocessableEntity, "server_event", "server events are always on; they cannot be watched")
	}
	if !slices.Contains(watchTypes, typ) {
		return "", dnsProblem(http.StatusUnprocessableEntity, "invalid_type", "type is one of "+strings.Join(watchTypes, ", "))
	}
	if !slices.Contains(watchKinds, kind) {
		return "", dnsProblem(http.StatusUnprocessableEntity, "invalid_target_kind", "target_kind is one of "+strings.Join(watchKinds, ", "))
	}
	bad := func(msg string) error { return dnsProblem(http.StatusUnprocessableEntity, "invalid_target", msg) }
	switch kind {
	case "all":
		if target != "" {
			return "", bad("target_kind all takes no target")
		}
	case "ip":
		a, err := netip.ParseAddr(target)
		if err != nil || !a.Is4() {
			return "", bad("target is not an IPv4 address")
		}
		return a.String(), nil
	case "mac":
		m, ok := normMAC(target)
		if !ok {
			return "", bad("target is not a MAC address")
		}
		return m, nil
	case "host", "subnet":
		m, err := s.appliedModel(ctx)
		if err != nil {
			return "", err
		}
		k := model.KindHost
		if kind == "subnet" {
			k = model.KindSubnet
		}
		if _, err := entityByID(m, target, k); err != nil {
			return "", dnsProblem(http.StatusUnprocessableEntity, "unknown_target", "the target is not in the applied configuration")
		}
	}
	return target, nil
}

func (s *Server) failWatch(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.fail(w, r, dnsProblem(http.StatusNotFound, "not_found", "no such watch"))
	case errors.Is(err, store.ErrDuplicate):
		s.fail(w, r, dnsProblem(http.StatusConflict, "duplicate_watch", "a watch with this type and target exists"))
	default:
		s.fail(w, r, err)
	}
}

func (s *Server) handleWatchList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	ws, err := s.store.WatchList(r.Context(), store.WatchQuery{Type: q.Get("type"), TargetKind: q.Get("target_kind"), Target: q.Get("target")})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := []map[string]any{}
	for _, x := range ws {
		if matchQ(q.Get("q"), watchName(x), x.ID) {
			items = append(items, watchView(x))
		}
	}
	items, page := applyPage(items, pg)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "page": page})
}

func (s *Server) handleWatchGet(w http.ResponseWriter, r *http.Request) {
	x, err := s.store.WatchGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failWatch(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, watchView(x))
}

// hostTracked reports whether a dhcpack watch exists on the host.
func (s *Server) hostTracked(ctx context.Context, host string) (bool, error) {
	ws, err := s.store.WatchList(ctx, store.WatchQuery{Type: "dhcpack", TargetKind: "host", Target: host})
	return len(ws) > 0, err
}

func (s *Server) handleWatchCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	raw, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Type       string `json:"type"`
		TargetKind string `json:"target_kind"`
		Target     string `json:"target"`
		Notify     *bool  `json:"notify"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	target, err := s.checkWatch(ctx, in.Type, in.TargetKind, in.Target)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	nw := store.Watch{Type: in.Type, TargetKind: in.TargetKind, Target: target, Notify: in.Notify == nil || *in.Notify}
	retrack := false
	if tracksHost(nw) {
		tracked, err := s.hostTracked(ctx, target)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		retrack = !tracked
	}
	got, err := s.store.WatchCreate(ctx, nw)
	if err != nil {
		s.failWatch(w, r, err)
		return
	}
	if retrack {
		if err := s.store.HostLifecycleRetrack(ctx, target, time.Now()); err != nil {
			s.log.Error("host tracking not restarted", "err_type", errType(err))
		}
	}
	actor, _ := draft.ActorOf(ctx)
	if err := s.watchHistory(ctx, got, "created", "manual", actor); err != nil {
		s.log.Error("watch history not recorded", "err_type", errType(err))
	}
	if tracksHost(got) {
		s.kick()
	}
	w.Header().Set("Location", "/v1/watches/"+got.ID)
	writeJSON(w, http.StatusCreated, watchView(got))
}

func (s *Server) handleWatchPatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	old, err := s.store.WatchGet(ctx, r.PathValue("id"))
	if err != nil {
		s.failWatch(w, r, err)
		return
	}
	raw, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Type       *string `json:"type"`
		TargetKind *string `json:"target_kind"`
		Target     *string `json:"target"`
		Notify     *bool   `json:"notify"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	nw := old
	if in.Type != nil {
		nw.Type = *in.Type
	}
	if in.TargetKind != nil {
		nw.TargetKind = *in.TargetKind
	}
	if in.Target != nil {
		nw.Target = *in.Target
	}
	if in.Notify != nil {
		nw.Notify = *in.Notify
	}
	if nw.Type != old.Type || nw.TargetKind != old.TargetKind || nw.Target != old.Target {
		if nw.Target, err = s.checkWatch(ctx, nw.Type, nw.TargetKind, nw.Target); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	retargeted := nw.Type != old.Type || nw.TargetKind != old.TargetKind || nw.Target != old.Target
	if retargeted {
		nw.Auto = false
	}
	retrack := false
	if retargeted && tracksHost(nw) {
		tracked, err := s.hostTracked(ctx, nw.Target)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		retrack = !tracked
	}
	got, err := s.store.WatchUpdate(ctx, nw)
	if err != nil {
		s.failWatch(w, r, err)
		return
	}
	if retargeted {
		if retrack {
			if err := s.store.HostLifecycleRetrack(ctx, got.Target, time.Now()); err != nil {
				s.log.Error("host tracking not restarted", "err_type", errType(err))
			}
		}
		actor, _ := draft.ActorOf(ctx)
		if err := s.recordWatchHistory(ctx, &old, &got, "changed", "manual", actor); err != nil {
			s.log.Error("watch history not recorded", "err_type", errType(err))
		}
		if tracksHost(old) || tracksHost(got) {
			s.kick()
		}
	}
	writeJSON(w, http.StatusOK, watchView(got))
}

func (s *Server) handleWatchDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	old, err := s.store.WatchGet(ctx, r.PathValue("id"))
	if err == nil {
		err = s.store.WatchDelete(ctx, old.ID)
	}
	if err != nil {
		s.failWatch(w, r, err)
		return
	}
	actor, _ := draft.ActorOf(ctx)
	if err := s.watchHistory(ctx, old, "deleted", "manual", actor); err != nil {
		s.log.Error("watch history not recorded", "err_type", errType(err))
	}
	if tracksHost(old) {
		s.kick()
	}
	w.WriteHeader(http.StatusNoContent)
}

// watchHistory records a created or deleted watch as a history entry
// (cause lifecycle, ruling 15e-14).
func (s *Server) watchHistory(ctx context.Context, w store.Watch, action, by, actor string) error {
	if action == "deleted" {
		return s.recordWatchHistory(ctx, &w, nil, action, by, actor)
	}
	return s.recordWatchHistory(ctx, nil, &w, action, by, actor)
}

// recordWatchHistory writes one watch history entry; before or after is nil
// for a create or a delete.
func (s *Server) recordWatchHistory(ctx context.Context, before, after *store.Watch, action, by, actor string) error {
	cur := after
	if cur == nil {
		cur = before
	}
	enc := func(w *store.Watch) json.RawMessage {
		if w == nil {
			return nil
		}
		b, _ := json.Marshal(watchView(*w))
		return b
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	_, via := draft.ActorOf(ctx)
	if by == "automatic" {
		via = ""
	}
	return s.store.RecordHistory(ctx, []store.HistoryEntry{{ID: id.String(), Cause: "lifecycle", By: by, Actor: actor, Via: via,
		Entity: cur.ID, Kind: "watch", Name: watchName(*cur), Action: action, Time: time.Now().UTC(),
		Before: enc(before), After: enc(after)}})
}
