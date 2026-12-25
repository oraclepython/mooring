package api

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

type enq struct {
	Kind, Target, Actor string
	NotBefore           time.Time
}

type fakeDNS struct {
	mu    sync.Mutex
	calls []enq
	gates []bool
	woken int
	err   error
}

func (f *fakeDNS) Enqueue(_ context.Context, kind, target, actor string, nb time.Time) (store.DNSJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, enq{kind, target, actor, nb})
	return store.DNSJob{}, f.err
}
func (f *fakeDNS) GateChanged(open bool) { f.mu.Lock(); f.gates = append(f.gates, open); f.mu.Unlock() }
func (f *fakeDNS) Wake()                 { f.mu.Lock(); f.woken++; f.mu.Unlock() }
func (f *fakeDNS) wakes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.woken
}
func (f *fakeDNS) Status() dnsrec.Status { return dnsrec.Status{} }
func (f *fakeDNS) list() []enq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]enq(nil), f.calls...)
}

const dnsWireHead = "ddns-update-style standard;\nupdate-static-leases on;\nkey k { algorithm hmac-sha256; secret \"c2VjcmV0\"; }\n" +
	"zone wired.example. { primary 192.0.2.1; key k; }\nzone 0.10.in-addr.arpa. { primary 192.0.2.1; key k; }\n"

