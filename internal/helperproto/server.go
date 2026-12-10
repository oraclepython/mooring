package helperproto

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ioTimeout bounds reading a request line and writing the answer.
const ioTimeout = 5 * time.Second

// Server is the helper side: it validates each request and runs it against
// one fixed target container. Every field comes from the helper's own
// configuration.
type Server struct {
	// Docker is the Engine API client.
	Docker *Docker
	// Target is the dhcpd container's name.
	Target string
	// ConfDir is the config directory inside the target.
	ConfDir string
	// Marker is the log line that shows dhcpd is serving.
	Marker string
	// Timeout bounds every request and is the longest wait-ready allowed.
	Timeout time.Duration
	// Poll is the wait-ready poll interval; 0 means one second.
	Poll time.Duration
	// Log gets one line per request: op, ok, rc, duration. Never output.
	Log *slog.Logger
	// Settle is how long wait-ready waits after seeing the marker before it
	// inspects the target again; the target must still run, not be
	// restarting, and keep its RestartCount.
	Settle time.Duration
	// PeerUID and PeerGID admit a connecting process: its UID must be
	// PeerUID (the helper's own) or its GID PeerGID (the socket's group).
	// Anyone else is refused before the request is read.
	PeerUID, PeerGID int
	// Now is the clock the ready window is measured by; nil means time.Now.
	Now func() time.Time
	// StopS, when above 0, is the stop timeout sent with a restart (?t=);
	// 0 leaves Docker's default.
	StopS int

	once  sync.Once
	lock  chan struct{}  // one request at a time; a channel so waiting can be abandoned
	conns chan struct{}  // open connections, at most maxConns
	open  sync.WaitGroup // connections being served; Serve waits for them
	// stopping is set when Serve's listener closes: requests still queued
	// are refused once they get the lock, so none starts after a stop.
	stopping atomic.Bool
	// ddnsCap bounds an OpDDNSLog's scan; 0 means DDNSScanCap.
	ddnsCap time.Duration

	// restartCount is the target's RestartCount read right after the last
	// restart, the baseline for the next wait-ready. It lives in memory
	// only: after a helper restart, wait-ready falls back to the count of
	// its own first poll.
	restartCount int
	haveCount    bool
}

// maxConns caps open connections; more are refused at once as busy.
const maxConns = 8

func (s *Server) init() {
	s.once.Do(func() {
		s.lock = make(chan struct{}, 1)
		s.conns = make(chan struct{}, maxConns)
	})
}

// acquire takes the request lock unless ctx ends first. A ctx that ended
// while waiting is an error even if the lock came free at the same time.
func (s *Server) acquire(ctx context.Context) error {
	s.init()
	select {
	case s.lock <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		s.release()
		return err
	}
	return nil
}

// tryAcquire takes the request lock if it is free at once.
func (s *Server) tryAcquire() bool {
	s.init()
	select {
	case s.lock <- struct{}{}:
		return true
	default:
		return false
	}
}

// release frees the request lock.
func (s *Server) release() { <-s.lock }

// peerAllowed reports whether a peer with uid and gid may talk to the
// helper: it runs as the helper's own UID or in the socket's group.
func peerAllowed(uid, gid, selfUID, sockGID uint32) bool {
	return uid == selfUID || gid == sockGID
}

// Serve answers connections on l, one request each, until l is closed.
// It then waits for the requests it accepted, each bounded by Timeout plus
// Settle and the I/O timeouts, so a restart in flight is never cut; those
// still queued are refused "helper stopping" instead of run.
func (s *Server) Serve(l net.Listener) error { return s.serve(l, false) }

// ServeStatus is Serve for the status-only socket: same peer check,
// connection limit and protocol, but every op other than OpStatus is
// refused "this socket serves only status" before it reaches Docker.
func (s *Server) ServeStatus(l net.Listener) error { return s.serve(l, true) }

func (s *Server) serve(l net.Listener, statusOnly bool) error {
	defer s.open.Wait()
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				s.stopping.Store(true)
				return nil
			}
			return err
		}
		s.init()
		if uid, gid, err := peerCred(c); err != nil || !peerAllowed(uid, gid, uint32(s.PeerUID), uint32(s.PeerGID)) {
			go s.answer(c, s.logged("peer-refused", time.Now(), refuse("peer uid/gid not allowed")))
			continue
		}
		select {
		case s.conns <- struct{}{}:
			s.open.Add(1)
			go func() {
				defer s.open.Done()
				defer func() { <-s.conns }()
				s.serveConn(c, statusOnly)
			}()
		default:
			go s.answer(c, s.logged("busy", time.Now(), refuse("helper busy: too many connections")))
		}
	}
}

