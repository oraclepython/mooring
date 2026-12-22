package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
)

// impactFx is the imported fixture with the impact route registered, and its
// draft model (ids included).
type impactFx struct {
	*fixture
	m *model.Model
}

func newImpactFx(t *testing.T) *impactFx {
	t.Helper()
	f, _ := importFixture(t)
	f.srv.RegisterImpact()
	w := f.do("GET", "/v1/export", f.authHdr(), "")
	var m model.Model
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return &impactFx{f, &m}
}

func (f *impactFx) reload(t *testing.T) {
	t.Helper()
	w := f.do("GET", "/v1/export", f.authHdr(), "")
	var m model.Model
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	f.m = &m
}

func (f *impactFx) hostID(t *testing.T, name string) string {
	t.Helper()
	for _, e := range model.MooringIDs(f.m) {
		if h, ok := e.Item.(*model.Host); ok && h.Name == name {
			return h.ID
		}
	}
	t.Fatalf("no host %s", name)
	return ""
}

func (f *impactFx) subnetID(t *testing.T, key string) string {
	t.Helper()
	for _, e := range model.MooringIDs(f.m) {
		if s, ok := e.Item.(*model.Subnet); ok && model.SubnetKey(s) == key {
			return s.ID
		}
	}
	t.Fatalf("no subnet %s", key)
	return ""
}

type tNote struct {
	Kind, Name, Value, Origin, Note string
	From                            *struct {
		Kind string
		ID   *string
		Name string
	}
}

