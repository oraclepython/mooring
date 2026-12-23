package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/leases"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// The leases mirror (leg 9b): the laptop-side watcher reads dhcpd.leases and
// PUTs a snapshot; the API is the only writer of the leases tables and owns
// the "active" rule and the history moves (leasesync.go).

// RegisterLeases registers the leases routes.
func (s *Server) RegisterLeases() {
	s.HandleFunc("PUT /v1/leases", s.handleLeasesPut)
	s.HandleFunc("GET /v1/leases", s.handleLeasesList)
	s.HandleFunc("GET /v1/leases/history", s.handleLeasesHistory)
	s.HandleFunc("GET /v1/leases/{id}", s.handleLeaseGet)
	s.registerLeasesGrid()
}

// leaseFinding is a finding about the mirror.
type leaseFinding struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Address string `json:"address,omitempty"`
	LeaseID string `json:"lease_id,omitempty"`
	HostID  string `json:"host_id,omitempty"`
	Line    int    `json:"line,omitempty"`
}

// deployedSubnets is the subnet-id function of the deployed revision (the
// draft's base); without an imported model no address is in a subnet.
func (s *Server) deployedModel(ctx context.Context) (*model.Model, error) {
	d, err := s.store.Draft(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m, _, err := s.pipeline.Revision(ctx, d.BaseID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return m, err
}

// subnetPrefixes lists the IPv4 subnets of m: prefixes and ids, in order.
func subnetPrefixes(m *model.Model) ([]netip.Prefix, []string) {
	var prefixes []netip.Prefix
	var ids []string
	if m != nil {
		subs, _, _, _ := semantic.Places(m)
		for _, sp := range subs {
			n := sp.Subnet
			if !n.Network.IsValid() || !n.Netmask.IsValid() || !n.Netmask.Is4() {
				continue
			}
			ones := 0
			for _, b := range n.Netmask.As4() {
				for ; b != 0; b <<= 1 {
					ones++
				}
			}
			prefixes = append(prefixes, netip.PrefixFrom(n.Network, ones))
			ids = append(ids, n.ID)
		}
	}
	return prefixes, ids
}

// subnetFunc returns the id of the subnet of m containing an address, "" if
// none.
func subnetFunc(m *model.Model) func(netip.Addr) string {
	prefixes, ids := subnetPrefixes(m)
	return func(a netip.Addr) string {
		for i, p := range prefixes {
			if p.Contains(a) {
				return ids[i]
			}
		}
		return ""
	}
}

// subnetCIDRFunc returns the "<network>/<bits>" of the subnet of m with an id, "" if none.
func subnetCIDRFunc(m *model.Model) func(string) string {
	prefixes, ids := subnetPrefixes(m)
	return func(id string) string {
		for i, x := range ids {
			if x == id {
				return prefixes[i].String()
			}
		}
		return ""
	}
}

func snapshotProblem(code, msg string) error {
	return &draft.Refusal{Status: http.StatusBadRequest, Errors: validate.Errors{{Path: "body", Code: code, Message: msg}}}
}

func (s *Server) handleLeasesPut(w http.ResponseWriter, r *http.Request) {
	b, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var req leases.Snapshot
	if err := decodeStrict(b, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.Source.ReadAt == nil || req.Source.ReadAt.IsZero() {
		s.fail(w, r, badRequest("source.read_at", "invalid_body", "source.read_at is required"))
		return
	}
	readAt := *req.Source.ReadAt
	var noteFindings []leaseFinding
	for _, n := range req.Notes {
		switch n {
		case "edited-while-stopped":
			noteFindings = append(noteFindings, leaseFinding{Code: "L-edited-while-stopped", Message: "dhcpd.leases changed while dhcpd was stopped"})
		case "watch-rearmed":
			noteFindings = append(noteFindings, leaseFinding{Code: "L-watch", Message: "the leases watch was re-established"})
		case "safety-net":
			noteFindings = append(noteFindings, leaseFinding{Code: "L-watch", Message: "the safety-net check found a change the watch missed"})
		default:
			s.fail(w, r, badRequest("notes", "invalid_note", "a note is one of: edited-while-stopped, watch-rearmed, safety-net"))
			return
		}
	}
	seen := map[netip.Addr]bool{}
	for _, l := range req.Leases {
		if !l.Address.IsValid() || seen[l.Address] {
			s.fail(w, r, snapshotProblem("invalid_lease", "every lease needs a valid address, once"))
			return
		}
		seen[l.Address] = true
	}

	s.leaseMu.Lock()
	defer s.leaseMu.Unlock()
	ctx := r.Context()
	if last, ok, err := s.store.LeaseSyncLatest(ctx); err != nil {
		s.failStore(w, r, err)
		return
	} else if ok && last.ReadAt.After(readAt) {
		s.fail(w, r, &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "stale_snapshot",
			Message: "a newer snapshot (read at " + last.ReadAt.UTC().Format(time.RFC3339) + ") is already applied"}}})
		return
	}
	prev, err := s.store.Leases(ctx, "")
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	m, err := s.deployedModel(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	now := time.Now().UTC()
	current, ended, counts := planSnapshotT(now, readAt, prev, req.Leases, subnetFunc(m), req.Truncated)

	fs := []leaseFinding{}
	for _, f := range req.Findings {
		fs = append(fs, leaseFinding{Code: f.Code, Message: f.Message, Line: f.Line})
	}
	if req.Truncated {
		fs = append(fs, leaseFinding{Code: "L-truncated", Message: "the leases file was cut off mid-write; the table was left unchanged"})
	}
	fs = append(fs, noteFindings...)
	for _, l := range req.Leases {
		if l.State() == "abandoned" {
			fs = append(fs, leaseFinding{Code: "L-abandoned", Address: l.Address.String(), Line: l.Line,
				Message: "dhcpd abandoned " + l.Address.String() + ": something answered on it before it was leased (an address conflict)"})
		}
	}
	// The prune runs inside the apply that stores the counts, so they have no
	// "pruned"; only this PUT's answer does.
	cj, _ := json.Marshal(map[string]int{"added": counts.Added, "kept": counts.Kept, "ended": counts.Ended})
	fj, _ := json.Marshal(fs)
	sync := store.LeaseSync{At: now, ReadAt: readAt, MTime: req.Source.MTime, Inode: req.Source.Inode, Size: req.Source.Size,
		DhcpdStartedAt: req.Source.DhcpdStartedAt, AuthoringByteOrder: req.AuthoringByteOrder, ServerDUID: req.ServerDUID, Counts: cj, Findings: fj}
	var pruneBefore time.Time
	if d := s.Mooring().LeaseHistoryDays; d > 0 {
		pruneBefore = now.AddDate(0, 0, -d)
	}
	counts.Pruned, err = s.store.LeasesApply(ctx, sync, current, ended, pruneBefore)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	s.dnsLeasesEnded(ctx, ended)
	if !pruneBefore.IsZero() {
		s.pruneDhcpEvents(ctx, pruneBefore)
	}
	latest, _, err := s.store.LeaseSyncLatest(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	ms := s.Mooring()
	writeJSON(w, http.StatusOK, map[string]any{"sync": syncView(latest), "counts": counts,
		"settings": map[string]any{"debounce_ms": ms.LeasesDebounceMs, "safety_net_seconds": ms.LeasesSafetyNetSeconds}})
}

func syncView(s store.LeaseSync) map[string]any {
	return map[string]any{"id": s.ID, "at": s.At, "read_at": s.ReadAt, "mtime": s.MTime, "inode": s.Inode, "size": s.Size,
		"dhcpd_started_at": s.DhcpdStartedAt, "authoring_byte_order": s.AuthoringByteOrder, "server_duid": s.ServerDUID,
		"counts": rawOr(s.Counts, "{}"), "findings": rawOr(s.Findings, "[]")}
}

func rawOr(b json.RawMessage, d string) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage(d)
	}
	return b
}

