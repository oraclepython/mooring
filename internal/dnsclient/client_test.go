package dnsclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

const (
	testSecret  = "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LTEyMw=="
	otherSecret = "b3RoZXItb3RoZXItb3RoZXItb3RoZXItb3RoZXI="
	testKey     = "test-key."
	testZone    = "example.test."
)

type fake struct {
	mu                            sync.Mutex
	rrs                           []dns.RR
	refuseAXFR                    bool
	updateRcode                   int // forced rcode for UPDATE when non-zero
	addr                          string
	port                          int
	truncUDP, unsigned, tcpSigned bool
	udp, tcp                      *dns.Server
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

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{rrs: []dns.RR{
		mustRR("example.test. 3600 IN SOA ns.example.test. h.example.test. 1 7200 900 1209600 86400"),
		mustRR("example.test. 3600 IN NS ns.example.test."),
		mustRR("H1.Example.Test. 300 IN A 192.0.2.10"),
		mustRR("10.2.0.192.in-addr.arpa. 300 IN PTR H1.example.test."),
		mustRR("h1.example.test. 300 IN TXT \"hello\""),
		mustRR("h1.example.test. 300 IN DHCID AAIBY2/AuCccgoJbsaxcQc9TUapptP69lOjxfNuVAA2kjEA="),
	}}
	var pc net.PacketConn
	var ln net.Listener
	for i := 0; ; i++ {
		var err error
		if pc, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		f.port = pc.LocalAddr().(*net.UDPAddr).Port
		if ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", f.port)); err == nil {
			break
		}
		pc.Close()
		if i > 20 {
			t.Fatal(err)
		}
	}
	f.addr = "127.0.0.1"
	accept := func(dh dns.Header) dns.MsgAcceptAction { return dns.MsgAccept }
	secrets := tsigProvider{testKey: testSecret}
	f.udp = &dns.Server{PacketConn: pc, Handler: f, TsigProvider: secrets, MsgAcceptFunc: accept}
	f.tcp = &dns.Server{Listener: ln, Handler: f, TsigProvider: secrets, MsgAcceptFunc: accept}
	ready := make(chan struct{}, 2)
	f.udp.NotifyStartedFunc = func() { ready <- struct{}{} }
	f.tcp.NotifyStartedFunc = func() { ready <- struct{}{} }
	go f.udp.ActivateAndServe()
	go f.tcp.ActivateAndServe()
	<-ready
	<-ready
	t.Cleanup(func() { f.udp.Shutdown(); f.tcp.Shutdown() })
	return f
}

func (f *fake) client() *Client {
	return &Client{Server: f.addr, Port: f.port, Key: Key{Name: "test-key", Algorithm: "hmac-sha256", Secret: testSecret}, Timeout: 2 * time.Second}
}

func (f *fake) has(name, typ, val string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rr := range f.rrs {
		if strings.EqualFold(rr.Header().Name, name) && dns.TypeToString[rr.Header().Rrtype] == typ && rdata(rr) == val {
			return true
		}
	}
	return false
}

func (f *fake) reply(w dns.ResponseWriter, r *dns.Msg, m *dns.Msg) {
	if f.unsigned {
		w.WriteMsg(m)
		return
	}
	if ts := r.IsTsig(); ts != nil {
		m.SetTsig(ts.Hdr.Name, ts.Algorithm, 300, time.Now().Unix())
	}
	w.WriteMsg(m)
}

func (f *fake) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	m := new(dns.Msg)
	if r.IsTsig() != nil && w.TsigStatus() != nil {
		m.SetRcode(r, dns.RcodeNotAuth)
		f.reply(w, r, m)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if w.RemoteAddr().Network() == "tcp" && r.IsTsig() != nil {
		f.tcpSigned = true
	}
	if w.RemoteAddr().Network() == "udp" && f.truncUDP {
		m.SetReply(r)
		m.Truncated = true
		f.reply(w, r, m)
		return
	}
	if r.Opcode == dns.OpcodeUpdate {
		f.update(w, r)
		return
	}
	q := r.Question[0]
	if q.Qtype == dns.TypeAXFR {
		if f.refuseAXFR {
			m.SetRcode(r, dns.RcodeRefused)
			f.reply(w, r, m)
			return
		}
		ch := make(chan *dns.Envelope, 1)
		tr := new(dns.Transfer)
		var all []dns.RR
		all = append(all, f.rrs[0])
		all = append(all, f.rrs[1:]...)
		all = append(all, f.rrs[0])
		ch <- &dns.Envelope{RR: all}
		close(ch)
		tr.Out(w, r, ch)
		return
	}
	m.SetReply(r)
	found := false
	for _, rr := range f.rrs {
		if strings.EqualFold(rr.Header().Name, q.Name) {
			found = true
			if rr.Header().Rrtype == q.Qtype {
				m.Answer = append(m.Answer, rr)
			}
		}
	}
	if !found {
		m.Rcode = dns.RcodeNameError
	}
	f.reply(w, r, m)
}