func (f *impactFx) notes(t *testing.T, id string) (kind string, notes []tNote) {
	t.Helper()
	path := "/v1/impact"
	if id != "" {
		path += "?id=" + id
	}
	w := f.do("GET", path, f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
	}
	var body struct {
		ID    *string
		Kind  string
		Notes []tNote
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Notes == nil || !strings.Contains(w.Body.String(), `"notes":[`) {
		t.Fatalf("notes is not an array: %s", w.Body.String())
	}
	return body.Kind, body.Notes
}

func pick(t *testing.T, ns []tNote, name, origin string) tNote {
	t.Helper()
	for _, n := range ns {
		if n.Name == name && n.Origin == origin {
			return n
		}
	}
	t.Fatalf("no %s note for %s", origin, name)
	return tNote{}
}

func TestImpactGlobal(t *testing.T) {
	f := newImpactFx(t)
	kind, ns := f.notes(t, "")
	if kind != "global" {
		t.Fatalf("kind %q", kind)
	}
	n := pick(t, ns, "domain-name-servers", "here")
	for _, want := range []string{"Overridden for", "subnet 192.168.30.0/24", "subnet 192.168.40.0/24"} {
		if !strings.Contains(n.Note, want) {
			t.Errorf("domain-name-servers note %q lacks %q", n.Note, want)
		}
	}
	// default-lease-time: the global statement is the one every placed
	// host and pool takes unless a scope below sets it. The fixture has 2 pools
	// and 70 hosts and none of them sets it, so all 72 take it.
	n = pick(t, ns, "default-lease-time", "here")
	if n.Note != impactDefaultLeaseNote {
		t.Errorf("default-lease-time note %q, want %q", n.Note, impactDefaultLeaseNote)
	}
	if n.Value != "86400" || n.From != nil {
		t.Errorf("value %q from %v", n.Value, n.From)
	}
	// the same count, computed here from the draft
	pools, hosts := 0, 0
	for _, e := range model.MooringIDs(f.m) {
		eff, err := semantic.Effective(f.m, e.Item)
		if err != nil {
			continue
		}
		if v, ok := eff["default-lease-time"]; ok && strings.HasPrefix(v.From, "Global/") {
			switch e.Item.(type) {
			case *model.Pool:
				pools++
			case *model.Host:
				hosts++
			}
		}
	}
	if pools == 0 && hosts == 0 {
		t.Fatal("nobody takes default-lease-time from the global scope")
	}
	if got := "Takes effect for " + plural(pools, "pool") + joinAnd(hosts, pools, plural(hosts, "reservation")) + "."; got != n.Note {
		t.Errorf("computed %q, note %q", got, n.Note)
	}
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return itoa(n) + " " + w + "s"
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func joinAnd(a, b int, s string) string {
	if a == 0 {
		return ""
	}
	if b == 0 {
		return s
	}
	return " and " + s
}

func TestImpactGlobalServerWide(t *testing.T) {
	f := newImpactFx(t)
	_, ns := f.notes(t, "")
	if n := pick(t, ns, "log-facility", "here"); n.Note != "Server-wide: dhcpd reads it once at start; it takes effect when the next deploy restarts dhcpd." {
		t.Errorf("log-facility: %q", n.Note)
	}
	if n := pick(t, ns, "authoritative", "here"); n.Note != "dhcpd reads it per subnet or shared network, not per client." {
		t.Errorf("authoritative: %q", n.Note)
	}
}

func TestImpactHost(t *testing.T) {
	f := newImpactFx(t)
	kind, ns := f.notes(t, f.hostID(t, "host002"))
	if kind != "host" {
		t.Fatalf("kind %q", kind)
	}
	// host002 sets domain-name-servers itself; nothing is below a host, so it
	// is its own one taker.
	n := pick(t, ns, "domain-name-servers", "here")
	if n.Note != impactHostDNSNote {
		t.Errorf("domain-name-servers: %q", n.Note)
	}
	if n := pick(t, ns, "ddns-txt", "here"); n.Kind != "verbatim" || n.Note != "Kept as written: Mooring does not know this statement's effect." {
		t.Errorf("ddns-txt: %+v", n)
	}
	n = pick(t, ns, "default-lease-time", "inherited")
	if n.Note != "Inherited from the global scope, where it is 86400." || n.From == nil || n.From.Kind != "global" || n.From.ID != nil || n.From.Name != "the global scope" {
		t.Errorf("default-lease-time: %+v", n)
	}
	n = pick(t, ns, "routers", "inherited")
	if n.From == nil || n.From.Name != "subnet 192.168.30.0/24" || n.Kind != "option" || !strings.HasPrefix(n.Note, "Inherited from subnet 192.168.30.0/24, where it is ") {
		t.Errorf("routers: %+v", n)
	}
}

func TestImpactSubnet(t *testing.T) {
	f := newImpactFx(t)
	_, ns := f.notes(t, f.subnetID(t, "192.168.30.0_24"))
	n := pick(t, ns, "routers", "here")
	if n.Note != impactSubnetRoutersNote {
		t.Errorf("routers: %q", n.Note)
	}
	n = pick(t, ns, "default-lease-time", "inherited")
	if n.From == nil || n.From.Kind != "global" || n.Note != "Inherited from the global scope, where it is 86400." {
		t.Errorf("default-lease-time: %+v", n)
	}
}

// apply runs edit on the draft through the pipeline.
func (f *impactFx) apply(t *testing.T, edit func(*model.Model) error) {
	t.Helper()
	tag := f.do("GET", "/v1/draft", f.authHdr(), "").Header().Get("ETag")
	if _, err := f.srv.pipeline.Apply(t.Context(), tag, draft.ChangeDesc{Method: "PATCH", Path: "/v1/impact-test", Summary: "impact test"}, edit); err != nil {
		t.Fatal(err)
	}
	f.reload(t)
}

// TestImpactNoEffectInPool: the draft refuses a statement dhcpd ignores in its
// scope (L2-no-effect), so the note cannot be reached through the API; it is
// checked on a model built in memory.
func TestImpactNoEffectInPool(t *testing.T) {
	m, _, err := model.FromFile("subnet 10.0.0.0 netmask 255.255.255.0 {\n pool {\n  range 10.0.0.10 10.0.0.20;\n }\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	var pool *model.Pool
	for _, e := range model.MooringIDs(m) {
		if p, ok := e.Item.(*model.Pool); ok {
			pool = p
		}
	}
	pool.Body = append(pool.Body, &model.Param{Name: "always-reply-rfc1048", Args: []model.Value{model.Identifier("true")}})
	_, path, _ := model.FindByID(m, pool.ID)
	im := &impactor{m: m, sc: impactScope{id: pool.ID, kind: "pool", item: pool, path: path, sc: catalogue.Pool}, ids: model.MooringIDs(m)}
	ns, err := im.run()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range ns {
		if n.Name == "always-reply-rfc1048" {
			if !strings.HasPrefix(n.Note, "dhcpd accepts this here but ignores it; it has effect in: ") {
				t.Errorf("note %q", n.Note)
			}
			return
		}
	}
	t.Fatalf("no note: %+v", ns)
}

func TestImpactClass(t *testing.T) {
	f := newImpactFx(t)
	var id string
	f.apply(t, func(m *model.Model) error {
		c := &model.Class{ID: model.NewID(model.KindClass), Keyword: "class", Name: "impact-test",
			Body: []model.ClassItem{&model.Option{Op: model.OpOption, Space: "dhcp", Name: "routers", Values: []model.Value{model.Addr{IP: netip.MustParseAddr("192.168.30.1")}}}}}
		id = c.ID
		m.Global.Body = append(m.Global.Body, c)
		return nil
	})
	kind, ns := f.notes(t, id)
	if kind != "class" {
		t.Fatalf("kind %q", kind)
	}
	n := pick(t, ns, "routers", "here")
	if n.Note != "Applies to clients that match this class, wherever they are." {
		t.Errorf("note %q", n.Note)
	}
}

func TestImpactErrors(t *testing.T) {
	f := newImpactFx(t)
	for _, c := range []struct {
		id   string
		code int
		typ  string
	}{
		{"nope", 400, "invalid_id"},
		{model.NewID(model.KindKey), 400, "wrong_kind"},
		{model.NewID(model.KindHost), 404, ""},
	} {
		w := f.do("GET", "/v1/impact?id="+c.id, f.authHdr(), "")
		if w.Code != c.code || (c.typ != "" && !strings.Contains(w.Body.String(), c.typ)) {
			t.Errorf("id %s: %d %s", c.id, w.Code, w.Body.String())
		}
	}
	w := f.do("GET", "/v1/impact", f.authHdr(), "")
	if got, want := w.Header().Get("ETag"), f.do("GET", "/v1/draft", f.authHdr(), "").Header().Get("ETag"); got == "" || got != want {
		t.Errorf("ETag %q, draft %q", got, want)
	}
}

const (
	impactDefaultLeaseNote  = "Takes effect for 2 pools and 70 reservations."
	impactHostDNSNote       = "Takes effect for 1 reservation."
	impactSubnetRoutersNote = "Takes effect for 1 pool and 12 reservations."
)

func ltParam(name string, n uint32) *model.Param {
	return &model.Param{Name: name, Args: []model.Value{model.LeaseTime{Seconds: n}}}
}

func (f *impactFx) globalLeaseNote(t *testing.T) string {
	t.Helper()
	_, ns := f.notes(t, "")
	for _, n := range ns {
		if n.Name == "default-lease-time" && n.Origin == "here" && n.Value == "86400" {
			return n.Note
		}
	}
	t.Fatalf("no global default-lease-time 86400 note: %+v", ns)
	return ""
}

func TestImpactClassConditional(t *testing.T) {
	f := newImpactFx(t)
	f.apply(t, func(m *model.Model) error {
		m.Global.Body = append(m.Global.Body, &model.Class{ID: model.NewID(model.KindClass), Keyword: "class", Name: "impact-cls",
			Body: []model.ClassItem{ltParam("default-lease-time", 600)}})
		return nil
	})
	want := "Takes effect for 2 pools and 70 reservations. Clients matching class impact-cls may get another value."
	if got := f.globalLeaseNote(t); got != want {
		t.Fatalf("note %q, want %q", got, want)
	}
	f.apply(t, func(m *model.Model) error {
		for _, e := range model.MooringIDs(m) {
			if s, ok := e.Item.(*model.Subnet); ok && model.SubnetKey(s) == "192.168.30.0_24" {
				s.Body = append(s.Body, ltParam("default-lease-time", 300))
			}
		}
		return nil
	})
	got := f.globalLeaseNote(t)
	for _, w := range []string{"Overridden for 1 pool and 12 reservations by subnet 192.168.30.0/24.",
		"Clients matching class impact-cls may get another value."} {
		if !strings.Contains(got, w) {
			t.Errorf("note %q lacks %q", got, w)
		}
	}
}

func memImpact(t *testing.T, conf string) (*impactor, []impactNote) {
	t.Helper()
	m, _, err := model.FromFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	im := &impactor{m: m, sc: impactScope{kind: "global", item: m.Global, path: "Global", sc: catalogue.Global}, ids: model.MooringIDs(m)}
	ns, err := im.run()
	if err != nil {
		t.Fatal(err)
	}
	return im, ns
}

func TestImpactLaterStatementHere(t *testing.T) {
	im, _ := memImpact(t, "max-lease-time 100;\nsubnet 10.0.0.0 netmask 255.255.255.0 {\n pool {\n  range 10.0.0.10 10.0.0.20;\n }\n}\n")
	im.m.Global.Body = slices.Insert(im.m.Global.Body, 1, model.GlobalItem(ltParam("max-lease-time", 200)))
	im = &impactor{m: im.m, sc: im.sc, ids: model.MooringIDs(im.m)}
	ns, err := im.run()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range ns {
		if n.Name == "max-lease-time" && n.Origin == "here" {
			got = append(got, n.Note)
		}
	}
	want := []string{"A later statement in this scope replaces it.", "Takes effect for 1 pool."}
	if !slices.Equal(got, want) {
		t.Fatalf("notes %q, want %q", got, want)
	}
}

func TestImpactNameListCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("max-lease-time 100;\n")
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&b, "subnet 10.0.%d.0 netmask 255.255.255.0 {\n max-lease-time 50;\n pool {\n  range 10.0.%d.10 10.0.%d.20;\n }\n}\n", i, i, i)
	}
	_, ns := memImpact(t, b.String())
	var n impactNote
	for _, c := range ns {
		if c.Name == "max-lease-time" && c.Origin == "here" {
			n = c
		}
	}
	if !strings.HasPrefix(n.Note, "Overridden for 6 pools by ") || !strings.HasSuffix(n.Note, " and 1 more.") {
		t.Fatalf("note %q", n.Note)
	}
}

