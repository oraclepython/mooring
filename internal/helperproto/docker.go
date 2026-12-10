package helperproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// apiPrefix pins the Docker Engine API version (Docker 24 and later).
const apiPrefix = "/v1.43"

// maxOutput caps the command or log output the helper keeps.
const maxOutput = 64 << 10

// Docker is a minimal Docker Engine API client over a Unix socket: exec,
// restart, inspect and logs, nothing else.
type Docker struct {
	hc *http.Client
}

// NewDocker returns a client for the Engine API on the Unix socket at path.
func NewDocker(path string) *Docker {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
		DisableKeepAlives: true,
	}
	return &Docker{hc: &http.Client{Transport: tr}}
}

// State is the part of a container's inspect output the helper reads.
type State struct {
	Running, Restarting bool
	RestartCount        int
	// StartedAt is when the container last started; zero when never.
	StartedAt time.Time
	// ID is the container's full ID (inspect's top-level Id).
	ID string
	// FinishedAt is when the container last stopped, ExitCode how; zero
	// FinishedAt when it never stopped.
	FinishedAt time.Time
	ExitCode   int
}

// do sends one request; body, when not nil, is sent as JSON. The response
// must have status want; otherwise the daemon's message is in the error.
func (d *Docker) do(ctx context.Context, method, path string, body any, want int) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+apiPrefix+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker %s %s: %w", method, req.URL.Path, err)
	}
	if resp.StatusCode != want {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		var m struct{ Message string }
		msg := strings.TrimSpace(string(b))
		if json.Unmarshal(b, &m) == nil && m.Message != "" {
			msg = m.Message
		}
		return nil, fmt.Errorf("docker %s %s: status %d: %s", method, req.URL.Path, resp.StatusCode, msg)
	}
	return resp, nil
}

// doJSON is do with the response body decoded into out (when not nil).
func (d *Docker) doJSON(ctx context.Context, method, path string, body any, want int, out any) error {
	resp, err := d.do(ctx, method, path, body, want)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return err
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

// Exec runs cmd in container and returns its exit code and its stdout and
// stderr, interleaved as written and capped.
func (d *Docker) Exec(ctx context.Context, container string, cmd []string) (int, string, error) {
	var created struct{ Id string }
	err := d.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(container)+"/exec",
		map[string]any{"Cmd": cmd, "AttachStdout": true, "AttachStderr": true}, http.StatusCreated, &created)
	if err != nil {
		return 0, "", err
	}
	if created.Id == "" {
		return 0, "", errors.New("docker exec: no id")
	}
	id := url.PathEscape(created.Id)
	resp, err := d.do(ctx, http.MethodPost, "/exec/"+id+"/start", map[string]any{"Detach": false, "Tty": false}, http.StatusOK)
	if err != nil {
		return 0, "", err
	}
	out, err := demux(resp.Body, maxOutput)
	resp.Body.Close()
	if err != nil {
		return 0, "", fmt.Errorf("docker exec output: %w", err)
	}
	for {
		var st struct {
			Running  bool
			ExitCode int
		}
		if err := d.doJSON(ctx, http.MethodGet, "/exec/"+id+"/json", nil, http.StatusOK, &st); err != nil {
			return 0, "", err
		}
		if !st.Running {
			return st.ExitCode, out, nil
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Restart restarts container. stopS above 0 is the stop timeout in
// seconds (?t=); 0 leaves Docker's default.
func (d *Docker) Restart(ctx context.Context, container string, stopS int) error {
	p := "/containers/" + url.PathEscape(container) + "/restart"
	if stopS > 0 {
		p += "?t=" + strconv.Itoa(stopS)
	}
	return d.doJSON(ctx, http.MethodPost, p, nil, http.StatusNoContent, nil)
}

// Inspect returns container's run state and restart count.
func (d *Docker) Inspect(ctx context.Context, container string) (State, error) {
	var v struct {
		Id           string
		RestartCount int
		State        struct {
			Running, Restarting bool
			StartedAt           string
			FinishedAt          string
			ExitCode            int
		}
	}
	if err := d.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(container)+"/json", nil, http.StatusOK, &v); err != nil {
		return State{}, err
	}
	st := State{ID: v.Id, Running: v.State.Running, Restarting: v.State.Restarting, RestartCount: v.RestartCount}
	if t, err := time.Parse(time.RFC3339Nano, v.State.StartedAt); err == nil && !t.IsZero() && t.Year() > 1 {
		st.StartedAt = t.UTC()
	}
	if t, err := time.Parse(time.RFC3339Nano, v.State.FinishedAt); err == nil && !t.IsZero() && t.Year() > 1 {
		st.FinishedAt = t.UTC()
		st.ExitCode = v.State.ExitCode
	}
	return st, nil
}

// Logs returns container's stdout and stderr written after since, capped.
func (d *Docker) Logs(ctx context.Context, container string, since time.Time) (string, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "since": {fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond())}}
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(container)+"/logs?"+q.Encode(), nil, http.StatusOK)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	out, err := demux(resp.Body, maxOutput)
	if err != nil {
		return "", fmt.Errorf("docker logs: %w", err)
	}
	return out, nil
}

// maxLogLine is the longest log line LogLines passes on; the rest of a
// longer line is dropped.
const maxLogLine = 64 << 10

// ErrLogRequest marks a LogLines failure before any of the log streamed:
// the request failed, timed out or was refused.
var ErrLogRequest = errors.New("docker logs request")

