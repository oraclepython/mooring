package dnsclient_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsclient/dnstest"
)

const (
	testSecret  = "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LTEyMw=="
	otherSecret = "b3RoZXItb3RoZXItb3RoZXItb3RoZXItb3RoZXI="
	testKey     = "test-key."
	testZone    = "example.test."
	revZone     = "2.0.192.in-addr.arpa."
)

func newFake(t *testing.T) *fake {
	t.Helper()
	s := dnstest.Start(t, testKey, testSecret, testZone, revZone)
	s.AddRR("H1.Example.Test. 300 IN A 192.0.2.10")
	s.AddRR("10.2.0.192.in-addr.arpa. 300 IN PTR H1.example.test.")
	s.AddRR("h1.example.test. 300 IN TXT \"hello\"")
	s.AddRR("h1.example.test. 300 IN DHCID AAIBY2/AuCccgoJbsaxcQc9TUapptP69lOjxfNuVAA2kjEA=")
	return &fake{Server: s}
}

type fake struct{ *dnstest.Server }

func (f *fake) client() *dnsclient.Client {
	return &dnsclient.Client{Server: f.Host, Port: f.Port, Key: dnsclient.Key{Name: "test-key", Algorithm: "hmac-sha256", Secret: testSecret}, Timeout: 2 * time.Second}
}

func TestTransfer(t *testing.T) {
	f := newFake(t)
	got, err := f.client().Transfer(context.Background(), "Example.Test")
	if err != nil {
		t.Fatal(err)
	}
	want := []dnsclient.Record{
		{Name: "h1.example.test.", Type: "A", Value: "192.0.2.10", TTL: 300},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestTransferReverseZone(t *testing.T) {
	f := newFake(t)
	got, err := f.client().Transfer(context.Background(), revZone)
	want := []dnsclient.Record{{Name: "10.2.0.192.in-addr.arpa.", Type: "PTR", Value: "h1.example.test.", TTL: 300}}
	if err != nil || fmt.Sprint(got) != fmt.Sprint(want) || fmt.Sprint(f.Records(revZone)) != fmt.Sprint(want) {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestTransferRefused(t *testing.T) {
	f := newFake(t)
	f.RefuseTransfer(testZone)
	_, err := f.client().Transfer(context.Background(), testZone)
	if !errors.Is(err, dnsclient.ErrTransferRefused) {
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
	rec := dnsclient.Record{Name: "h2.example.test.", Type: "A", Value: "192.0.2.11", TTL: 120}
	if err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Absent: []dnsclient.Record{rec}, Add: []dnsclient.Record{rec}}); err != nil {
		t.Fatal(err)
	}
	if !f.Has("h2.example.test.", "A", "192.0.2.11") {
		t.Fatal("not added")
	}
	if err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Present: []dnsclient.Record{rec}, Delete: []dnsclient.Record{rec}}); err != nil {
		t.Fatal(err)
	}
	if f.Has("h2.example.test.", "A", "192.0.2.11") {
		t.Fatal("not deleted")
	}
}

func TestUpdatePrereqFails(t *testing.T) {
	f := newFake(t)
	c := f.client()
	exists := dnsclient.Record{Name: "h1.example.test.", Type: "A", Value: "192.0.2.99", TTL: 60}
	err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Absent: []dnsclient.Record{exists}, Add: []dnsclient.Record{exists}})
	if !errors.Is(err, dnsclient.ErrPrereq) {
		t.Fatalf("YXRRSET: %v", err)
	}
	missing := dnsclient.Record{Name: "h1.example.test.", Type: "A", Value: "192.0.2.98"}
	err = c.Update(context.Background(), dnsclient.Change{Zone: testZone, Present: []dnsclient.Record{missing}, Delete: []dnsclient.Record{missing}})
	if !errors.Is(err, dnsclient.ErrPrereq) {
		t.Fatalf("NXRRSET: %v", err)
	}
}

func TestUpdateUnsupported(t *testing.T) {
	f := newFake(t)
	rec := dnsclient.Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.13", TTL: 60}
	ch := dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}
	f.SetUpdateRcode(dns.RcodeNotImplemented)
	if err := f.client().Update(context.Background(), ch); !errors.Is(err, dnsclient.ErrUnsupported) {
		t.Fatalf("NOTIMP: %v", err)
	}
	f.SetUpdateRcode(dns.RcodeRefused)
	if err := f.client().Update(context.Background(), ch); !errors.Is(err, dnsclient.ErrUpdateRefused) {
		t.Fatalf("REFUSED: %v", err)
	}
}

