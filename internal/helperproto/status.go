package helperproto

import (
	"context"
	"strings"
	"time"
)

// statusTimeout bounds one OpStatus, Docker calls included.
const statusTimeout = 5 * time.Second

// readyAfter is how long a running target is taken to be serving without its
// start marker being seen. The marker can be rotated out of docker logs
// (json-file keeps 10m x 5), a non-readable log driver can hide it, or the
// log read can fail; a dhcpd with a broken config exits at once, so one that
// has kept running for this long is serving.
const readyAfter = 60 * time.Second

// handleStatus runs a validated OpStatus. It never takes or waits for the
// request lock, so it answers while a restart runs, reporting what Docker
// says then. Only ctx's cancellation (the peer gone) and statusTimeout end
// it early.
func (s *Server) handleStatus(ctx context.Context, start time.Time) Response {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	st, err := s.Docker.Inspect(ctx, s.Target)
	if err != nil {
		resp := failed(err)
		resp.Output = Mask(resp.Output)
		return s.logged(OpStatus, start, resp)
	}
	ts := &TargetStatus{Running: st.Running}
	if !st.StartedAt.IsZero() {
		ts.StartedAt = st.StartedAt.UTC().Format(time.RFC3339Nano)
	}
	if st.Running && !st.StartedAt.IsZero() {
		// Ready: the marker since this start, or running for readyAfter (a
		// failed or rotated log read then does not hide a serving dhcpd).
		now := time.Now
		if s.Now != nil {
			now = s.Now
		}
		if now().Sub(st.StartedAt) >= readyAfter {
			ts.Ready = true
		}
		s.Docker.LogLines(ctx, s.Target, st.StartedAt, func(l string) bool {
			if strings.Contains(l, s.Marker) {
				ts.Ready = true
				return false
			}
			return true
		})
	}
	return s.logged(OpStatus, start, Response{OK: true, Status: ts})
}
