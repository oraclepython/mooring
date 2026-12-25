package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/store"
)

func TestPrefersAsync(t *testing.T) {
	for _, c := range []struct {
		v    []string
		want bool
	}{
		{[]string{"respond-async"}, true},
		{[]string{"RESPOND-ASYNC"}, true},
		{[]string{"wait=5, respond-async"}, true},
		{[]string{"wait=5", "respond-async"}, true},
		{nil, false},
		{[]string{""}, false},
		{[]string{"respond-async-x"}, false},
	} {
		r := httptest.NewRequest("POST", "/", nil)
		for _, v := range c.v {
			r.Header.Add("Prefer", v)
		}
		if got := prefersAsync(r); got != c.want {
			t.Errorf("%q: %v, want %v", c.v, got, c.want)
		}
	}
}

// opEvents collects the hub's events in the background.
type opEvents struct{ ch chan events.Event }

func collectEvents(t *testing.T, d *depFixture) *opEvents {
	t.Helper()
	hub := events.NewHub()
	d.srv.SetHub(hub)
	ch, cancel := hub.Subscribe()
	t.Cleanup(cancel)
	out := make(chan events.Event, 512)
	go func() {
		for e := range ch {
			out <- e
		}
	}()
	return &opEvents{ch: out}
}

// until returns the deploy-step ("step state") labels, then the deploy-result
// data, up to the first deploy-result.
func (o *opEvents) until(t *testing.T) (steps []string, result map[string]any) {
	t.Helper()
	for {
		select {
		case e := <-o.ch:
			switch e.Name {
			case "deploy-step":
				m := e.Data.(map[string]any)
				steps = append(steps, m["step"].(string)+" "+m["state"].(string))
			case "deploy-result":
				b, _ := json.Marshal(e.Data)
				_ = json.Unmarshal(b, &result)
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no deploy-result; steps %v", steps)
		}
	}
}

func (d *depFixture) deployAsync(tag string) *httptest.ResponseRecorder {
	return d.do("POST", "/v1/deployments", d.authHdr(), "", "If-Match", tag, "Prefer", "respond-async")
}

func TestDeployAsyncApplied(t *testing.T) {
	d := newDepFixture(t)
	ev := collectEvents(t, d)
	w := d.deployAsync(d.tag)
	m := body(t, w, 202)
	id, _ := m["id"].(string)
	if id == "" || m["status"] != "running" || w.Header().Get("Location") != "/v1/deployments/"+id ||
		w.Header().Get("Preference-Applied") != "respond-async" || w.Header().Get("ETag") != "" {
		t.Fatalf("202: %v %v", m, w.Header())
	}
	steps, res := ev.until(t)
	want := []string{"test start", "test ok", "backup start", "backup ok", "install start", "install ok",
		"restart start", "restart ok", "wait-ready start", "wait-ready ok", "record start", "record ok"}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps %v, want %v", steps, want)
	}
	if res["id"] != id || res["kind"] != "deployment" || res["status"] != "applied" || res["http_status"] != float64(201) ||
		res["body"].(map[string]any)["status"] != "applied" {
		t.Fatalf("result %v", res)
	}
	g := body(t, d.do("GET", "/v1/deployments/"+id, d.authHdr(), ""), 200)
	if got := g["steps"].([]any); len(got) != len(want) {
		t.Errorf("GET steps %v", got)
	}
	if g["result"].(map[string]any)["http_status"] != float64(201) {
		t.Errorf("GET result %v", g["result"])
	}
}

func TestDeployAsyncResultEqualsBlocking(t *testing.T) {
	for name, setup := range map[string]func(d *depFixture){
		"applied":     func(*depFixture) {},
		"test failed": func(d *depFixture) { d.h.TestResp.RC, d.h.TestResp.Output = 1, "line 3: bad\n" },
		"restored":    func(d *depFixture) { d.h.WaitErrs = []error{errors.New("dhcpd exited")} },
	} {
		t.Run(name, func(t *testing.T) {
			b := newDepFixture(t)
			setup(b)
			bw := b.deploy(b.tag)
			a := newDepFixture(t)
			setup(a)
			ev := collectEvents(t, a)
			body(t, a.deployAsync(a.tag), 202)
			_, res := ev.until(t)
			if int(res["http_status"].(float64)) != bw.Code {
				t.Fatalf("async %v, blocking %d", res["http_status"], bw.Code)
			}
			var bb map[string]any
			_ = json.Unmarshal(bw.Body.Bytes(), &bb)
			ab := res["body"].(map[string]any)
			if bw.Code == 201 {
				if ab["status"] != bb["status"] {
					t.Errorf("status %v vs %v", ab["status"], bb["status"])
				}
				return
			}
			if problemCode(t, bw.Body.String()) != ab["errors"].([]any)[0].(map[string]any)["code"] {
				t.Errorf("codes differ: %v vs %s", ab["errors"], bw.Body.String())
			}
		})
	}
}

