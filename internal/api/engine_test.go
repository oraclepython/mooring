package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
)

// fakeLister gives its answers in order, then the last one again.
type fakeLister struct {
	answers [][]durable.OpenWorkflow
	err     error
	calls   int
}

func (e *fakeLister) Open() ([]durable.OpenWorkflow, error) {
	e.calls++
	if e.err != nil || len(e.answers) == 0 {
		return nil, e.err
	}
	return e.answers[min(e.calls, len(e.answers))-1], nil
}

// leftFx is a server whose time stands still, with a fake engine.
type leftFx struct {
	*csFx
	now time.Time
}

func newLeftFx(t *testing.T) *leftFx {
	t.Helper()
	f := &leftFx{csFx: newCSFx(t), now: time.Now().UTC().Truncate(time.Millisecond)}
	f.srv.nowFn = func() time.Time { return f.now }
	f.srv.started = f.now.Add(-time.Hour)
	return f
}

// add stores the operation id, created and finished that long ago; a zero
// finished is none.
func (f *leftFx) add(t *testing.T, id, status string, created, finished time.Duration) {
	t.Helper()
	op := store.Operation{ID: id, Kind: store.OperationChangeSet, Status: status, CreatedAt: f.now.Add(-created)}
	if finished != 0 {
		at := f.now.Add(-finished)
		op.FinishedAt = &at
	}
	if _, err := f.st.CommitOperation(context.Background(), time.Time{}, f.draftNow(t).HeadID, store.Revision{}, nil, op); err != nil {
		t.Fatal(err)
	}
}

func (f *leftFx) workflow(id string, age time.Duration) durable.OpenWorkflow {
	op, _, _ := strings.Cut(id, ".")
	return durable.OpenWorkflow{ID: id, Operation: op, Kind: durable.KindChangeSet, Status: "PENDING", Started: f.now.Add(-age)}
}

type leftAnswer struct {
	Checked  time.Time        `json:"checked"`
	Open     []map[string]any `json:"open"`
	Problems []map[string]any `json:"problems"`
	Totals   [2]int
	raw      string
}

func (f *leftFx) get(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	w := f.do("GET", "/v1/engine", f.authHdr(), "")
	if w.Code == 200 {
		matchesSpec(t, w, "/v1/engine", "get")
		return w
	}
	// A problem: matchesSpec knows only application/json.
	doc := answerDoc(t)
	cur := any(doc)
	for _, k := range []string{"paths", "/v1/engine", "get", "responses", strconv.Itoa(w.Code), "content", "application/problem+json", "schema"} {
		m, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("no schema for /v1/engine %d", w.Code)
		}
		cur = m[k]
	}
	for _, msg := range checkSchema(doc, cur, decodeNumbers(t, w.Body.String()), "/v1/engine") {
		t.Error(msg)
	}
	return w
}

func (f *leftFx) read(t *testing.T) leftAnswer {
	t.Helper()
	w := f.get(t)
	body(t, w, 200)
	var a leftAnswer
	var totals struct {
		Open     int `json:"open_total"`
		Problems int `json:"problems_total"`
	}
	if err := errors.Join(json.Unmarshal(w.Body.Bytes(), &a), json.Unmarshal(w.Body.Bytes(), &totals)); err != nil {
		t.Fatal(err)
	}
	a.Totals, a.raw = [2]int{totals.Open, totals.Problems}, w.Body.String()
	return a
}

// found is the problems as "code operation workflow".
func (a leftAnswer) found() []string {
	out := []string{}
	for _, p := range a.Problems {
		w, _ := p["workflow"].(string)
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %s %s", p["code"], p["operation"], w)))
	}
	return out
}

