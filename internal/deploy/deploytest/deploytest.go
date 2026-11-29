// Package deploytest is a scripted deploy.Helper for tests: it records
// every call, what the test file and the live file held at each step, and
// answers from its script. It never touches Docker.
package deploytest

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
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
	restarts      int
	waits         int
	clock         time.Time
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
	if h.TestResp == (helperproto.Response{}) {
		return helperproto.Response{OK: true}, nil
	}
	return h.TestResp, nil
}

// Restart records the live file and answers from the script.
func (h *Helper) Restart(ctx context.Context) (time.Time, error) {
	h.record("restart")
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
