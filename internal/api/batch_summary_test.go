package api

import (
	"encoding/json"
	"testing"
)

const (
	sumHost   = `{"name":"h1","mac":"02:00:00:00:00:aa","fixed_addresses":["192.0.2.50"]}`
	sumGlobal = `{"options":[{"name":"ntp-servers","op":"option","value":"192.168.10.2"}]}`
	sumOps    = `[{"method":"POST","path":"/v1/reservations","body":` + sumHost + `},
		{"method":"PATCH","path":"/v1/global","body":` + sumGlobal + `}]`
)

// lastSummaries returns the summary of every stored change, oldest first.
func lastSummaries(t *testing.T, f *fixture) []string {
	t.Helper()
	w := f.do("GET", "/v1/draft", f.authHdr(), "")
	var m struct {
		Changes []struct {
			Summary string `json:"summary"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || w.Code != 200 {
		t.Fatalf("draft: %d %s", w.Code, w.Body.String())
	}
	var out []string
	for _, c := range m.Changes {
		out = append(out, c.Summary)
	}
	return out
}

// singleSummaries stores the two operations one by one in a separate fixture
// and returns the summaries the routes themselves gave.
func singleSummaries(t *testing.T) (string, string) {
	t.Helper()
	f, tag := batchFixture(t)
	if code, _ := f.write(t, "POST", "/v1/reservations", tag, sumHost); code != 201 {
		t.Fatalf("single POST: %d", code)
	}
	if code, _ := f.write(t, "PATCH", "/v1/global", f.etagNow(t), sumGlobal); code != 200 {
		t.Fatalf("single PATCH: %d", code)
	}
	s := lastSummaries(t, f)
	if len(s) < 2 {
		t.Fatalf("summaries %v", s)
	}
	return s[len(s)-2], s[len(s)-1]
}

func resultSummaries(t *testing.T, m map[string]any) []string {
	t.Helper()
	res, _ := m["results"].([]any)
	var out []string
	for _, r := range res {
		s, _ := r.(map[string]any)["summary"].(string)
		out = append(out, s)
	}
	return out
}

func TestBatchResultSummaries(t *testing.T) {
	want0, want1 := singleSummaries(t)
	f, tag := batchFixture(t)
	code, m, body := f.batch(t, tag, sumOps)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	got := resultSummaries(t, m)
	if len(got) != 2 || got[0] != want0 || got[1] != want1 || want0 == "" || want1 == "" {
		t.Errorf("summaries %q, want %q and %q", got, want0, want1)
	}
}

func TestBatchStoredSummary(t *testing.T) {
	f, tag := batchFixture(t)
	code, m, body := f.batch(t, tag, sumOps)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	got := resultSummaries(t, m)
	s := lastSummaries(t, f)
	if len(got) != 2 || len(s) == 0 || s[len(s)-1] != got[0]+"; "+got[1] {
		t.Errorf("stored %q, results %q", s, got)
	}
}

func TestDryRunSummaries(t *testing.T) {
	want0, want1 := singleSummaries(t)
	f, tag := batchFixture(t)
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+sumOps+`}`, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	got := resultSummaries(t, m)
	if w.Code != 200 || len(got) != 2 || got[0] != want0 || got[1] != want1 {
		t.Errorf("dry run %d %s", w.Code, w.Body.String())
	}
}