func TestEngineProblems(t *testing.T) {
	f := newLeftFx(t)
	const (
		long  = time.Hour
		over  = time.Minute + time.Millisecond
		under = time.Minute
	)
	wf := func(id string, age time.Duration, change ...func(*durable.OpenWorkflow)) durable.OpenWorkflow {
		w := f.workflow(id, age)
		for _, c := range change {
			c(&w)
		}
		return w
	}
	other := func(w *durable.OpenWorkflow) { w.OtherVersion = true }
	unfollowed := func(w *durable.OpenWorkflow) { w.NotFollowed = true }
	suspended := func(w *durable.OpenWorkflow) { w.Status = "SUSPENDED" }
	usedUp := func(w *durable.OpenWorkflow) { w.Status = "MAX_RECOVERY_ATTEMPTS_EXCEEDED" }
	type op struct {
		id, status        string
		created, finished time.Duration
	}
	running := func(age time.Duration) op { return op{"a", store.OperationRunning, age, 0} }
	for _, c := range []struct {
		name  string
		up    time.Duration // since the server's start; 0: an hour
		ops   []op
		open  []durable.OpenWorkflow
		want  []string
		since time.Duration // of the one problem
		ends  bool          // the workflow is about to end: not listed as open
	}{
		{name: "nothing"},
		{name: "running and open", ops: []op{running(long)}, open: []durable.OpenWorkflow{wf("a", long)}},
		{name: "other version", up: time.Millisecond, open: []durable.OpenWorkflow{wf("a", time.Second, other, unfollowed, suspended)},
			want: []string{"other_version a a"}, since: time.Second},
		{name: "not followed", up: time.Millisecond, open: []durable.OpenWorkflow{wf("a", time.Second, unfollowed, suspended)},
			want: []string{"not_followed_kind a a"}, since: time.Second},
		{name: "suspended", up: time.Millisecond, ops: []op{running(long)}, open: []durable.OpenWorkflow{wf("a", time.Second, suspended)},
			want: []string{"suspended a a"}, since: time.Second},
		{name: "recovery used up", up: time.Millisecond, open: []durable.OpenWorkflow{wf("a", time.Second, usedUp)},
			want: []string{"recovery_used_up a a"}, since: time.Second},

		{name: "gone", open: []durable.OpenWorkflow{wf("a", over)}, want: []string{"operation_gone a a"}, since: over},
		{name: "gone, young", open: []durable.OpenWorkflow{wf("a", under)}},
		{name: "gone, just started", up: under, open: []durable.OpenWorkflow{wf("a", long)}},
		{name: "gone, started", up: over, open: []durable.OpenWorkflow{wf("a", long)}, want: []string{"operation_gone a a"}, since: long},

		{name: "ended", ops: []op{{"a", store.OperationDone, long, over}}, open: []durable.OpenWorkflow{wf("a", long)},
			want: []string{"operation_ended a a"}, since: over},
		{name: "failed, young end", ops: []op{{"a", store.OperationFailed, long, under}}, open: []durable.OpenWorkflow{wf("a", long)}, ends: true},
		{name: "cancelled, just started", up: under, ops: []op{{"a", store.OperationCancelled, long, long}}, open: []durable.OpenWorkflow{wf("a", long)}, ends: true},
		{name: "ended, started", up: over, ops: []op{{"a", store.OperationDone, long, long}}, open: []durable.OpenWorkflow{wf("a", long)},
			want: []string{"operation_ended a a"}, since: long},
		{name: "ended without a time", ops: []op{{"a", store.OperationDone, long, 0}}, open: []durable.OpenWorkflow{wf("a", over)},
			want: []string{"operation_ended a a"}, since: over},
		{name: "ended without a time, young", ops: []op{{"a", store.OperationDone, long, 0}}, open: []durable.OpenWorkflow{wf("a", under)}, ends: true},

		{name: "no workflow", ops: []op{running(over)}, want: []string{"no_workflow a"}, since: over},
		{name: "no workflow, young", ops: []op{running(under)}},
		{name: "no workflow, just started", up: under, ops: []op{running(long)}},
		{name: "no workflow, started", up: over, ops: []op{running(long)}, want: []string{"no_workflow a"}, since: long},

		{name: "needs attention", ops: []op{{"a", store.OperationNeedsAttention, long, 0}}, open: []durable.OpenWorkflow{wf("a", long)}, ends: true},
		{name: "needs attention, suspended", ops: []op{{"a", store.OperationNeedsAttention, long, 0}}, open: []durable.OpenWorkflow{wf("a", long, suspended)},
			want: []string{"suspended a a"}, since: long},
		{name: "needs attention, nothing open", ops: []op{{"a", store.OperationNeedsAttention, long, 0}}},
		{name: "taken up again", ops: []op{running(long)}, open: []durable.OpenWorkflow{wf("a.2", long)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := f.st.DB().Exec("DELETE FROM operations"); err != nil {
				t.Fatal(err)
			}
			for _, o := range c.ops {
				f.add(t, o.id, o.status, o.created, o.finished)
			}
			// The store gives an end to every row; older ones have none.
			if _, err := f.st.DB().Exec("UPDATE operations SET finished_at = NULL WHERE finished_at = created_at"); err != nil {
				t.Fatal(err)
			}
			f.srv.started = f.now.Add(-time.Hour)
			if c.up != 0 {
				f.srv.started = f.now.Add(-c.up)
			}
			f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{c.open}})
			a := f.read(t)
			if got := a.found(); !slices.Equal(got, c.want) && len(got)+len(c.want) > 0 {
				t.Fatalf("problems %v, want %v: %s", got, c.want, a.raw)
			}
			listed := len(c.open)
			if c.ends {
				listed = 0
			}
			if len(a.Open) != listed || a.Totals != [2]int{listed, len(c.want)} {
				t.Errorf("totals %v", a.Totals)
			}
			if len(c.want) == 1 {
				if got, want := a.Problems[0]["since"], f.now.Add(-c.since).Format(time.RFC3339Nano); got != want {
					t.Errorf("since %v, want %s", got, want)
				}
			}
		})
	}
}