func TestTSIGWrongKey(t *testing.T) {
	f := newFake(t)
	c := f.client()
	c.Key.Secret = otherSecret
	rec := dnsclient.Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.13", TTL: 60}
	if err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}); !errors.Is(err, dnsclient.ErrTSIG) {
		t.Fatalf("update: %v", err)
	}
	if _, err := c.Transfer(context.Background(), testZone); !errors.Is(err, dnsclient.ErrTSIG) {
		t.Fatalf("transfer: %v", err)
	}
	if _, err := c.Query(context.Background(), "h1.example.test.", "A"); !errors.Is(err, dnsclient.ErrTSIG) {
		t.Fatalf("query: %v", err)
	}
}

func TestAlgorithms(t *testing.T) {
	f := newFake(t)
	for _, alg := range []string{"hmac-md5", "HMAC-SHA256.", "hmac-md5.sig-alg.reg.int", "hmac-sha1", "hmac-sha512"} {
		c := f.client()
		c.Key.Algorithm = alg
		rec := dnsclient.Record{Name: "alg.example.test.", Type: "A", Value: "192.0.2.50", TTL: 60}
		if err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}); err != nil {
			t.Errorf("%s update: %v", alg, err)
		}
		if _, err := c.Transfer(context.Background(), testZone); err != nil {
			t.Errorf("%s transfer: %v", alg, err)
		}
		if err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Delete: []dnsclient.Record{rec}}); err != nil {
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
	rec := dnsclient.Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.13", TTL: 60}
	_, e := bad.Transfer(context.Background(), testZone)
	errs = append(errs, e)
	errs = append(errs, bad.Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}))
	good := f.client()
	errs = append(errs, good.Update(context.Background(), dnsclient.Change{Zone: testZone, Absent: []dnsclient.Record{{Name: "h1.example.test.", Type: "A", Value: "192.0.2.10"}}}))
	f.SetUpdateRcode(dns.RcodeRefused)
	errs = append(errs, good.Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}))
	f.SetUpdateRcode(dns.RcodeNotImplemented)
	errs = append(errs, good.Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}))
	f.SetUpdateRcode(0)
	f.RefuseTransfer(testZone)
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
	c := &dnsclient.Client{Server: "127.0.0.1", Port: pc.LocalAddr().(*net.UDPAddr).Port,
		Key: dnsclient.Key{Name: "test-key", Algorithm: "hmac-sha256", Secret: testSecret}, Timeout: 200 * time.Millisecond}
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
	f.SetTruncUDP(true)
	got, err := f.client().Query(context.Background(), "h1.example.test.", "A")
	if err != nil || len(got) != 1 {
		t.Fatalf("query: %v %v", got, err)
	}
	if !f.TCPSigned() {
		t.Fatal("TCP retry was not signed")
	}
	f.ResetTCPSigned()
	rec := dnsclient.Record{Name: "h4.example.test.", Type: "A", Value: "192.0.2.14", TTL: 60}
	if err := f.client().Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}); err != nil {
		t.Fatal(err)
	}
	if !f.TCPSigned() || !f.Has("h4.example.test.", "A", "192.0.2.14") {
		t.Fatal("update TCP retry not signed or not applied")
	}
}

func TestUnsignedAnswerRejected(t *testing.T) {
	f := newFake(t)
	f.SetUnsigned(true)
	if _, err := f.client().Query(context.Background(), "h1.example.test.", "A"); !errors.Is(err, dnsclient.ErrTSIG) {
		t.Fatalf("query: %v", err)
	}
	rec := dnsclient.Record{Name: "h4.example.test.", Type: "A", Value: "192.0.2.14", TTL: 60}
	if err := f.client().Update(context.Background(), dnsclient.Change{Zone: testZone, Add: []dnsclient.Record{rec}}); !errors.Is(err, dnsclient.ErrTSIG) {
		t.Fatalf("update: %v", err)
	}
}

// RFC 2136 §2.4.2: a value-dependent prerequisite names the whole RRset.
func TestUpdatePrereqWholeRRset(t *testing.T) {
	f := newFake(t)
	f.AddRR("h1.example.test. 300 IN A 192.0.2.50")
	c := f.client()
	one := dnsclient.Record{Name: "h1.example.test.", Type: "A", Value: "192.0.2.10", TTL: 1}
	two := dnsclient.Record{Name: "h1.example.test.", Type: "A", Value: "192.0.2.50", TTL: 2}
	add := dnsclient.Record{Name: "h3.example.test.", Type: "A", Value: "192.0.2.77", TTL: 60}
	err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Present: []dnsclient.Record{one}, Add: []dnsclient.Record{add}})
	if !errors.Is(err, dnsclient.ErrPrereq) {
		t.Fatalf("partial RRset must fail NXRRSET: %v", err)
	}
	if err := c.Update(context.Background(), dnsclient.Change{Zone: testZone, Present: []dnsclient.Record{two, one}, Add: []dnsclient.Record{add}}); err != nil {
		t.Fatalf("full RRset (TTL ignored): %v", err)
	}
}
