package draft

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/profile"
)

// fakeProfile is a test-only site profile: an error for every top-level
// host whose name starts with "bad", a standing warning, and one data key.
type fakeProfile struct{}

func (fakeProfile) Name() string { return "fake" }

func (fakeProfile) Check(m *model.Model) ([]model.SemanticFinding, error) {
	out := []model.SemanticFinding{{ID: "fake-warn:global", Check: "fake-warn", Severity: model.SeverityWarning, Path: "global", Msg: "fake warning"}}
	for _, it := range m.Global.Body {
		if h, ok := it.(*model.Host); ok && strings.HasPrefix(h.Name, "bad") {
			out = append(out, model.SemanticFinding{ID: "fake-err:Host(" + h.Name + ")", Check: "fake-err",
				Severity: model.SeverityError, Path: "Host(" + h.Name + ")", Msg: "fake error"})
		}
	}
	return out, nil
}

func fakeK(m *model.Model) string {
	var v struct{ K string }
	_ = json.Unmarshal(m.Profiles["fake"], &v)
	return v.K
}

func (fakeProfile) Effects(base, head *model.Model) []profile.Effect {
	o, n := fakeK(base), fakeK(head)
	if o == n {
		return nil
	}
	kind := "changed"
	switch {
	case o == "":
		kind = "added"
	case n == "":
		kind = "removed"
	}
	return []profile.Effect{{Subject: "profile fake", Key: "k", Old: o, New: n, Kind: kind}}
}

func (fakeProfile) Writes() []profile.Write { return nil }
func (fakeProfile) Reads() []profile.Read   { return nil }

func setFakeK(k string) func(*model.Model) error {
	return func(m *model.Model) error {
		m.Profiles = map[string]json.RawMessage{"fake": json.RawMessage(`{"K":"` + k + `"}`)}
		return nil
	}
}

func hasID(fs []model.SemanticFinding, id string) bool {
	for _, f := range fs {
		if f.ID == id {
			return true
		}
	}
	return false
}

const badHost = "host bad { hardware ethernet 00:00:00:00:00:09; fixed-address 192.168.2.9; }\n"

func TestApplyProfileErrorBlocks(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	p.Profile = fakeProfile{}
	_, err := p.Apply(context.Background(), ETag(d.HeadID), desc(), addHost(badHost))
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Status != http.StatusUnprocessableEntity || !hasID(ref.Findings, "fake-err:Host(bad)") {
		t.Fatalf("err = %v, findings %v; want a 422 refusal with fake-err", err, ref)
	}
	if head(t, st).HeadID != d.HeadID {
		t.Error("head moved")
	}
}

func TestApplyProfileWarning(t *testing.T) {
	p, d := setup(t, open(t))
	p.Profile = fakeProfile{}
	res, err := p.Apply(context.Background(), ETag(d.HeadID), desc(), setLease(7200))
	if err != nil || !hasID(res.Warnings, "fake-warn:global") {
		t.Fatalf("res = %+v, %v; want the fake warning", res, err)
	}
}

// withBadBase imports a base holding host bad before the profile is set.
func withBadBase(t *testing.T) (*Pipeline, string) {
	t.Helper()
	p, d := setupFrom(t, open(t), base+badHost)
	p.Profile = fakeProfile{}
	p.snaps = nil // the cached snapshot was analysed without the profile
	return p, ETag(d.HeadID)
}

func TestProfilePreExisting(t *testing.T) {
	p, tag := withBadBase(t)
	res, err := p.Apply(context.Background(), tag, desc(), setLease(7200))
	if err != nil || !hasID(res.PreExisting, "fake-err:Host(bad)") {
		t.Fatalf("res = %+v, %v; want fake-err pre-existing", res, err)
	}
}

func TestProfilePreExistingRename(t *testing.T) {
	p, tag := withBadBase(t)
	d := desc()
	d.Renames = map[string]string{"bad": "bad2"}
	rename := func(m *model.Model) error {
		for _, it := range m.Global.Body {
			if h, ok := it.(*model.Host); ok && h.Name == "bad" {
				h.Name = "bad2"
			}
		}
		return nil
	}
	res, err := p.Apply(context.Background(), tag, d, rename)
	if err != nil || !hasID(res.PreExisting, "fake-err:Host(bad2)") {
		t.Fatalf("res = %+v, %v; want the renamed pre-existing error", res, err)
	}
}

func TestReconcileProfileErrorNotRefused(t *testing.T) {
	f := setupDeploy(t)
	f.p.Profile = fakeProfile{}
	f.p.snaps = nil
	ctx := context.Background()
	d, err := f.p.Reset(ctx, f.tag)
	if err != nil {
		t.Fatal(err)
	}
	baseM, _, err := f.p.Revision(ctx, d.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.Render(baseM)
	if err != nil {
		t.Fatal(err)
	}
	read := func() ([]byte, error) {
		return append(out, []byte("host bad { hardware ethernet 00:00:00:00:00:09; }\n")...), nil
	}
	res, _, err := f.p.Reconcile(ctx, ETag(d.HeadID), read)
	if err != nil || !hasID(res.PreExisting, "fake-err:Host(bad)") {
		t.Fatalf("reconcile = %+v, %v; want accepted with fake-err pre-existing", res, err)
	}
	if res2, err := f.p.Apply(ctx, res.ETag, desc(), setLease(1800)); err != nil || res2.NoChange {
		t.Fatalf("following apply = %+v, %v; want accepted", res2, err)
	}
}

func TestProfileEffects(t *testing.T) {
	p, d := setup(t, open(t))
	p.Profile = fakeProfile{}
	res, err := p.Apply(context.Background(), ETag(d.HeadID), desc(), setFakeK("a"))
	if err != nil {
		t.Fatal(err)
	}
	want := Effect{Subject: "profile fake", Key: "k", New: "a", Kind: EffectKind("added")}
	for _, e := range res.Effects {
		if e == want {
			return
		}
	}
	t.Fatalf("effects %+v lack %+v", res.Effects, want)
}