// answer writes resp as one line and closes c. A peer that is gone only
// costs a log line: the request has run either way.
func (s *Server) answer(c net.Conn, resp Response) {
	defer c.Close()
	b, _ := json.Marshal(resp)
	c.SetWriteDeadline(time.Now().Add(ioTimeout))
	if _, err := c.Write(append(b, '\n')); err != nil && s.Log != nil {
		s.Log.Warn("answer not delivered", "ok", resp.OK, "rc", resp.RC, "error", err.Error())
	}
}

// serveConn reads one request line, runs it and answers. The request's
// context is cancelled when the peer closes its side (or sends more than a
// request's worth of extra bytes), so an abandoned request that is still
// queued never runs; one that already runs is not cut (see Handle).
func (s *Server) serveConn(c net.Conn, statusOnly bool) {
	c.SetReadDeadline(time.Now().Add(ioTimeout))
	br := bufio.NewReaderSize(c, maxRequest)
	line, err := br.ReadSlice('\n')
	if err != nil {
		if len(line) == 0 && errors.Is(err, io.EOF) {
			// Closed before any byte (a health probe): nothing to log or answer.
			c.Close()
			return
		}
		s.answer(c, s.logged("invalid", time.Now(), refuse("request is not one JSON line of at most 4 KiB")))
		return
	}
	var req Request
	if err := decodeStrict(line, &req); err != nil {
		s.answer(c, s.logged("invalid", time.Now(), refuse("request is not valid: "+err.Error())))
		return
	}
	if statusOnly && req.Op != OpStatus {
		s.answer(c, s.logged("status-socket-refused", time.Now(), refuse("this socket serves only status")))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.SetReadDeadline(time.Time{})
	go func() {
		io.Copy(io.Discard, io.LimitReader(br, maxRequest))
		cancel()
	}()
	s.answer(c, s.Handle(ctx, req))
}

// StartAllowance is the time a restart allows for the target's start after
// its stop timeout; the helper's Timeout must exceed the two together.
const StartAllowance = 10 * time.Second

// Handle validates req and runs it, one request at a time, under a context
// of Timeout plus Settle that starts before it queues. A refused request,
// one whose context ends before it gets its turn, or one that gets its turn
// after Serve's listener closed ("helper stopping"), never reaches Docker.
// Once a request holds the lock, ctx's cancellation no longer reaches its
// Docker calls: a restart cut between stop and start would leave the
// target stopped. Test and wait-ready keep the queueing deadline; a restart
// gets a fresh Timeout, which exceeds stop plus StartAllowance. A ddns-log
// never queues (handleDDNSLog); a status never touches the lock (handleStatus).
func (s *Server) Handle(ctx context.Context, req Request) Response {
	start := time.Now()
	op := req.Op
	if op != OpTest && op != OpRestart && op != OpWaitReady && op != OpDDNSLog && op != OpStatus {
		op = "invalid"
	}
	if msg := s.validate(req); msg != "" {
		return s.logged(op, start, refuse(msg))
	}
	if req.Op == OpDDNSLog {
		return s.handleDDNSLog(start, req)
	}
	if req.Op == OpStatus {
		return s.handleStatus(ctx, start)
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout+s.Settle)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		msg := "caller gone before the request ran"
		if errors.Is(err, context.DeadlineExceeded) {
			msg = "timeout waiting for the previous request"
		}
		return s.logged(op, start, refuse(msg))
	}
	defer s.release()
	if s.stopping.Load() {
		return s.logged(op, start, refuse("helper stopping"))
	}
	dl, _ := ctx.Deadline()
	if req.Op == OpRestart {
		dl = time.Now().Add(s.Timeout)
	}
	ctx, cancelRun := context.WithDeadline(context.WithoutCancel(ctx), dl)
	defer cancelRun()
	var resp Response
	switch req.Op {
	case OpTest:
		resp = s.test(ctx, req.Name)
	case OpRestart:
		resp = s.restart(ctx)
	case OpWaitReady:
		since, _ := time.Parse(time.RFC3339Nano, req.Since)
		resp = s.waitReady(ctx, since, time.Duration(req.TimeoutS)*time.Second)
	}
	resp.Output = Mask(resp.Output)
	resp.Lines = maskLines(resp.Lines)
	return s.logged(op, start, resp)
}

// validate returns why req is refused, or "" when it is acceptable.
func (s *Server) validate(req Request) string {
	switch req.Op {
	case OpTest:
		if req.Since != "" || req.TimeoutS != 0 {
			return "test takes only name"
		}
		if !TestNamePattern.MatchString(req.Name) {
			return `test name must match ^\.mooring-test-[0-9a-f]{16}\.conf$`
		}
	case OpRestart:
		if req.Name != "" || req.Since != "" || req.TimeoutS != 0 {
			return "restart takes no arguments"
		}
	case OpWaitReady:
		if req.Name != "" {
			return "wait-ready takes only since and timeout_s"
		}
		if _, err := time.Parse(time.RFC3339Nano, req.Since); err != nil {
			return "wait-ready since must be an RFC 3339 time"
		}
		if limit := int(s.Timeout / time.Second); req.TimeoutS < 1 || req.TimeoutS > limit {
			return fmt.Sprintf("wait-ready timeout_s must be 1 to %d", limit)
		}
	case OpDDNSLog:
		if req.Name != "" || req.TimeoutS != 0 {
			return "ddns-log takes only since"
		}
		if msg := validDDNSSince(req.Since, time.Now()); msg != "" {
			return msg
		}
	case OpStatus:
		if req.Name != "" || req.Since != "" || req.TimeoutS != 0 {
			return "status takes no arguments"
		}
	default:
		return "unknown op; accepted: test, restart, wait-ready, ddns-log, status"
	}
	return ""
}

