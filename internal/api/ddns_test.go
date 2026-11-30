package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// ddnsView is the decoded body of GET /v1/ddns.
type ddnsView struct {
	Since     time.Time             `json:"since"`
	Failures  []helperproto.LogLine `json:"failures"`
	Truncated bool                  `json:"truncated"`
	Total     int                   `json:"total"`
	Partial   bool                  `json:"partial"`
}

func (d *depFixture) ddns(t *testing.T, query string, want int) (ddnsView, string) {
	t.Helper()
	w := d.do("GET", "/v1/ddns"+query, d.authHdr(), "")
	if w.Code != want {
		t.Fatalf("GET /v1/ddns%s: status %d, want %d: %s", query, w.Code, want, w.Body.String())
	}
	var v ddnsView
	if want == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return v, w.Body.String()
}

// at is t plus n nanoseconds as a helper log timestamp.
func at(t time.Time, n time.Duration) string { return t.Add(n).UTC().Format(time.RFC3339Nano) }

func TestDDNSEndpoint(t *testing.T) {
	d := newDepFixture(t)
	// No applied deployment yet: the default since is the start of the
	// helper's 7-day window.
	v, _ := d.ddns(t, "", 200)
	if lo := time.Now().Add(-helperproto.DDNSWindow); v.Since.Before(lo) || v.Since.After(lo.Add(2*time.Minute)) {
		t.Errorf("default since without a deployment = %v", v.Since)
	}
	id, _ := d.deployChange(t, d.tag, "first.example")
	row, err := d.srv.store.DeploymentGet(context.Background(), id)
	if err != nil || row.Status != store.DeploymentApplied {
		t.Fatalf("row %+v, %v", row, err)
	}
	start := row.Started
	d.h.DDNSLines = []helperproto.LogLine{
		{Time: at(start, -time.Second), Line: "Unable to add forward map from old.example. to 10.0.0.1: timed out"},
		{Time: at(start, time.Millisecond), Line: "Unable to add forward map from a.example. to 10.0.0.2: REFUSED"},
		{Time: at(start, 2*time.Millisecond), Line: "Can't remove reverse map on 3.0.0.10.in-addr.arpa.: " + fixtureSecret},
	}
	v, raw := d.ddns(t, "", 200)
	calls := d.h.DDNSCalls()
	if len(calls) != 2 || !calls[1].Equal(start) || !v.Since.Equal(start) {
		t.Fatalf("default since = %v (helper got %v), want the last applied deployment's start %v", v.Since, calls, start)
	}
	if len(v.Failures) != 2 || v.Failures[0].Line != "Unable to add forward map from a.example. to 10.0.0.2: REFUSED" ||
		v.Failures[0].Time != at(start, time.Millisecond) || v.Truncated || v.Total != 2 {
		t.Fatalf("failures %+v", v)
	}
	if strings.Contains(raw, fixtureSecret) || !strings.Contains(v.Failures[1].Line, "[REDACTED]") {
		t.Fatalf("known secret not masked: %s", raw)
	}
	// An explicit since is passed on as is.
	since := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if v, _ = d.ddns(t, "?since="+url.QueryEscape(since.Format(time.RFC3339)), 200); !v.Since.Equal(since) || len(v.Failures) != 3 {
		t.Fatalf("explicit since: %+v", v)
	}
	if c := d.h.DDNSCalls(); !c[len(c)-1].Equal(since) {
		t.Fatalf("helper since %v, want %v", c[len(c)-1], since)
	}
	// Bad since values never reach the helper.
	n := len(d.h.DDNSCalls())
	for _, q := range []string{"yesterday", "2026-11-29T10:00:00", time.Now().Add(time.Hour).Format(time.RFC3339),
		time.Now().Add(-8 * 24 * time.Hour).Format(time.RFC3339)} {
		_, b := d.ddns(t, "?since="+url.QueryEscape(q), 400)
		if problemCode(t, b) != "bad_since" {
			t.Errorf("since %q: %s", q, b)
		}
	}
	if len(d.h.DDNSCalls()) != n {
		t.Error("a bad since reached the helper")
	}
	// Helper failures are named.
	d.h.DDNSErr = &net.OpError{Op: "dial", Net: "unix", Err: errors.New("no such file")}
	if _, b := d.ddns(t, "", 503); problemCode(t, b) != "helper_unavailable" {
		t.Errorf("dial failure: %s", b)
	}
	d.h.DDNSErr = &deploy.HelperError{Op: helperproto.OpDDNSLog, RC: helperproto.RCNotRun, Output: "docker logs: boom secret " + fakeSecretA}
	if _, b := d.ddns(t, "", 502); problemCode(t, b) != "ddns_log_failed" || strings.Contains(b, fakeSecretA) || !strings.Contains(b, "boom") {
		t.Errorf("helper failure: %s", b)
	}
	d.h.DDNSErr = &deploy.HelperError{Op: helperproto.OpDDNSLog, RC: helperproto.RCNotRun, Output: "refused: helper busy: another request runs"}
	if _, b := d.ddns(t, "", 409); problemCode(t, b) != "helper_busy" {
		t.Errorf("busy: %s", b)
	}
	d.h.DDNSErr = nil
	// More than 200 matches: the newest 200 in time order, the total, truncated.
	for i := range helperproto.MaxDDNSLines + 10 {
		d.h.DDNSLines = append(d.h.DDNSLines, helperproto.LogLine{Time: at(start, time.Second+time.Duration(i)), Line: fmt.Sprintf("Unable to add forward map from n%d. to 10.0.0.9: timed out", i)})
	}
	v, _ = d.ddns(t, "", 200)
	if len(v.Failures) != 200 || v.Total != 212 || !v.Truncated || v.Partial ||
		!strings.Contains(v.Failures[0].Line, "n10.") || !strings.Contains(v.Failures[199].Line, "n209.") {
		t.Errorf("newest 200: %d lines, total %d, truncated %v, first %q", len(v.Failures), v.Total, v.Truncated, v.Failures[0].Line)
	}
	d.h.DDNSLines = d.h.DDNSLines[:3]
	// Without a helper.
	d.srv.helper = nil
	if _, b := d.ddns(t, "", 503); problemCode(t, b) != "helper_unavailable" {
		t.Errorf("no helper: %s", b)
	}
}

