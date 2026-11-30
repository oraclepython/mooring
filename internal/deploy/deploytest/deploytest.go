// Package deploytest is a scripted deploy.Helper for tests: it records
// every call, what the test file and the live file held at each step, and
// answers from its script. It never touches Docker.
package deploytest

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// Helper is a scripted deploy.Helper. Set the script fields before use;
// read the record fields after the call under test returns.
type Helper struct {
	// Dir is the config folder; Live is the live file's name in it.
	Dir, Live string
	// TestResp and TestErr answer Test; a zero TestResp is OK.
	TestResp helperproto.Response
	TestErr  error
	// RestartErrs and WaitErrs answer the n-th Restart and WaitReady;
	// calls past the end succeed.
	RestartErrs, WaitErrs []error
	// Started, when set, receives once when Test starts; Release, when
	// set, is waited for before Test answers.
	Started chan<- struct{}
	Release <-chan struct{}
	// RestartStarted and RestartRelease do the same for Restart; a Restart
	// whose ctx ends while it waits fails with ctx's error, as a cut
	// Docker request would.
	RestartStarted chan<- struct{}
	RestartRelease <-chan struct{}
	// DDNSLines are dhcpd's DDNS failure lines (Time in RFC 3339), in
	// time order; DDNSLog returns the newest helperproto.MaxDDNSLines
	// after since and their total, as the helper does. DDNSErr, when set,
	// answers DDNSLog instead.
	DDNSLines []helperproto.LogLine
	DDNSErr   error
	// Now is the helper's clock for DDNSLog's checks of since; zero means
	// time.Now.
	Now func() time.Time

	mu sync.Mutex
	// Calls lists the calls in order: "test <name>", "restart",
	// "wait <timeout>".
	Calls []string
	// Tested and TestModes are each test file's content and mode as Test
	// saw them.
	Tested    [][]byte
	TestModes []fs.FileMode
	// LiveAtRestart is the live file's content at each Restart.
	LiveAtRestart [][]byte
	// DDNSSince is each DDNSLog call's since.
	DDNSSince []time.Time
	restarts  int
	waits     int
	clock     time.Time
}

func (h *Helper) record(c string) {
	h.mu.Lock()
	h.Calls = append(h.Calls, c)
	h.mu.Unlock()
}

// Test records the test file and answers from the script.
func (h *Helper) Test(ctx context.Context, name string) (helperproto.Response, error) {
	h.record("test " + name)
	p := filepath.Join(h.Dir, name)
	b, _ := os.ReadFile(p)
	var mode fs.FileMode
	if fi, err := os.Stat(p); err == nil {
		mode = fi.Mode().Perm()
	}
	h.mu.Lock()
	h.Tested = append(h.Tested, b)
	h.TestModes = append(h.TestModes, mode)
	h.mu.Unlock()
	if h.Started != nil {
		h.Started <- struct{}{}
	}
	if h.Release != nil {
		select {
		case <-h.Release:
		case <-ctx.Done():
			return helperproto.Response{}, ctx.Err()
		}
	}
	if h.TestErr != nil {
		return helperproto.Response{}, h.TestErr
	}
	if reflect.DeepEqual(h.TestResp, helperproto.Response{}) {
		return helperproto.Response{OK: true}, nil
	}
	return h.TestResp, nil
}

// Restart records the live file and answers from the script.
func (h *Helper) Restart(ctx context.Context) (time.Time, error) {
	h.record("restart")
	if h.RestartStarted != nil {
		h.RestartStarted <- struct{}{}
	}
	if h.RestartRelease != nil {
		select {
		case <-h.RestartRelease:
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		}
	}
	b, _ := os.ReadFile(filepath.Join(h.Dir, h.Live))
	h.mu.Lock()
	defer h.mu.Unlock()
	h.LiveAtRestart = append(h.LiveAtRestart, b)
	n := h.restarts
	h.restarts++
	if n < len(h.RestartErrs) && h.RestartErrs[n] != nil {
		return time.Time{}, h.RestartErrs[n]
	}
	h.clock = time.Date(2026, 11, 29, 12, 0, n, 0, time.UTC)
	return h.clock, nil
}

// WaitReady answers from the script.
func (h *Helper) WaitReady(ctx context.Context, since time.Time, timeout time.Duration) error {
	h.record("wait " + timeout.String())
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.waits
	h.waits++
	if n < len(h.WaitErrs) {
		return h.WaitErrs[n]
	}
	return nil
}

// CallList returns a copy of Calls.
func (h *Helper) CallList() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.Calls...)
}

// DDNSLog records since, refuses it as the helper would (more than
// helperproto.DDNSWindow ago or in the future) and answers with the newest
// helperproto.MaxDDNSLines scripted lines after it and their total.
func (h *Helper) DDNSLog(ctx context.Context, since time.Time) (helperproto.Response, error) {
	h.mu.Lock()
	h.DDNSSince = append(h.DDNSSince, since)
	h.mu.Unlock()
	if h.DDNSErr != nil {
		return helperproto.Response{}, h.DDNSErr
	}
	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	if since.After(now) || since.Before(now.Add(-helperproto.DDNSWindow)) {
		return helperproto.Response{}, fmt.Errorf("deploytest: ddns-log since %s refused", since.Format(time.RFC3339Nano))
	}
	var out []helperproto.LogLine
	for _, l := range h.DDNSLines {
		t, err := time.Parse(time.RFC3339Nano, l.Time)
		if err != nil || t.Before(since) {
			continue
		}
		out = append(out, helperproto.LogLine{Time: l.Time, Line: helperproto.Mask(l.Line)})
	}
	total := len(out)
	if total > helperproto.MaxDDNSLines {
		out = out[total-helperproto.MaxDDNSLines:]
	}
	return helperproto.Response{OK: true, Lines: out, Total: total}, nil
}

// DDNSCalls returns a copy of DDNSSince.
func (h *Helper) DDNSCalls() []time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]time.Time(nil), h.DDNSSince...)
}
