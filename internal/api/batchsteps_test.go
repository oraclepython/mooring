package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// stepFixture is the default hosts fixture with the batch route.
func stepFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := hostFixture(t, "")
	f.srv.RegisterBatch()
	return f, tag
}

const (
	harmlessOp = `{"method":"PATCH","path":"/v1/reservations/{host:host002}","body":{"comments":null}}`
	dupMacOp   = `{"method":"POST","path":"/v1/reservations","body":{"name":"x1","mac":"02:00:00:00:00:01","fixed_addresses":["192.168.30.40"]}}`
)

// findingSteps maps "check subject" of the findings of a problem or the
// warnings of an answer to their step (-1: none).
func findingSteps(t *testing.T, m map[string]any, key string) map[string]int {
	t.Helper()
	out := map[string]int{}
	list, _ := m[key].([]any)
	for _, x := range list {
		x := x.(map[string]any)
		step := -1
		if s, ok := x["step"].(float64); ok {
			step = int(s)
		}
		out[fmt.Sprint(x["check"], " ", x["subject"])] = step
	}
	return out
}

func wantStep(t *testing.T, got map[string]int, check string, step int) {
	t.Helper()
	n := 0
	for k, s := range got {
		if strings.HasPrefix(k, check+" ") {
			n++
			if s != step {
				t.Errorf("%s: step %d, want %d (%v)", k, s, step, got)
			}
		}
	}
	if n == 0 {
		t.Errorf("no %s finding: %v", check, got)
	}
}

func TestBatchFindingStep(t *testing.T) {
	f, tag := stepFixture(t)
	code, m, body := f.batch(t, tag, f.at(t, `[`+harmlessOp+`,`+dupMacOp+`]`))
	if code != 422 {
		t.Fatalf("%d %s", code, body)
	}
	wantStep(t, findingSteps(t, m, "findings"), "S-dup-mac", 1)
	f.unchanged(t, tag)

	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), f.at(t, `{"operations":[`+harmlessOp+`,`+dupMacOp+`]}`), "If-Match", tag)
	if w.Code != 422 {
		t.Fatalf("dry: %d %s", w.Code, w.Body.String())
	}
	wantStep(t, findingSteps(t, decodeMaybe(w.Body.Bytes()), "findings"), "S-dup-mac", 1)
}

func TestBatchFindingStepLastCause(t *testing.T) {
	f, tag := stepFixture(t)
	code, m, body := f.batch(t, tag, f.at(t, `[
		{"method":"POST","path":"/v1/reservations","body":{"name":"x1","mac":"02:00:00:00:00:01","fixed_addresses":["192.168.30.40"]}},
		{"method":"PATCH","path":"/v1/reservations/{host:host003}","body":{"mac":"02:00:00:00:00:b1"}},
		{"method":"POST","path":"/v1/reservations","body":{"name":"x2","mac":"02:00:00:00:00:b1","fixed_addresses":["192.168.30.41"]}}]`))
	if code != 422 {
		t.Fatalf("%d %s", code, body)
	}
	got := findingSteps(t, m, "findings")
	wantStep(t, got, "S-dup-mac", 2)
	if len(got) != 1 {
		t.Errorf("findings: %v", got)
	}
}

func TestBatchFindingPreExisting(t *testing.T) {
	f, tag := stepFixture(t)
	// host005 and host006 already share a MAC.
	code, m, body := f.batch(t, tag, f.at(t, `[`+harmlessOp+`,`+dupMacOp+`]`))
	if code != 422 {
		t.Fatalf("%d %s", code, body)
	}
	for k, s := range findingSteps(t, m, "findings") {
		pre := strings.Contains(k, "host005") || strings.Contains(k, "host006")
		if pre && s != -1 {
			t.Errorf("pre-existing %s has step %d", k, s)
		}
	}
	// An applied batch: the standing warnings carry no step.
	code, m, body = f.batch(t, tag, f.at(t, `[`+harmlessOp+`]`))
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	for k, s := range findingSteps(t, m, "warnings") {
		if s != -1 {
			t.Errorf("warning %s has step %d", k, s)
		}
	}
	for k, s := range findingSteps(t, m, "pre_existing") {
		if s != -1 {
			t.Errorf("pre_existing %s has step %d", k, s)
		}
	}
}

