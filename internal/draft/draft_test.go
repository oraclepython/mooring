package draft

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// base has two pre-existing errors: a C6 gap (host g's reverse name in
// 192.168.4.0 falls under no zone) and S-dup-mac:Host(a). Subnet
// 192.168.3.0 has no reverse zone and no reservation yet.
const base = `ddns-update-style standard;
update-static-leases on;
option domain-name "example.org";
default-lease-time 600;
zone example.org. { primary 127.0.0.1; }
zone 1.168.192.in-addr.arpa. { primary 127.0.0.1; }
zone 2.168.192.in-addr.arpa. { primary 127.0.0.1; }
subnet 192.168.1.0 netmask 255.255.255.0 { }
subnet 192.168.2.0 netmask 255.255.255.0 { }
subnet 192.168.3.0 netmask 255.255.255.0 { }
subnet 192.168.4.0 netmask 255.255.255.0 { }
host x { hardware ethernet 00:00:00:00:00:01; fixed-address 192.168.1.10; }
host a { hardware ethernet 00:00:00:00:00:01; fixed-address 192.168.1.11; }
host g { hardware ethernet 00:00:00:00:00:02; fixed-address 192.168.4.10; }
`

const desc0 = "PUT /v1/test"

func setup(t *testing.T, st store.Store) (*Pipeline, store.Draft) {
	t.Helper()
	return setupFrom(t, st, base)
}

// setupFrom imports src as the base of st's draft.
func setupFrom(t *testing.T, st store.Store, src string) (*Pipeline, store.Draft) {
	t.Helper()
	ctx := context.Background()
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	if _, err := st.Import(ctx, store.Revision{Model: b, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(sum[:]), Summary: "import"}); err != nil {
		t.Fatal(err)
	}
	d, err := st.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return &Pipeline{Store: st}, d
}

func open(t *testing.T) store.Store {
	t.Helper()
	s, _ := openDir(t)
	return s
}

// openDir is open that also returns the store's folder.
func openDir(t *testing.T) (store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

// v1ify turns every stored revision into what a pre-leg-9a database holds:
// model_version 1 in the row and in the model JSON.
func v1ify(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "mooring.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.Exec(`UPDATE revisions SET model_version = 1, model = replace(model, '"model_version":3', '"model_version":1')`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		t.Fatal("no revisions to turn into version 1")
	}
}

func desc() ChangeDesc { return ChangeDesc{Method: "PUT", Path: "/v1/test", Summary: desc0} }

func setLease(v int64) func(*model.Model) error {
	return func(m *model.Model) error {
		it, err := validate.ParseStatement(validate.Global, fmt.Sprintf("default-lease-time %d", v))
		if err != nil {
			return err
		}
		for i, old := range m.Global.Body {
			if p, ok := old.(*model.Param); ok && p.Name == "default-lease-time" {
				m.Global.Body[i] = it.(model.GlobalItem)
			}
		}
		return nil
	}
}

func addHost(src string) func(*model.Model) error {
	return func(m *model.Model) error {
		h, _, err := model.FromFileNoSemantic(src)
		if err != nil {
			return err
		}
		m.Global.Body = append(m.Global.Body, h.Global.Body...)
		return nil
	}
}

