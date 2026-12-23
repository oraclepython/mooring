package api

import (
	"context"
	"errors"
	"io/fs"
	"syscall"

	"github.com/oraclepython/mooring/internal/dhcpevent"
)

// LeasesEvent is the events subscriber's OnEvent for mooring-leases: a dhcpd start asks it to read (leg 16b).
func (s *Server) LeasesEvent(e dhcpevent.Event) {
	if e.Type == dhcpevent.Started {
		s.nudgeLeases("dhcpd-started")
	}
}

// nudgeLeases asks mooring-leases to read now. It never blocks: the read runs
// in its own goroutine, one at a time; nudges during a run collapse into one
// more run.
func (s *Server) nudgeLeases(cause string) {
	s.leasesNudge.mu.Lock()
	if s.leasesNudge.running {
		s.leasesNudge.pending = true
		s.leasesNudge.mu.Unlock()
		return
	}
	s.leasesNudge.running = true
	s.leasesNudge.mu.Unlock()
	go s.runLeasesNudge(cause)
}

func (s *Server) runLeasesNudge(cause string) {
	for {
		s.leasesNudgeOnce(cause)
		s.leasesNudge.mu.Lock()
		if s.leasesNudge.pending {
			s.leasesNudge.pending = false
			s.leasesNudge.mu.Unlock()
			cause = "pending"
			continue
		}
		s.leasesNudge.running = false
		s.leasesNudge.mu.Unlock()
		return
	}
}

func (s *Server) leasesNudgeOnce(cause string) {
	wait := s.cfg.LeasesWait
	if wait <= 0 {
		wait = defaultLeasesWait
	}
	res, err := s.readNow(context.Background(), wait)
	if err != nil && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)) {
		// mooring-leases reads at its own start; L-stale reports a service that stays down (leg 21, B-182.4).
		s.log.Info("leases nudge skipped: mooring-leases is not listening (it reads at its own start)", "cause", cause)
		return
	}
	s.leasesNudge.mu.Lock()
	wasFailing := s.leasesNudge.failing
	// An answer that carries an error is a failed read too: one streak.
	failed := err != nil || res.Error != ""
	s.leasesNudge.failing = failed
	s.leasesNudge.mu.Unlock()
	if failed {
		if !wasFailing {
			if err != nil {
				s.log.Warn("leases nudge failed", "cause", cause, "err", err)
			} else {
				s.log.Warn("leases nudge failed", "cause", cause, "stored", res.Stored, "preview", res.Preview, "error", res.Error)
			}
		}
		return
	}
	if wasFailing {
		s.log.Info("leases nudge recovered")
	}
	s.log.Info("leases nudge", "cause", cause, "stored", res.Stored, "preview", res.Preview)
}
