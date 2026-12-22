package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

func (d *depFixture) restartReq() (int, []byte) {
	w := d.do("POST", "/v1/dhcpd/restart", d.authHdr(), "")
	return w.Code, w.Body.Bytes()
}

func TestRestartLoaded(t *testing.T) {
	d := newDepFixture(t)
	code, b := d.restartReq()
	if code != 200 {
		t.Fatalf("status %d: %s", code, b)
	}
	var v struct {
		Result      string `json:"result"`
		RestartedAt string `json:"restarted_at"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339Nano, v.RestartedAt); err != nil || v.Result != "loaded" {
		t.Errorf("body %s", b)
	}
	if got := strings.Join(d.h.CallList(), ","); !strings.HasPrefix(got, "restart,wait ") || strings.Contains(got, "test") {
		t.Errorf("calls %s", got)
	}
}

func TestRestartNotReadyProblems(t *testing.T) {
	d := newDepFixture(t)
	d.h.WaitErrs = []error{errors.New("no start marker")}
	var out strings.Builder
	for i := range 25 {
		out.WriteString("line ")
		out.WriteString(string(rune('a' + i)))
		out.WriteString(" " + fixtureSecret + "\n")
	}
	d.h.TestResp = helperproto.Response{RC: 1, Output: out.String()}
	code, b := d.restartReq()
	if code != 502 || problemCode(t, string(b)) != "dhcpd_not_ready" {
		t.Fatalf("status %d: %s", code, b)
	}
	var v struct {
		Result      string   `json:"result"`
		RestartedAt string   `json:"restarted_at"`
		Problems    []string `json:"problems"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.Result != "not_ready" || v.RestartedAt == "" || len(v.Problems) != 20 {
		t.Errorf("body %s", b)
	}
	if strings.Contains(string(b), fixtureSecret) || !strings.Contains(v.Problems[1], "[REDACTED]") {
		t.Errorf("not masked: %s", b)
	}
	if got := strings.Join(d.h.CallList(), ","); !strings.Contains(got, "test dhcpd.conf") {
		t.Errorf("calls %s", got)
	}
}

func TestRestartWhileDeploying409(t *testing.T) {
	d := newDepFixture(t)
	d.srv.pipeline.SetDeployingForTest(true)
	code, b := d.restartReq()
	if code != 409 || problemCode(t, string(b)) != "deployment_running" {
		t.Fatalf("status %d: %s", code, b)
	}
	if n := len(d.h.CallList()); n != 0 {
		t.Errorf("helper called %d times", n)
	}
}

func TestDeployWhileRestarting(t *testing.T) {
	d := newDepFixture(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.RestartStarted, d.h.RestartRelease = started, release
	done := make(chan int, 1)
	go func() { c, _ := d.restartReq(); done <- c }()
	<-started
	w := d.deploy(d.tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
		t.Errorf("deploy: %d %s", w.Code, w.Body.String())
	}
	if code, _ := d.restartReq(); code != 409 {
		t.Errorf("second restart: %d", code)
	}
	close(release)
	if c := <-done; c != 200 {
		t.Fatalf("restart: %d", c)
	}
}

func TestRestartHooks(t *testing.T) {
	d := newDepFixture(t)
	var starts atomic.Int32
	ends := make(chan string, 4)
	d.srv.pipeline.OnDeployStart(func(k string) {
		if k != "restart" {
			t.Errorf("start hook kind %q", k)
		}
		starts.Add(1)
	})
	d.srv.pipeline.OnDeployEnd(func(r string) { ends <- r })
	if code, b := d.restartReq(); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	select {
	case r := <-ends:
		if r != "restart" {
			t.Errorf("end hook reason %q", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("end hook not called")
	}
	select {
	case <-ends:
		t.Error("end hook called twice")
	case <-time.After(50 * time.Millisecond):
	}
	if starts.Load() != 1 {
		t.Errorf("start hook calls %d", starts.Load())
	}
}

func TestRestartNoHelper503(t *testing.T) {
	d := newDepFixture(t)
	d.srv.helper = nil
	code, b := d.restartReq()
	if code != 503 || problemCode(t, string(b)) != "helper_unavailable" {
		t.Errorf("%d %s", code, b)
	}
}

func TestRestartHelperErrors(t *testing.T) {
	d := newDepFixture(t)
	d.h.RestartErrs = []error{&net.OpError{Op: "dial", Err: errors.New("no socket")},
		errors.New("restart refused " + fixtureSecret), context.DeadlineExceeded}
	if code, b := d.restartReq(); code != 503 || problemCode(t, string(b)) != "helper_unavailable" {
		t.Errorf("dial: %d %s", code, b)
	}
	code, b := d.restartReq()
	if code != 502 || problemCode(t, string(b)) != "dhcpd_restart_failed" || strings.Contains(string(b), fixtureSecret) {
		t.Errorf("failed: %d %s", code, b)
	}
	if code, b := d.restartReq(); code != 504 || problemCode(t, string(b)) != "helper_timeout" {
		t.Errorf("timeout: %d %s", code, b)
	}
}

func TestRestartAudited(t *testing.T) {
	d := newDepFixture(t)
	if code, b := d.restartReq(); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	for _, e := range d.audit.entries {
		if e.Method == "POST" && e.Path == "/v1/dhcpd/restart" {
			return
		}
	}
	t.Errorf("no audit row: %+v", d.audit.entries)
}

// TestRestartMasksLiveFileSecret: a key secret only the live file holds
// (a hand edit) is masked in problems.
func TestRestartMasksLiveFileSecret(t *testing.T) {
	d := newDepFixture(t)
	const hand = "HandEditedOnlyInLive0123456789abcdefQQ=="
	live := readFile(t, d.path) + "\nkey \"handkey\" { algorithm hmac-sha256; secret \"" + hand + "\"; };\n"
	if err := os.WriteFile(d.path, []byte(live), 0o640); err != nil {
		t.Fatal(err)
	}
	d.h.WaitErrs = []error{errors.New("no start marker")}
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad value " + hand + " here\n"}
	code, b := d.restartReq()
	if code != 502 || strings.Contains(string(b), hand) {
		t.Errorf("%d %s", code, b)
	}
}

// TestRestartWaitFailureKeepsRestartedAt: a wait that fails after the
// restart (deadline, busy, dial) is still dhcpd_not_ready with
// restarted_at, never a 504 or 503 that hides the restart.
func TestRestartWaitFailureKeepsRestartedAt(t *testing.T) {
	d := newDepFixture(t)
	d.h.WaitErrs = []error{context.DeadlineExceeded, &net.OpError{Op: "dial", Err: errors.New("gone")}}
	for range 2 {
		code, b := d.restartReq()
		if code != 502 || problemCode(t, string(b)) != "dhcpd_not_ready" {
			t.Fatalf("%d %s", code, b)
		}
		var v struct {
			RestartedAt string   `json:"restarted_at"`
			Problems    []string `json:"problems"`
		}
		if err := json.Unmarshal(b, &v); err != nil || v.RestartedAt == "" || len(v.Problems) == 0 {
			t.Errorf("body %s", b)
		}
	}
}

func restartProblems(t *testing.T, b []byte) []string {
	t.Helper()
	var v struct {
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v.Problems
}

// TestRestartNotReadyRC0KeepsReason: the wait failed but dhcpd -t accepts the
// live file: the wait reason leads, with a pointer instead of the banner.
func TestRestartNotReadyRC0KeepsReason(t *testing.T) {
	d := newDepFixture(t)
	d.h.WaitErrs = []error{errors.New("no start marker")}
	d.h.TestResp = helperproto.Response{OK: true, RC: 0, Output: "Internet Systems Consortium DHCP Server 4.4.3\n"}
	code, b := d.restartReq()
	if code != 502 {
		t.Fatalf("%d %s", code, b)
	}
	p := restartProblems(t, b)
	if len(p) != 2 || !strings.Contains(p[0], "dhcpd did not report ready after the restart: no start marker") ||
		p[1] != "dhcpd -t accepts the live file; see dhcpd's log or the events page" || strings.Contains(string(b), "Internet Systems") {
		t.Errorf("problems %q", p)
	}
}

// TestRestartNotReadyRC1ReasonFirst: the wait reason, then the -t lines.
func TestRestartNotReadyRC1ReasonFirst(t *testing.T) {
	d := newDepFixture(t)
	d.h.WaitErrs = []error{errors.New("no start marker")}
	d.h.TestResp = helperproto.Response{RC: 1, Output: "line 3: bad\n"}
	_, b := d.restartReq()
	p := restartProblems(t, b)
	if len(p) != 2 || !strings.Contains(p[0], "dhcpd did not report ready after the restart: no start marker") || p[1] != "line 3: bad" {
		t.Errorf("problems %q", p)
	}
}