func leaseView(r store.LeaseRow) map[string]any {
	l := rowLease(r)
	stm := rawOr(r.Statements, "[]")
	return map[string]any{"id": r.ID, "address": r.Address, "client_key": r.ClientKey, "hardware": l.Hardware(), "uid": l.UID(),
		"client_hostname": l.ClientHostname(), "subnet_id": r.SubnetID, "starts": r.Starts, "ends": r.Ends, "cltt": r.Cltt,
		"first_seen": r.FirstSeen, "last_seen": r.LastSeen, "statements": stm}
}

func leaseViews(rows []store.LeaseRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, leaseView(r))
	}
	return out
}

// hostClientID is the client identifier of a host in the form of a lease's
// uid (lower-case hex, colon-separated), "" if it has none.
func hostClientID(o *model.Option) string {
	if len(o.Values) != 1 {
		return ""
	}
	var raw []byte
	switch v := o.Values[0].(type) {
	case model.Text:
		raw = []byte(string(v))
	case model.HexData:
		raw = v
	default:
		return ""
	}
	parts := make([]string, len(raw))
	for i, c := range raw {
		parts[i] = fmt.Sprintf("%02x", c)
	}
	return strings.Join(parts, ":")
}

// derivedLeaseFindings are the findings computed at read time from the table
// and the deployed revision: L-clash and L-unplaced.
func derivedLeaseFindings(m *model.Model, rows []store.LeaseRow) []leaseFinding {
	out := []leaseFinding{}
	byAddr := map[string]store.LeaseRow{}
	for _, r := range rows {
		byAddr[r.Address] = r
		if r.SubnetID == "" {
			out = append(out, leaseFinding{Code: "L-unplaced", Address: r.Address, LeaseID: r.ID, Message: r.Address + " is in no declared subnet"})
		}
	}
	if m == nil {
		return out
	}
	_, _, hosts, _ := semantic.Places(m)
	for _, hp := range hosts {
		var cid, hw string
		var fixed []string
		for _, it := range hp.Host.Body {
			switch n := it.(type) {
			case *model.Option:
				if isClientID(n) {
					cid = hostClientID(n)
				}
			case *model.Hardware:
				hw = n.MAC.Canonical()
			case *model.FixedAddress:
				for _, a := range n.Addrs {
					if ad, ok := a.(model.Addr); ok {
						fixed = append(fixed, ad.Canonical())
					}
				}
			}
		}
		for _, a := range fixed {
			r, ok := byAddr[a]
			if !ok {
				continue
			}
			l := rowLease(r)
			var differs bool
			var who string
			switch {
			case cid != "":
				differs, who = l.UID() != cid, "client id "+l.UID()
				if l.UID() == "" {
					who = "a client with no client id"
				}
			case hw != "":
				differs, who = l.Hardware() != hw, l.Hardware()
				if l.Hardware() == "" {
					who = "a client with no hardware address"
				}
			}
			if differs {
				out = append(out, leaseFinding{Code: "L-clash", Address: a, LeaseID: r.ID, HostID: hp.Host.ID,
					Message: a + " is reserved for host " + hp.Host.Name + " but leased to " + who})
			}
		}
	}
	return out
}

