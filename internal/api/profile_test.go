package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/profile"
)

// fakeProfile is a test-only site profile with one data key, "k".
type fakeProfile struct{}

func (fakeProfile) Name() string { return "fake" }

func (fakeProfile) Check(*model.Model) ([]model.SemanticFinding, error) { return nil, nil }

func fakeK(m *model.Model) string {
	var v struct{ K string }
	_ = json.Unmarshal(m.Profiles["fake"], &v)
	return v.K
}

func (fakeProfile) Effects(base, head *model.Model) []profile.Effect {
	if o, n := fakeK(base), fakeK(head); o != n {
		return []profile.Effect{{Subject: "profile fake", Key: "k", Old: o, New: n, Kind: "changed"}}
	}
	return nil
}

func (fakeProfile) Writes() []profile.Write {
	return []profile.Write{{
		Method: http.MethodPut, Pattern: "/v1/profile/fake/{k}",
		Plan: func(pv []string, _ []byte) (func(*model.Model) error, string, profile.Target, error) {
			k := pv[0]
			return func(m *model.Model) error {
				m.Profiles = map[string]json.RawMessage{"fake": json.RawMessage(`{"k":"` + k + `"}`)}
				return nil
			}, "set fake " + k, profile.Target{Entity: "profile/fake"}, nil
		},
		View: func(pv []string, _ *model.Model) (map[string]any, error) { return map[string]any{"k": pv[0]}, nil },
	}}
}

func (fakeProfile) Reads() []profile.Read {
	return []profile.Read{{
		Pattern: "/v1/profile/fake",
		View: func(_ []string, m *model.Model) (map[string]any, int, error) {
			if k := fakeK(m); k != "" {
				return map[string]any{"k": k}, http.StatusOK, nil
			}
			return map[string]any{"message": "no fake data"}, http.StatusNotFound, nil
		},
	}}
}

// profileFixture is batchFixture with the fake profile enabled; the
// profile routes are registered.
func profileFixture(t *testing.T, on bool) (*fixture, string) {
	t.Helper()
	f, tag := batchFixture(t)
	if on {
		f.srv.cfg.Profile = fakeProfile{}
		f.srv.pipeline.Profile = fakeProfile{}
		f.srv.writes = writeTable(fakeProfile{})
	}
	f.srv.RegisterProfile()
	return f, tag
}

func TestNoProfile(t *testing.T) {
	f, tag := profileFixture(t, false)
	w := f.do("GET", "/v1/profile", f.authHdr(), "")
	if w.Code != 404 || problemCode(t, w.Body.String()) != "no_profile" {
		t.Fatalf("GET /v1/profile: %d %s", w.Code, w.Body)
	}
	if w := f.do("GET", "/v1/profile/subnets", f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("GET /v1/profile/subnets without profile: %d", w.Code)
	}
	code, _, body := f.batch(t, tag, `[{"method":"PUT","path":"/v1/profile/fake/x"}]`)
	if code != 422 || problemCode(t, string(body)) != codeBatchPath {
		t.Fatalf("batch: %d %s; want 422 %s", code, body, codeBatchPath)
	}
}

func TestProfileRoutes(t *testing.T) {
	f, tag := profileFixture(t, true)
	w := f.do("GET", "/v1/profile", f.authHdr(), "")
	if w.Code != 200 || w.Body.String() != "{\"name\":\"fake\"}\n" {
		t.Fatalf("GET /v1/profile: %d %q", w.Code, w.Body)
	}
	if w := f.do("GET", "/v1/profile/fake", f.authHdr(), ""); w.Code != 404 || problemCode(t, w.Body.String()) != "not_found" {
		t.Fatalf("GET before data: %d %s", w.Code, w.Body)
	}
	w = f.do("PUT", "/v1/profile/fake/a", f.authHdr(), "", "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code != 200 || m["k"] != "a" {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	tag2 := f.etagNow(t)
	if tag2 == tag {
		t.Fatal("ETag did not advance")
	}
	w = f.do("GET", "/v1/profile/fake", f.authHdr(), "")
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || got["k"] != "a" {
		t.Fatalf("GET /v1/profile/fake: %d %s", w.Code, w.Body)
	}
	code, bm, body := f.batch(t, tag2, `[
		{"method":"POST","path":"/v1/reservations","body":{"name":"c","mac":"02:00:00:00:00:03","fixed_addresses":["192.0.2.7"]}},
		{"method":"PUT","path":"/v1/profile/fake/b"}]`)
	if code != 200 || bm["etag"] == tag2 || bm["etag"] == nil {
		t.Fatalf("batch: %d %s", code, body)
	}
	w = f.do("GET", "/v1/draft", f.authHdr(), "")
	var dv struct {
		Effects []struct{ Subject, Key, Old, New, Kind string }
		Changes []struct{ Summary string }
	}
	_ = json.Unmarshal(w.Body.Bytes(), &dv)
	found := false
	for _, e := range dv.Effects {
		found = found || (e.Subject == "profile fake" && e.New == "b")
	}
	if !found {
		t.Errorf("draft effects lack the fake effect: %s", w.Body)
	}
}