func TestEngineAnswer(t *testing.T) {
	f := newLeftFx(t)
	f.add(t, "a", store.OperationRunning, time.Hour, 0)
	f.add(t, "b", store.OperationRunning, 2*time.Hour, 0)
	var open []durable.OpenWorkflow
	for i, k := range []string{"operation", durable.KindHostDNS, durable.KindChangeSet, durable.KindDeployment, "new-kind"} {
		w := f.workflow(fmt.Sprintf("w%d", i), time.Hour)
		w.Kind, w.Status = k, []string{"PENDING", "ENQUEUED", "DELAYED", "SUSPENDED", "MAX_RECOVERY_ATTEMPTS_EXCEEDED"}[i]
		open = append(open, w)
	}
	open = append(open, f.workflow("a.2", time.Second))
	f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{open}})
	a := f.read(t)
	if !a.Checked.Equal(f.now) {
		t.Errorf("checked %v", a.Checked)
	}
	var got []string
	for _, w := range a.Open {
		got = append(got, fmt.Sprint(w["id"], " ", w["operation"], " ", w["kind"], " ", w["status"], " ", w["operation_known"]))
	}
	want := []string{"w0 w0 batch pending false", "w1 w1 dns-records enqueued false", "w2 w2 change-set delayed false",
		"w3 w3 deployment suspended false", "w4 w4 other recovery_used_up false", "a.2 a change-set pending true"}
	if !slices.Equal(got, want) {
		t.Errorf("open %q", got)
	}
	if got := a.Open[5]["started"]; got != f.now.Add(-time.Second).Format(time.RFC3339Nano) {
		t.Errorf("started %v", got)
	}
	messages := map[string]string{}
	for _, p := range a.Problems {
		messages[p["code"].(string)] = p["message"].(string)
	}
	p := a.Problems[len(a.Problems)-1]
	if p["code"] != "no_workflow" || p["operation"] != "b" || p["operation_known"] != true || p["kind"] != "change-set" {
		t.Errorf("no_workflow: %v", p)
	}
	if _, ok := p["workflow"]; ok {
		t.Errorf("no_workflow has a workflow: %v", p)
	}
	if _, ok := p["status"]; ok {
		t.Errorf("no_workflow has a status: %v", p)
	}
	if p := a.Problems[0]; p["workflow"] != "w0" || p["kind"] != "batch" || p["status"] != "pending" || p["operation_known"] != false {
		t.Errorf("first: %v", p)
	}
	if messages["operation_gone"] != "DBOS still has this work open, but Mooring has no operation for it." ||
		messages["suspended"] != "DBOS has suspended this work; it does not go on by itself." ||
		messages["recovery_used_up"] != "DBOS tried to take this work up again too often and has given up." ||
		messages["no_workflow"] != "The operation is still running, but nothing in DBOS follows it." {
		t.Errorf("messages %q", messages)
	}
	f.add(t, "c", store.OperationDone, time.Hour, time.Hour)
	other, unfollowed, ended := f.workflow("x", 0), f.workflow("y", 0), f.workflow("c", 0)
	other.OtherVersion, unfollowed.NotFollowed, ended.Started = true, true, f.now.Add(-time.Hour)
	f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{{other, unfollowed, ended}}})
	for _, p := range f.read(t).Problems {
		messages[p["code"].(string)] = p["message"].(string)
	}
	if messages["other_version"] != "This work belongs to another version of Mooring, so this one will not run it." ||
		messages["not_followed_kind"] != "Nothing in this Mooring takes care of this kind of work." ||
		messages["operation_ended"] != "DBOS still has this work open, but the operation has ended." {
		t.Errorf("messages %q", messages)
	}
}