// LogLines streams container's stdout and stderr written after since, with
// Docker's timestamp before each line, and calls fn with each line (at most
// maxLogLine bytes, newline removed) until the log ends or fn returns
// false. Nothing is kept beyond the line at hand.
func (d *Docker) LogLines(ctx context.Context, container string, since time.Time, fn func(line string) bool) error {
	return d.streamLogs(ctx, container, since, false, fn)
}

// FollowLogs is LogLines with follow=1: it keeps streaming new lines until
// the container stops (nil), fn returns false (nil) or ctx ends (ctx's
// error). A zero since streams the whole log.
func (d *Docker) FollowLogs(ctx context.Context, container string, since time.Time, fn func(line string) bool) error {
	err := d.streamLogs(ctx, container, since, true, fn)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (d *Docker) streamLogs(ctx context.Context, container string, since time.Time, follow bool, fn func(line string) bool) error {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}}
	if !follow || !since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()))
	}
	if follow {
		q.Set("follow", "1")
	}
	resp, err := d.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(container)+"/logs?"+q.Encode(), nil, http.StatusOK)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrLogRequest, err)
	}
	defer resp.Body.Close()
	br := bufio.NewReaderSize(&frameReader{r: resp.Body}, maxLogLine)
	for {
		b, err := br.ReadSlice('\n')
		line := string(b)
		for err == bufio.ErrBufferFull { // drop the rest of a long line
			_, err = br.ReadSlice('\n')
		}
		if len(line) > 0 && !fn(strings.TrimSuffix(line, "\n")) {
			return nil
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("docker logs: %w", err)
		}
	}
}

// frameReader is the payload of a multiplexed stream (see demux), stdout
// and stderr interleaved.
type frameReader struct {
	r    io.Reader
	left int64 // payload bytes left in the current frame
}

func (f *frameReader) Read(p []byte) (int, error) {
	for f.left == 0 {
		var h [8]byte
		if _, err := io.ReadFull(f.r, h[:]); err != nil {
			if err == io.EOF {
				return 0, io.EOF
			}
			return 0, fmt.Errorf("frame header: %w", err)
		}
		if h[0] > 2 || h[1] != 0 || h[2] != 0 || h[3] != 0 {
			return 0, errors.New("not a multiplexed stream")
		}
		f.left = int64(binary.BigEndian.Uint32(h[4:]))
	}
	n, err := f.r.Read(p[:min(int64(len(p)), f.left)])
	f.left -= int64(n)
	if err == io.EOF {
		if f.left > 0 {
			return n, fmt.Errorf("frame payload: %w", io.ErrUnexpectedEOF)
		}
		err = nil
	}
	return n, err
}

// demux reads a multiplexed stream (8-byte header per frame: stream type,
// three zero bytes, big-endian size) to EOF and returns stdout and stderr
// interleaved. Beyond limit bytes the payload is dropped, the stream still
// drained, and a truncation note appended. A short frame is an error.
func demux(r io.Reader, limit int) (string, error) {
	var out bytes.Buffer
	truncated := false
	var h [8]byte
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			if err == io.EOF {
				break
			}
			return "", fmt.Errorf("frame header: %w", err)
		}
		if h[0] > 2 || h[1] != 0 || h[2] != 0 || h[3] != 0 {
			return "", errors.New("not a multiplexed stream")
		}
		n := int64(binary.BigEndian.Uint32(h[4:]))
		keep := min(n, int64(limit-out.Len()))
		if _, err := io.CopyN(&out, r, keep); err != nil {
			return "", fmt.Errorf("frame payload: %w", err)
		}
		if keep < n {
			truncated = true
			if _, err := io.CopyN(io.Discard, r, n-keep); err != nil {
				return "", fmt.Errorf("frame payload: %w", err)
			}
		}
	}
	if truncated {
		out.WriteString("\n[output truncated]\n")
	}
	return out.String(), nil
}

// DockerEvent is a container start or die event from Docker.
type DockerEvent struct {
	Action      string // "start" or "die"
	Time        time.Time
	ContainerID string
	ExitCode    int
	HasExit     bool // ExitCode was reported
}

// Events streams start and die events of container since since (zero: from
// now) and calls fn with each until fn returns false (nil), the stream ends
// (nil) or ctx ends (ctx's error).
func (d *Docker) Events(ctx context.Context, container string, since time.Time, fn func(DockerEvent) bool) error {
	filters, err := json.Marshal(map[string][]string{
		"type": {"container"}, "container": {container}, "event": {"start", "die"}})
	if err != nil {
		return err
	}
	q := url.Values{"filters": {string(filters)}}
	if !since.IsZero() {
		q.Set("since", fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()))
	}
	resp, err := d.do(ctx, http.MethodGet, "/events?"+q.Encode(), nil, http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var v struct {
			Action   string
			TimeNano int64 `json:"timeNano"`
			Actor    struct {
				ID         string
				Attributes map[string]string
			}
		}
		if err := dec.Decode(&v); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("docker events: %w", err)
		}
		ev := DockerEvent{Action: v.Action, Time: time.Unix(0, v.TimeNano).UTC(), ContainerID: v.Actor.ID}
		if s, ok := v.Actor.Attributes["exitCode"]; ok {
			if n, err := strconv.Atoi(s); err == nil {
				ev.ExitCode, ev.HasExit = n, true
			}
		}
		if !fn(ev) {
			return nil
		}
	}
}