// oldStarts shows every deployment as started age earlier.
type oldStarts struct {
	store.Store
	age time.Duration
}

func (s oldStarts) DeploymentGet(ctx context.Context, id string) (store.Deployment, error) {
	d, err := s.Store.DeploymentGet(ctx, id)
	d.Started = d.Started.Add(-s.age)
	return d, err
}

func (s oldStarts) DeploymentList(ctx context.Context) ([]store.Deployment, error) {
	l, err := s.Store.DeploymentList(ctx)
	for i := range l {
		l[i].Started = l[i].Started.Add(-s.age)
	}
	return l, err
}

func TestDDNSDefaultSinceClamped(t *testing.T) {
	d := newDepFixture(t)
	d.deployChange(t, d.tag, "first.example")
	d.srv.store = oldStarts{Store: d.srv.store, age: 10 * 24 * time.Hour}
	v, _ := d.ddns(t, "", 200)
	if lo := time.Now().Add(-helperproto.DDNSWindow); v.Since.Before(lo) || v.Since.After(lo.Add(2*time.Minute)) {
		t.Errorf("since %v, want clamped to the 7-day window", v.Since)
	}
}

// deploymentDDNS is the ddns part of GET /v1/deployments/{id}.
func (d *depFixture) deploymentDDNS(t *testing.T, id string) map[string]any {
	t.Helper()
	return d.deploymentDDNSQ(t, id, "?ddns=1")
}

func (d *depFixture) deploymentDDNSQ(t *testing.T, id, query string) map[string]any {
	t.Helper()
	m := body(t, d.do("GET", "/v1/deployments/"+id+query, d.authHdr(), ""), 200)
	out := map[string]any{}
	for k, v := range m {
		if strings.HasPrefix(k, "ddns") {
			out[k] = v
		}
	}
	return out
}

