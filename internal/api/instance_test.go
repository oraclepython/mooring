package api

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/events"
)

type fakeInstDNS struct {
	recs []dnsclient.Record
	err  error
	got  string
}

func (f *fakeInstDNS) Query(_ context.Context, name, typ string) ([]dnsclient.Record, error) {
	f.got = name + "/" + typ
	return f.recs, f.err
}

const instHead = "key k { algorithm hmac-sha256; secret \"c2VjcmV0\"; }\n"

func instServer(t *testing.T, src string, tls []string, dns *fakeInstDNS) *Server {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(Config{TLSHosts: tls}, nil, nil, slog.New(slog.DiscardHandler))
	s.appliedFn = func(context.Context) (*model.Model, error) { return m, nil }
	s.instanceDNS = func(string, dnsclient.Key) instanceQuerier { return dns }
	return s
}

func TestInstancePTR(t *testing.T) {
	dns := &fakeInstDNS{recs: []dnsclient.Record{{Name: "10.10.168.192.in-addr.arpa.", Type: "PTR", Value: "ns10.apps.homelab.org."}}}
	s := instServer(t, "server-identifier 192.168.10.10;\n"+instHead+"zone 10.168.192.in-addr.arpa. { primary 192.0.2.1; key k; }\n", []string{"ns10.example"}, dns)
	r := s.instance(context.Background())
	if r.FQDN != "ns10.apps.homelab.org" || r.Source != "ptr" || r.Address != "192.168.10.10" || r.Label != "ns10.example" || r.Reason != "" || r.ResolvedAt.IsZero() {
		t.Fatalf("%+v", r)
	}
	if dns.got != "10.10.168.192.in-addr.arpa./PTR" {
		t.Errorf("query %q", dns.got)
	}
}

func TestInstanceTLSAddress(t *testing.T) {
	dns := &fakeInstDNS{err: errors.New("no answer path")}
	s := instServer(t, instHead+"zone 10.168.192.in-addr.arpa. { primary 192.0.2.1; key k; }\n", []string{"ns10.example", "192.168.10.10"}, dns)
	r := s.instance(context.Background())
	if r.Address != "192.168.10.10" || r.Label != "ns10.example" || r.Source != "label" || r.FQDN != "ns10.example" {
		t.Fatalf("%+v", r)
	}
}

func TestInstanceNoAddress(t *testing.T) {
	s := instServer(t, instHead, []string{"ns10.example"}, &fakeInstDNS{})
	r := s.instance(context.Background())
	if r.Address != "" || r.Source != "label" || r.Reason != "no server address: set server-identifier or put the server's IPv4 address in MOORING_TLS_HOSTS" {
		t.Fatalf("%+v", r)
	}
}

func TestInstanceNoZone(t *testing.T) {
	s := instServer(t, "server-identifier 192.168.10.10;\n"+instHead, []string{"ns10.example"}, &fakeInstDNS{})
	r := s.instance(context.Background())
	if r.Source != "label" || r.Reason != "no reverse zone for 192.168.10.10 in the configuration" {
		t.Fatalf("%+v", r)
	}
}

func TestInstanceQueryError(t *testing.T) {
	s := instServer(t, "server-identifier 192.168.10.10;\n"+instHead+"zone 10.168.192.in-addr.arpa. { primary 192.0.2.1; key k; }\n", []string{"ns10.example"}, &fakeInstDNS{err: errors.New("timeout")})
	r := s.instance(context.Background())
	if r.Source != "label" || r.Reason != "PTR query at 192.0.2.1 failed: timeout" {
		t.Fatalf("%+v", r)
	}
}

func TestInstanceNoRecord(t *testing.T) {
	s := instServer(t, "server-identifier 192.168.10.10;\n"+instHead+"zone 10.168.192.in-addr.arpa. { primary 192.0.2.1; key k; }\n", []string{"ns10.example"}, &fakeInstDNS{})
	r := s.instance(context.Background())
	if r.Reason != "no PTR record for 192.168.10.10" {
		t.Fatalf("%+v", r)
	}
}

func TestInstancePublishesOnChange(t *testing.T) {
	dns := &fakeInstDNS{recs: []dnsclient.Record{{Type: "PTR", Value: "ns10.apps.homelab.org."}}}
	s := instServer(t, "server-identifier 192.168.10.10;\n"+instHead+"zone 10.168.192.in-addr.arpa. { primary 192.0.2.1; key k; }\n", nil, dns)
	hub := events.NewHub()
	s.SetHub(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()
	s.ResolveInstance(context.Background())
	s.ResolveInstance(context.Background())
	n := 0
	for done := false; !done; {
		select {
		case e := <-ch:
			if e.Name == "instance" {
				n++
			}
		case <-time.After(200 * time.Millisecond):
			done = true
		}
	}
	if n != 1 {
		t.Fatalf("instance events: %d", n)
	}
}
