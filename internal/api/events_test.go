package api

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

// eventsServer serves d's server over HTTP with the given write timeout.
func eventsServer(t *testing.T, d *depFixture, wt time.Duration) *httptest.Server {
	t.Helper()
	ts := httptest.NewUnstartedServer(d.srv)
	ts.Config.WriteTimeout = wt
	ts.Start()
	t.Cleanup(ts.Close)
	return ts
}

func openEvents(t *testing.T, ts *httptest.Server, auth string) (*http.Response, *bufio.Scanner, context.CancelFunc) {
	t.Helper()
	return openEventsHdr(t, ts, "Authorization", auth)
}

// openEventsHdr opens the stream with one request header (skipped when value is "").
func openEventsHdr(t *testing.T, ts *httptest.Server, name, value string) (*http.Response, *bufio.Scanner, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/events", nil)
	if value != "" {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); resp.Body.Close() })
	return resp, bufio.NewScanner(resp.Body), cancel
}

// readUntil reads lines until one has prefix, within 3 s.
func readUntil(t *testing.T, sc *bufio.Scanner, prefix string) string {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), prefix) {
				done <- sc.Text()
				return
			}
		}
		done <- ""
	}()
	select {
	case l := <-done:
		if l == "" {
			t.Fatalf("stream ended before %q", prefix)
		}
		return l
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout waiting for %q", prefix)
	}
	return ""
}

func TestEventsStreamDeliversDrift(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ts := eventsServer(t, d, time.Minute)
	resp, sc, _ := openEvents(t, ts, d.authHdr())
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
	}
	readUntil(t, sc, "retry: 3000")
	hub.Publish(events.Event{Name: "drift", Data: map[string]any{"kind": "drift"}})
	readUntil(t, sc, "event: drift")
	if l := readUntil(t, sc, "data: "); !strings.Contains(l, `"kind":"drift"`) {
		t.Errorf("data line %q", l)
	}
}

func TestEventsHeartbeat(t *testing.T) {
	old := eventsHeartbeat
	eventsHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { eventsHeartbeat = old })
	d := newDepFixture(t)
	d.srv.SetHub(events.NewHub())
	ts := eventsServer(t, d, time.Minute)
	_, sc, _ := openEvents(t, ts, d.authHdr())
	readUntil(t, sc, ": heartbeat")
}

func TestEventsUnauthenticated(t *testing.T) {
	d := newDepFixture(t)
	d.srv.SetHub(events.NewHub())
	if w := d.do("GET", "/v1/events", "", ""); w.Code != 401 {
		t.Errorf("status %d", w.Code)
	}
}

func TestEventsNoHub(t *testing.T) {
	d := newDepFixture(t)
	w := d.do("GET", "/v1/events", d.authHdr(), "")
	m := body(t, w, 503)
	if problemCode(t, w.Body.String()) != "events_unavailable" {
		t.Errorf("body %v", m)
	}
}

func TestEventsOutlivesWriteTimeout(t *testing.T) {
	old := eventsHeartbeat
	eventsHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { eventsHeartbeat = old })
	d := newDepFixture(t)
	d.srv.SetHub(events.NewHub())
	ts := eventsServer(t, d, 100*time.Millisecond)
	_, sc, _ := openEvents(t, ts, d.authHdr())
	readUntil(t, sc, ": heartbeat")
	time.Sleep(300 * time.Millisecond)
	readUntil(t, sc, ": heartbeat")
}