func TestDeploymentDDNSCount(t *testing.T) {
	d := newDepFixture(t)
	id1, tag := d.deployChange(t, d.tag, "first.example")
	id2, tag := d.deployChange(t, tag, "second.example")
	r2, _ := d.srv.store.DeploymentGet(context.Background(), id2)
	// A failed deployment after the latest applied one.
	tag = patchDomainTo(t, d, tag, "third.example")
	d.h.TestResp = helperproto.Response{RC: 1, Output: "bad"}
	if w := d.deploy(tag); w.Code != 422 {
		t.Fatalf("failed deploy: %d %s", w.Code, w.Body.String())
	}
	d.h.TestResp = helperproto.Response{}
	rows, _ := d.srv.store.DeploymentList(context.Background())
	id3 := rows[0].ID
	if rows[0].Status != store.DeploymentFailed {
		t.Fatalf("newest row %+v", rows[0])
	}
	line := "Unable to add forward map from a.example. to 10.0.0.2: timed out"
	d.h.DDNSLines = []helperproto.LogLine{
		{Time: at(r2.Started, -time.Nanosecond), Line: line},
		{Time: at(r2.Started, 0), Line: line},
	}
	// Without ?ddns=1: no helper call and no ddns fields.
	n := len(d.h.DDNSCalls())
	for _, id := range []string{id1, id2, id3} {
		if got := d.deploymentDDNSQ(t, id, ""); len(got) != 0 {
			t.Errorf("%s without ?ddns=1: %v", id, got)
		}
	}
	list := body(t, d.do("GET", "/v1/deployments", d.authHdr(), ""), 200)
	if len(d.h.DDNSCalls()) != n || strings.Contains(fmt.Sprint(list), "ddns") {
		t.Errorf("helper called without ?ddns=1 (%d calls) or list shows ddns: %v", len(d.h.DDNSCalls())-n, list)
	}
	// Only the latest applied deployment is counted: its total since its start.
	if got := fmt.Sprint(d.deploymentDDNS(t, id2)); got != "map[ddns_failures:1]" {
		t.Errorf("latest applied: %s", got)
	}
	if c := d.h.DDNSCalls(); !c[len(c)-1].Equal(r2.Started) {
		t.Errorf("since %v, want %v", c[len(c)-1], r2.Started)
	}
	n = len(d.h.DDNSCalls())
	if got := d.deploymentDDNS(t, id1); got["ddns_failures"] != nil || !strings.Contains(fmt.Sprint(got["ddns_failures_unavailable"]), "superseded") {
		t.Errorf("superseded: %v", got)
	}
	if got := d.deploymentDDNS(t, id3); got["ddns_failures"] != nil || !strings.Contains(fmt.Sprint(got["ddns_failures_unavailable"]), "not applied") {
		t.Errorf("failed: %v", got)
	}
	if len(d.h.DDNSCalls()) != n {
		t.Error("the helper was called for a deployment that is not the latest applied")
	}
	// The total counts every match, beyond the 200 lines the helper keeps.
	for i := range helperproto.MaxDDNSLines + 5 {
		d.h.DDNSLines = append(d.h.DDNSLines, helperproto.LogLine{Time: at(r2.Started, time.Duration(i+1)), Line: line})
	}
	if got := fmt.Sprint(d.deploymentDDNS(t, id2)); got != "map[ddns_failures:206]" {
		t.Errorf("beyond 200: %s", got)
	}
	// Busy helper: 409 helper_busy.
	d.h.DDNSErr = &deploy.HelperError{Op: helperproto.OpDDNSLog, RC: helperproto.RCNotRun, Output: "refused: helper busy: another request runs"}
	if w := d.do("GET", "/v1/deployments/"+id2+"?ddns=1", d.authHdr(), ""); w.Code != 409 || problemCode(t, w.Body.String()) != "helper_busy" {
		t.Errorf("busy: %d %s", w.Code, w.Body.String())
	}
	// Not counted: a helper failure, no helper, a start past the 7 days;
	// each says why, and the deployment is still shown.
	d.h.DDNSErr = errors.New("helper: no answer: EOF")
	if got := d.deploymentDDNS(t, id2); got["ddns_failures"] != nil || !strings.Contains(fmt.Sprint(got["ddns_failures_unavailable"]), "no answer") {
		t.Errorf("helper failure: %v", got)
	}
	d.h.DDNSErr = nil
	st := d.srv.store
	d.srv.store = oldStarts{Store: st, age: 8 * 24 * time.Hour}
	if got := d.deploymentDDNS(t, id2); got["ddns_failures"] != nil || !strings.Contains(fmt.Sprint(got["ddns_failures_unavailable"]), "7 days") {
		t.Errorf("old start: %v", got)
	}
	d.srv.store = st
	d.srv.helper = nil
	if got := d.deploymentDDNS(t, id2); got["ddns_failures"] != nil || !strings.Contains(fmt.Sprint(got["ddns_failures_unavailable"]), "helper") {
		t.Errorf("no helper: %v", got)
	}
}

// TestDDNSWhileDeploying: the one-at-a-time helper is busy with the
// deployment, so GET /v1/ddns is 409 deployment_running and a deployment's
// count says why it is missing; neither queues behind the restart.
func TestDDNSWhileDeploying(t *testing.T) {
	d := newDepFixture(t)
	id1, tag := d.deployChange(t, d.tag, "first.example")
	tag = patchDomainTo(t, d, tag, "second.example")
	started, release := make(chan struct{}, 1), make(chan struct{})
	d.h.Started, d.h.Release = started, release
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- d.deploy(tag) }()
	<-started
	n := len(d.h.DDNSCalls())
	if _, b := d.ddns(t, "", 409); problemCode(t, b) != "deployment_running" {
		t.Errorf("ddns: %s", b)
	}
	if got := d.deploymentDDNS(t, id1); got["ddns_failures"] != nil || !strings.Contains(fmt.Sprint(got["ddns_failures_unavailable"]), "deployment") {
		t.Errorf("deployment view: %v", got)
	}
	if len(d.h.DDNSCalls()) != n {
		t.Error("the helper was called during a deployment")
	}
	close(release)
	if w := <-done; w.Code != 201 {
		t.Fatalf("the deployment: %d %s", w.Code, w.Body.String())
	}
}