func (f *fake) update(w dns.ResponseWriter, r *dns.Msg) {
	m := new(dns.Msg)
	m.SetReply(r)
	if f.updateRcode != 0 {
		m.Rcode = f.updateRcode
		f.reply(w, r, m)
		return
	}
	for _, p := range r.Answer {
		h := p.Header()
		switch h.Class {
		case dns.ClassNONE: // RRset does not exist
			for _, rr := range f.rrs {
				if strings.EqualFold(rr.Header().Name, h.Name) && rr.Header().Rrtype == h.Rrtype {
					m.Rcode = dns.RcodeYXRrset
					f.reply(w, r, m)
					return
				}
			}
		case dns.ClassINET: // value dependent
			ok := false
			for _, rr := range f.rrs {
				if same(rr, p) {
					ok = true
				}
			}
			if !ok {
				m.Rcode = dns.RcodeNXRrset
				f.reply(w, r, m)
				return
			}
		}
	}
	for _, u := range r.Ns {
		switch u.Header().Class {
		case dns.ClassNONE:
			var keep []dns.RR
			for _, rr := range f.rrs {
				if !same(rr, u) {
					keep = append(keep, rr)
				}
			}
			f.rrs = keep
		case dns.ClassINET:
			f.rrs = append(f.rrs, u)
		}
	}
	f.reply(w, r, m)
}

func TestTransfer(t *testing.T) {
	f := newFake(t)
	got, err := f.client().Transfer(context.Background(), "Example.Test")
	if err != nil {
		t.Fatal(err)
	}
	want := []Record{
		{Name: "10.2.0.192.in-addr.arpa.", Type: "PTR", Value: "h1.example.test.", TTL: 300},
		{Name: "h1.example.test.", Type: "A", Value: "192.0.2.10", TTL: 300},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestTransferRefused(t *testing.T) {
	f := newFake(t)
	f.refuseAXFR = true
	_, err := f.client().Transfer(context.Background(), testZone)
	if !errors.Is(err, ErrTransferRefused) {
		t.Fatalf("got %v", err)
	}
}

func TestQuery(t *testing.T) {
	f := newFake(t)
	got, err := f.client().Query(context.Background(), "H1.example.test", "A")
	if err != nil || len(got) != 1 || got[0].Value != "192.0.2.10" || got[0].Name != "h1.example.test." {
		t.Fatalf("got %v %v", got, err)
	}
	got, err = f.client().Query(context.Background(), "nope.example.test.", "A")
	if err != nil || len(got) != 0 {
		t.Fatalf("missing: got %v %v", got, err)
	}
}

func TestUpdateAddDelete(t *testing.T) {
	f := newFake(t)
	c := f.client()
	rec := Record{Name: "h2.example.test.", Type: "A", Value: "192.0.2.11", TTL: 120}
	if err := c.Update(context.Background(), Change{Zone: testZone, Absent: []Record{rec}, Add: []Record{rec}}); err != nil {
		t.Fatal(err)
	}
	if !f.has("h2.example.test.", "A", "192.0.2.11") {
		t.Fatal("not added")
	}
	if err := c.Update(context.Background(), Change{Zone: testZone, Present: []Record{rec}, Delete: []Record{rec}}); err != nil {
		t.Fatal(err)
	}
	if f.has("h2.example.test.", "A", "192.0.2.11") {
		t.Fatal("not deleted")
	}
}

func TestUpdatePrereqFails(t *testing.T) {
	f := newFake(t)
	c := f.client()
	exists := Record{Name: "h1.example.test.", Type: "A", Value: "192.0.2.99", TTL: 60}
	err := c.Update(context.Background(), Change{Zone: testZone, Absent: []Record{exists}, Add: []Record{exists}})
	if !errors.Is(err, ErrPrereq) {
		t.Fatalf("YXRRSET: %v", err)
	}
	missing := Record{Name: "h1.example.test.", Type: "A", Value: "192.0.2.98"}
	err = c.Update(context.Background(), Change{Zone: testZone, Present: []Record{missing}, Delete: []Record{missing}})
	if !errors.Is(err, ErrPrereq) {
		t.Fatalf("NXRRSET: %v", err)
	}
}

func TestUpdateUnsupported(t *testing.T) {
	f := newFake(t)
	rec := Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.13", TTL: 60}
	ch := Change{Zone: testZone, Add: []Record{rec}}
	f.updateRcode = dns.RcodeNotImplemented
	if err := f.client().Update(context.Background(), ch); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("NOTIMP: %v", err)
	}
	f.updateRcode = dns.RcodeRefused
	if err := f.client().Update(context.Background(), ch); !errors.Is(err, ErrUpdateRefused) {
		t.Fatalf("REFUSED: %v", err)
	}
}

func TestTSIGWrongKey(t *testing.T) {
	f := newFake(t)
	c := f.client()
	c.Key.Secret = otherSecret
	rec := Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.13", TTL: 60}
	if err := c.Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}); !errors.Is(err, ErrTSIG) {
		t.Fatalf("update: %v", err)
	}
	if _, err := c.Transfer(context.Background(), testZone); !errors.Is(err, ErrTSIG) {
		t.Fatalf("transfer: %v", err)
	}
	if _, err := c.Query(context.Background(), "h1.example.test.", "A"); !errors.Is(err, ErrTSIG) {
		t.Fatalf("query: %v", err)
	}
}