func TestDeployAsyncRefusalSync(t *testing.T) {
	d := newDepFixture(t)
	w := d.do("POST", "/v1/deployments", d.authHdr(), "", "If-Match", `"nope"`, "Prefer", "respond-async")
	if w.Code != 412 {
		t.Fatalf("if-match: %d %s", w.Code, w.Body.String())
	}
	if len(d.srv.ops.list) != 0 {
		t.Errorf("operation kept")
	}
}

func TestDeployAsyncEmptyDraft(t *testing.T) {
	d := newDepFixture(t)
	_, tag := d.deployChange(t, d.tag, "x.example")
	w := d.deployAsync(tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "empty_draft" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if n := len(d.srv.ops.list); n != 0 {
		t.Errorf("%d operations kept", n)
	}
}

func TestDeployAsyncOneAtATime(t *testing.T) {
	d := newDepFixture(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.RestartStarted, d.h.RestartRelease = started, release
	ev := collectEvents(t, d)
	body(t, d.deployAsync(d.tag), 202)
	<-started
	w := d.deployAsync(d.tag)
	if w.Code != 409 || problemCode(t, w.Body.String()) != "deployment_running" {
		t.Errorf("second: %d %s", w.Code, w.Body.String())
	}
	close(release)
	if _, res := ev.until(t); res["http_status"] != float64(201) {
		t.Errorf("result %v", res)
	}
}

func TestRestoreAsync(t *testing.T) {
	d := newDepFixture(t)
	id1, tag1 := d.deployChange(t, d.tag, "first.example")
	_, tag2 := d.deployChange(t, tag1, "second.example")
	ev := collectEvents(t, d)
	w := d.do("POST", "/v1/deployments/"+id1+"/restore", d.authHdr(), "", "If-Match", tag2, "Prefer", "respond-async")
	m := body(t, w, 202)
	if w.Header().Get("Location") != "/v1/deployments/"+m["id"].(string) {
		t.Errorf("headers %v", w.Header())
	}
	_, res := ev.until(t)
	if res["http_status"] != float64(201) || res["body"].(map[string]any)["status"] != "applied" {
		t.Fatalf("result %v", res)
	}
}

func TestRestartAsync(t *testing.T) {
	d := newDepFixture(t)
	ev := collectEvents(t, d)
	w := d.do("POST", "/v1/dhcpd/restart", d.authHdr(), "", "Prefer", "respond-async")
	m := body(t, w, 202)
	id, _ := m["id"].(string)
	if id == "" || m["kind"] != "restart" || m["status"] != "running" ||
		w.Header().Get("Location") != "/v1/dhcpd/restarts/"+id || w.Header().Get("Preference-Applied") != "respond-async" {
		t.Fatalf("202 %v %v", m, w.Header())
	}
	steps, res := ev.until(t)
	if !slices.Contains(steps, "restart ok") || !slices.Contains(steps, "wait-ready ok") {
		t.Errorf("steps %v", steps)
	}
	if res["kind"] != "restart" || res["http_status"] != float64(200) || res["body"].(map[string]any)["result"] != "loaded" {
		t.Fatalf("result %v", res)
	}
	g := body(t, d.do("GET", "/v1/dhcpd/restarts/"+id, d.authHdr(), ""), 200)
	if g["status"] != "loaded" || g["kind"] != "restart" || len(g["steps"].([]any)) < 4 || g["finished"] == nil {
		t.Errorf("GET %v", g)
	}
	if w := d.do("GET", "/v1/dhcpd/restarts/nope", d.authHdr(), ""); w.Code != 404 || !strings.Contains(w.Body.String(), "not_found") {
		t.Errorf("unknown: %d %s", w.Code, w.Body.String())
	}
}

func TestFirstAck(t *testing.T) {
	d := newDepFixture(t)
	ev := collectEvents(t, d)
	m := body(t, d.deployAsync(d.tag), 202)
	id := m["id"].(string)
	ev.until(t)
	op := d.srv.ops.get(id)
	op.mu.Lock()
	at := op.restartAt
	op.mu.Unlock()
	d.srv.FirstAckEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck, Time: at.Add(-time.Second)})
	if op.hasStep("first-ack", "ok") {
		t.Fatal("an ACK before the restart counted")
	}
	d.srv.FirstAckEvent(dhcpevent.Event{Type: "dhcpoffer", Time: at.Add(time.Second)})
	if op.hasStep("first-ack", "ok") {
		t.Fatal("a non-ACK counted")
	}
	d.srv.FirstAckEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck, Time: at.Add(time.Second)})
	if !op.hasStep("first-ack", "ok") {
		t.Fatal("first ACK not recorded")
	}
	for got := false; !got; {
		select {
		case e := <-ev.ch:
			if e.Name == "deploy-step" {
				if e.Data.(map[string]any)["step"] != "first-ack" {
					t.Errorf("event %v", e)
				}
				got = true
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no deploy-step for first-ack")
		}
	}
	d.srv.FirstAckEvent(dhcpevent.Event{Type: dhcpevent.DHCPAck, Time: at.Add(2 * time.Second)})
	if _, steps, _, _ := op.snapshot(); steps[len(steps)-1].Step != "first-ack" || countStep(steps, "first-ack") != 1 {
		t.Errorf("steps %v", steps)
	}
}