// refuse is the answer to a request that is not run.
func refuse(msg string) Response {
	return Response{RC: RCNotRun, Output: "refused: " + msg}
}

// failed is the answer when Docker or the wait failed before a result.
func failed(err error) Response {
	return Response{RC: RCNotRun, Output: err.Error()}
}

// logged writes the request's log line and returns resp.
func (s *Server) logged(op string, start time.Time, resp Response) Response {
	if s.Log != nil {
		s.Log.Info("request", "op", op, "ok", resp.OK, "rc", resp.RC, "duration_ms", time.Since(start).Milliseconds())
	}
	return resp
}

func (s *Server) test(ctx context.Context, name string) Response {
	rc, out, err := s.Docker.Exec(ctx, s.Target, []string{"dhcpd", "-t", "-4", "-cf", path.Join(s.ConfDir, name)})
	if err != nil {
		return failed(err)
	}
	return Response{OK: rc == 0, RC: rc, Output: out}
}

func (s *Server) restart(ctx context.Context) Response {
	t := time.Now().UTC()
	s.haveCount = false
	if err := s.Docker.Restart(ctx, s.Target, s.StopS); err != nil {
		return failed(err)
	}
	if st, err := s.Docker.Inspect(ctx, s.Target); err == nil {
		s.restartCount, s.haveCount = st.RestartCount, true
	}
	return Response{OK: true, Time: t.Format(time.RFC3339Nano)}
}

// waitReady polls the target until the marker appears in its log after
// since while it runs, is not restarting and its RestartCount has not grown
// (from the last restart's, else the first poll's), and is still so after
// Settle. Any of those failing, or the timeout, ends it early with the log
// lines since since.
func (s *Server) waitReady(ctx context.Context, since time.Time, timeout time.Duration) Response {
	poll := s.Poll
	if poll <= 0 {
		poll = time.Second
	}
	deadline := time.Now().Add(timeout)
	base, haveBase := s.restartCount, s.haveCount
	var logs string
	for {
		st, err := s.Docker.Inspect(ctx, s.Target)
		if err != nil {
			return failed(err)
		}
		if !haveBase {
			base, haveBase = st.RestartCount, true
		}
		l, err := s.Docker.Logs(ctx, s.Target, since)
		if err != nil {
			return failed(err)
		}
		logs = l
		if why := unhealthy(st, base); why != "" {
			return Response{RC: RCNotRun, Output: why + "\n" + logs}
		}
		if hasLine(logs, s.Marker) {
			// The state read above predates the log read: settle, then
			// require the target to be healthy still.
			select {
			case <-ctx.Done():
				return Response{RC: RCNotRun, Output: "timeout: " + ctx.Err().Error() + "\n" + logs}
			case <-time.After(s.Settle):
			}
			st, err := s.Docker.Inspect(ctx, s.Target)
			if err != nil {
				return failed(err)
			}
			if why := unhealthy(st, base); why != "" {
				return Response{RC: RCNotRun, Output: why + " after the start marker\n" + logs}
			}
			return Response{OK: true, Output: logs}
		}
		left := time.Until(deadline)
		if left <= 0 {
			return Response{RC: RCNotRun, Output: fmt.Sprintf("timeout: %q not seen within %s\n%s", s.Marker, timeout, logs)}
		}
		select {
		case <-ctx.Done():
			return Response{RC: RCNotRun, Output: "timeout: " + ctx.Err().Error() + "\n" + logs}
		case <-time.After(min(poll, left)):
		}
	}
}

// hasLine reports whether a line of logs contains marker.
func hasLine(logs, marker string) bool {
	for line := range strings.Lines(logs) {
		if strings.Contains(line, marker) {
			return true
		}
	}
	return false
}

// unhealthy says why st is not a serving target, or "" if it is.
func unhealthy(st State, base int) string {
	switch {
	case !st.Running:
		return "container is not running"
	case st.Restarting:
		return "container is restarting"
	case st.RestartCount > base:
		return fmt.Sprintf("container restart count grew from %d to %d", base, st.RestartCount)
	case st.RestartCount != base:
		return fmt.Sprintf("container restart count changed from %d to %d", base, st.RestartCount)
	}
	return ""
}
