package e2e

import (
	"encoding/json"
	"testing"
	"time"
)

// Work left over in DBOS on the real stack: a finished change set's workflow is
// put back to pending under another version while the API is down.

// enWait is how long after a start the one notification must have come: the
// API looks once, two minutes after it starts.
const enWait = 150 * time.Second

// enView is GET /v1/engine.
type enView struct {
	Open []struct {
		Operation      string `json:"operation"`
		OperationKnown bool   `json:"operation_known"`
		Kind           string `json:"kind"`
	} `json:"open"`
	OpenTotal int `json:"open_total"`
	Problems  []struct {
		Code           string `json:"code"`
		Message        string `json:"message"`
		Workflow       string `json:"workflow"`
		Operation      string `json:"operation"`
		OperationKnown bool   `json:"operation_known"`
		Kind           string `json:"kind"`
	} `json:"problems"`
	ProblemsTotal int `json:"problems_total"`
}

// engine reads GET /v1/engine, requires 200 and no secret in the answer.
func (s drStack) engine(step string) enView {
	s.t.Helper()
	code, _, b := s.call("GET", "/v1/engine", "", "")
	if code != 200 {
		s.t.Fatalf("%s: GET /v1/engine = %d %s", step, code, s.scrub(string(b)))
	}
	if s.scrub(string(b)) != string(b) {
		s.t.Fatalf("%s: GET /v1/engine holds a secret", step)
	}
	var v enView
	if err := json.Unmarshal(b, &v); err != nil {
		s.t.Fatalf("%s: GET /v1/engine: %v\n%s", step, err, s.scrub(string(b)))
	}
	return v
}

func (s drStack) engineIdle(step string) {
	s.t.Helper()
	if v := s.engine(step); v.OpenTotal != 0 || len(v.Open) != 0 || v.ProblemsTotal != 0 || len(v.Problems) != 0 {
		s.t.Fatalf("%s: GET /v1/engine = %+v, want nothing open and no problems", step, v)
	}
}

// engineLeftover requires exactly the other_version problem of the operation id.
func (s drStack) engineLeftover(step, id string) {
	s.t.Helper()
	v := s.engine(step)
	if v.ProblemsTotal != 1 || len(v.Problems) != 1 {
		s.t.Fatalf("%s: GET /v1/engine = %+v, want one problem", step, v)
	}
	const message = "This work belongs to another version of Mooring, so this one will not run it."
	if p := v.Problems[0]; p.Code != "other_version" || p.Message != message || p.Workflow != id || p.Operation != id ||
		!p.OperationKnown || p.Kind != "change-set" {
		s.t.Fatalf("%s: problem %+v, want other_version of the change set %s", step, p, id)
	}
}

// engineNotices are the severities of the engine-leftovers notifications.
func (s drStack) engineNotices(step string) []string {
	s.t.Helper()
	var v struct {
		Items []struct {
			Severity string `json:"severity"`
		} `json:"items"`
	}
	s.csGet(step, "/v1/notifications?type=engine-leftovers", &v)
	var got []string
	for _, n := range v.Items {
		got = append(got, n.Severity)
	}
	return got
}

// engineStop stops the API politely.
func (s drStack) engineStop(step string) {
	s.t.Helper()
	if out, err := docker(s.t, "stop", s.apiID); err != nil {
		s.t.Fatalf("%s: docker stop: %v: %s", step, err, s.scrub(out))
	}
	if out, _ := docker(s.t, "inspect", "-f", "{{.State.ExitCode}}", s.apiID); out != "0" {
		s.t.Fatalf("%s: mooring-api exited %s, want 0", step, out)
	}
}

