package api

import (
	"encoding/json"
	"slices"
	"testing"
)

// maskedErrors returns the paths of the masked_secret errors of a problem.
func maskedErrors(t *testing.T, body []byte) []string {
	t.Helper()
	var p struct{ Errors []struct{ Path, Code string } }
	_ = json.Unmarshal(body, &p)
	var out []string
	for _, e := range p.Errors {
		if e.Code == "masked_secret" {
			out = append(out, e.Path)
		}
	}
	return out
}

// TestMaskedPlaceholderRefusedAnywhere is Ruling R15: "[REDACTED]" in any
// string of a write body, quoted or not, is a 400 naming its JSON path, and
// nothing is stored.
func TestMaskedPlaceholderRefusedAnywhere(t *testing.T) {
	f, tag := batchFixture(t)
	for _, tc := range []struct{ method, path, body, want string }{
		{"POST", "/v1/reservations", `{"name":"x1","mac":"02:00:00:00:00:a1","client_id":"\"[REDACTED]\""}`, "client_id"},
		{"PATCH", "/v1/reservations/{host:a}", `{"client_id":"\"[REDACTED]\""}`, "client_id"},
		{"PATCH", "/v1/reservations/{host:a}", `{"client_id":"[REDACTED]"}`, "client_id"},
		{"PATCH", "/v1/reservations/{host:a}", `{"comments":["[REDACTED]"]}`, "comments[0]"},
		{"PUT", "/v1/reservations/{host:a}/options/domain-name", `{"op":"option","value":"\"[REDACTED]\""}`, "value"},
		{"PATCH", "/v1/global", `{"options":[{"name":"domain-name","op":"option","value":"[REDACTED]"}]}`, "options[0].value"},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
		if got := maskedErrors(t, w.Body.Bytes()); w.Code != 400 || !slices.Contains(got, tc.want) {
			t.Errorf("%s %s %s: %d %v, want 400 at %s", tc.method, tc.path, tc.body, w.Code, got, tc.want)
		}
		f.unchanged(t, tag)
	}
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"comments":["# ok"]}},
		{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"client_id":"\"[REDACTED]\""}}]`))
	if got := maskedErrors(t, body); code != 400 || !slices.Contains(got, "operations[1].body.client_id") {
		t.Errorf("batch: %d %v", code, got)
	}
	f.unchanged(t, tag)
}