func head(t *testing.T, st store.Store) store.Draft {
	t.Helper()
	d, err := st.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestBaselineRelative(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	ctx := context.Background()
	// Head 1 introduces a reservation in 192.168.3.0, which has no reverse
	// zone: a new C6 error, refused.
	_, err := p.Apply(ctx, ETag(d.HeadID), desc(), addHost("host c { hardware ethernet 00:00:00:00:00:03; fixed-address 192.168.3.10; }\n"))
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Status != http.StatusUnprocessableEntity || len(ref.Findings) == 0 || ref.Findings[0].Check != "S-ddns-zone" {
		t.Fatalf("new C6 gap: got %v", err)
	}
	if head(t, st).HeadID != d.HeadID {
		t.Fatal("refused write moved the head")
	}
	// The base's pre-existing errors (S-dup-mac:Host(a), and C6 for
	// 192.168.4.0) do not block an unrelated edit and are returned.
	r, err := p.Apply(ctx, ETag(d.HeadID), desc(), setLease(7200))
	if err != nil {
		t.Fatalf("unrelated edit: %v", err)
	}
	ids := map[string]bool{}
	for _, f := range r.PreExisting {
		ids[f.ID] = true
	}
	if !ids["S-dup-mac:Host(a)"] || len(r.PreExisting) < 2 {
		t.Errorf("pre-existing: %v", r.PreExisting)
	}
	if r.ETag != ETag(r.Draft.HeadID) || r.Draft.HeadID == d.HeadID || len(r.Draft.Changes) != 1 {
		t.Errorf("result: %+v", r)
	}
	rev, err := st.Revision(ctx, r.Draft.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	var m model.Model
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		t.Fatal(err)
	}
	out, err := render.SelfCheck(&m)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(out); rev.RenderedSHA256 != hex.EncodeToString(sum[:]) {
		t.Error("stored hash is not of SelfCheck output")
	}
	// Renaming a to b keeps the pre-existing dup-mac finding (now on b)
	// from counting as new: the pipeline finds the rename by the host's id.
	rename := func(m *model.Model) error {
		for _, it := range m.Global.Body {
			if h, ok := it.(*model.Host); ok && h.Name == "a" {
				h.Name = "b"
			}
		}
		return nil
	}
	r, err = p.Apply(ctx, r.ETag, desc(), rename)
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	// After the rename, an unrelated edit is still accepted.
	r, err = p.Apply(ctx, r.ETag, desc(), setLease(900))
	if err != nil {
		t.Fatalf("edit after rename: %v", err)
	}
	// A base error fixed in one write and reintroduced later is refused.
	setMAC := func(mac string) func(*model.Model) error {
		return func(m *model.Model) error {
			for _, it := range m.Global.Body {
				if h, ok := it.(*model.Host); ok && h.Name == "b" {
					for i, hi := range h.Body {
						if _, ok := hi.(*model.Hardware); ok {
							hw, err := validate.ParseStatement(validate.Host, "hardware ethernet "+mac)
							if err != nil {
								return err
							}
							h.Body[i] = hw.(model.HostItem)
						}
					}
				}
			}
			return nil
		}
	}
	r, err = p.Apply(ctx, r.ETag, desc(), setMAC("00:00:00:00:00:09"))
	if err != nil {
		t.Fatalf("fix dup-mac: %v", err)
	}
	if _, err := p.Apply(ctx, r.ETag, desc(), setMAC("00:00:00:00:00:01")); !errors.As(err, &ref) {
		t.Fatalf("reintroduced dup-mac: got %v", err)
	}
}

func TestNewFindings(t *testing.T) {
	e := func(id string) model.SemanticFinding {
		return model.SemanticFinding{ID: id, Severity: model.SeverityError}
	}
	base := []model.SemanticFinding{e("S-dup-mac:Host(a)"), e("S-x:Host(ab)")}
	next := []model.SemanticFinding{e("S-dup-mac:Host(b)"), e("S-x:Host(ab)"), e("S-new:Host(c)"),
		{ID: "S-w:Host(d)", Severity: model.SeverityWarning}}
	got := NewFindings(base, next, map[string]string{"a": "b"})
	if len(got) != 1 || got[0].ID != "S-new:Host(c)" {
		t.Errorf("got %v", got)
	}
}

type failCommit struct{ store.Store }

func (failCommit) Commit(context.Context, string, store.Revision, store.Change) (store.Draft, error) {
	return store.Draft{}, errors.New("disk on fire")
}

func TestRefusalsLeaveHead(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		edit   func(*model.Model) error
		status int
		fail   bool
	}{
		"L1": {func(*model.Model) error {
			_, errs := validate.ParseMAC("body.mac", "zz")
			return errs
		}, 400, false},
		"L2": {func(*model.Model) error {
			_, err := validate.ParseStatement(validate.Global, "default-lease-time 1; } host x {")
			return err
		}, 422, false},
		"Validate": {func(m *model.Model) error {
			m.Global.Body = append(m.Global.Body, nil)
			return nil
		}, 422, false},
		"L3": {addHost("host c { hardware ethernet 00:00:00:00:00:03; fixed-address 192.168.3.10; }\n"), 422, false},
		// The rendered result does not import again: the edit caused it.
		"Reimport": {func(m *model.Model) error {
			m.Global.Body = append(m.Global.Body, &model.Param{Name: "default-lease-time", Args: []model.Value{model.Text("x")}})
			return nil
		}, 422, false},
		// The renderer cannot render the result: an internal error.
		"SelfCheck": {func(m *model.Model) error {
			m.Global.Body = append(m.Global.Body, &model.Option{Op: "option", Name: "no-such-option", Values: []model.Value{model.Text("x")}})
			return nil
		}, 500, false},
		"Commit": {setLease(1), 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			var st store.Store = open(t)
			p, d := setup(t, st)
			if tc.fail {
				p.Store = failCommit{st}
			}
			_, err := p.Apply(ctx, ETag(d.HeadID), desc(), tc.edit)
			var ref *Refusal
			switch {
			case err == nil:
				t.Fatal("accepted")
			case tc.status != 0 && (!errors.As(err, &ref) || ref.Status != tc.status):
				t.Fatalf("got %v (%+v), want status %d", err, ref, tc.status)
			}
			if got := head(t, st); got.HeadID != d.HeadID || len(got.Changes) != 0 {
				t.Fatal("refused write changed the draft")
			}
		})
	}
}

