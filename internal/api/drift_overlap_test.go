package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/store"
)

const draftOverlapHint = "; this change is already in the draft: discard the draft or edit dhcpd.conf back"

// patchPoolInDraft stores a pool operation in the draft through the API and
// returns the new head tag.
func patchPoolInDraft(t *testing.T, f *fixture, tag, pool string) string {
	t.Helper()
	w := f.do("PATCH", "/v1/pools/"+pool, f.authHdr(), `{"ranges":[{"low":"10.0.0.201","high":"10.0.0.210"}]}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("pool patch: %d %s", w.Code, w.Body.String())
	}
	return w.Header().Get("ETag")
}

func getDriftCurrent(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	w := f.do("GET", "/v1/drift", f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("GET /v1/drift: %d %s", w.Code, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	cur, _ := m["current"].(map[string]any)
	return cur
}

func TestDraftOverlapReportedAndHinted(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	f.srv.RegisterDeployments(nil)
	tag = patchPoolInDraft(t, f, tag, pool)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
	cur := getDriftCurrent(t, f)
	ov, ok := cur["draft_overlap"].([]any)
	if !ok || len(ov) != 1 {
		t.Fatalf("draft_overlap: %v", cur["draft_overlap"])
	}
	e := ov[0].(map[string]any)
	if e["index"].(float64) != 0 || e["reason"].(string) == "" || strings.HasSuffix(e["reason"].(string), draftOverlapHint) {
		t.Errorf("entry: %v", e)
	}
	w := f.do("PUT", "/v1/subnets/"+sub+"/options/routers", f.authHdr(), `{"value":"10.0.1.254"}`, "If-Match", tag)
	paths, _ := problemOf(t, w.Body.Bytes())
	if w.Code != 409 || len(paths) != 1 || paths[0] != "draft[0]" || !strings.Contains(w.Body.String(), draftOverlapHint) {
		t.Fatalf("single write: %d %v %s", w.Code, paths, w.Body.String())
	}
	var p struct {
		Errors []struct{ Message string } `json:"errors"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	if len(p.Errors) != 1 || !strings.HasSuffix(p.Errors[0].Message, draftOverlapHint) {
		t.Errorf("message: %s", w.Body.String())
	}
}

func TestDraftOverlapEmptyCases(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	f.srv.RegisterDeployments(nil)
	patchPoolInDraft(t, f, tag, pool)
	if cur := getDriftCurrent(t, f); cur != nil {
		t.Errorf("no record: current %v", cur)
	}
	empty := func(name string) {
		t.Helper()
		cur := getDriftCurrent(t, f)
		ov, ok := cur["draft_overlap"].([]any)
		if !ok || len(ov) != 0 {
			t.Errorf("%s: draft_overlap %v", name, cur["draft_overlap"])
		}
	}
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: sub, Field: "option"}}})
	empty("elsewhere")
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftClear})
	empty("clear")
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftUnparseable, ParseError: "x"})
	empty("unparseable")
}

func TestDraftOverlapBatchStepHasNoHint(t *testing.T) {
	f, tag, pool, sub := gateFixture(t, editPoolRange)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
	code, _, body := f.batch(t, tag, gateOps(pool, sub))
	paths, _ := problemOf(t, body)
	if code != 409 || len(paths) != 1 || paths[0] != "operations[1]" || strings.Contains(string(body), "already in the draft") {
		t.Fatalf("batch: %d %v %s", code, paths, body)
	}
}

// failingOps is a store whose stored draft operations cannot be read.
type failingOps struct{ store.Store }

func (failingOps) DraftOps(context.Context) ([]store.Op, bool, error) {
	return nil, false, errors.New("ops unreadable")
}

func TestDriftSurvivesOverlapCheckFailure(t *testing.T) {
	f, tag, pool, _ := gateFixture(t, editPoolRange)
	f.srv.RegisterDeployments(nil)
	patchPoolInDraft(t, f, tag, pool)
	recordDrift(t, f, store.DriftEvent{Kind: store.DriftDrift, Changed: []store.DriftChange{{EntityID: pool, Field: "range"}}})
	var logs bytes.Buffer
	f.srv.log = slog.New(slog.NewJSONHandler(&logs, nil))
	f.srv.store = failingOps{f.srv.store}
	cur := getDriftCurrent(t, f)
	if ov, ok := cur["draft_overlap"].([]any); !ok || len(ov) != 0 {
		t.Errorf("draft_overlap: %v", cur["draft_overlap"])
	}
	if !strings.Contains(logs.String(), "drift: draft overlap check failed") || !strings.Contains(logs.String(), "ops unreadable") {
		t.Errorf("log: %s", logs.String())
	}
}
