// Package dnstest is an in-process fake DNS server for tests: AXFR, queries
// and RFC 2136 updates for A and PTR records, every answer TSIG signed.
package dnstest

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/oraclepython/mooring/internal/dnsclient"
)

// Server is the fake. All methods are safe for concurrent use.
type Server struct {
	Addr string // host:port
	Host string
	Port int

	mu          sync.Mutex
	zones       map[string][]dns.RR // lower-case fqdn zone -> records
	refuse      map[string]bool
	updateRcode int
	updates     int
	truncUDP    bool
	unsigned    bool
	tcpSigned   bool
	udp, tcp    *dns.Server
}

func fq(s string) string { return dns.Fqdn(strings.ToLower(s)) }

// Start serves zones on 127.0.0.1 (UDP and TCP, one port), signing with the
// key keyName/secret; t.Cleanup closes it.
func Start(t testing.TB, keyName, secret string, zones ...string) *Server {
	t.Helper()
	return StartOn(t, "127.0.0.1", keyName, secret, zones...)
}

// StartOn is Start bound to host, an IP address of this machine.
func StartOn(t testing.TB, host, keyName, secret string, zones ...string) *Server {
	t.Helper()
	s := &Server{Host: host, zones: map[string][]dns.RR{}, refuse: map[string]bool{}}
	for _, z := range zones {
		z = fq(z)
		s.zones[z] = []dns.RR{
			mustRR(z + " 3600 IN SOA ns." + z + " h." + z + " 1 7200 900 1209600 86400"),
			mustRR(z + " 3600 IN NS ns." + z),
		}
	}
	var pc net.PacketConn
	var ln net.Listener
	for i := 0; ; i++ {
		var err error
		if pc, err = net.ListenPacket("udp", net.JoinHostPort(host, "0")); err != nil {
			t.Fatal(err)
		}
		s.Port = pc.LocalAddr().(*net.UDPAddr).Port
		if ln, err = net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(s.Port))); err == nil {
			break
		}
		pc.Close()
		if i > 20 {
			t.Fatal(err)
		}
	}
	s.Addr = net.JoinHostPort(host, fmt.Sprint(s.Port))
	accept := func(dh dns.Header) dns.MsgAcceptAction { return dns.MsgAccept }
	p := dnsclient.NewTSIGProvider(keyName, secret)
	s.udp = &dns.Server{PacketConn: pc, Handler: s, TsigProvider: p, MsgAcceptFunc: accept}
	s.tcp = &dns.Server{Listener: ln, Handler: s, TsigProvider: p, MsgAcceptFunc: accept}
	ready := make(chan struct{}, 2)
	s.udp.NotifyStartedFunc = func() { ready <- struct{}{} }
	s.tcp.NotifyStartedFunc = func() { ready <- struct{}{} }
	go s.udp.ActivateAndServe()
	go s.tcp.ActivateAndServe()
	<-ready
	<-ready
	t.Cleanup(func() { s.udp.Shutdown(); s.tcp.Shutdown() })
	return s
}

func mustRR(s string) dns.RR {
	rr, err := dns.NewRR(s)
	if err != nil {
		panic(err)
	}
	return rr
}

func rdata(rr dns.RR) string {
	switch v := rr.(type) {
	case *dns.A:
		return v.A.String()
	case *dns.PTR:
		return strings.ToLower(v.Ptr)
	}
	return rr.String()
}

func same(a, b dns.RR) bool {
	return strings.EqualFold(a.Header().Name, b.Header().Name) &&
		a.Header().Rrtype == b.Header().Rrtype && rdata(a) == rdata(b)
}

// zoneOf is the longest held zone that name falls under, "" if none.
func (s *Server) zoneOf(name string) string {
	name = fq(name)
	best := ""
	for z := range s.zones {
		if (name == z || strings.HasSuffix(name, "."+z)) && len(z) > len(best) {
			best = z
		}
	}
	return best
}