func TestAlgorithms(t *testing.T) {
	f := newFake(t)
	for _, alg := range []string{"hmac-md5", "HMAC-SHA256.", "hmac-md5.sig-alg.reg.int", "hmac-sha1", "hmac-sha512"} {
		c := f.client()
		c.Key.Algorithm = alg
		rec := Record{Name: "alg.example.test.", Type: "A", Value: "192.0.2.50", TTL: 60}
		if err := c.Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}); err != nil {
			t.Errorf("%s update: %v", alg, err)
		}
		if _, err := c.Transfer(context.Background(), testZone); err != nil {
			t.Errorf("%s transfer: %v", alg, err)
		}
		if err := c.Update(context.Background(), Change{Zone: testZone, Delete: []Record{rec}}); err != nil {
			t.Errorf("%s delete: %v", alg, err)
		}
	}
	c := f.client()
	c.Key.Algorithm = "hmac-rot13"
	_, err := c.Query(context.Background(), "h1.example.test.", "A")
	if err == nil || !strings.Contains(err.Error(), `unsupported TSIG algorithm "hmac-rot13"`) {
		t.Fatalf("got %v", err)
	}
}

func TestSecretNotInErrors(t *testing.T) {
	f := newFake(t)
	var errs []error
	bad := f.client()
	bad.Key.Secret = otherSecret
	rec := Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.13", TTL: 60}
	_, e := bad.Transfer(context.Background(), testZone)
	errs = append(errs, e)
	errs = append(errs, bad.Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}))
	good := f.client()
	errs = append(errs, good.Update(context.Background(), Change{Zone: testZone, Absent: []Record{{Name: "h1.example.test.", Type: "A", Value: "192.0.2.10"}}}))
	f.updateRcode = dns.RcodeRefused
	errs = append(errs, good.Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}))
	f.updateRcode = dns.RcodeNotImplemented
	errs = append(errs, good.Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}))
	f.updateRcode = 0
	f.refuseAXFR = true
	_, e = good.Transfer(context.Background(), testZone)
	errs = append(errs, e)
	alg := f.client()
	alg.Key.Algorithm = "nope"
	_, e = alg.Query(context.Background(), "x.example.test.", "A")
	errs = append(errs, e)
	for i, err := range errs {
		if err == nil {
			t.Errorf("case %d: expected error", i)
			continue
		}
		for _, s := range []string{testSecret, otherSecret} {
			if strings.Contains(err.Error(), s) {
				t.Errorf("case %d leaks secret: %v", i, err)
			}
		}
	}
}

func TestTimeout(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	c := &Client{Server: "127.0.0.1", Port: pc.LocalAddr().(*net.UDPAddr).Port,
		Key: Key{Name: "test-key", Algorithm: "hmac-sha256", Secret: testSecret}, Timeout: 200 * time.Millisecond}
	start := time.Now()
	_, err = c.Query(context.Background(), "h1.example.test.", "A")
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
	var ne net.Error
	if !errors.Is(err, context.DeadlineExceeded) && !(errors.As(err, &ne) && ne.Timeout()) {
		t.Fatalf("not a timeout: %v", err)
	}
}

func TestTruncatedRetrySigned(t *testing.T) {
	f := newFake(t)
	f.truncUDP = true
	got, err := f.client().Query(context.Background(), "h1.example.test.", "A")
	if err != nil || len(got) != 1 {
		t.Fatalf("query: %v %v", got, err)
	}
	if !f.tcpSigned {
		t.Fatal("TCP retry was not signed")
	}
	f.tcpSigned = false
	rec := Record{Name: "h4.example.test.", Type: "A", Value: "192.0.2.14", TTL: 60}
	if err := f.client().Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}); err != nil {
		t.Fatal(err)
	}
	if !f.tcpSigned || !f.has("h4.example.test.", "A", "192.0.2.14") {
		t.Fatal("update TCP retry not signed or not applied")
	}
}

func TestUnsignedAnswerRejected(t *testing.T) {
	f := newFake(t)
	f.unsigned = true
	if _, err := f.client().Query(context.Background(), "h1.example.test.", "A"); !errors.Is(err, ErrTSIG) {
		t.Fatalf("query: %v", err)
	}
	rec := Record{Name: "h4.example.test.", Type: "A", Value: "192.0.2.14", TTL: 60}
	if err := f.client().Update(context.Background(), Change{Zone: testZone, Add: []Record{rec}}); !errors.Is(err, ErrTSIG) {
		t.Fatalf("update: %v", err)
	}
}