func countStep(steps []opStep, s string) (n int) {
	for _, st := range steps {
		if st.Step == s {
			n++
		}
	}
	return
}

func TestDeployBlockingUnchanged(t *testing.T) {
	d := newDepFixture(t)
	w := d.deploy(d.tag)
	m := body(t, w, 201)
	if _, ok := m["steps"]; ok || m["status"] != "applied" || w.Header().Get("Preference-Applied") != "" {
		t.Errorf("body %v", m)
	}
}

// A panic in the background tail still ends the console with a 500 deploy-result.
func TestAsyncTailPanicStillPublishesResult(t *testing.T) {
	d := newDepFixture(t)
	ev := collectEvents(t, d)
	dp, err := d.srv.deployer()
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/v1/deployments", nil)
	d.srv.startAsyncDeploy(w, r, dp, func(ctx context.Context) (*draft.Run, error) {
		return d.srv.pipeline.BeginDeploy(ctx, d.tag, dp)
	}, func(http.ResponseWriter, *http.Request, store.Deployment, error) { panic("secret-value") })
	_, res := ev.until(t)
	if res["http_status"] != float64(500) || res["status"] == "applied" {
		t.Fatalf("result %v", res)
	}
	b, _ := json.Marshal(res["body"])
	if !strings.Contains(string(b), "internal_error") || strings.Contains(string(b), "secret-value") {
		t.Fatalf("body %s", b)
	}
}

// panicOnUse is a helper error that panics when read, inside Install.
type panicOnUse struct{}

func (panicOnUse) Error() string { panic("helper exploded") }

// panickedDeploy runs an async deployment that panics and returns its id,
// the deploy-result and the log.
func panickedDeploy(t *testing.T, d *depFixture) (id string, res map[string]any, log string) {
	t.Helper()
	var logs bytes.Buffer
	d.srv.log = slog.New(slog.NewJSONHandler(&logs, nil))
	ev := collectEvents(t, d)
	id, _ = body(t, d.deployAsync(d.tag), 202)["id"].(string)
	_, res = ev.until(t)
	b, _ := json.Marshal(res["body"])
	if res["http_status"] != float64(500) || strings.Contains(string(b)+logs.String(), "helper exploded") {
		t.Fatalf("result %v, log %s", res, logs.String())
	}
	return id, res, logs.String()
}

// A deployment that panicked reports the status its row was stored with.
func TestDeployAsyncPanicReportsStoredStatus(t *testing.T) {
	for _, c := range []struct {
		name, want string
		arm        func(*depFixture)
	}{
		{"after the rename", "interrupted", func(d *depFixture) {
			// dhcpd does not run on the new file, so the question stays.
			d.h.RestartErrs, d.h.WaitErrs = []error{panicOnUse{}}, []error{errors.New("down")}
		}},
		{"before the file was touched", "failed", func(d *depFixture) { d.h.TestErr = panicOnUse{} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDepFixture(t)
			c.arm(d)
			id, res, _ := panickedDeploy(t, d)
			if res["status"] != c.want {
				t.Errorf("result status %v, want %s", res["status"], c.want)
			}
			g := body(t, d.do("GET", "/v1/deployments/"+id, d.authHdr(), ""), 200)
			if g["status"] != c.want || g["result"].(map[string]any)["http_status"] != float64(500) {
				t.Errorf("GET %v", g)
			}
		})
	}
}

// noReadBack is a store whose deployments cannot be read.
type noReadBack struct{ store.Store }

func (noReadBack) DeploymentGet(context.Context, string) (store.Deployment, error) {
	return store.Deployment{}, errors.New("disk gone")
}

func TestDeployAsyncPanicRowNotReadBack(t *testing.T) {
	d := newDepFixture(t)
	d.h.TestErr = panicOnUse{}
	d.srv.store = noReadBack{d.srv.store}
	_, res, log := panickedDeploy(t, d)
	if res["status"] != "failed" {
		t.Errorf("result status %v", res["status"])
	}
	if strings.Count(log, `"WARN"`) != 1 || !strings.Contains(log, "deployment row not read back") ||
		!strings.Contains(log, `"err_type"`) {
		t.Errorf("log %s", log)
	}
}