func TestPreconditions(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	ctx := context.Background()
	if _, err := p.Apply(ctx, "", desc(), setLease(1)); !errors.Is(err, ErrNoPrecondition) {
		t.Errorf("missing: %v", err)
	}
	if _, err := p.Apply(ctx, ETag("nope"), desc(), setLease(1)); !errors.Is(err, ErrPrecondition) {
		t.Errorf("stale: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { _, errs[i] = p.Apply(ctx, ETag(d.HeadID), desc(), setLease(int64(100+i))) })
	}
	wg.Wait()
	ok, stale := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrPrecondition):
			stale++
		}
	}
	if ok != 1 || stale != 1 {
		t.Errorf("concurrent: %v", errs)
	}
	if n := len(head(t, st).Changes); n != 1 {
		t.Errorf("changes: %d", n)
	}
}

func TestComposeRenames(t *testing.T) {
	chs := []store.Change{{Renames: map[string]string{"a": "b", "x": "y"}}, {}, {Renames: map[string]string{"b": "c", "y": "x"}}, {Renames: map[string]string{"n": "m"}}}
	if got, want := ComposeRenames(chs), map[string]string{"a": "c", "n": "m"}; !maps.Equal(got, want) {
		t.Errorf("ComposeRenames = %v, want %v", got, want)
	}
}

// TestNoChangeCommitsNothing is Ruling R16: a write whose result equals the
// head (no semantic diff, no secret change) stores no revision and no
// change and returns the head's ETag with NoChange; a secret-only change is
// a change.
func TestNoChangeCommitsNothing(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d := setup(t, st)
	revs, _ := st.Revisions(ctx)
	r, err := p.Apply(ctx, ETag(d.HeadID), desc(), setLease(600))
	if err != nil {
		t.Fatal(err)
	}
	if !r.NoChange || r.ETag != ETag(d.HeadID) || r.Draft.HeadID != d.HeadID {
		t.Fatalf("no-op: NoChange %v, ETag %s, want %s", r.NoChange, r.ETag, ETag(d.HeadID))
	}
	if now, _ := st.Revisions(ctx); len(now) != len(revs) || len(head(t, st).Changes) != 0 {
		t.Fatalf("no-op stored: %d revisions (was %d), %d changes", len(now), len(revs), len(head(t, st).Changes))
	}
	key := addHost("key k { algorithm hmac-md5; secret \"QUFBQUFBQUFBQUFBQUFBQQ==\"; }\n")
	r, err = p.Apply(ctx, r.ETag, desc(), key)
	if err != nil || r.NoChange {
		t.Fatalf("add key: %v, NoChange %v", err, r.NoChange)
	}
	swap := func(m *model.Model) error {
		for _, it := range m.Global.Body {
			if k, ok := it.(*model.Key); ok {
				for _, ki := range k.Body {
					if pa, ok := ki.(*model.Param); ok && pa.Name == "secret" {
						pa.Args[0] = model.Secret("QkJCQkJCQkJCQkJCQkJCQg==")
					}
				}
			}
		}
		return nil
	}
	r2, err := p.Apply(ctx, r.ETag, desc(), swap)
	if err != nil || r2.NoChange || r2.ETag == r.ETag {
		t.Fatalf("secret-only change: %v, NoChange %v", err, r2.NoChange)
	}
}

