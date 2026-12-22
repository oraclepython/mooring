package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// TestServerRefusalLogged: a refusal of status 500 or more is logged at
// error level with its codes and the path, never its messages.
func TestServerRefusalLogged(t *testing.T) {
	f := newFixture(t, 0)
	r := httptest.NewRequest("PATCH", "/v1/global", nil)
	w := httptest.NewRecorder()
	f.srv.fail(w, r, &draft.Refusal{Status: 500, Errors: validate.Errors{{Path: "p", Code: "self_check", Message: "private words"}}})
	l := f.logs.String()
	if w.Code != 500 || !strings.Contains(l, `"level":"ERROR"`) || !strings.Contains(l, "self_check") || !strings.Contains(l, "/v1/global") || strings.Contains(l, "private words") {
		t.Errorf("%d, log %s", w.Code, l)
	}
	f.logs.Reset()
	f.srv.fail(httptest.NewRecorder(), r, &draft.Refusal{Status: 422, Errors: validate.Errors{{Code: "x"}}})
	if strings.Contains(f.logs.String(), `"level":"ERROR"`) {
		t.Errorf("422 logged as error: %s", f.logs.String())
	}
}

// TestStoredChangeReadFailure: when the answer cannot be built after a
// commit, the new ETag is still sent and the detail says it was stored.
func TestStoredChangeReadFailure(t *testing.T) {
	f, tag := globalFixture(t)
	edit, desc, err := editGlobalOptionPut("domain-name-servers", []byte(`{"value":"192.168.10.11, 192.168.10.12"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.srv.pipeline.Apply(context.Background(), tag, desc, edit)
	if err != nil || res.NoChange {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.srv.writeResult(w, httptest.NewRequest("PATCH", "/v1/global", nil), res,
		func(*model.Model) (map[string]any, error) { return nil, errors.New("boom") }, http.StatusOK, "")
	if w.Code < 500 || w.Header().Get("ETag") != res.ETag || !strings.Contains(w.Body.String(), "stored") {
		t.Errorf("%d ETag %q body %s", w.Code, w.Header().Get("ETag"), w.Body.String())
	}
}

// TestPipelineReset: Reset checks If-Match, sets the head back to the base
// and keeps only base and head cached.
func TestPipelineReset(t *testing.T) {
	f, tag := globalFixture(t)
	ctx := context.Background()
	_, m := f.write(t, "PUT", "/v1/global/options/domain-name-servers", tag, `{"value":"192.168.10.11, 192.168.10.12"}`)
	head := m["etag"].(string)
	if _, err := f.srv.pipeline.Reset(ctx, ""); !errors.Is(err, draft.ErrNoPrecondition) {
		t.Errorf("empty If-Match: %v", err)
	}
	if _, err := f.srv.pipeline.Reset(ctx, tag); !errors.Is(err, draft.ErrPrecondition) {
		t.Errorf("stale If-Match: %v", err)
	}
	d, err := f.srv.pipeline.Reset(ctx, head)
	if err != nil || d.HeadID != d.BaseID || draft.ETag(d.HeadID) != tag {
		t.Fatalf("reset: %+v %v", d, err)
	}
	if ids := f.srv.pipeline.CachedIDs(); len(ids) > 1 {
		t.Errorf("cache after reset: %v", ids)
	}
}

// TestWriteRouteParity: every registered global and reservation write
// route is in writeRoutes (so a batch takes it), and every entry is
// registered and planned by a batch operation of its shape.
func TestWriteRouteParity(t *testing.T) {
	f, _ := batchFixture(t)
	f.srv.RegisterSubnets()
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	f.srv.RegisterClasses()
	f.srv.RegisterFailoverPeers()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterKeysZones()
	f.srv.RegisterComments()
	f.srv.RegisterBlocks()
	table := map[string]bool{}
	for _, rt := range writeRoutes {
		table[rt.method+" "+rt.pattern] = true
	}
	registered := map[string]bool{}
	for _, r := range f.srv.Routes() {
		registered[r] = true
		method, path, _ := strings.Cut(r, " ")
		if method == "GET" || !slices.ContainsFunc([]string{"/v1/global", "/v1/reservations", "/v1/subnets", "/v1/option-", "/v1/keys", "/v1/zones"},
			func(p string) bool { return strings.HasPrefix(path, p) }) {
			continue
		}
		if !table[r] {
			t.Errorf("write route %s is not in writeRoutes", r)
		}
	}
	for k := range table {
		if !registered[k] {
			t.Errorf("writeRoutes entry %s is not registered", k)
		}
		method, path, _ := strings.Cut(k, " ")
		path = strings.NewReplacer("{host}", "a", "{name}", "routers", "{net}", "192.0.2.0_24").Replace(path)
		if _, err := (&Server{writes: writeRoutes}).planOp(batchOp{Method: method, Path: path}); err != nil {
			var ref *draft.Refusal
			if errors.As(err, &ref) && len(ref.Errors) > 0 && (ref.Errors[0].Code == codeBatchPath || ref.Errors[0].Code == codeBatchMethod) {
				t.Errorf("batch does not route %s: %v", k, err)
			}
		}
	}
}

// TestCommentsReadOnly is Ruling R17: comments is read-only on every 6a
// write, single or batch, and the refusal points at /v1/comments; the
// draft is unchanged.
func TestCommentsReadOnly(t *testing.T) {
	f, tag := hostFixture(t, "")
	f.srv.RegisterBatch()
	for _, tc := range []struct{ method, path, body string }{
		{"PATCH", "/v1/reservations/{host:host001}", `{"comments":["# probe comment"]}`},
		{"POST", "/v1/reservations", `{"name":"x1","mac":"02:00:00:00:00:a1","comments":["# c"]}`},
		{"PATCH", "/v1/global", `{"comments":["# c"]}`},
	} {
		w := f.do(tc.method, f.at(t, tc.path), f.authHdr(), tc.body, "If-Match", tag)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"read_only"`) || !strings.Contains(w.Body.String(), "/v1/comments") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
	}
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:host001}","body":{"fixed_addresses":["192.168.30.99"]}},
		{"method":"PATCH","path":"/v1/reservations/{host:host001}","body":{"comments":["# probe comment"]}}]`))
	if paths, _ := problemOf(t, body); code != 400 || !slices.Contains(paths, "operations[1].body.comments") && !slices.Contains(paths, "operations[1].comments") {
		t.Errorf("batch: %d %s", code, body)
	}
	f.unchanged(t, tag)
}
