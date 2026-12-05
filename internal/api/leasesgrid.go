package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/leasewatch"
	"github.com/oraclepython/mooring/internal/profile/ns10"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// DefaultLeasesSocket is the read-now socket of mooring-leases.
const DefaultLeasesSocket = "/run/mooring-leases/leases.sock"

const (
	// defaultLeasesWait is how long POST /v1/leases/sync waits for the
	// leases service.
	defaultLeasesWait = 10 * time.Second
	// staleAfter is the age of the latest snapshot, and of dhcpd's start,
	// past which L-stale is raised.
	staleAfter = 12 * time.Minute
	// maxGridBits is the longest-prefix limit: grids are drawn for /22 and
	// smaller subnets.
	minGridPrefix = 22
)

// registerLeasesGrid registers the sync and grid routes.
func (s *Server) registerLeasesGrid() {
	s.HandleFunc("POST /v1/leases/sync", s.handleLeasesSync)
	s.HandleFunc("GET /v1/subnets/{id}/grid", s.handleSubnetGrid)
}

// leasesUnavailable is the 503 of a leases service that did not answer; it
// carries the latest sync's read_at (null if none).
type leasesUnavailable struct {
	problem
	LastSync *time.Time `json:"last_sync"`
}

func (s *Server) handleLeasesSync(w http.ResponseWriter, r *http.Request) {
	wait := s.cfg.LeasesWait
	if wait <= 0 {
		wait = defaultLeasesWait
	}
	res, err := s.readNow(r.Context(), wait)
	if err != nil {
		s.leasesUnavailable(w, r, "the leases service did not answer")
		return
	}
	// The service answers {"error":...} when it is busy, timed out or
	// refused: nothing was read, which is not a 200.
	if res.Error != "" && !res.Stored && !res.Preview {
		s.leasesUnavailable(w, r, "the leases service could not read: "+res.Error)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// leasesUnavailable answers 503 leases_unavailable with the last sync time.
func (s *Server) leasesUnavailable(w http.ResponseWriter, r *http.Request, detail string) {
	latest, have, e := s.store.LeaseSyncLatest(r.Context())
	if e != nil {
		s.failStore(w, r, e)
		return
	}
	p := leasesUnavailable{problem: problem{Type: "about:blank", Title: "leases_unavailable", Status: http.StatusServiceUnavailable,
		Detail: detail, Errors: validate.Errors{{Code: "leases_unavailable", Message: detail}}}}
	if have {
		t := latest.ReadAt
		p.LastSync = &t
	}
	s.log.Error("request refused", "method", r.Method, "path", capPath(r.URL.Path), "status", p.Status, "code", "leases_unavailable")
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// readNow asks the leases service for an immediate read.
func (s *Server) readNow(ctx context.Context, wait time.Duration) (leasewatch.ReadNowResult, error) {
	var res leasewatch.ReadNowResult
	sock := s.cfg.LeasesSocket
	if sock == "" {
		sock = DefaultLeasesSocket
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return res, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	if _, err := c.Write([]byte(`{"op":"read-now"}` + "\n")); err != nil {
		return res, err
	}
	// One JSON line; the decoder stops at the end of the value.
	if err := json.NewDecoder(c).Decode(&res); err != nil {
		return res, err
	}
	return res, nil
}

// dhcpdStatus is the helper's view of dhcpd, nil when the helper is not
// configured or does not answer.
func (s *Server) dhcpdStatus(ctx context.Context) *helperproto.TargetStatus {
	if s.cfg.HelperSocket == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := helperproto.Call(ctx, s.cfg.HelperSocket, helperproto.Request{Op: helperproto.OpStatus})
	if err != nil || resp.Status == nil {
		return nil
	}
	return resp.Status
}

func dhcpdView(st *helperproto.TargetStatus) any {
	if st == nil {
		return nil
	}
	return map[string]any{"running": st.Running, "started_at": st.StartedAt, "ready": st.Ready}
}

// staleFinding is L-stale: dhcpd has been running for more than twelve
// minutes (twice the watcher's default safety net, with margin, as it pushes
// a heartbeat every period) and no snapshot newer than that exists. Running
// is enough: a watcher that cannot tell ready must not hide the finding.
func staleFinding(st *helperproto.TargetStatus, latest store.LeaseSync, have bool, now time.Time) []leaseFinding {
	if st == nil || !st.Running {
		return nil
	}
	started, err := time.Parse(time.RFC3339, st.StartedAt)
	if err != nil || now.Sub(started) <= staleAfter {
		return nil
	}
	if have && now.Sub(latest.ReadAt) <= staleAfter {
		return nil
	}
	since := "ever"
	if have {
		since = latest.ReadAt.UTC().Format(time.RFC3339)
	}
	return []leaseFinding{{Code: "L-stale", Message: "no leases snapshot since " + since + "; is mooring-leases running?"}}
}

// ---- the grid ----

type gridCell struct {
	Address string         `json:"address"`
	State   string         `json:"state"`
	Flags   []string       `json:"flags"`
	Host    map[string]any `json:"host,omitempty"`
	Lease   map[string]any `json:"lease,omitempty"`
	PoolID  string         `json:"pool_id,omitempty"`
}

func prefixOf(n *model.Subnet) (netip.Prefix, bool) {
	if !n.Network.IsValid() || !n.Netmask.IsValid() || !n.Netmask.Is4() {
		return netip.Prefix{}, false
	}
	ones := 0
	for _, b := range n.Netmask.As4() {
		for ; b != 0; b <<= 1 {
			ones++
		}
	}
	return netip.PrefixFrom(n.Network, ones), true
}

func (s *Server) handleSubnetGrid(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := checkID("", id, model.KindSubnet); err != nil {
		s.fail(w, r, err)
		return
	}
	rev := "draft"
	switch v := r.URL.Query().Get("revision"); v {
	case "", "draft":
	case "deployed":
		rev = v
	default:
		s.fail(w, r, badRequest("revision", "invalid_revision", "revision must be draft or deployed"))
		return
	}
	ctx := r.Context()
	d, err := s.store.Draft(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	revID := d.HeadID
	if rev == "deployed" {
		revID = d.BaseID
	}
	m, _, err := s.pipeline.Revision(ctx, revID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	it, err := entityByID(m, id, model.KindSubnet)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sub := it.(*model.Subnet)
	pfx, ok := prefixOf(sub)
	if !ok {
		s.fail(w, r, notFound())
		return
	}
	if pfx.Bits() < minGridPrefix {
		s.fail(w, r, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Code: "grid_too_large", Message: "grids are drawn for /22 and smaller subnets"}}})
		return
	}
	rows, err := s.store.Leases(ctx, id)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	latest, have, err := s.store.LeaseSyncLatest(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	dep, err := s.deployedModel(ctx)
	if err != nil {
		s.failStore(w, r, err)
		return
	}

	// Clashes (against the deployed revision) and abandoned addresses.
	clash := map[string]bool{}
	for _, f := range derivedLeaseFindings(dep, rows) {
		if f.Code == "L-clash" {
			clash[f.Address] = true
		}
	}
	abandoned := map[string]bool{}
	if have {
		var fs []leaseFinding
		_ = json.Unmarshal(latest.Findings, &fs)
		for _, f := range fs {
			if f.Code == "L-abandoned" {
				abandoned[f.Address] = true
			}
		}
	}
	byAddr := map[string]store.LeaseRow{}
	for _, row := range rows {
		byAddr[row.Address] = row
	}

	// Hosts of the chosen revision by fixed address, and of the deployed one.
	hostsAt := func(mm *model.Model) map[string]*model.Host {
		out := map[string]*model.Host{}
		if mm == nil {
			return out
		}
		_, _, hosts := semantic.Places(mm)
		for _, hp := range hosts {
			for _, hi := range hp.Host.Body {
				if fa, ok := hi.(*model.FixedAddress); ok {
					for _, a := range fa.Addrs {
						if ad, ok := a.(model.Addr); ok {
							out[ad.Canonical()] = hp.Host
						}
					}
				}
			}
		}
		return out
	}
	hosts := hostsAt(m)
	depHosts := hosts
	if rev != "deployed" {
		depHosts = hostsAt(dep)
	}

	type poolRange struct {
		lo, hi netip.Addr
		id     string
	}
	var pools []poolRange
	for _, si := range sub.Body {
		switch x := si.(type) {
		case *model.Pool:
			for _, pi := range x.Body {
				if rg, ok := pi.(*model.Range); ok {
					hi := rg.Low
					if rg.High.IsValid() {
						hi = rg.High
					}
					pools = append(pools, poolRange{rg.Low, hi, x.ID})
				}
			}
		case *model.Range:
			hi := x.Low
			if x.High.IsValid() {
				hi = x.High
			}
			pools = append(pools, poolRange{x.Low, hi, ""})
		}
	}

	// The profile's ranges.
	var static, resv *ns10.Range
	isNS10 := s.cfg.Profile != nil && s.cfg.Profile.Name() == ns10.Name
	if isNS10 {
		doc, err := ns10.Decode(m)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		rs := doc.Subnets[id]
		static, resv = rs.Static, rs.Reservation
	}
	// A subnet with no profile range is drawn as without the profile.
	hasRanges := static != nil || resv != nil
	rangeStr := func(r *ns10.Range) any {
		if r == nil {
			return nil
		}
		return r.String()
	}

	cells := make([]gridCell, 0, 1<<(32-pfx.Bits()))
	bcast := pfx.Masked().Addr()
	for n := 0; n < 1<<(32-pfx.Bits())-1; n++ {
		bcast = bcast.Next()
	}
	for a := pfx.Masked().Addr(); pfx.Contains(a); a = a.Next() {
		key := a.String()
		c := gridCell{Address: key, Flags: []string{}}
		var inStatic, inResv bool
		if static != nil && static.Contains(a) {
			inStatic = true
		}
		if resv != nil && resv.Contains(a) {
			inResv = true
		}
		if h, ok := hosts[key]; ok {
			c.Host = map[string]any{"id": h.ID, "name": h.Name}
		}
		if row, ok := byAddr[key]; ok {
			l := rowLease(row)
			client := l.ClientHostname()
			if client == "" {
				// Hardware is "<type> <mac>": the MAC is the client.
				client = l.Hardware()
				if i := strings.LastIndexByte(client, ' '); i >= 0 {
					client = client[i+1:]
				}
			}
			if client == "" {
				client = l.UID()
			}
			c.Lease = map[string]any{"id": row.ID, "client": client, "hostname": l.ClientHostname(), "ends": row.Ends}
		}
		inPool := ""
		for _, p := range pools {
			if p.lo.Compare(a) <= 0 && a.Compare(p.hi) <= 0 {
				inPool = "y"
				c.PoolID = p.id
				break
			}
		}
		switch {
		case a == pfx.Masked().Addr():
			c.State = "network"
		case a == bcast:
			c.State = "broadcast"
		case c.Host != nil:
			c.State = "reserved"
			if _, ok := depHosts[key]; !ok {
				c.Flags = append(c.Flags, "pending")
			}
		case c.Lease != nil:
			c.State = "leased"
		case inPool != "":
			c.State = "pool-free"
		default:
			c.State = "unassigned"
		}
		if c.State != "pool-free" {
			c.PoolID = ""
		}
		if clash[key] {
			c.Flags = append(c.Flags, "clash")
		}
		if abandoned[key] {
			c.Flags = append(c.Flags, "abandoned")
		}
		if inStatic {
			c.Flags = append(c.Flags, "static-range")
		}
		if inResv {
			c.Flags = append(c.Flags, "reservation-range")
		}
		if hasRanges && c.State == "reserved" && !inStatic && !inResv {
			c.Flags = append(c.Flags, "outside-range")
		}
		if c.State == "unassigned" && (!hasRanges || inStatic || inResv) {
			c.Flags = append(c.Flags, "clickable")
		}
		cells = append(cells, c)
	}
	var asOf any
	if have {
		asOf = latest.ReadAt
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subnet":   map[string]any{"id": id, "network": pfx.Masked().Addr().String(), "prefix": pfx.Bits()},
		"revision": rev, "as_of": asOf,
		"ranges": map[string]any{"static": rangeStr(static), "reservation": rangeStr(resv)},
		"cells":  cells,
	})
}