// TestGroupKeySecretChange: a secret-only change of a base key inside a
// group commits (not a no-op) and the write's effects say secret-changed.
func TestGroupKeySecretChange(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d := setupFrom(t, st, base+"group {\n\tkey k { algorithm hmac-sha256; secret QUFBQQ==; }\n}\n")
	rotate := func(m *model.Model) error {
		g := m.Global.Body[len(m.Global.Body)-1].(*model.Group)
		g.Body[0].(*model.Key).Body[1].(*model.Param).Args[0] = model.Secret("QkJCQg==")
		return nil
	}
	r2, err := p.Apply(ctx, ETag(d.HeadID), desc(), rotate)
	if err != nil || r2.NoChange {
		t.Fatalf("rotate: %v, NoChange %v", err, r2.NoChange)
	}
	n := 0
	for _, e := range r2.Effects {
		if e.Kind == EffectSecretChanged && e.Subject == "Global/Group#0/Key(k)#0/secret" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("effects %+v", r2.Effects)
	}
}

func setProfiles(v string) func(*model.Model) error {
	return func(m *model.Model) error {
		m.Profiles = map[string]json.RawMessage{"x": json.RawMessage(v)}
		return nil
	}
}

// TestApplyProfileOnlyChange (leg 9a): a change to profile data alone is a
// change; the same edit again is not.
func TestApplyProfileOnlyChange(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d := setup(t, st)
	r, err := p.Apply(ctx, ETag(d.HeadID), desc(), setProfiles(`{"k":1}`))
	if err != nil || r.NoChange || r.ETag == ETag(d.HeadID) {
		t.Fatalf("profile-only edit: %+v, %v; want a commit", r, err)
	}
	r2, err := p.Apply(ctx, r.ETag, desc(), setProfiles(`{"k": 1}`))
	if err != nil || !r2.NoChange || r2.ETag != r.ETag {
		t.Fatalf("identical profile edit: %+v, %v; want NoChange", r2, err)
	}
}

// TestDriftIgnoresProfiles (leg 9a): drift compares the global region only.
func TestDriftIgnoresProfiles(t *testing.T) {
	m, _, err := model.FromFile(base)
	if err != nil {
		t.Fatal(err)
	}
	m.Profiles = map[string]json.RawMessage{"x": json.RawMessage(`{"k":1}`)}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	if eq, err := live.SemanticallyEqual(m, out); err != nil || !eq {
		t.Fatalf("drift with profiles: equal %v, %v", eq, err)
	}
}

// A renderer that loses a marker must fail the write: the file would not
// carry the entity's id.
func TestWriteRefusedWhenMarkerLost(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d := setup(t, st)
	restore := render.SetRenderHook(func(b []byte) []byte {
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "# mooring-id:") {
				lines = append(lines[:i], lines[i+1:]...)
				break
			}
		}
		return []byte(strings.Join(lines, "\n"))
	})
	defer restore()
	_, err := p.Apply(ctx, ETag(d.HeadID), desc(), setLease(1))
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Status != 500 || !strings.Contains(err.Error()+fmt.Sprint(ref), "id not recovered") {
		t.Fatalf("got %v (%+v), want a self-check refusal naming id not recovered", err, ref)
	}
	if got := head(t, st); got.HeadID != d.HeadID || len(got.Changes) != 0 {
		t.Fatal("refused write changed the draft")
	}
}

func hostNamed(t *testing.T, m *model.Model, name string) *model.Host {
	t.Helper()
	for _, it := range m.Global.Body {
		if h, ok := it.(*model.Host); ok && h.Name == name {
			return h
		}
	}
	t.Fatalf("no host %s", name)
	return nil
}