func TestEngineEmptyLists(t *testing.T) {
	f := newLeftFx(t)
	f.srv.SetEngine(&fakeLister{})
	if a := f.read(t); !strings.Contains(a.raw, `"open":[]`) || !strings.Contains(a.raw, `"problems":[]`) {
		t.Errorf("%s", a.raw)
	}
}

func TestEngineSecondLook(t *testing.T) {
	f := newLeftFx(t)
	a, b := f.workflow("a", time.Hour), f.workflow("b", time.Hour)
	stuck := a
	stuck.Status = "SUSPENDED"
	for _, c := range []struct {
		name    string
		answers [][]durable.OpenWorkflow
		want    []string
		calls   int
		open    int
	}{
		{"gone at once", [][]durable.OpenWorkflow{{a}, {}}, []string{}, 2, 0},
		{"only in the second", [][]durable.OpenWorkflow{{a}, {a, b}}, []string{"operation_gone a a"}, 2, 2},
		{"another problem", [][]durable.OpenWorkflow{{a}, {stuck}}, []string{}, 2, 1},
		{"another one", [][]durable.OpenWorkflow{{a}, {b}}, []string{}, 2, 1},
		{"clean", [][]durable.OpenWorkflow{{}, {a}}, []string{}, 1, 0},
	} {
		e := &fakeLister{answers: c.answers}
		f.srv.SetEngine(e)
		got := f.read(t)
		if !slices.Equal(got.found(), c.want) || e.calls != c.calls || len(got.Open) != c.open {
			t.Errorf("%s: %v, %d calls, %d open", c.name, got.found(), e.calls, len(got.Open))
		}
	}
}

func TestEngineManyAreCut(t *testing.T) {
	f := newLeftFx(t)
	var open []durable.OpenWorkflow
	for i := range 101 {
		open = append(open, f.workflow(fmt.Sprintf("w%03d", i), time.Hour))
	}
	f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{open}})
	a := f.read(t)
	if len(a.Open) != 100 || len(a.Problems) != 100 || a.Totals != [2]int{101, 101} || a.Open[0]["id"] != "w000" {
		t.Errorf("%d open, %d problems, totals %v", len(a.Open), len(a.Problems), a.Totals)
	}
}