// Add seeds an A or PTR record into the zone its name falls under.
func (s *Server) Add(r dnsclient.Record) {
	ttl := r.TTL
	if ttl == 0 {
		ttl = 300
	}
	switch r.Type {
	case "A":
		s.AddRR(fmt.Sprintf("%s %d IN A %s", r.Name, ttl, r.Value))
	case "PTR":
		s.AddRR(fmt.Sprintf("%s %d IN PTR %s", r.Name, ttl, r.Value))
	default:
		panic("dnstest: unsupported record type " + r.Type)
	}
}

// AddRR seeds a record of any type, given in zone file syntax.
func (s *Server) AddRR(rr string) {
	r := mustRR(rr)
	s.mu.Lock()
	defer s.mu.Unlock()
	z := s.zoneOf(r.Header().Name)
	if z == "" {
		panic("dnstest: no zone for " + r.Header().Name)
	}
	s.zones[z] = append(s.zones[z], r)
}

// Records are the A and PTR records zone holds now, sorted by name, type, value.
func (s *Server) Records(zone string) []dnsclient.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []dnsclient.Record
	for _, rr := range s.zones[fq(zone)] {
		switch v := rr.(type) {
		case *dns.A:
			out = append(out, dnsclient.Record{Name: fq(v.Hdr.Name), Type: "A", Value: v.A.String(), TTL: v.Hdr.Ttl})
		case *dns.PTR:
			out = append(out, dnsclient.Record{Name: fq(v.Hdr.Name), Type: "PTR", Value: fq(v.Ptr), TTL: v.Hdr.Ttl})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		if x.Type != y.Type {
			return x.Type < y.Type
		}
		return x.Value < y.Value
	})
	return out
}

// Has reports whether any zone holds the record (typ "A", "PTR", ...).
func (s *Server) Has(name, typ, val string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rrs := range s.zones {
		for _, rr := range rrs {
			if strings.EqualFold(rr.Header().Name, name) && dns.TypeToString[rr.Header().Rrtype] == typ && rdata(rr) == val {
				return true
			}
		}
	}
	return false
}

// Updates counts the UPDATE messages received, whatever their outcome.
func (s *Server) Updates() int { s.mu.Lock(); defer s.mu.Unlock(); return s.updates }

// RefuseTransfer makes AXFR of zone answer REFUSED.
func (s *Server) RefuseTransfer(zone string) {
	s.mu.Lock()
	s.refuse[fq(zone)] = true
	s.mu.Unlock()
}

// SetUpdateRcode forces rcode rc on every UPDATE (0 = normal handling).
func (s *Server) SetUpdateRcode(rc int) { s.mu.Lock(); s.updateRcode = rc; s.mu.Unlock() }

// SetTruncUDP makes every UDP answer truncated, forcing a TCP retry.
func (s *Server) SetTruncUDP(v bool) { s.mu.Lock(); s.truncUDP = v; s.mu.Unlock() }

// SetUnsigned makes answers go out without TSIG.
func (s *Server) SetUnsigned(v bool) { s.mu.Lock(); s.unsigned = v; s.mu.Unlock() }

// TCPSigned reports whether a signed request arrived over TCP since ResetTCPSigned.
func (s *Server) TCPSigned() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.tcpSigned }

// ResetTCPSigned clears TCPSigned.
func (s *Server) ResetTCPSigned() { s.mu.Lock(); s.tcpSigned = false; s.mu.Unlock() }

func (s *Server) reply(w dns.ResponseWriter, r *dns.Msg, m *dns.Msg) {
	if s.unsigned {
		w.WriteMsg(m)
		return
	}
	if ts := r.IsTsig(); ts != nil {
		m.SetTsig(ts.Hdr.Name, ts.Algorithm, 300, time.Now().Unix())
	}
	w.WriteMsg(m)
}