func TestBatchFindingStepCap(t *testing.T) {
	f, tag := stepFixture(t)
	var parts []string
	for i := 0; i < 201; i++ {
		parts = append(parts, fmt.Sprintf(`{"method":"POST","path":"/v1/reservations","body":{"name":"n%d","mac":"02:00:00:01:%02x:%02x"}}`, i, i/256, i%256))
	}
	parts = append(parts, dupMacOp)
	code, m, body := f.batch(t, tag, `[`+strings.Join(parts, ",")+`]`)
	if code != 422 {
		t.Fatalf("%d %.300s", code, body)
	}
	wantStep(t, findingSteps(t, m, "findings"), "S-dup-mac", -1)
	if !strings.Contains(f.logs.String(), `"reason":"too_many_steps"`) {
		t.Errorf("no reason in the log: %s", f.logs.String())
	}
}

func TestBatchFindingStepBudget(t *testing.T) {
	old := attributionBudget
	attributionBudget = 0
	t.Cleanup(func() { attributionBudget = old })
	f, tag := stepFixture(t)
	code, m, body := f.batch(t, tag, f.at(t, `[`+harmlessOp+`,`+dupMacOp+`]`))
	if code != 422 {
		t.Fatalf("%d %s", code, body)
	}
	wantStep(t, findingSteps(t, m, "findings"), "S-dup-mac", -1)
	if !strings.Contains(f.logs.String(), `"reason":"time_budget"`) {
		t.Errorf("no reason in the log: %s", f.logs.String())
	}
}

func TestBatchWarningStep(t *testing.T) {
	f, tag := stepFixture(t)
	code, m, body := f.batch(t, tag, f.at(t, `[`+harmlessOp+`,
		{"method":"PUT","path":"/v1/reservations/{host:host002}/options/dhcp-requested-address","body":{"value":"192.168.30.77"}}]`))
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	wantStep(t, findingSteps(t, m, "warnings"), "S-harmful-option", 1)
}

func TestAttributeNeverWrites(t *testing.T) {
	f, tag := stepFixture(t)
	revs, err := f.srv.store.Revisions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if code, _, body := f.batch(t, tag, f.at(t, `[`+harmlessOp+`,`+dupMacOp+`]`)); code != 422 {
		t.Fatalf("%d %s", code, body)
	}
	f.unchanged(t, tag)
	after, _ := f.srv.store.Revisions(context.Background())
	if len(after) != len(revs) {
		t.Errorf("revisions %d -> %d", len(revs), len(after))
	}
}

const (
	harmfulOp  = `{"method":"PUT","path":"/v1/reservations/{host:host002}/options/dhcp-requested-address","body":{"value":"192.168.30.77"}}`
	otherOp    = `{"method":"PATCH","path":"/v1/reservations/{host:host004}","body":{"comments":null}}`
	renameOp   = `{"method":"PATCH","path":"/v1/reservations/{host:host002}","body":{"name":"host002b"}}`
	harmfulChk = "S-harmful-option"
)

func TestBatchFindingStepRenamedStanding(t *testing.T) {
	f, tag := stepFixture(t)
	code, m, body := f.batch(t, tag, f.at(t, `[`+harmfulOp+`]`))
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	tag, _ = m["etag"].(string)
	ops := f.at(t, `{"operations":[`+otherOp+`,`+renameOp+`]}`)
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), ops, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("dry: %d %s", w.Code, w.Body.String())
	}
	wantStep(t, findingSteps(t, decodeMaybe(w.Body.Bytes()), "warnings"), harmfulChk, -1)
	w = f.do("POST", "/v1/draft/batch", f.authHdr(), ops, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	wantStep(t, findingSteps(t, decodeMaybe(w.Body.Bytes()), "warnings"), harmfulChk, -1)
}

func TestBatchFindingStepThenRenamed(t *testing.T) {
	f, tag := stepFixture(t)
	code, m, body := f.batch(t, tag, f.at(t, `[`+harmfulOp+`,`+renameOp+`]`))
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	wantStep(t, findingSteps(t, m, "warnings"), harmfulChk, 0)
}