// engineRewrite changes DBOS's one row of the workflow id from one status and
// version to another; only while the API is down.
func (s drStack) engineRewrite(step, id, status, version, toStatus, toVersion string) {
	s.t.Helper()
	db := s.openDB(step)
	defer db.Close()
	res, err := db.ExecContext(s.t.Context(), `UPDATE workflow_status SET status = ?, application_version = ?
		WHERE workflow_uuid = ? AND status = ? AND application_version = ?`, toStatus, toVersion, id, status, version)
	if err != nil {
		s.t.Fatalf("%s: update workflow_status: %v", step, err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		s.t.Fatalf("%s: %d rows of workflow_status changed (%v), want 1 %s of version %s", step, n, err, status, version)
	}
}

func TestEngineEndToEnd(t *testing.T) {
	s := drStart(t)

	const s1 = "step 1"
	s.engineIdle(s1)

	const s2 = "step 2"
	h := csNthHost(1)
	code, op, raw := s.csPost(s2, s.etag(s2), "e2e-"+h.name, h.body())
	if code != 202 {
		t.Fatalf("%s: POST /v1/change-sets = %d %s, want 202", s2, code, raw)
	}
	s.until(s2, "the running change set is open in DBOS", func() bool {
		v := s.engine(s2)
		if v.ProblemsTotal != 0 {
			t.Fatalf("%s: problems while the change set runs: %+v", s2, v.Problems)
		}
		for _, w := range v.Open {
			if w.Operation == op.ID {
				if w.Kind != "change-set" || !w.OperationKnown {
					t.Fatalf("%s: open %+v, want a known change-set", s2, w)
				}
				return true
			}
		}
		return false
	})
	if got := s.csOperation(s2, op.ID); got.Status != "running" {
		t.Fatalf("%s: the change set is %s after it was seen open, want running", s2, got.Status)
	}
	s.csWait(s2, op.ID, "done")
	s.until(s2, "nothing open in DBOS", func() bool { return s.engine(s2).OpenTotal == 0 })
	s.engineIdle(s2)
	_, _, done := s.call("GET", "/v1/operations/"+op.ID, "", "")
	live, _ := s.liveState()
	after := time.Now()

	const s3 = "step 3"
	s.engineStop(s3)
	s.engineRewrite(s3, op.ID, "SUCCESS", "1", "PENDING", "0")
	s.csStartAPI(s3, s.apiID)

	const s4 = "step 4"
	s.engineLeftover(s4, op.ID)
	if _, _, now := s.call("GET", "/v1/operations/"+op.ID, "", ""); string(now) != string(done) {
		t.Errorf("%s: the operation changed:\n%s\nwas\n%s", s4, s.scrub(string(now)), s.scrub(string(done)))
	}
	unchanged := func(step string) {
		t.Helper()
		if got := s.csOperation(step, op.ID); got.Status != "done" {
			t.Errorf("%s: the change set is %s, want done", step, got.Status)
		}
		if n := s.csStarts(after); n != 0 {
			t.Errorf("%s: dhcpd started %d times since the change set was done", step, n)
		}
		if now, _ := s.liveState(); now != live {
			t.Errorf("%s: the live file changed since the change set was done", step)
		}
	}
	unchanged(s4)

	const s5 = "step 5"
	s.until(s5, "the engine-leftovers notification", func() bool { return len(s.engineNotices(s5)) > 0 })
	if got := s.engineNotices(s5); len(got) != 1 || got[0] != "warning" {
		t.Fatalf("%s: notifications of severity %v, want one warning", s5, got)
	}

	const s6 = "step 6"
	s.engineStop(s6)
	again := time.Now()
	s.csStartAPI(s6, s.apiID)
	s.engineLeftover(s6, op.ID)
	// Nothing to watch for: the second look must raise nothing.
	time.Sleep(time.Until(again.Add(enWait)))
	if got := s.engineNotices(s6); len(got) != 1 {
		t.Errorf("%s: %d engine-leftovers notifications %s after the second start, want still 1", s6, len(got), enWait)
	}
	s.engineLeftover(s6, op.ID)
	unchanged(s6)
	s.engineStop(s6)
	s.engineRewrite(s6, op.ID, "PENDING", "0", "SUCCESS", "1")
	s.csStartAPI(s6, s.apiID)
	s.engineIdle(s6)
}
