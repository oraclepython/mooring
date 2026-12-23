// Package helperproto is the protocol between the Mooring API and
// mooring-helper, the one Mooring container that holds the Docker socket,
// and the helper's server side.
//
// One request per Unix-socket connection: the client writes one JSON line
// (Request), the helper answers with one JSON line (Response) and closes the
// connection. The helper accepts exactly four operations (OpTest,
// OpRestart, OpWaitReady, OpDDNSLog) and refuses anything else, or any field an
// operation does not use, without touching Docker. A client that half-closes
// its write side after the request (nc -N, socat) gets the request
// cancelled: the helper treats the end of the client's stream as the client
// going away and stops the work, so such a client must keep the connection
// open until the answer arrives. Its target container,
// config directory, start marker and timeouts come from its own
// configuration, never from a request.
package helperproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
)

// The operations the helper accepts.
const (
	// OpTest runs "dhcpd -t -4 -cf <conf dir>/<Name>" in the target.
	OpTest = "test"
	// OpRestart restarts the target and returns the helper's UTC time
	// taken just before the restart.
	OpRestart = "restart"
	// OpWaitReady waits up to TimeoutS seconds for the start marker in the
	// target's log after Since.
	OpWaitReady = "wait-ready"
	// OpDDNSLog returns the newest MaxDDNSLines of the target's log
	// lines since Since that match a DDNS-failure pattern, masked, with
	// their count. It never waits for the lock: busy is refused at once.
	OpDDNSLog = "ddns-log"
	// OpStatus returns whether the target runs, since when and whether its
	// start marker is in the log since then. It takes no arguments and
	// never takes or waits for the request lock.
	OpStatus = "status"
)

// RCNotRun is Response.RC when no command ran or an operation failed
// without one: the request was refused, Docker failed, or a wait-ready
// after a restart failed. A test whose dhcpd ran carries dhcpd's exit code
// instead. Callers tell results apart by op and OK, not by RC alone.
const RCNotRun = -1

// Request is one helper request.
type Request struct {
	// Op is OpTest, OpRestart, OpWaitReady, OpDDNSLog or OpStatus.
	Op string `json:"op"`
	// Name is the test file's base name (OpTest only); it must match
	// TestNamePattern.
	Name string `json:"name,omitempty"`
	// Since is an RFC 3339 time. For OpWaitReady it must be the Time
	// returned by the restart being waited for: an older one could match
	// an earlier start's marker. For OpDDNSLog it is the start of the log
	// read, within the last DDNSWindow and not in the future.
	Since string `json:"since,omitempty"`
	// TimeoutS is the wait in seconds, 1 up to the helper's own timeout
	// (OpWaitReady only).
	TimeoutS int `json:"timeout_s,omitempty"`
}

// Response is the helper's answer.
type Response struct {
	// OK is true when the operation succeeded: dhcpd -t exited 0, the
	// restart was done, or the target came up.
	OK bool `json:"ok"`
	// RC is dhcpd's exit code for OpTest, 0 for another operation that
	// ran, and RCNotRun when nothing ran.
	RC int `json:"rc"`
	// Output is dhcpd's output, the failure reason or the log lines that
	// explain a failed wait, always passed through Mask.
	Output string `json:"output"`
	// Time is the helper's UTC time in RFC 3339 with nanoseconds, taken
	// just before an OpRestart.
	Time string `json:"time,omitempty"`
	// Lines are the newest MaxDDNSLines matching log lines of an
	// OpDDNSLog, in time order, each passed through Mask.
	Lines []LogLine `json:"lines,omitempty"`
	// Truncated is true when an OpDDNSLog's scan hit DDNSScanCap before
	// the log's end: Lines and Total cover the part scanned.
	Truncated bool `json:"truncated,omitempty"`
	// Total is the number of matching lines an OpDDNSLog found, Lines
	// included.
	Total int `json:"total,omitempty"`
	// Status is an OpStatus's answer.
	Status *TargetStatus `json:"status,omitempty"`
}

// TargetStatus is the target's state as an OpStatus reports it.
type TargetStatus struct {
	Running   bool   `json:"running"`
	StartedAt string `json:"started_at,omitempty"` // RFC 3339 (UTC) from Docker's State.StartedAt; "" when never started
	Ready     bool   `json:"ready"`                // running and Marker appears in the logs since StartedAt
}

// LogLine is one log line of the target with Docker's timestamp.
type LogLine struct {
	// Time is Docker's RFC 3339 timestamp of the line ("" if absent).
	Time string `json:"time"`
	// Line is the line's text after the timestamp, masked.
	Line string `json:"line"`
}

// TestNamePattern is the only accepted OpTest file name.
var TestNamePattern = regexp.MustCompile(`^\.mooring-test-[0-9a-f]{16}\.conf$`)

// maxRequest and maxResponse bound one JSON line each way.
const (
	maxRequest  = 4 << 10
	maxResponse = 1 << 20
)

// secretRE matches the keyword "secret" (any case) followed by optional
// separators (dhcpd's lexer accepts secret"abc";) and a value: a quoted string, closed or running to the end of the line,
// or a bare token. It errs towards masking too much.
var secretRE = regexp.MustCompile(`(?im)secret[\s:=]*(?:"(?:[^"\\\n]|\\.)*(?:"|$)|[^\s;"{}]+)`)

// Mask replaces the value of every secret statement in s with [REDACTED],
// quoted or not, in any case, so dhcpd output that quotes a config line
// never carries a key.
func Mask(s string) string {
	return secretRE.ReplaceAllString(s, "secret [REDACTED]")
}

// maskLines passes each line's text through Mask, in place.
func maskLines(ls []LogLine) []LogLine {
	for i := range ls {
		ls[i].Line = Mask(ls[i].Line)
	}
	return ls
}

// Call sends req to the helper listening on socket and returns its answer,
// one request per connection. ctx bounds the whole exchange. The answer's
// Output is masked again on arrival. A helper that refuses a peer answers
// before it reads, so the answer is read even when the request cannot be
// written.
func Call(ctx context.Context, socket string, req Request) (Response, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return Response{}, fmt.Errorf("helper: %w", err)
	}
	defer c.Close()
	return callConn(ctx, c, req)
}

// callConn is Call's exchange on an already dialled connection.
func callConn(ctx context.Context, c net.Conn, req Request) (Response, error) {
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	}
	line, err := json.Marshal(req)
	if err != nil {
		return Response{}, err
	}
	_, werr := c.Write(append(line, '\n'))
	r := bufio.NewReader(io.LimitReader(c, maxResponse))
	b, err := r.ReadBytes('\n')
	if err != nil {
		// Without an answer, the failed write is the cause to report.
		if werr != nil {
			return Response{}, fmt.Errorf("helper: %w", werr)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return Response{}, fmt.Errorf("helper: no answer: %w", err)
	}
	var resp Response
	if err := decodeStrict(b, &resp); err != nil {
		if werr != nil {
			return Response{}, fmt.Errorf("helper: %w", werr)
		}
		return Response{}, fmt.Errorf("helper: bad answer: %w", err)
	}
	resp.Output = Mask(resp.Output)
	resp.Lines = maskLines(resp.Lines)
	return resp, nil
}

// decodeStrict decodes exactly one JSON object with no unknown fields.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if len(bytes.TrimSpace(b[dec.InputOffset():])) != 0 {
		return errors.New("trailing data")
	}
	return nil
}