func TestHostRenames(t *testing.T) {
	st := open(t)
	_, d := setup(t, st)
	rev, err := st.Revision(context.Background(), d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	dec := func() *model.Model {
		m := new(model.Model)
		if err := m.UnmarshalJSON(rev.Model); err != nil {
			t.Fatal(err)
		}
		return m
	}
	from := dec()
	to := dec()
	if got := HostRenames(from, to); got != nil {
		t.Errorf("same models: %v", got)
	}
	hostNamed(t, to, "a").Name = "b"
	if got, want := HostRenames(from, to), map[string]string{"a": "b"}; !maps.Equal(got, want) {
		t.Errorf("rename = %v, want %v", got, want)
	}
	// A host removed and another added with the old name is no rename.
	to = dec()
	old := hostNamed(t, to, "a")
	for i, it := range to.Global.Body {
		if it == model.GlobalItem(old) {
			to.Global.Body[i] = &model.Host{Name: "a", ID: model.NewID(model.KindHost)}
		}
	}
	if got := HostRenames(from, to); got != nil {
		t.Errorf("replaced host: %v", got)
	}
}

func TestSummaryNamesIDs(t *testing.T) {
	st := open(t)
	p, d := setup(t, st)
	ctx := context.Background()
	rev, err := st.Revision(ctx, d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		t.Fatal(err)
	}
	id := hostNamed(t, m, "a").ID
	dd := desc()
	dd.Summary = "edit reservation " + id
	r, err := p.Apply(ctx, ETag(d.HeadID), dd, setLease(7200))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Draft.Changes[len(r.Draft.Changes)-1].Summary; got != "edit reservation a" {
		t.Errorf("summary = %q", got)
	}
	dd.Summary = "rename reservation " + id + " to b"
	r, err = p.Apply(ctx, r.ETag, dd, func(m *model.Model) error { hostNamed(t, m, "a").Name = "b"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Draft.Changes[len(r.Draft.Changes)-1].Summary; got != "rename reservation a to b" {
		t.Errorf("rename summary = %q", got)
	}
	dd.Summary = "delete reservation " + id
	r, err = p.Apply(ctx, r.ETag, dd, func(m *model.Model) error {
		m.Global.Body = slices.DeleteFunc(m.Global.Body, func(it model.GlobalItem) bool { h, ok := it.(*model.Host); return ok && h.ID == id })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Draft.Changes[len(r.Draft.Changes)-1].Summary; got != "delete reservation b" {
		t.Errorf("delete summary = %q", got)
	}
}

// TestPrepareSeesLockedModels: Prepare gets the current head (holding the
// entity the previous Apply committed) and the base, for Apply and Preview;
// its refusal aborts with its status and nothing committed.
func TestPrepareSeesLockedModels(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	p, d0 := setup(t, st)
	if _, err := p.Apply(ctx, ETag(d0.HeadID), desc(), addHost("host n { hardware ethernet 00:00:00:00:00:09; fixed-address 192.168.1.50; }")); err != nil {
		t.Fatal(err)
	}
	d1 := head(t, st)
	var gotHead, gotBase *model.Model
	prep := func(h, b *model.Model) error { gotHead, gotBase = h, b; return nil }
	hasN := func(m *model.Model) bool {
		if m == nil {
			return false
		}
		for _, it := range m.Global.Body {
			if h, ok := it.(*model.Host); ok && h.Name == "n" {
				return true
			}
		}
		return false
	}
	ds := desc()
	ds.Prepare = prep
	if _, err := p.Preview(ctx, ETag(d1.HeadID), ds, setLease(777)); err != nil {
		t.Fatal(err)
	}
	if !hasN(gotHead) || hasN(gotBase) {
		t.Errorf("Preview: head has n = %v, base has n = %v", hasN(gotHead), hasN(gotBase))
	}
	gotHead, gotBase = nil, nil
	if _, err := p.Apply(ctx, ETag(d1.HeadID), ds, setLease(777)); err != nil {
		t.Fatal(err)
	}
	if !hasN(gotHead) || gotBase == nil || hasN(gotBase) {
		t.Errorf("Apply: head has n = %v, base has n = %v", hasN(gotHead), hasN(gotBase))
	}
	d2 := head(t, st)
	ds.Prepare = func(h, b *model.Model) error {
		return &Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "id", Code: "id_taken", Message: "m"}}}
	}
	_, err := p.Apply(ctx, ETag(d2.HeadID), ds, setLease(888))
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Status != http.StatusConflict || len(ref.Errors) != 1 || ref.Errors[0].Code != "id_taken" {
		t.Fatalf("got %v", err)
	}
	if head(t, st).HeadID != d2.HeadID {
		t.Error("a refused Prepare committed")
	}
}
