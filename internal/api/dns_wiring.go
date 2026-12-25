package api

import (
	"context"
	"errors"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// DNSRunner is the part of dnsrec.Runner the API drives.
type DNSRunner interface {
	Enqueue(ctx context.Context, kind, target, actor string, notBefore time.Time) (store.DNSJob, error)
	GateChanged(open bool)
	Wake()
	Status() dnsrec.Status
}

// SetDNS hands the DNS runner to the server; call it before serving.
func (s *Server) SetDNS(r DNSRunner) { s.dns = r }

func desiredOf(m *model.Model) []semantic.DesiredRecord {
	if m == nil {
		return nil
	}
	d, _, err := semantic.DNSDesired(m)
	if err != nil {
		return nil
	}
	return d
}

// dnsApplied is the OnApplied hook: it queues a sweep of every zone whose
// desired records changed. It never fails the deployment.
func (s *Server) dnsApplied(ctx context.Context, a draft.Applied) error {
	if s.dns == nil {
		return nil
	}
	for _, z := range dnsrec.ZonesChanged(desiredOf(a.Before), desiredOf(a.After)) {
		if _, err := s.dns.Enqueue(ctx, dnsrec.JobSweep, z, a.Actor, time.Now()); err != nil {
			s.log.Error("dns: enqueue after deployment", "zone", z, "err", err)
		}
	}
	return nil
}

// appliedModel is the model of the applied revision.
func (s *Server) appliedModel(ctx context.Context) (*model.Model, error) {
	if s.appliedFn != nil {
		return s.appliedFn(ctx)
	}
	if s.store == nil || s.pipeline == nil {
		return nil, errors.New("no store")
	}
	d, err := s.store.Draft(ctx)
	if err != nil {
		return nil, err
	}
	m, _, err := s.pipeline.Revision(ctx, d.BaseID)
	return m, err
}

// DNSEvent is the events subscriber's OnEvent: an ack or DDNS event of a
// reserved host queues a check of that host.
func (s *Server) DNSEvent(e dhcpevent.Event) {
	if s.dns == nil {
		return
	}
	switch e.Type {
	case "dhcpack", "ddns-update", "ddns-failure":
	default:
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, err := s.appliedModel(ctx)
	if err != nil {
		s.log.Warn("dns: applied model for event", "err", err)
		return
	}
	id := dnsrec.HostFor(desiredOf(m), e.IP, e.Name)
	if id == "" {
		return
	}
	if _, err := s.dns.Enqueue(ctx, dnsrec.JobHost, id, "", time.Now()); err != nil {
		s.log.Warn("dns: enqueue host after event", "host", id, "err", err)
	}
}

// dnsLeasesEnded queues a check of each ended lease's address once the grace
// has passed.
func (s *Server) dnsLeasesEnded(ctx context.Context, ended []store.LeaseRow) {
	if s.dns == nil {
		return
	}
	set, err := s.lifecycleSettings(ctx)
	if err != nil {
		s.log.Warn("dns: lifecycle settings unreadable", "err_type", errType(err))
		return
	}
	grace := time.Duration(set.DynamicGraceMinutes) * time.Minute
	for _, r := range ended {
		if r.EndedAt == nil {
			continue
		}
		if _, err := s.dns.Enqueue(ctx, dnsrec.JobDynamic, r.Address, "", r.EndedAt.Add(grace)); err != nil {
			s.log.Warn("dns: enqueue after lease end", "address", r.Address, "err", err)
		}
	}
}