func (s *Server) handleLeasesList(w http.ResponseWriter, r *http.Request) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && state != "active" && state != "expired" {
		s.fail(w, r, badRequest("state", "invalid_value", "state must be active or expired"))
		return
	}
	subnet := r.URL.Query().Get("subnet")
	if subnet != "" {
		if err := checkID("subnet", subnet, model.KindSubnet); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	host := r.URL.Query().Get("host")
	if host != "" {
		if err := checkID("host", host, model.KindHost); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	ctx := r.Context()
	rows, err := s.store.Leases(ctx, subnet)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	all := rows
	if subnet != "" {
		if all, err = s.store.Leases(ctx, ""); err != nil {
			s.failStore(w, r, err)
			return
		}
	}
	latest, have, err := s.store.LeaseSyncLatest(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	m, err := s.deployedModel(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	findings := []leaseFinding{}
	if have {
		_ = json.Unmarshal(latest.Findings, &findings)
		if findings == nil {
			findings = []leaseFinding{}
		}
	}
	// Derived findings are computed over the whole table; a subnet read
	// keeps those of its own leases.
	inView := map[string]bool{}
	for _, r := range rows {
		inView[r.ID] = true
	}
	for _, f := range derivedLeaseFindings(m, all) {
		if subnet == "" || inView[f.LeaseID] {
			findings = append(findings, f)
		}
	}
	st := s.dhcpdStatus(ctx)
	findings = append(findings, staleFinding(st, latest, have, time.Now(), time.Duration(s.Mooring().LeasesStaleMinutes)*time.Minute)...)
	var hostMAC string
	hostAddrs := map[string]bool{}
	if host != "" && m != nil {
		if e, err := entityByID(m, host, model.KindHost); err == nil {
			if h, ok := e.(*model.Host); ok {
				hostMAC, hostAddrs = hostIdentity(h)
			}
		}
	}
	shown := slices.DeleteFunc(leaseViews(rows), func(v map[string]any) bool {
		if host != "" && !(hostMAC != "" && strings.EqualFold(strOf(v["hardware"]), hostMAC)) && !hostAddrs[strOf(v["address"])] {
			return true
		}
		if state != "" {
			ends, _ := v["ends"].(*time.Time)
			if (ends == nil || ends.After(time.Now())) != (state == "active") {
				return true
			}
		}
		return !matchQ(r.URL.Query().Get("q"), strOf(v["address"]), strOf(v["hardware"]), strOf(v["client_hostname"]))
	})
	sort.SliceStable(shown, func(i, j int) bool {
		return ipKey(strOf(shown[i]["address"])).Compare(ipKey(strOf(shown[j]["address"]))) < 0
	})
	window, page := applyPage(shown, pg)
	v := map[string]any{"as_of": nil, "sync": nil, "leases": window, "page": page, "findings": findings, "dhcpd": dhcpdView(st)}
	if have {
		v["as_of"], v["sync"] = latest.ReadAt, syncView(latest)
	}
	writeJSON(w, http.StatusOK, v)
}

// hostIdentity is the ethernet hardware ("ethernet <mac>", "" if none) and the fixed addresses of h.
func hostIdentity(h *model.Host) (string, map[string]bool) {
	mac, addrs := "", map[string]bool{}
	for _, it := range h.Body {
		switch x := it.(type) {
		case *model.Hardware:
			if strings.EqualFold(x.MAC.Type, "ethernet") {
				mac = x.MAC.Canonical() // "ethernet aa:bb:..", the form of a lease view
			}
		case *model.FixedAddress:
			for _, a := range x.Addrs {
				addrs[a.Canonical()] = true
			}
		}
	}
	return mac, addrs
}

func (s *Server) handleLeaseGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !model.IsLeaseID(id) {
		s.fail(w, r, badRequest("", "invalid_id", "not a lease id: lease=<lower-case uuid>"))
		return
	}
	row, hist, err := s.store.LeaseGet(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, notFound())
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v := leaseView(row)
	v["history"], v["ended_at"], v["end_state"] = hist, row.EndedAt, row.EndState
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleLeasesHistory(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	subnet := q.Get("subnet")
	if subnet != "" {
		if err := checkID("subnet", subnet, model.KindSubnet); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	var since time.Time
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			s.fail(w, r, badRequest("since", "invalid_since", "since must be an RFC 3339 time"))
			return
		}
		since = t
	}
	rows, err := s.store.LeaseHistory(r.Context(), subnet, since)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	out := leaseViews(rows)
	for i, row := range rows {
		out[i]["ended_at"], out[i]["end_state"] = row.EndedAt, row.EndState
	}
	out = slices.DeleteFunc(out, func(v map[string]any) bool {
		return !matchQ(q.Get("q"), strOf(v["address"]), strOf(v["hardware"]), strOf(v["client_hostname"]))
	})
	out, page := applyPage(out, pg)
	writeJSON(w, http.StatusOK, map[string]any{"leases": out, "page": page})
}

// recomputeLeaseSubnets sets the subnet id of every lease from the deployed
// revision (after a deploy, restore, reconcile, adopt or import, and at
// start). A failure is logged: the next snapshot recomputes them anyway.
func (s *Server) recomputeLeaseSubnets(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	s.leaseMu.Lock()
	defer s.leaseMu.Unlock()
	m, err := s.deployedModel(ctx)
	if err == nil {
		var rows []store.LeaseRow
		if rows, err = s.store.Leases(ctx, ""); err == nil {
			sf := subnetFunc(m)
			upd := map[string]string{}
			for _, r := range rows {
				if a, e := netip.ParseAddr(r.Address); e == nil {
					if id := sf(a); id != r.SubnetID {
						upd[r.ID] = id
					}
				}
			}
			if len(upd) > 0 {
				err = s.store.LeasesSetSubnets(ctx, upd)
			}
		}
	}
	if err != nil {
		s.log.Error("lease subnets not recomputed", "err_type", errType(err))
	}
}

// PruneLeaseHistory deletes the lease history older than
// the lease_history_days setting (0 keeps everything) and logs the count.
func (s *Server) PruneLeaseHistory(ctx context.Context) {
	days := s.Mooring().LeaseHistoryDays
	if days <= 0 {
		return
	}
	n, err := s.store.LeaseHistoryPrune(ctx, time.Now().AddDate(0, 0, -days))
	if err != nil {
		s.log.Error("lease history retention failed", "err_type", errType(err))
		return
	}
	s.log.Info("lease history pruned", "deleted", n, "retention_days", days)
}

// pruneAll is the start-time retention: lease history and DHCP events, one cut.
func (s *Server) pruneAll(ctx context.Context) {
	s.PruneLeaseHistory(ctx)
	if days := s.Mooring().LeaseHistoryDays; days > 0 {
		cut := time.Now().AddDate(0, 0, -days)
		s.pruneDhcpEvents(ctx, cut)
		s.pruneLifecycle(ctx, cut)
	}
	s.pruneHistory(ctx)
}

// StartLeases recomputes the lease subnets and prunes the history and the DHCP events, once.
func (s *Server) StartLeases(ctx context.Context) {
	s.recomputeLeaseSubnets(ctx)
	s.pruneAll(ctx)
}
