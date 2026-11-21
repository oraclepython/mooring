package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// batchSrc is a small configuration with two hosts and a global option.
const batchSrc = "option domain-name \"example.org\";\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 192.0.2.5; }\n" +
	"host b { hardware ethernet 02:00:00:00:00:02; fixed-address 192.0.2.6; }\n"

// batchFixture imports batchSrc with the global, reservation and batch routes.
func batchFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := hostFixture(t, batchSrc)
	f.srv.RegisterBatch()
	return f, tag
}

// batch posts ops (a JSON array) as a batch and decodes the answer.
func (f *fixture) batch(t *testing.T, tag, ops string) (int, map[string]any, []byte) {
	t.Helper()
	w := f.do("POST", "/v1/draft/batch", f.authHdr(), `{"operations":`+ops+`}`, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m, w.Body.Bytes()
}

func TestBatchSwapsFixedAddresses(t *testing.T) {
	f, tag := batchFixture(t)
	if code, _ := f.write(t, "PATCH", "/v1/reservations/a", tag, `{"fixed_addresses":["192.0.2.6"]}`); code != 422 {
		t.Fatalf("single PATCH: %d, want 422 (C4)", code)
	}
	code, m, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/reservations/a","body":{"fixed_addresses":["192.0.2.6"]}},
		{"method":"PATCH","path":"/v1/reservations/b","body":{"fixed_addresses":["192.0.2.5"]}},
		{"method":"PUT","path":"/v1/reservations/a/options/domain-name","body":{"value":"\"a.example\""}},
		{"method":"PUT","path":"/v1/reservations/b/options/domain-name","body":{"value":"\"b.example\""}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if m["etag"] == tag || m["etag"] == nil {
		t.Errorf("etag %v", m["etag"])
	}
	for _, k := range []string{"warnings", "pre_existing"} {
		if _, ok := m[k]; !ok {
			t.Errorf("no %q", k)
		}
	}
	res, _ := m["results"].([]any)
	if len(res) != 4 || res[1].(map[string]any)["index"] != 1.0 || res[1].(map[string]any)["status"] != 200.0 {
		t.Errorf("results %v", m["results"])
	}
	var subjects []string
	for _, e := range m["effects"].([]any) {
		subjects = append(subjects, e.(map[string]any)["subject"].(string))
	}
	if !slices.Contains(subjects, "host a") || !slices.Contains(subjects, "host b") {
		t.Errorf("effects for the whole batch: %v", subjects)
	}
	d, err := f.srv.store.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changes) != 1 || !strings.Contains(d.Changes[0].Summary, "4 operations") {
		t.Errorf("changes %+v", d.Changes)
	}
}

func TestBatchRenameChainSwapsNames(t *testing.T) {
	f, tag := batchFixture(t)
	code, _, body := f.batch(t, tag, `[
		{"method":"PATCH","path":"/v1/reservations/a","body":{"name":"t"}},
		{"method":"PATCH","path":"/v1/reservations/b","body":{"name":"a"}},
		{"method":"PATCH","path":"/v1/reservations/t","body":{"name":"b"}}]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	d, _ := f.srv.store.Draft(context.Background())
	if r := d.Changes[0].Renames; len(r) != 2 || r["a"] != "b" || r["b"] != "a" {
		t.Errorf("renames %v", r)
	}
}

func TestBatchRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		code      int
		paths     []string
	}{
		{"last fails", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}},
			{"method":"DELETE","path":"/v1/reservations/nosuch"}]`, 404, []string{"operations[1]"}},
		{"deleted", `[{"method":"DELETE","path":"/v1/reservations/a"},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"set twice", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"set twice after rename", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"name":"z","mac":"02:00:00:00:00:08"}},
			{"method":"PATCH","path":"/v1/reservations/z","body":{"mac":"02:00:00:00:00:09"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"undo", `[{"method":"DELETE","path":"/v1/global/options/domain-name"},
			{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"rename back", `[{"method":"PATCH","path":"/v1/reservations/a","body":{"name":"z"}},
			{"method":"PATCH","path":"/v1/reservations/z","body":{"name":"a"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"statement undo", `[{"method":"POST","path":"/v1/global/statements","body":{"statement":"default-lease-time 600"}},
			{"method":"DELETE","path":"/v1/global/statements","body":{"statement":"default-lease-time 600"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"list covers item", `[{"method":"PATCH","path":"/v1/global","body":{"options":[]}},
			{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"example.net\""}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"re-add deleted host", `[{"method":"DELETE","path":"/v1/reservations/a"},
			{"method":"POST","path":"/v1/reservations","body":{"name":"a","mac":"02:00:00:00:00:07"}}]`, 422, []string{"operations[1]", "operations[0]"}},
		{"path not allowed", `[{"method":"DELETE","path":"/v1/draft"}]`, 422, []string{"operations[0].path"}},
		{"method not allowed", `[{"method":"GET","path":"/v1/global"}]`, 422, []string{"operations[0].method"}},
		{"L1 with index", `[{"method":"PATCH","path":"/v1/global","body":{}},
			{"method":"PATCH","path":"/v1/reservations/b","body":{"mac":"zz"}},
			{"method":"PATCH","path":"/v1/reservations/a","body":{"fixed_addresses":["1.2.3.400"]}}]`, 400, []string{"operations[1].mac", "operations[2].fixed_addresses[0]"}},
		{"empty", `[]`, 400, []string{"operations"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := batchFixture(t)
			code, _, body := f.batch(t, tag, tc.ops)
			paths, _ := problemOf(t, body)
			if code != tc.code || !slices.Equal(paths, tc.paths) {
				t.Errorf("got %d %v, want %d %v: %s", code, paths, tc.code, tc.paths, body)
			}
			f.unchanged(t, tag)
		})
	}
}

func TestBatchPreconditions(t *testing.T) {
	f, _ := batchFixture(t)
	w := f.do("POST", "/v1/draft/batch", f.authHdr(), `{"operations":[{"method":"DELETE","path":"/v1/global/options/domain-name"}]}`)
	if w.Code != http.StatusPreconditionRequired {
		t.Errorf("no If-Match: %d", w.Code)
	}
}