func dnsWireModel(t *testing.T, name string) *model.Model {
	t.Helper()
	src := dnsWireHead + "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; ddns-hostname \"" + name + "\"; " +
		"host h1 { hardware ethernet 00:11:22:33:44:55; fixed-address 10.0.1.5; } range 10.0.2.10 10.0.2.20; }\n"
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func dnsServer(t *testing.T, applied *model.Model) (*Server, *fakeDNS) {
	t.Helper()
	s := NewServer(Config{}, nil, nil, slog.New(slog.DiscardHandler))
	f := &fakeDNS{}
	s.SetDNS(f)
	s.appliedFn = func(context.Context) (*model.Model, error) { return applied, nil }
	return s, f
}

func TestDNSAppliedRename(t *testing.T) {
	s, f := dnsServer(t, nil)
	if err := s.dnsApplied(context.Background(), draft.Applied{Before: dnsWireModel(t, "h1"), After: dnsWireModel(t, "h2")}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range f.list() {
		if c.Kind != dnsrec.JobSweep {
			t.Fatalf("kind %q", c.Kind)
		}
		got = append(got, c.Target)
	}
	if want := []string{"0.10.in-addr.arpa.", "wired.example."}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestDNSAppliedNoHostChange(t *testing.T) {
	s, f := dnsServer(t, nil)
	same := dnsWireModel(t, "h1") // host ids differ per parse, so one model stands for an unchanged config
	if err := s.dnsApplied(context.Background(), draft.Applied{Before: same, After: same}); err != nil {
		t.Fatal(err)
	}
	if err := s.dnsApplied(context.Background(), draft.Applied{}); err != nil {
		t.Fatal(err)
	}
	if c := f.list(); len(c) != 0 {
		t.Fatalf("enqueued %+v", c)
	}
}

func TestDNSEvent(t *testing.T) {
	m := dnsWireModel(t, "h1")
	s, f := dnsServer(t, m)
	s.DNSEvent(dhcpevent.Event{Type: "dhcpack", IP: "10.0.2.15"})
	s.DNSEvent(dhcpevent.Event{Type: "dhcpdiscover", IP: "10.0.1.5"})
	if c := f.list(); len(c) != 0 {
		t.Fatalf("enqueued %+v", c)
	}
	s.DNSEvent(dhcpevent.Event{Type: "dhcpack", IP: "10.0.1.5"})
	s.DNSEvent(dhcpevent.Event{Type: "ddns-failure", Name: "h1.wired.example"})
	c := f.list()
	if len(c) != 2 || c[0].Kind != dnsrec.JobHost || c[0].Target == "" || c[1].Kind != dnsrec.JobHost || c[1].Target != c[0].Target {
		t.Fatalf("got %+v", c)
	}
}

func TestDNSEventModelError(t *testing.T) {
	s, f := dnsServer(t, nil)
	s.appliedFn = func(context.Context) (*model.Model, error) { return nil, errors.New("boom") }
	s.DNSEvent(dhcpevent.Event{Type: "dhcpack", IP: "10.0.1.5"})
	if c := f.list(); len(c) != 0 {
		t.Fatalf("enqueued %+v", c)
	}
}

func TestDNSEventNilModel(t *testing.T) {
	s, f := dnsServer(t, nil)
	s.DNSEvent(dhcpevent.Event{Type: "dhcpack", IP: "10.0.1.5"})
	if c := f.list(); len(c) != 0 {
		t.Fatalf("enqueued %+v", c)
	}
}

func TestDNSEventEnqueueError(t *testing.T) {
	s, f := dnsServer(t, dnsWireModel(t, "h1"))
	f.err = errors.New("store down")
	s.DNSEvent(dhcpevent.Event{Type: "dhcpack", IP: "10.0.1.5"})
	if c := f.list(); len(c) != 1 {
		t.Fatalf("calls %+v", c)
	}
}

func TestDNSLeasesEnded(t *testing.T) {
	s, f := dnsServer(t, nil)
	end := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	s.dnsLeasesEnded(context.Background(), []store.LeaseRow{{Address: "10.0.2.15", EndedAt: &end}, {Address: "10.0.2.16"}})
	c := f.list()
	if len(c) != 1 || c[0].Kind != dnsrec.JobDynamic || c[0].Target != "10.0.2.15" || !c[0].NotBefore.Equal(end.Add(time.Hour)) {
		t.Fatalf("got %+v", c)
	}
}

func TestDNSGateChanged(t *testing.T) {
	s, f := dnsServer(t, nil)
	s.GateChanged(dhcpgate.State{Open: true})
	s.GateChanged(dhcpgate.State{Open: false})
	if !reflect.DeepEqual(f.gates, []bool{true, false}) {
		t.Fatalf("got %v", f.gates)
	}
}

func TestDNSNilRunner(t *testing.T) {
	s := NewServer(Config{}, nil, nil, slog.New(slog.DiscardHandler))
	s.GateChanged(dhcpgate.State{Open: true})
	s.DNSEvent(dhcpevent.Event{Type: "dhcpack", IP: "10.0.1.5"})
	s.dnsLeasesEnded(context.Background(), nil)
	if err := s.dnsApplied(context.Background(), draft.Applied{}); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConfigDNS(t *testing.T) {
	env := func(k, v string) func(string) string {
		return func(n string) string {
			if n == k {
				return v
			}
			return ""
		}
	}
	c, err := LoadConfig(nil, env("", ""))
	if err != nil || c.DNSWrites || c.DNSSweepHours != 24 || c.DNSPort != 53 {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if c, err = LoadConfig(nil, env("MOORING_DNS_WRITES", "on")); err != nil || !c.DNSWrites {
		t.Fatalf("on: %v", err)
	}
	if c, err = LoadConfig(nil, env("MOORING_DNS_WRITES", "off")); err != nil || c.DNSWrites {
		t.Fatalf("off: %v", err)
	}
	if c, err = LoadConfig(nil, env("MOORING_DNS_SWEEP_HOURS", "168")); err != nil || c.DNSSweepHours != 168 {
		t.Fatalf("hours: %v", err)
	}
	if c, err = LoadConfig(nil, env("MOORING_DNS_PORT", "5353")); err != nil || c.DNSPort != 5353 {
		t.Fatalf("port: %v", err)
	}
	for _, b := range []struct{ k, v, msg string }{
		{"MOORING_DNS_WRITES", "yes", `MOORING_DNS_WRITES must be on or off, got "yes"`},
		{"MOORING_DNS_SWEEP_HOURS", "0", `MOORING_DNS_SWEEP_HOURS must be a whole number of hours from 1 to 168, got "0"`},
		{"MOORING_DNS_SWEEP_HOURS", "169", `MOORING_DNS_SWEEP_HOURS must be a whole number of hours from 1 to 168, got "169"`},
		{"MOORING_DNS_SWEEP_HOURS", "x", `MOORING_DNS_SWEEP_HOURS must be a whole number of hours from 1 to 168, got "x"`},
		{"MOORING_DNS_PORT", "0", `MOORING_DNS_PORT must be a whole number from 1 to 65535, got "0"`},
		{"MOORING_DNS_PORT", "65536", `MOORING_DNS_PORT must be a whole number from 1 to 65535, got "65536"`},
	} {
		if _, err := LoadConfig(nil, env(b.k, b.v)); err == nil || err.Error() != b.msg {
			t.Errorf("%s=%s: got %v", b.k, b.v, err)
		}
	}
}
