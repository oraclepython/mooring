package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/events", nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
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
		Changed: []store.DriftChange{{EntityID: "e1", Field: "routers"}}})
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
