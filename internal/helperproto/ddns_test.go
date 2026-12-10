package helperproto

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

// ts is a Docker log timestamp prefix (timestamps=1) for second n after
// base.
func ts(base time.Time, n int) string {
	return base.Add(time.Duration(n) * time.Second).Format(time.RFC3339Nano)
}

func TestDDNSLogFiltersAndMasks(t *testing.T) {
	f := newFakeEngine(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	lines := []string{
		ts(base, 1) + " Server starting service.",
		ts(base, 2) + " DHCPDISCOVER from 02:42:ac:1f:fa:05 via eth0",
		ts(base, 3) + " Unable to add forward map from client.wifi.example.net. to 172.31.250.5: timed out",
		ts(base, 4) + " Added new forward map from ok.wifi.example.net. to 172.31.250.6",
		ts(base, 5) + ` Unable to add reverse map from 5.250.31.172.in-addr.arpa. to client.wifi.example.net.: tsig verify failure key "rndc-key" { secret "c2VjcmV0QQ=="; }`,
		ts(base, 6) + " Forward map from x.wifi.example.net. to 172.31.250.7 FAILED: Has an address record but no DHCID, not mine.",
		ts(base, 7) + " key rndc-key secret c2VjcmV0Qg== in an unrelated line",
		ts(base, 8) + " Can't remove reverse map on 7.250.31.172.in-addr.arpa.: REFUSED",
	}
	// One line split across two frames: the helper joins frames into lines.
	all := strings.Join(lines, "\n") + "\n"
	cut := strings.Index(all, "timed out") + 3
	f.logFrames = []string{all[:cut], all[cut:]}
	var logBuf bytes.Buffer
	s := newTestServer(f)
	s.Log = slog.New(slog.NewJSONHandler(&logBuf, nil))
	since := base.Format(time.RFC3339Nano)

	resp := s.Handle(context.Background(), Request{Op: OpDDNSLog, Since: since})

	if !resp.OK || resp.RC != 0 || resp.Truncated || resp.Total != 4 {
		t.Fatalf("resp = %+v, want ok", resp)
	}
	want := []LogLine{
		{Time: ts(base, 3), Line: "Unable to add forward map from client.wifi.example.net. to 172.31.250.5: timed out"},
		{Time: ts(base, 5), Line: `Unable to add reverse map from 5.250.31.172.in-addr.arpa. to client.wifi.example.net.: tsig verify failure key "rndc-key" { secret [REDACTED]; }`},
		{Time: ts(base, 6), Line: "Forward map from x.wifi.example.net. to 172.31.250.7 FAILED: Has an address record but no DHCID, not mine."},
		{Time: ts(base, 8), Line: "Can't remove reverse map on 7.250.31.172.in-addr.arpa.: REFUSED"},
	}
	if fmt.Sprint(resp.Lines) != fmt.Sprint(want) {
		t.Fatalf("lines =\n%q\nwant\n%q", resp.Lines, want)
	}
	all2 := fmt.Sprint(resp)
	for _, leak := range []string{"c2VjcmV0", "DHCPDISCOVER", "starting service", "Added new", "unrelated"} {
		if strings.Contains(all2, leak) {
			t.Errorf("answer holds %q: %s", leak, all2)
		}
	}
	if len(f.logsTS) != 1 || f.logsTS[0] != "1" {
		t.Errorf("logs timestamps param = %v, want [1]", f.logsTS)
	}
	if want := fmt.Sprintf("%d.%09d", base.Unix(), 0); len(f.logsSince) != 1 || f.logsSince[0] != want {
		t.Errorf("logs since = %v, want %s", f.logsSince, want)
	}
	if strings.Contains(logBuf.String(), "map") || !strings.Contains(logBuf.String(), `"op":"ddns-log"`) {
		t.Errorf("helper log: %s", logBuf.String())
	}
}

func TestDDNSLogRejectsBadSince(t *testing.T) {
	now := time.Now().UTC()
	for name, req := range map[string]Request{
		"missing":     {Op: OpDDNSLog},
		"malformed":   {Op: OpDDNSLog, Since: "yesterday"},
		"no zone":     {Op: OpDDNSLog, Since: now.Add(-time.Hour).Format("2006-01-02T15:04:05")},
		"future":      {Op: OpDDNSLog, Since: now.Add(time.Hour).Format(time.RFC3339Nano)},
		"8 days":      {Op: OpDDNSLog, Since: now.Add(-8 * 24 * time.Hour).Format(time.RFC3339Nano)},
		"7 days + 1m": {Op: OpDDNSLog, Since: now.Add(-7*24*time.Hour - time.Minute).Format(time.RFC3339Nano)},
		"with name":   {Op: OpDDNSLog, Since: now.Add(-time.Hour).Format(time.RFC3339Nano), Name: testName},
		"with time":   {Op: OpDDNSLog, Since: now.Add(-time.Hour).Format(time.RFC3339Nano), TimeoutS: 1},
	} {
		f := newFakeEngine(t)
		resp := newTestServer(f).Handle(context.Background(), req)
		if resp.OK || resp.RC != RCNotRun || !strings.HasPrefix(resp.Output, "refused: ") || len(resp.Lines) != 0 {
			t.Errorf("%s: resp = %+v, want refused", name, resp)
		}
		if c := f.callList(); len(c) != 0 {
			t.Errorf("%s: engine called: %v", name, c)
		}
	}
	// Just inside the window is accepted.
	f := newFakeEngine(t)
	if resp := newTestServer(f).Handle(context.Background(), Request{Op: OpDDNSLog,
		Since: now.Add(-7*24*time.Hour + time.Minute).Format(time.RFC3339Nano)}); !resp.OK {
		t.Errorf("7 days - 1m: resp = %+v, want ok", resp)
	}
}

func TestDDNSLogCap200(t *testing.T) {
	f := newFakeEngine(t)
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	var b strings.Builder
	for i := range 250 {
		fmt.Fprintf(&b, "%s Unable to add forward map from h%d.example. to 10.0.0.1: timed out\n", ts(base, i), i)
		fmt.Fprintf(&b, "%s DHCPACK on 10.0.0.%d\n", ts(base, i), i%250)
	}
	f.logs = b.String()
	resp := newTestServer(f).Handle(context.Background(), Request{Op: OpDDNSLog, Since: base.Format(time.RFC3339Nano)})
	// The newest 200 in time order, all 250 counted; the scan completed.
	if !resp.OK || resp.Truncated || resp.Total != 250 || len(resp.Lines) != MaxDDNSLines {
		t.Fatalf("ok=%v truncated=%v total=%d lines=%d, want ok, complete, 250, %d", resp.OK, resp.Truncated, resp.Total, len(resp.Lines), MaxDDNSLines)
	}
	if MaxDDNSLines != 200 {
		t.Fatalf("MaxDDNSLines = %d", MaxDDNSLines)
	}
	for i, l := range resp.Lines {
		if want := fmt.Sprintf("h%d.", i+50); !strings.Contains(l.Line, want) || l.Time != ts(base, i+50) {
			t.Fatalf("line %d = %+v, want %s", i, l, want)
		}
	}
}

// TestDDNSLogNeverQueues: a ddns-log while another request holds the lock
// is refused at once as busy and never reaches Docker.
func TestDDNSLogNeverQueues(t *testing.T) {
	f := newFakeEngine(t)
	s := newTestServer(f)
	release := holdLock(t, s)
	defer release()
	start := time.Now()
	resp := s.Handle(context.Background(), Request{Op: OpDDNSLog, Since: time.Now().Add(-time.Hour).Format(time.RFC3339Nano)})
	if resp.OK || resp.RC != RCNotRun || !strings.HasPrefix(resp.Output, "refused: helper busy") {
		t.Fatalf("resp = %+v, want refused busy", resp)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("refusal took %v, want at once", d)
	}
	if c := f.callList(); len(c) != 0 {
		t.Errorf("engine called: %v", c)
	}
}

// TestDDNSLogScanCap: a scan still running at the cap returns what it found
// so far, truncated, not a failure.
func TestDDNSLogScanCap(t *testing.T) {
	f := newFakeEngine(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	f.logFrames = []string{
		ts(base, 1) + " Unable to add forward map from a. to 10.0.0.1: timed out\n",
		ts(base, 2) + " Unable to add forward map from b. to 10.0.0.2: timed out\n",
		ts(base, 3) + " Unable to add forward map from c. to 10.0.0.3: timed out\n",
	}
	f.logDelay = 400 * time.Millisecond // after each frame
	s := newTestServer(f)
	s.ddnsCap = 200 * time.Millisecond
	start := time.Now()
	resp := s.Handle(context.Background(), Request{Op: OpDDNSLog, Since: base.Format(time.RFC3339Nano)})
	if !resp.OK || !resp.Truncated || resp.Total != 1 || len(resp.Lines) != 1 || !strings.Contains(resp.Lines[0].Line, "from a.") {
		t.Fatalf("resp = %+v, want ok, truncated, the first line only", resp)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v, want about the cap", d)
	}
	if DDNSScanCap != 10*time.Second {
		t.Errorf("DDNSScanCap = %v", DDNSScanCap)
	}
}

// TestDDNSLogHangBeforeStreamFails: a Docker that does not answer before
// the cap is a failure, not an empty partial result.
func TestDDNSLogHangBeforeStreamFails(t *testing.T) {
	f := newFakeEngine(t)
	f.logHang = true
	s := newTestServer(f)
	s.ddnsCap = 200 * time.Millisecond
	resp := s.Handle(context.Background(), Request{Op: OpDDNSLog, Since: time.Now().Add(-time.Hour).Format(time.RFC3339Nano)})
	if resp.OK || resp.Truncated || resp.Total != 0 {
		t.Fatalf("resp = %+v, want a failure", resp)
	}
}

// TestLogLinesRequestError: LogLines wraps a failure before streaming in
// ErrLogRequest.
func TestLogLinesRequestError(t *testing.T) {
	f := newFakeEngine(t)
	f.logHang = true
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := newTestServer(f).Docker.LogLines(ctx, "t", time.Now().Add(-time.Hour), func(string) bool { return true })
	if !errors.Is(err, ErrLogRequest) {
		t.Fatalf("err = %v, want ErrLogRequest", err)
	}
}

func TestDDNSLogLongLineCut(t *testing.T) {
	f := newFakeEngine(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	long := "Unable to add forward map from a. to 10.0.0.1: " + strings.Repeat("x", 3*maxDDNSLine) + " secret c2VjcmV0"
	f.logs = ts(base, 1) + " " + long + "\n" + ts(base, 2) + " Can't remove reverse map on b.: SERVFAIL\n"
	resp := newTestServer(f).Handle(context.Background(), Request{Op: OpDDNSLog, Since: base.Format(time.RFC3339Nano)})
	if !resp.OK || len(resp.Lines) != 2 {
		t.Fatalf("resp = %+v", resp)
	}
	if l := resp.Lines[0].Line; len(l) > maxDDNSLine+len(cutMarker) || !strings.HasSuffix(l, cutMarker) || strings.Contains(l, "c2VjcmV0") {
		t.Errorf("long line: %d bytes, %q...", len(l), l[:40])
	}
}

func TestDDNSLogOverSocket(t *testing.T) {
	f := newFakeEngine(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	f.logs = ts(base, 1) + " Unable to add forward map from a. to 10.0.0.1: secret c2VjcmV0 REFUSED\n"
	sock := serveTest(t, newTestServer(f))
	resp, err := Call(context.Background(), sock, Request{Op: OpDDNSLog, Since: base.Format(time.RFC3339Nano)})
	if err != nil || !resp.OK || len(resp.Lines) != 1 || strings.Contains(resp.Lines[0].Line, "c2VjcmV0") {
		t.Fatalf("resp = %+v, err %v", resp, err)
	}
}

func TestDDNSPatternsFromDhcpd(t *testing.T) {
	// Each failure message dhcpd 4.4.3-P1 logs (see ddnsFailure) matches;
	// its successes and unrelated lines do not.
	for _, l := range []string{
		"Unable to add forward map from a.example. to 10.0.0.1: timed out",
		"Unable to add reverse map from 1.0.0.10.in-addr.arpa. to a.example.: NOTAUTH",
		"Forward map from a.example. to 10.0.0.1 FAILED: DHCID mismatch, belongs to another client.",
		"Can't remove reverse map on 1.0.0.10.in-addr.arpa.: NOTZONE",
		"DDNS: bad zone information, repudiating zone wifi.example.net.",
		"DDNS: Failed to retry after zone failure",
		"Failed to properly update internal lease structure with DDNS",
		"ddns.c(123): ddns_update_lease_ptr failed. Lease for 10.0.0.1 not found.",
		"ddns_update: host.domain name too long",
		"ddns_modify_fwd: Invalid state: 3",
		"find_zone_start: Unable to build name or start resolve: a. no more",
		"find_zone_ns: unable to continue resolve: a. timed out",
		"Unable to perform DDNS update, address family not supported",
		"Unable to set resolver from resolv.conf; startup continuing but DDNS support may be affected: result 1",
		"dns_client_setservers failed: 2.",
	} {
		if !ddnsFailure.MatchString(l) {
			t.Errorf("not matched: %q", l)
		}
	}
	for _, l := range []string{
		"Added new forward map from a.example. to 10.0.0.1",
		"Added reverse map from 1.0.0.10.in-addr.arpa. to a.example.",
		"Removed forward map from a.example. to 10.0.0.1",
		"Removed reverse map on 1.0.0.10.in-addr.arpa.",
		"DHCPREQUEST for 10.0.0.1 from 02:00:00:00:00:01 via eth0",
		"Server starting service.",
		"failover peer p: I move from normal to communications-interrupted: timed out",
	} {
		if ddnsFailure.MatchString(l) {
			t.Errorf("matched: %q", l)
		}
	}
}

func TestFollowLogsSendsFollowAndSince(t *testing.T) {
	f := newFakeEngine(t)
	f.logs = "2026-12-10T10:00:00.000000001Z hello\n"
	since := time.Unix(1700000000, 5)
	var got []string
	err := newTestServer(f).Docker.FollowLogs(context.Background(), "t", since, func(l string) bool { got = append(got, l); return true })
	if err != nil || len(got) != 1 {
		t.Fatalf("err=%v lines=%v", err, got)
	}
	if f.logsFollow[0] != "1" || f.logsSince[0] != "1700000000.000000005" {
		t.Errorf("follow=%v since=%v", f.logsFollow, f.logsSince)
	}
	if err := newTestServer(f).Docker.FollowLogs(context.Background(), "t", time.Time{}, func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if f.logsSince[1] != "" {
		t.Errorf("zero since sent %q", f.logsSince[1])
	}
}

func TestEventsFilterAndDecode(t *testing.T) {
	f := newFakeEngine(t)
	f.containerID = "abc123"
	f.eventsOut = `{"Type":"container","Action":"die","Actor":{"ID":"abc123","Attributes":{"exitCode":"137","name":"t"}},"timeNano":1700000000000000007}` + "\n" +
		`{"Type":"container","Action":"start","Actor":{"ID":"abc123","Attributes":{}},"timeNano":1700000001000000000}` + "\n"
	var got []DockerEvent
	err := newTestServer(f).Docker.Events(context.Background(), "t", time.Unix(1700000000, 1), func(e DockerEvent) bool { got = append(got, e); return true })
	if err != nil || len(got) != 2 {
		t.Fatalf("err=%v got=%v", err, got)
	}
	q := f.eventsQ[0]
	if q.Get("since") != "1700000000.000000001" {
		t.Errorf("since = %q", q.Get("since"))
	}
	var flt map[string][]string
	if err := json.Unmarshal([]byte(q.Get("filters")), &flt); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(flt, map[string][]string{"type": {"container"}, "container": {"t"}, "event": {"start", "die"}}) {
		t.Errorf("filters = %v", flt)
	}
	d := got[0]
	if d.Action != "die" || !d.HasExit || d.ExitCode != 137 || d.ContainerID != "abc123" || d.Time.UnixNano() != 1700000000000000007 {
		t.Errorf("die = %+v", d)
	}
	if got[1].HasExit {
		t.Errorf("start has exit: %+v", got[1])
	}
}

func TestInspectReturnsID(t *testing.T) {
	f := newFakeEngine(t)
	f.containerID = "deadbeef"
	st, err := newTestServer(f).Docker.Inspect(context.Background(), "t")
	if err != nil || st.ID != "deadbeef" {
		t.Fatalf("st=%+v err=%v", st, err)
	}
}

func TestInspectFinished(t *testing.T) {
	f := newFakeEngine(t)
	f.states = []fakeState{{StartedAt: "2026-12-10T10:00:00Z", FinishedAt: "2026-12-10T10:05:00.5Z", ExitCode: 137}}
	st, err := newTestServer(f).Docker.Inspect(context.Background(), "t")
	if err != nil || st.ExitCode != 137 || st.FinishedAt.UnixNano() != time.Date(2026, 12, 10, 10, 5, 0, 5e8, time.UTC).UnixNano() {
		t.Fatalf("st=%+v err=%v", st, err)
	}
	f.states = []fakeState{{FinishedAt: "0001-01-01T00:00:00Z"}}
	if st, _ := newTestServer(f).Docker.Inspect(context.Background(), "t"); !st.FinishedAt.IsZero() {
		t.Errorf("zero FinishedAt = %v", st.FinishedAt)
	}
}
