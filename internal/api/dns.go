package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// DNS reconciliation (leg 15d): status, findings, Remove of an unattributed
// record and Check now. The runner does the work; these routes read the store
// and queue jobs.

// dnsFindingKinds is the closed set of finding kinds.
var dnsFindingKinds = []string{
	"missing_written", "wrong_overwritten", "leftover_removed", "would_write", "would_remove",
	"dynamic_mismatch", "dynamic_leftover", "dynamic_leftover_removed", "reserved_name_conflict", "unattributed", "untracked",
	"changed_meanwhile", "zone_unreachable", "transfer_refused", "update_refused",
}

// RegisterDNS registers the DNS reconciliation routes.
func (s *Server) RegisterDNS() {
	s.HandleFunc("GET /v1/dns", s.handleDNSStatus)
	s.HandleFunc("GET /v1/dns/findings", s.handleDNSFindings)
	s.HandleFunc("GET /v1/dns/findings/{id}", s.handleDNSFindingGet)
	s.HandleFunc("POST /v1/dns/findings/{id}/remove", s.handleDNSRemove)
	s.HandleFunc("POST /v1/dns/sweep", s.handleDNSSweep)
}

func dnsProblem(status int, code, msg string) error {
	return &draft.Refusal{Status: status, Errors: validate.Errors{{Code: code, Message: msg}}}
}

func dnsFindingView(f store.DNSFinding) map[string]any {
	var resolved any
	if f.ResolvedAt != nil {
		resolved = fmtTime(*f.ResolvedAt)
	}
	return map[string]any{
		"id": f.ID, "zone": f.Zone, "name": f.Name, "type": f.Type, "value": f.Value, "kind": f.Kind,
		"detail": f.Detail, "host_id": f.HostID, "first_seen": fmtTime(f.FirstSeen), "last_seen": fmtTime(f.LastSeen),
		"resolved_at": resolved, "removable": dnsRemovable(f),
	}
}

func dnsRemovable(f store.DNSFinding) bool {
	return (f.Kind == "unattributed" || f.Kind == "dynamic_mismatch" || f.Kind == "dynamic_leftover") && f.ResolvedAt == nil && dnsrec.HostRecord(f.Zone, f.Name)
}

func (s *Server) handleDNSStatus(w http.ResponseWriter, r *http.Request) {
	writes := "off"
	if s.Mooring().DNSWrites {
		writes = "on"
	}
	g := s.gate()
	zones := []map[string]any{}
	lastSweep := ""
	if s.dns != nil {
		st := s.dns.Status()
		for _, z := range st.Zones {
			zones = append(zones, map[string]any{"name": z.Name, "server": z.Server, "mode": z.Mode, "updates": z.Updates,
				"last_check": fmtTime(z.LastCheck), "last_error": z.LastError})
		}
		lastSweep = fmtTime(st.LastSweep)
	}
	jobs, err := s.store.DNSJobs(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	failing := 0
	var next time.Time
	for _, j := range jobs {
		if j.Attempts > 0 {
			failing++
		}
		if next.IsZero() || j.NotBefore.Before(next) {
			next = j.NotBefore
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"writes": writes, "gate": map[string]any{"open": g.Open, "reason": string(g.Reason)},
		"zones": zones, "queue": map[string]any{"pending": len(jobs), "failing": failing, "next_due": fmtTime(next)},
		"last_sweep": lastSweep,
	})
}

func (s *Server) handleDNSFindings(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	q := store.DNSFindingQuery{Zone: qv.Get("zone"), Open: true, Limit: 100}
	if v := qv.Get("host"); v != "" {
		if err := checkID("host", v, model.KindHost); err != nil {
			s.fail(w, r, err)
			return
		}
		q.HostID = v
	}
	if v := qv.Get("kind"); v != "" {
		if !slices.Contains(dnsFindingKinds, v) {
			s.fail(w, r, badRequest("kind", "invalid_kind", "kind is not a known DNS finding kind"))
			return
		}
		q.Kind = v
	}
	if v := qv.Get("open"); v != "" {
		switch v {
		case "true":
		case "false":
			q.Open = false
		default:
			s.fail(w, r, badRequest("open", "invalid_open", "open must be true or false"))
			return
		}
	}
	if v := qv.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			s.fail(w, r, badRequest("limit", "invalid_range", "limit must be 1..1000"))
			return
		}
		q.Limit = n
	}
	if v := qv.Get("before"); v != "" {
		t, id, err := decodeDhcpCursor(v)
		if err != nil {
			s.fail(w, r, badRequest("before", "invalid_cursor", "before is not a cursor returned as next"))
			return
		}
		q.BeforeTime, q.BeforeID = t, id
	}
	offset, err := parseCursorOffset(r, "before")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q.Offset = offset
	rows, err := s.store.DNSFindings(r.Context(), q)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	items := make([]map[string]any, len(rows))
	for i, f := range rows {
		items[i] = dnsFindingView(f)
	}
	next := ""
	if len(rows) == q.Limit {
		last := rows[len(rows)-1]
		next = encodeDhcpCursor(last.LastSeen, last.ID)
	}
	total, err := s.store.DNSFindingsCount(r.Context(), q)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next, "page": cursorPage(total, next, q.Offset, q.Limit)})
}

func (s *Server) handleDNSFindingGet(w http.ResponseWriter, r *http.Request) {
	f, err := s.store.DNSFindingGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failLookup(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dnsFindingView(f))
}

func (s *Server) handleDNSRemove(w http.ResponseWriter, r *http.Request) {
	f, err := s.store.DNSFindingGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failLookup(w, r, err)
		return
	}
	switch {
	case !dnsRemovable(f):
		s.fail(w, r, dnsProblem(http.StatusUnprocessableEntity, "remove_unsupported", "only an open unattributed, dynamic_mismatch or dynamic_leftover finding of a host record can be removed"))
	case !s.Mooring().DNSWrites:
		s.fail(w, r, dnsProblem(http.StatusConflict, "writes_off", "DNS writes are off (Mooring setting dns_writes)"))
	case s.dns == nil:
		s.fail(w, r, dnsProblem(http.StatusServiceUnavailable, "dns_unavailable", "DNS reconciliation is not running"))
	default:
		actor, _ := draft.ActorOf(r.Context())
		s.enqueueDNS(w, r, "remove", f.ID, actor)
	}
}

func (s *Server) handleDNSSweep(w http.ResponseWriter, r *http.Request) {
	if s.dns == nil {
		s.fail(w, r, dnsProblem(http.StatusServiceUnavailable, "dns_unavailable", "DNS reconciliation is not running"))
		return
	}
	actor, _ := draft.ActorOf(r.Context())
	s.enqueueDNS(w, r, "sweep", "", actor)
}

func (s *Server) enqueueDNS(w http.ResponseWriter, r *http.Request, kind, target, actor string) {
	j, err := s.dns.Enqueue(r.Context(), kind, target, actor, time.Now())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job_id": j.ID})
}

// failLookup answers a finding lookup that failed: 404 not_found for an
// unknown id.
func (s *Server) failLookup(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, dnsProblem(http.StatusNotFound, "not_found", "no such DNS finding"))
		return
	}
	s.failStore(w, r, err)
}
