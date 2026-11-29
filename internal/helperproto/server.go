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

	mu sync.Mutex // one request at a time
	// restartCount is the target's RestartCount read right after the last
	// restart, the baseline for the next wait-ready.
	restartCount int
	haveCount    bool
}

// Serve answers connections on l, one request each, until l is closed.
func (s *Server) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.serveConn(c)
	}
}

// serveConn reads one request line, answers it and closes c.
func (s *Server) serveConn(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(ioTimeout))
	line, err := bufio.NewReader(io.LimitReader(c, maxRequest)).ReadBytes('\n')
	var resp Response
	if err != nil {
		resp = s.logged("invalid", time.Now(), refuse("request is not one JSON line of at most 4 KiB"))
	} else {
		var req Request
		if err := decodeStrict(line, &req); err != nil {
			resp = s.logged("invalid", time.Now(), refuse("request is not valid: "+err.Error()))
		} else {
			resp = s.Handle(context.Background(), req)
		}
	}
	b, _ := json.Marshal(resp)
	c.SetWriteDeadline(time.Now().Add(ioTimeout))
	c.Write(append(b, '\n'))
}

// Handle validates req and runs it, one request at a time. A refused
// request never reaches Docker.
func (s *Server) Handle(ctx context.Context, req Request) Response {
	start := time.Now()
	op := req.Op
	if op != OpTest && op != OpRestart && op != OpWaitReady {
		op = "invalid"
	}
	if msg := s.validate(req); msg != "" {
		return s.logged(op, start, refuse(msg))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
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
	default:
		return "unknown op; accepted: test, restart, wait-ready"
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
	if err := s.Docker.Restart(ctx, s.Target); err != nil {
		return failed(err)
	}
	if st, err := s.Docker.Inspect(ctx, s.Target); err == nil {
		s.restartCount, s.haveCount = st.RestartCount, true
	}
	return Response{OK: true, Time: t.Format(time.RFC3339Nano)}
}

// waitReady polls the target until the marker appears in its log after
// since while it runs, is not restarting and its RestartCount has not grown
// (from the last restart's, else the first poll's). Any of those failing,
// or the timeout, ends it early with the log lines since since.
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
		var why string
		switch {
		case !st.Running:
			why = "container is not running"
		case st.Restarting:
			why = "container is restarting"
		case st.RestartCount > base:
			why = fmt.Sprintf("container restart count grew from %d to %d", base, st.RestartCount)
		}
		if why != "" {
			return Response{RC: RCNotRun, Output: why + "\n" + logs}
		}
		if hasLine(logs, s.Marker) {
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
