package api

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/events"
)

// instanceQuerier is the part of the DNS client the instance lookup uses.
type instanceQuerier interface {
	Query(ctx context.Context, name, typ string) ([]dnsclient.Record, error)
}

// instanceResult is the answer of GET /v1/instance.
type instanceResult struct {
	Label      string    `json:"label"`
	FQDN       string    `json:"fqdn"`
	Source     string    `json:"fqdn_source"` // "ptr" or "label"
	Address    string    `json:"address,omitempty"`
	ResolvedAt time.Time `json:"resolved_at,omitzero"`
	Reason     string    `json:"reason,omitempty"`
}

type instanceState struct {
	r atomic.Pointer[instanceResult]
}

func (s *Server) instanceLabel() string {
	for _, h := range s.cfg.TLSHosts {
		if _, err := netip.ParseAddr(h); err != nil {
			return h
		}
	}
	h, _ := os.Hostname()
	return h
}

// instanceAddress is the server's IPv4 address: the global server-identifier
// of m, else the first IPv4 literal of the TLS hosts.
func (s *Server) instanceAddress(m *model.Model) string {
	if m != nil && m.Global != nil {
		for _, it := range m.Global.Body {
			p, ok := it.(*model.Param)
			if !ok || p.Name != "server-identifier" || len(p.Args) != 1 {
				continue
			}
			if a, err := netip.ParseAddr(strings.Trim(p.Args[0].Canonical(), `"`)); err == nil && a.Is4() {
				return a.String()
			}
		}
	}
	for _, h := range s.cfg.TLSHosts {
		if a, err := netip.ParseAddr(h); err == nil && a.Is4() {
			return a.String()
		}
	}
	return ""
}

func (s *Server) instanceClient(server string, key dnsclient.Key) instanceQuerier {
	if s.instanceDNS != nil {
		return s.instanceDNS(server, key)
	}
	return &dnsclient.Client{Server: server, Key: key, Timeout: 10 * time.Second}
}

// instance works out the instance's name now: the PTR record of its address,
// else the label.
func (s *Server) instance(ctx context.Context) instanceResult {
	res := instanceResult{Label: s.instanceLabel(), Source: "label", ResolvedAt: s.clock().UTC()}
	res.FQDN = res.Label
	m, _ := s.appliedModel(ctx)
	res.Address = s.instanceAddress(m)
	if res.Address == "" {
		res.Reason = "no server address: set server-identifier or put the server's IPv4 address in MOORING_TLS_HOSTS"
		return res
	}
	a := netip.MustParseAddr(res.Address).As4()
	rev := fmt.Sprintf("%d.%d.%d.%d.in-addr.arpa.", a[3], a[2], a[1], a[0])
	var zone *semantic.ZoneConf
	if m != nil {
		for _, z := range semantic.DNSZones(m) {
			n := strings.ToLower(z.Name)
			if (rev == n || strings.HasSuffix(rev, "."+n)) && (zone == nil || len(n) > len(zone.Name)) {
				z := z
				z.Name = n
				zone = &z
			}
		}
	}
	if zone == nil {
		res.Reason = "no reverse zone for " + res.Address + " in the configuration"
		return res
	}
	key, err := dnsrec.ZoneKey(m, zone.KeyName)
	if err != nil {
		res.Reason = "PTR query at " + zone.Primary + " failed: " + err.Error()
		return res
	}
	recs, err := s.instanceClient(zone.Primary, key).Query(ctx, rev, "PTR")
	if err != nil {
		res.Reason = "PTR query at " + zone.Primary + " failed: " + err.Error()
		return res
	}
	for _, r := range recs {
		if r.Type == "PTR" && r.Value != "" {
			res.FQDN, res.Source = strings.TrimSuffix(r.Value, "."), "ptr"
			return res
		}
	}
	res.Reason = "no PTR record for " + res.Address
	return res
}

// ResolveInstance looks the instance's name up and stores it; it publishes
// the SSE event "instance" when the name, its source, the address or the
// reason changed.
func (s *Server) ResolveInstance(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res := s.instance(c)
	old := s.inst.r.Swap(&res)
	if s.hub != nil && (old == nil || old.FQDN != res.FQDN || old.Source != res.Source || old.Address != res.Address || old.Reason != res.Reason) {
		s.hub.Publish(events.Event{Name: "instance", Data: map[string]any{}})
	}
}

func (s *Server) handleInstance(w http.ResponseWriter, r *http.Request) {
	if s.inst.r.Load() == nil {
		s.ResolveInstance(r.Context())
	}
	writeJSON(w, http.StatusOK, *s.inst.r.Load())
}