// ServeDNS implements dns.Handler.
func (s *Server) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	m := new(dns.Msg)
	if r.IsTsig() != nil && w.TsigStatus() != nil {
		m.SetRcode(r, dns.RcodeNotAuth)
		s.mu.Lock()
		s.reply(w, r, m)
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.RemoteAddr().Network() == "tcp" && r.IsTsig() != nil {
		s.tcpSigned = true
	}
	if w.RemoteAddr().Network() == "udp" && s.truncUDP {
		m.SetReply(r)
		m.Truncated = true
		s.reply(w, r, m)
		return
	}
	if r.Opcode == dns.OpcodeUpdate {
		s.update(w, r)
		return
	}
	q := r.Question[0]
	if q.Qtype == dns.TypeAXFR {
		z := fq(q.Name)
		rrs, ok := s.zones[z]
		if s.refuse[z] || !ok {
			m.SetRcode(r, dns.RcodeRefused)
			s.reply(w, r, m)
			return
		}
		all := append([]dns.RR{}, rrs...)
		all = append(all, rrs[0])
		ch := make(chan *dns.Envelope, 1)
		ch <- &dns.Envelope{RR: all}
		close(ch)
		new(dns.Transfer).Out(w, r, ch)
		return
	}
	m.SetReply(r)
	found := false
	for _, rrs := range s.zones {
		for _, rr := range rrs {
			if strings.EqualFold(rr.Header().Name, q.Name) {
				found = true
				if rr.Header().Rrtype == q.Qtype {
					m.Answer = append(m.Answer, rr)
				}
			}
		}
	}
	if !found {
		m.Rcode = dns.RcodeNameError
	}
	s.reply(w, r, m)
}

func (s *Server) update(w dns.ResponseWriter, r *dns.Msg) {
	s.updates++
	m := new(dns.Msg)
	m.SetReply(r)
	if s.updateRcode != 0 {
		m.Rcode = s.updateRcode
		s.reply(w, r, m)
		return
	}
	z := fq(r.Question[0].Name)
	rrs, ok := s.zones[z]
	if !ok {
		m.Rcode = dns.RcodeNotAuth
		s.reply(w, r, m)
		return
	}
	for _, p := range r.Answer {
		h := p.Header()
		switch h.Class {
		case dns.ClassNONE: // RRset does not exist
			for _, rr := range rrs {
				if strings.EqualFold(rr.Header().Name, h.Name) && rr.Header().Rrtype == h.Rrtype {
					m.Rcode = dns.RcodeYXRrset
					s.reply(w, r, m)
					return
				}
			}
		}
	}
	// Value dependent: per name+type, the prerequisite RRs must equal the
	// whole RRset (as sets of values, TTL ignored).
	type nt struct {
		name  string
		typ   uint16
		class uint16
	}
	want := map[nt][]dns.RR{}
	for _, p := range r.Answer {
		if h := p.Header(); h.Class == dns.ClassINET {
			k := nt{strings.ToLower(h.Name), h.Rrtype, h.Class}
			want[k] = append(want[k], p)
		}
	}
	for k, ps := range want {
		var have []dns.RR
		for _, rr := range rrs {
			if strings.EqualFold(rr.Header().Name, k.name) && rr.Header().Rrtype == k.typ {
				have = append(have, rr)
			}
		}
		if !sameSet(have, ps) {
			m.Rcode = dns.RcodeNXRrset
			s.reply(w, r, m)
			return
		}
	}
	for _, u := range r.Ns {
		switch u.Header().Class {
		case dns.ClassNONE:
			var keep []dns.RR
			for _, rr := range rrs {
				if !same(rr, u) {
					keep = append(keep, rr)
				}
			}
			rrs = keep
		case dns.ClassINET:
			rrs = append(rrs, u)
		}
	}
	s.zones[z] = rrs
	s.reply(w, r, m)
}

// sameSet reports whether a and b hold the same RDATA values, ignoring TTL.
func sameSet(a, b []dns.RR) bool {
	in := func(x dns.RR, set []dns.RR) bool {
		for _, y := range set {
			if same(x, y) {
				return true
			}
		}
		return false
	}
	for _, x := range a {
		if !in(x, b) {
			return false
		}
	}
	for _, y := range b {
		if !in(y, a) {
			return false
		}
	}
	return true
}