func TestImpactOccurrence(t *testing.T) {
	im, _ := memImpact(t, "max-lease-time 100;\nsubnet 10.0.0.0 netmask 255.255.255.0 {\n}\n")
	im.m.Global.Body = append(im.m.Global.Body, ltParam("max-lease-time", 200),
		&model.Verbatim{Words: []string{"ddns-txt", "a"}}, &model.Verbatim{Words: []string{"ddns-txt", "b"}},
		&model.Verbatim{Words: []string{"other-thing"}})
	im = &impactor{m: im.m, sc: im.sc, ids: model.MooringIDs(im.m)}
	ns, err := im.run()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]int{}
	for _, n := range ns {
		if n.Origin == "here" {
			got[n.Kind+" "+n.Name] = append(got[n.Kind+" "+n.Name], n.Occurrence)
		}
	}
	for k, want := range map[string][]int{"parameter max-lease-time": {0, 1}, "verbatim ddns-txt": {0, 1}, "verbatim other-thing": {0}} {
		if !slices.Equal(got[k], want) {
			t.Errorf("%s: occurrences %v, want %v", k, got[k], want)
		}
	}
}

// TestImpactSkipsBadTarget: one target that cannot be evaluated is left
// out, counted in "skipped" and logged without the error's text.
func TestImpactSkipsBadTarget(t *testing.T) {
	f := newImpactFx(t)
	var buf bytes.Buffer
	f.srv.log = slog.New(slog.NewTextHandler(&buf, nil))
	var bad string
	for _, e := range model.MooringIDs(f.m) {
		if h, ok := e.Item.(*model.Host); ok {
			bad = h.ID
			break
		}
	}
	real := effective
	t.Cleanup(func() { effective = real })
	effective = func(m *model.Model, target any) (map[string]semantic.Value, error) {
		if h, ok := target.(*model.Host); ok && h.ID == bad {
			return nil, errors.New("boom-secret-text")
		}
		return real(m, target)
	}
	w := f.do("GET", "/v1/impact", f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var body struct {
		Skipped int
		Notes   []tNote
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Skipped != 1 || len(body.Notes) == 0 {
		t.Errorf("skipped %d, notes %d", body.Skipped, len(body.Notes))
	}
	if !strings.Contains(buf.String(), "impact: a target was left out") || strings.Contains(buf.String(), "boom-secret-text") {
		t.Errorf("log: %s", buf.String())
	}
}

func TestImpactUnknownPermit(t *testing.T) {
	m, _, err := model.FromFile("max-lease-time 100;\n")
	if err != nil {
		t.Fatal(err)
	}
	im := &impactor{m: m, sc: impactScope{kind: "global", item: m.Global, path: "Global", sc: catalogue.Global}, ids: model.MooringIDs(m)}
	got, err := im.hereNote(&model.Permit{Keyword: "made-up"}, "", "Global")
	if err != nil || got != "Mooring does not know this permit's effect." {
		t.Errorf("%q %v", got, err)
	}
}

// TestImpactRedaction is a guard only. Impact notes carry names, values and
// counts, never key statements, and the draft model the handler reads holds
// the key's secret as "[REDACTED]" (a mutation that appends the secret to a
// note cannot produce fakeSecretA). The test fails only if a future note
// starts to carry key text that is not redacted at its source.
func TestImpactRedaction(t *testing.T) {
	f := newImpactFx(t)
	f.apply(t, func(m *model.Model) error {
		k, _, err := model.FromFile("key k9 {\n algorithm hmac-sha256;\n secret \"" + fakeSecretA + "\";\n}\n")
		if err != nil {
			return err
		}
		m.Global.Body = append(m.Global.Body, k.Global.Body...)
		m.Global.Body = append(m.Global.Body, ltParam("min-lease-time", 777))
		return nil
	})
	w := f.do("GET", "/v1/impact", f.authHdr(), "")
	if w.Code != 200 || strings.Contains(w.Body.String(), fakeSecretA) || !strings.Contains(w.Body.String(), "min-lease-time") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
}

func TestImpactPoolCounts(t *testing.T) {
	_, ns := memImpactScope(t, "subnet 10.0.0.0 netmask 255.255.255.0 {\n max-lease-time 100;\n pool {\n  range 10.0.0.10 10.0.0.20;\n }\n pool {\n  range 10.0.0.30 10.0.0.40;\n  max-lease-time 200;\n }\n}\n")
	var got []string
	for _, n := range ns {
		if n.Name == "max-lease-time" && n.Origin == "here" {
			got = append(got, n.Note)
		}
	}
	all := strings.Join(got, " | ")
	if !strings.Contains(all, "Takes effect for 1 pool") || !strings.Contains(all, "Overridden for 1 pool by") {
		t.Errorf("%q", all)
	}
}

// memImpactScope runs the impact of the first subnet of conf.
func memImpactScope(t *testing.T, conf string) (*impactor, []impactNote) {
	t.Helper()
	m, _, err := model.FromFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	var sub *model.Subnet
	for _, e := range model.MooringIDs(m) {
		if s, ok := e.Item.(*model.Subnet); ok {
			sub = s
			break
		}
	}
	_, path, _ := model.FindByID(m, sub.ID)
	im := &impactor{m: m, sc: impactScope{id: sub.ID, kind: "subnet", item: sub, path: path, sc: catalogue.Subnet}, ids: model.MooringIDs(m)}
	ns, err := im.run()
	if err != nil {
		t.Fatal(err)
	}
	return im, ns
}

// TestImpactNilLogSkips: an impactor built without a logger counts a bad
// target and does not panic.
func TestImpactNilLogSkips(t *testing.T) {
	m, _, err := model.FromFile("subnet 10.0.0.0 netmask 255.255.255.0 {\n pool {\n  range 10.0.0.10 10.0.0.20;\n }\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	real := effective
	t.Cleanup(func() { effective = real })
	effective = func(*model.Model, any) (map[string]semantic.Value, error) { return nil, errors.New("boom") }
	im := &impactor{m: m, ids: model.MooringIDs(m)}
	if err := im.load(); err != nil || im.skipped != 1 {
		t.Errorf("skipped %d, err %v", im.skipped, err)
	}
}

// TestImpactEffectiveNotPlaced: ErrNotPlaced from effective is left out
// silently, as from Chain: not counted.
func TestImpactEffectiveNotPlaced(t *testing.T) {
	m, _, err := model.FromFile("subnet 10.0.0.0 netmask 255.255.255.0 {\n pool {\n  range 10.0.0.10 10.0.0.20;\n }\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	real := effective
	t.Cleanup(func() { effective = real })
	effective = func(*model.Model, any) (map[string]semantic.Value, error) { return nil, semantic.ErrNotPlaced }
	im := &impactor{m: m, ids: model.MooringIDs(m)}
	if err := im.load(); err != nil || im.skipped != 0 || len(im.targets) != 0 {
		t.Errorf("skipped %d targets %d err %v", im.skipped, len(im.targets), err)
	}
}