func TestEventsEndsOnClientGone(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ts := eventsServer(t, d, time.Minute)
	_, sc, cancel := openEvents(t, ts, d.authHdr())
	readUntil(t, sc, "retry: 3000")
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for hub.Subscribers() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("subscriber still registered after the client left")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDriftCurrent(t *testing.T) {
	d := newDepFixture(t)
	m := body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
	if v, ok := m["current"]; !ok || v != nil {
		t.Fatalf("current %v (present %v), want null", v, ok)
	}
	_, err := d.srv.store.DriftRecord(context.Background(), store.DriftEvent{Kind: store.DriftDrift,
		Changed: []store.DriftChange{{EntityID: "e1", Field: "routers"}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	m = body(t, d.do("GET", "/v1/drift", d.authHdr(), ""), 200)
	c, _ := m["current"].(map[string]any)
	if c == nil || c["kind"] != "drift" || c["id"] == "" {
		t.Fatalf("current %v", m["current"])
	}
	ch, _ := c["changed"].([]any)
	if len(ch) != 1 || ch[0].(map[string]any)["entity_id"] != "e1" || ch[0].(map[string]any)["field"] != "routers" {
		t.Errorf("changed %v", c["changed"])
	}
}

func TestEventsEndsOnHubClose(t *testing.T) {
	d := newDepFixture(t)
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ts := eventsServer(t, d, time.Minute)
	_, sc, _ := openEvents(t, ts, d.authHdr())
	readUntil(t, sc, "retry: 3000")
	hub.Close()
	done := make(chan struct{})
	go func() {
		for sc.Scan() {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream still open after hub close")
	}
}

// sessionEvents serves a hub-backed server with sessions and logs in once.
func sessionEvents(t *testing.T) (*depFixture, *httptest.Server, string) {
	t.Helper()
	d := newDepFixture(t)
	d.srv.SetHub(events.NewHub())
	d.srv.RegisterSession()
	cookie, _ := login(t, d.fixture)
	return d, eventsServer(t, d, time.Minute), cookie
}

func fastHeartbeat(t *testing.T) {
	old := eventsHeartbeat
	eventsHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { eventsHeartbeat = old })
}

// readAll reads every line until EOF, within 3 s.
func readAll(t *testing.T, sc *bufio.Scanner) []string {
	t.Helper()
	done := make(chan []string, 1)
	go func() {
		var out []string
		for sc.Scan() {
			out = append(out, sc.Text())
		}
		done <- out
	}()
	select {
	case l := <-done:
		return l
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not end")
	}
	return nil
}

// checkStub overrides SessionCheck: ok until okUntil calls, an error from errFrom.
type checkStub struct {
	store.Store
	mu                      sync.Mutex
	calls, okUntil, errFrom int
}

func (c *checkStub) SessionCheck(ctx context.Context, plain string, now time.Time, touch bool, idle, max time.Duration) (string, time.Time, bool, error) {
	c.mu.Lock()
	c.calls++
	n := c.calls
	c.mu.Unlock()
	if c.errFrom > 0 && n >= c.errFrom {
		return "", time.Time{}, false, errors.New("store down")
	}
	if c.okUntil > 0 && n > c.okUntil {
		return "", time.Time{}, false, nil
	}
	return c.Store.SessionCheck(ctx, plain, now, touch, idle, max)
}

func TestEventsSessionEndsOnLogout(t *testing.T) {
	d, ts, cookie := sessionEvents(t)
	_, sc, _ := openEventsHdr(t, ts, "Cookie", cookie)
	readUntil(t, sc, "retry: 3000")
	if n := d.srv.streams.count(); n != 1 {
		t.Fatalf("streams %d", n)
	}
	if w := d.do("DELETE", "/v1/session", "", "", "Cookie", cookie, "Origin", testOrigin); w.Code != 204 {
		t.Fatalf("logout %d", w.Code)
	}
	readUntil(t, sc, "event: session-ended")
	if l := readUntil(t, sc, "data: "); l != `data: {"reason":"logout"}` {
		t.Fatalf("data %q", l)
	}
	readAll(t, sc)
}

func TestEventsLogoutLeavesOtherSession(t *testing.T) {
	fastHeartbeat(t)
	d, ts, a := sessionEvents(t)
	b, _ := login(t, d.fixture)
	_, sa, _ := openEventsHdr(t, ts, "Cookie", a)
	_, sb, _ := openEventsHdr(t, ts, "Cookie", b)
	readUntil(t, sa, "retry: 3000")
	readUntil(t, sb, "retry: 3000")
	if w := d.do("DELETE", "/v1/session", "", "", "Cookie", a, "Origin", testOrigin); w.Code != 204 {
		t.Fatalf("logout %d", w.Code)
	}
	readUntil(t, sa, "event: session-ended")
	readUntil(t, sb, ": heartbeat")
}

func TestEventsSessionInvalidAtHeartbeat(t *testing.T) {
	fastHeartbeat(t)
	d, ts, cookie := sessionEvents(t)
	_, sc, _ := openEventsHdr(t, ts, "Cookie", cookie)
	readUntil(t, sc, ": heartbeat")
	if err := d.srv.store.TokenDelete(context.Background(), d.tokID); err != nil {
		t.Fatal(err)
	}
	readUntil(t, sc, "event: session-ended")
	if l := readUntil(t, sc, "data: "); l != `data: {"reason":"invalid"}` {
		t.Fatalf("data %q", l)
	}
	readAll(t, sc)
}

func TestEventsBearerInvalidAtHeartbeat(t *testing.T) {
	fastHeartbeat(t)
	d := newDepFixture(t)
	d.srv.SetHub(events.NewHub())
	ts := eventsServer(t, d, time.Minute)
	_, sc, _ := openEvents(t, ts, d.authHdr())
	readUntil(t, sc, "retry: 3000")
	if err := d.srv.store.TokenDelete(context.Background(), d.tokID); err != nil {
		t.Fatal(err)
	}
	readUntil(t, sc, "event: session-ended")
	if l := readUntil(t, sc, "data: "); l != `data: {"reason":"invalid"}` {
		t.Fatalf("data %q", l)
	}
}

func TestEventsCheckDoesNotTouch(t *testing.T) {
	fastHeartbeat(t)
	d, ts, cookie := sessionEvents(t)
	rec := &touchRecorder{Store: d.srv.store}
	d.srv.store = rec
	_, sc, _ := openEventsHdr(t, ts, "Cookie", cookie)
	readUntil(t, sc, ": heartbeat")
	readUntil(t, sc, ": heartbeat")
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.touches) < 3 || !rec.touches[0] {
		t.Fatalf("touches %v", rec.touches)
	}
	for _, x := range rec.touches[1:] {
		if x {
			t.Fatalf("a stream check touched: %v", rec.touches)
		}
	}
}

func TestEventsRecheckAfterRegister(t *testing.T) {
	d, ts, cookie := sessionEvents(t)
	d.srv.store = &checkStub{Store: d.srv.store, okUntil: 1}
	resp, _, _ := openEventsHdr(t, ts, "Cookie", cookie)
	if resp.StatusCode != 401 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if n := d.srv.streams.count(); n != 0 {
		t.Fatalf("streams %d", n)
	}
}

func TestEventsCheckErrorEndsSilently(t *testing.T) {
	fastHeartbeat(t)
	d, ts, cookie := sessionEvents(t)
	d.srv.store = &checkStub{Store: d.srv.store, errFrom: 3}
	resp, sc, _ := openEventsHdr(t, ts, "Cookie", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	for _, l := range readAll(t, sc) {
		if l == "event: session-ended" {
			t.Fatal("session-ended on a store error")
		}
	}
	ts.Close()
	logs := d.logs.String()
	if !strings.Contains(logs, "event stream: credential check failed") {
		t.Errorf("no log line: %s", logs)
	}
	if strings.Contains(logs, strings.TrimPrefix(cookie, "mooring_session=")) {
		t.Error("logs carry the cookie")
	}
}

func TestEventsSessionStreamDeregisters(t *testing.T) {
	d, ts, cookie := sessionEvents(t)
	_, sc, cancel := openEventsHdr(t, ts, "Cookie", cookie)
	readUntil(t, sc, "retry: 3000")
	if n := d.srv.streams.count(); n != 1 {
		t.Fatalf("streams %d", n)
	}
	cancel()
	deadline := time.Now().Add(3 * time.Second)
	for d.srv.streams.count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("stream still registered after the client left")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// blockedWriter is a client that stops reading: every Write after the
// first (the retry line) blocks until release is closed.
type blockedWriter struct {
	header  http.Header
	release chan struct{}
	blocked chan struct{} // closed when the first Write blocks

	mu     sync.Mutex
	buf    strings.Builder
	writes int
}

func (w *blockedWriter) Header() http.Header              { return w.header }
func (w *blockedWriter) WriteHeader(int)                  {}
func (w *blockedWriter) Flush()                           {}
func (w *blockedWriter) SetWriteDeadline(time.Time) error { return nil }

func (w *blockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	n := w.writes
	w.mu.Unlock()
	if n == 2 {
		close(w.blocked)
	}
	if n >= 2 {
		<-w.release
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *blockedWriter) body() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// TestEventsMissedNotice: a client too slow for a burst of lossy events is
// told once that it missed some, and keeps its stream (leg 21d). The last
// buffered event cannot be encoded, so the notice must not depend on it.
func TestEventsMissedNotice(t *testing.T) {
	for _, tc := range []struct {
		name string
		last any
	}{{"last event written", 1}, {"last event unencodable", make(chan int)}} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDepFixture(t)
			hub := events.NewHub()
			d.srv.SetHub(hub)
			w := &blockedWriter{header: http.Header{}, release: make(chan struct{}), blocked: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			req := httptest.NewRequestWithContext(ctx, "GET", "/v1/events", nil)
			req.Header.Set("Authorization", d.authHdr())
			done := make(chan struct{})
			go func() { defer close(done); d.srv.ServeHTTP(w, req) }()
			release := sync.OnceFunc(func() { close(w.release) })
			defer func() { cancel(); release(); <-done }()
			waitSubscribers(t, hub, 1)
			missable := func(data any) {
				hub.Publish(events.Event{Name: "dhcp-event", Data: data, Lossy: true, Missed: "dhcp-events-missed"})
			}
			missable(0)
			<-w.blocked // the handler holds event 0; the buffer is empty
			for i := 0; i < 191; i++ {
				missable(1)
			}
			missable(tc.last) // the 192nd: from here on lossy events are skipped
			for i := 0; i < 20; i++ {
				missable(1) // skipped
			}
			release()
			const notice = "event: dhcp-events-missed\ndata: {}\n\n"
			waitBody(t, w, notice)
			hub.Publish(events.Event{Name: "deploy-result", Data: 1})
			waitBody(t, w, "event: deploy-result\n")
			body := w.body()
			if n := strings.Count(body, "event: dhcp-events-missed\n"); n != 1 {
				t.Fatalf("%d notices", n)
			}
			if strings.LastIndex(body, "event: dhcp-event\n") > strings.Index(body, notice) {
				t.Fatal("notice before the last dhcp-event")
			}
		})
	}
}

func waitSubscribers(t *testing.T, hub *events.Hub, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for hub.Subscribers() != n {
		if time.Now().After(deadline) {
			t.Fatalf("subscribers %d, want %d", hub.Subscribers(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitBody(t *testing.T, w *blockedWriter, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(w.body(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in stream", want)
		}
		time.Sleep(time.Millisecond)
	}
}