func TestEngineUnavailable(t *testing.T) {
	f := newLeftFx(t)
	var log bytes.Buffer
	f.srv.log = slog.New(slog.NewJSONHandler(&log, nil))
	check := func(name string) {
		t.Helper()
		w := f.get(t)
		m := body(t, w, 503)
		want := `[map[code:engine_unavailable message:DBOS could not be read, so it is not known whether anything is left over path:]]`
		if got := fmt.Sprint(m["errors"]); got != want {
			t.Errorf("%s: %s", name, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "s3cret") {
			t.Errorf("%s: the answer has the error's text", name)
		}
	}
	f.srv.SetEngine(nil)
	check("no engine")
	log.Reset()
	f.srv.SetEngine(&fakeLister{err: errors.New("s3cret")})
	check("error")
	if l := log.String(); !strings.Contains(l, `"level":"ERROR"`) || !strings.Contains(l, `"err_type":"*errors.errorString"`) || strings.Contains(l, "s3cret") {
		t.Errorf("log %s", l)
	}
	log.Reset()
	f.srv.CheckEngine(context.Background())
	if l := log.String(); !strings.Contains(l, `"err_type"`) || strings.Contains(l, "s3cret") {
		t.Errorf("check's log %s", l)
	}
	if _, ok, err := f.st.NotificationLatest(context.Background(), "engine-leftovers"); ok || err != nil {
		t.Errorf("notification %v %v", ok, err)
	}
}

// noGet is a store that cannot read one operation.
type noGet struct{ store.Store }

func (noGet) OperationGet(context.Context, string) (store.Operation, error) {
	return store.Operation{}, errors.New("s3cret")
}

func TestEngineStoreFails(t *testing.T) {
	f := newLeftFx(t)
	f.srv.store = noGet{f.srv.store}
	f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{{f.workflow("a", time.Hour)}}})
	if w := f.get(t); w.Code != 500 || strings.Contains(w.Body.String(), "s3cret") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestEngineNeedsToken(t *testing.T) {
	f := newLeftFx(t)
	f.srv.SetEngine(&fakeLister{})
	if w := f.do("GET", "/v1/engine", "", ""); w.Code != 401 {
		t.Errorf("%d", w.Code)
	}
}

func TestEngineRealRunner(t *testing.T) {
	f := newCSFx(t)
	f.restart(t) // the run never starts
	id := f.begin(t, csOps)
	e := &leftFx{csFx: f}
	a := e.read(t)
	if len(a.Open) != 1 || a.Open[0]["id"] != id || a.Open[0]["kind"] != "change-set" || a.Open[0]["operation_known"] != true || len(a.Problems) != 0 {
		t.Fatalf("while it runs: %s", a.raw)
	}
	f.open()
	f.ended(t, id)
	if a := e.read(t); len(a.Open) != 0 || len(a.Problems) != 0 {
		t.Errorf("after its end: %s", a.raw)
	}
}

func TestCheckEngine(t *testing.T) {
	f := newLeftFx(t)
	latest := func() (store.Notification, bool) {
		n, ok, err := f.st.NotificationLatest(context.Background(), "engine-leftovers")
		if err != nil {
			t.Fatal(err)
		}
		return n, ok
	}
	check := func(open ...durable.OpenWorkflow) {
		f.srv.SetEngine(&fakeLister{answers: [][]durable.OpenWorkflow{open}})
		f.srv.CheckEngine(context.Background())
	}
	check()
	if _, ok := latest(); ok {
		t.Fatal("raised without problems")
	}
	f.add(t, "z", store.OperationRunning, time.Hour, 0)
	b, a := f.workflow("b", time.Hour), f.workflow("a", time.Hour)
	check(b, a)
	first, ok := latest()
	if !ok || first.Severity != "warning" || first.Title != "Work is left over in DBOS" || first.Entity != "" {
		t.Fatalf("%+v", first)
	}
	want := `{"problems":[{"code":"no_workflow","operation":"z"},{"code":"operation_gone","operation":"a","workflow":"a"},` +
		`{"code":"operation_gone","operation":"b","workflow":"b"}],"total":3}`
	if string(first.Detail) != want {
		t.Errorf("detail %s", first.Detail)
	}
	check(a, b)
	if n, _ := latest(); n.ID != first.ID {
		t.Error("raised again for the same")
	}
	check(a)
	second, _ := latest()
	if second.ID == first.ID {
		t.Fatal("not raised for another set")
	}
	var many []durable.OpenWorkflow
	for i := range 25 {
		many = append(many, f.workflow(fmt.Sprintf("w%02d", i), time.Hour))
	}
	check(many...)
	n, _ := latest()
	check(append(many, f.workflow("w99", time.Hour))...) // the first 20 are the same
	if more, _ := latest(); more.ID == n.ID {
		t.Error("not raised for one more")
	}
	var d struct {
		Problems []map[string]string `json:"problems"`
		Total    int                 `json:"total"`
	}
	if err := json.Unmarshal(n.Detail, &d); err != nil || len(d.Problems) != 20 || d.Total != 26 {
		t.Errorf("%v: %s", err, n.Detail)
	}
}
