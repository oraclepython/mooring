package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

const marker = "BODY-MARKER-7f3a"

// auditRecorder is a store that records audit entries.
type auditRecorder struct {
	store.Store
	mu      sync.Mutex
	entries []store.AuditEntry
	failErr error
}

func (a *auditRecorder) Audit(ctx context.Context, e store.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	if a.failErr != nil {
		return a.failErr
	}
	return a.Store.Audit(ctx, e)
}

type fixture struct {
	srv   *Server
	audit *auditRecorder
	logs  *bytes.Buffer
	token string
	tokID string
	dir   string // the store's folder
	// byID, when set, keeps do from translating reservation names in
	// paths into ids (a test of the name paths themselves).
	byID bool
}

var resName = regexp.MustCompile(`/v1/reservations/([A-Za-z0-9_.-]+)`)

// hostIDs is the id of each host of the draft head, by name.
func (f *fixture) hostIDs() map[string]string {
	ctx := context.Background()
	d, err := f.srv.store.Draft(ctx)
	if err != nil {
		return nil
	}
	m, _, err := f.srv.pipeline.Revision(ctx, d.HeadID)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, h := range findHosts(m) {
		out[h.host.Name] = h.host.ID
	}
	return out
}

var (
	subKeyPoolRe  = regexp.MustCompile(`/v1/subnets/([0-9][0-9.]*_[0-9a-z.]+)/pools/([0-9][0-9.]*(?:-[0-9.]+)?)`)
	subKeyPoolsRe = regexp.MustCompile(`^/v1/subnets/([0-9][0-9.]*_[0-9a-z.]+)/pools$`)
	subKeyRe      = regexp.MustCompile(`/v1/(profile/)?subnets/([0-9][0-9.]*_[0-9a-z.]+)`)
	postPoolRe    = regexp.MustCompile(`"path":\s*"/v1/subnets/([0-9][0-9.]*_[0-9a-z.]+)/pools",\s*"body":\s*\{(\s*\})?`)
)

// subnetIDs is the id of each subnet of the draft head by key, and of each
// pool by "subnet key/pool key".
func (f *fixture) subnetIDs() (subs, pools map[string]string) {
	ctx := context.Background()
	d, err := f.srv.store.Draft(ctx)
	if err != nil {
		return nil, nil
	}
	m, _, err := f.srv.pipeline.Revision(ctx, d.HeadID)
	if err != nil {
		return nil, nil
	}
	subs, pools = map[string]string{}, map[string]string{}
	for _, sa := range findSubnets(m) {
		k := model.SubnetKey(sa.subnet)
		if _, dup := subs[k]; !dup {
			subs[k] = sa.subnet.ID
		}
		for _, it := range sa.subnet.Body {
			if p, ok := it.(*model.Pool); ok {
				pools[k+"/"+model.PoolKey(p)] = p.ID
			}
		}
	}
	return subs, pools
}

func (f *fixture) subnetIDsOnly() map[string]string { subs, _ := f.subnetIDs(); return subs }

// ids is s with each /v1/reservations/NAME, /v1/subnets/KEY and
// /v1/subnets/KEY/pools/RANGE (in a path or in a batch body) whose name is
// one of the draft head's turned into the entity's id: the legacy tests are
// written by name and the API takes ids. A POST to /v1/subnets/KEY/pools
// becomes a POST to /v1/pools with the subnet's id in the body (a batch
// operation too); a GET of it, /v1/pools?subnet=ID. A name that is no
// entity (or already an id) stays as written.
func (f *fixture) ids(s string) string {
	if f.byID || !strings.Contains(s, "/v1/") {
		return s
	}
	if strings.Contains(s, "/v1/reservations/") {
		ids := f.hostIDs()
		s = resName.ReplaceAllStringFunc(s, func(m string) string {
			name := m[len("/v1/reservations/"):]
			if id, ok := ids[name]; ok {
				return "/v1/reservations/" + id
			}
			return m
		})
	}
	s = f.famPaths(s)
	if !strings.Contains(s, "/v1/subnets/") && !strings.Contains(s, "/v1/profile/subnets/") {
		return s
	}
	subs, pools := f.subnetIDs()
	s = postPoolRe.ReplaceAllStringFunc(s, func(m string) string {
		g := postPoolRe.FindStringSubmatch(m)
		id, ok := subs[g[1]]
		if !ok {
			return m
		}
		out := `"path":"/v1/pools","body":{"subnet":"` + id + `"`
		if g[2] == "" {
			return out + ","
		}
		return out + "}"
	})
	s = subKeyPoolRe.ReplaceAllStringFunc(s, func(m string) string {
		g := subKeyPoolRe.FindStringSubmatch(m)
		if id, ok := pools[g[1]+"/"+g[2]]; ok {
			return "/v1/pools/" + id
		}
		return m
	})
	return subKeyRe.ReplaceAllStringFunc(s, func(m string) string {
		g := subKeyRe.FindStringSubmatch(m)
		if id, ok := subs[g[2]]; ok {
			return "/v1/" + g[1] + "subnets/" + id
		}
		return m
	})
}

var (
	famRe     = regexp.MustCompile(`/v1/(shared-networks|groups|classes|failover-peers|keys|zones|option-spaces|option-definitions)/([^/"?\s]+)`)
	subKeyRe2 = regexp.MustCompile(`/v1/classes/([^/"?\s]+)/subclasses/([^/"?\s]+)`)
	subPostRe = regexp.MustCompile(`"path":\s*"/v1/classes/([^/"?\s]+)/subclasses",\s*"body":\s*\{(\s*\})?`)
	subListRe = regexp.MustCompile(`^/v1/classes/([^/?]+)/subclasses$`)
	famKindOf = map[string]model.Kind{"shared-networks": model.KindSharedNetwork, "groups": model.KindGroup, "classes": model.KindClass, "failover-peers": model.KindFailoverPeer,
		"keys": model.KindKey, "zones": model.KindZone, "option-spaces": model.KindOptionSpace, "option-definitions": model.KindOptionDef}
)

// famIDs is the id of each shared network, named group, class and failover
// peer of the draft head, by "family/name".
func (f *fixture) famIDs() (ids map[string]string, subs []subclassAt, classes map[string]string) {
	ctx := context.Background()
	d, err := f.srv.store.Draft(ctx)
	if err != nil {
		return nil, nil, nil
	}
	m, _, err := f.srv.pipeline.Revision(ctx, d.HeadID)
	if err != nil {
		return nil, nil, nil
	}
	ids, classes = map[string]string{}, map[string]string{}
	for _, x := range model.MooringIDs(m) {
		switch n := x.Item.(type) {
		case *model.SharedNetwork:
			ids["shared-networks/"+n.Name] = n.ID
		case *model.Group:
			if n.Name != "" {
				ids["groups/"+n.Name] = n.ID
			}
		case *model.Class:
			ids["classes/"+string(n.Name)] = n.ID
			classes[string(n.Name)] = n.ID
		case *model.FailoverPeer:
			ids["failover-peers/"+string(n.Name)] = n.ID
		case *model.Subclass:
			subs = append(subs, subclassAt{sc: n})
		case *model.Key:
			ids["keys/"+keyID(n.Name)] = n.ID
		case *model.Zone:
			ids["zones/"+zoneID(n.Name)] = n.ID
		case *model.OptionSpace:
			ids["option-spaces/"+strings.ToLower(n.Name)] = n.ID
		case *model.OptionDefinition:
			ids["option-definitions/"+defKey(n)] = n.ID
		}
	}
	return ids, subs, classes
}

// famID is the id the name of a family's entity stands for; a name no
// entity has stands for an id of the kind that no entity has (a 404).
func famID(ids map[string]string, fam, name string) string {
	if n, err := url.PathUnescape(name); err == nil {
		name = n
	}
	if id, ok := ids[fam+"/"+name]; ok {
		return id
	}
	if id, ok := ids[fam+"/"+zoneID(name)]; ok && (fam == "keys" || fam == "zones" || fam == "option-spaces" || fam == "option-definitions") {
		return id // dhcpd folds the case of these names
	}
	if k, ok := famKindOf[fam]; ok {
		if _, isID := model.ParseID(name); !isID {
			return model.DerivedID(k, "no such "+name)
		}
	}
	return name
}

// subID is the id of the subclass of the class named class with the data
// key (any spelling of the same bytes), or an id no entity has.
func subID(subs []subclassAt, class, key string) string {
	if k, err := url.PathUnescape(key); err == nil {
		key = k
	}
	if data, ok := parseSubclassData(key); ok {
		for _, sa := range subs {
			if string(sa.sc.Class) == class && bytes.Equal(dataBytes(sa.sc.Data), dataBytes(data)) {
				return sa.sc.ID
			}
		}
	}
	return model.DerivedID(model.KindSubclass, "no such "+class+"/"+key)
}

// famPaths turns the name paths of shared networks, groups, classes,
// failover peers, keys, zones, option spaces and option definitions, and the nested subclass paths, in s into id paths. A POST
// to /v1/classes/NAME/subclasses becomes a POST to /v1/subclasses with the
// class's id in the body (a batch operation too).
func (f *fixture) famPaths(s string) string {
	if !strings.Contains(s, "/v1/shared-networks/") && !strings.Contains(s, "/v1/groups/") && !strings.Contains(s, "/v1/classes/") && !strings.Contains(s, "/v1/failover-peers/") &&
		!strings.Contains(s, "/v1/keys/") && !strings.Contains(s, "/v1/zones/") && !strings.Contains(s, "/v1/option-spaces/") && !strings.Contains(s, "/v1/option-definitions/") {
		return s
	}
	ids, subs, classes := f.famIDs()
	s = subPostRe.ReplaceAllStringFunc(s, func(m string) string {
		g := subPostRe.FindStringSubmatch(m)
		cn, _ := url.PathUnescape(g[1])
		id, ok := classes[cn]
		if !ok {
			id = model.DerivedID(model.KindClass, "no such "+cn)
		}
		out := `"path":"/v1/subclasses","body":{"class":"` + id + `"`
		if g[2] == "" {
			return out + ","
		}
		return out + "}"
	})
	s = subKeyRe2.ReplaceAllStringFunc(s, func(m string) string {
		g := subKeyRe2.FindStringSubmatch(m)
		cn, _ := url.PathUnescape(g[1])
		return "/v1/subclasses/" + subID(subs, cn, g[2])
	})
	return famRe.ReplaceAllStringFunc(s, func(m string) string {
		g := famRe.FindStringSubmatch(m)
		return "/v1/" + g[1] + "/" + famID(ids, g[1], g[2])
	})
}

var (
	zoneBodyKeyRe  = regexp.MustCompile(`("key":\s*)"([^"]*)"`)
	zoneBatchKeyRe = regexp.MustCompile(`("path":\s*"/v1/zones(?:/[^"]*)?",\s*"body":\s*\{[^{}]*?"key":\s*)"([^"]*)"`)
)

// zoneKeyIDs turns the key name a zone body (or a batch operation on a
// zone) gives into the id of the key of the draft head with that name; a
// name no key has becomes an id of the kind no key has (a 422).
func (f *fixture) zoneKeyIDs(s string, re *regexp.Regexp) string {
	ids, _, _ := f.famIDs()
	return re.ReplaceAllStringFunc(s, func(m string) string {
		g := re.FindStringSubmatch(m)
		return g[1] + `"` + famID(ids, "keys", g[2]) + `"`
	})
}

func newFixture(t *testing.T, maxBody int64) *fixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	id, tok, err := st.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rec := &auditRecorder{Store: st}
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	s := NewServer(Config{MaxBody: maxBody}, rec, &draft.Pipeline{Store: rec}, log)
	// Test routes: echo reads the body; write checks If-Match against "rev-1".
	s.HandleFunc("POST /v1/echo", func(w http.ResponseWriter, r *http.Request) {
		b, err := readBody(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"len": len(b)})
	})
	s.HandleFunc("PUT /v1/write", func(w http.ResponseWriter, r *http.Request) {
		tag, err := ifMatch(r)
		if err == nil && tag != etag("rev-1") {
			err = draft.ErrPrecondition
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("ETag", etag("rev-2"))
		writeJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	})
	s.HandleFunc("GET /v1/panic", func(http.ResponseWriter, *http.Request) {
		panic("PANIC-VALUE " + marker)
	})
	return &fixture{srv: s, audit: rec, logs: logs, token: tok, tokID: id, dir: dir}
}

var (
	permitsRe = regexp.MustCompile(`"permits":\s*\[([^\]]*)\]`)
	peerRefRe = regexp.MustCompile(`"failover_peer":\s*("(?:[^"\\]|\\.)*")`)
)

// poolRefs turns the legacy pool bodies in s into the id shapes: a permits
// list of strings into permit objects (a members-of permit naming the
// class's id) and a failover_peer name into the peer's id. A name no entity
// has stands for an id of the kind that no entity has.
func (f *fixture) poolRefs(s string) string {
	if !strings.Contains(s, `"permits"`) && !strings.Contains(s, `"failover_peer"`) {
		return s
	}
	ids, _, classes := f.famIDs()
	s = permitsRe.ReplaceAllStringFunc(s, func(m string) string {
		g := permitsRe.FindStringSubmatch(m)
		var in []string
		if json.Unmarshal([]byte("["+g[1]+"]"), &in) != nil {
			return m
		}
		out := []map[string]string{}
		for _, line := range in {
			verb, rest, _ := strings.Cut(line, " ")
			if strings.HasPrefix(rest, `members of "`) && strings.HasSuffix(rest, `"`) {
				name := rest[len(`members of "`) : len(rest)-1]
				id, ok := classes[name]
				if !ok {
					id = model.DerivedID(model.KindClass, "no such "+name)
				}
				out = append(out, map[string]string{"permit": verb, "members_of": id})
				continue
			}
			out = append(out, map[string]string{"permit": verb, "text": rest})
		}
		b, _ := json.Marshal(out)
		return `"permits":` + string(b)
	})
	return peerRefRe.ReplaceAllStringFunc(s, func(m string) string {
		g := peerRefRe.FindStringSubmatch(m)
		var name string
		if json.Unmarshal([]byte(g[1]), &name) != nil || name == "" {
			return m
		}
		if _, isID := model.ParseID(name); isID {
			return m
		}
		id, ok := ids["failover-peers/"+name]
		if !ok {
			id = model.DerivedID(model.KindFailoverPeer, "no such "+name)
		}
		return `"failover_peer":"` + id + `"`
	})
}

func (f *fixture) do(method, path, auth, body string, hdr ...string) *httptest.ResponseRecorder {
	if atRe.MatchString(path) || atRe.MatchString(body) {
		panic("unresolved {kind:key}; use f.at")
	}
	var rd io.Reader
	asWritten := [2]string{path, body}
	path, body = f.legacyAnchors(path, body)
	if g := subKeyPoolsRe.FindStringSubmatch(path); g != nil && !f.byID {
		// The pools of a subnet by key: GET /v1/pools?subnet=ID, POST
		// /v1/pools with the subnet's id in the body.
		if id, ok := f.subnetIDsOnly()[g[1]]; ok {
			if method == http.MethodGet {
				path = "/v1/pools?subnet=" + id
			} else {
				path = "/v1/pools"
				if t := strings.TrimSpace(body); strings.HasPrefix(t, "{") {
					rest := strings.TrimSpace(t[1:])
					sep := ","
					if strings.HasPrefix(rest, "}") {
						sep = ""
					}
					body = `{"subnet":"` + id + `"` + sep + rest
				}
			}
		}
	}
	if g := subListRe.FindStringSubmatch(path); g != nil && !f.byID {
		// The subclasses of a class by name: GET /v1/subclasses?class=ID,
		// POST /v1/subclasses with the class's id in the body.
		_, _, classes := f.famIDs()
		cn, _ := url.PathUnescape(g[1])
		id, ok := classes[cn]
		if !ok {
			id = model.DerivedID(model.KindClass, "no such "+cn)
		}
		if method == http.MethodGet {
			path = "/v1/subclasses?class=" + id
		} else {
			path = "/v1/subclasses"
			if t := strings.TrimSpace(body); strings.HasPrefix(t, "{") {
				rest := strings.TrimSpace(t[1:])
				sep := ","
				if strings.HasPrefix(rest, "}") {
					sep = ""
				}
				body = `{"class":"` + id + `"` + sep + rest
			}
		}
	}
	path, body = f.ids(path), f.ids(body)
	if strings.Contains(body, "/v1/zones") && !f.byID {
		body = f.zoneKeyIDs(body, zoneBatchKeyRe)
	}
	if strings.HasPrefix(path, "/v1/zones") && !f.byID {
		body = f.zoneKeyIDs(body, zoneBodyKeyRe)
	}
	if !f.byID {
		body = f.poolRefs(body)
	}
	if asWritten != [2]string{path, body} {
		refuseByName()
	}
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Add(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, req)
	return w
}

func decodeObject(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	return m
}

func TestAuthRefusesWithoutDetails(t *testing.T) {
	f := newFixture(t, 0)
	for name, auth := range map[string]string{
		"missing":   "",
		"wrong":     "Bearer not-a-token",
		"no-scheme": f.token,
		"basic":     "Basic " + f.token,
	} {
		w := f.do("POST", "/v1/echo", auth, `{"a":1}`)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, w.Code)
			continue
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("%s: content type %q", name, ct)
		}
		if w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: WWW-Authenticate %q", name, w.Header().Get("WWW-Authenticate"))
		}
		m := decodeObject(t, w)
		for k := range m {
			if k != "type" && k != "title" && k != "status" {
				t.Errorf("%s: 401 body has %q: %s", name, k, w.Body)
			}
		}
	}
	// Unknown routes are refused too, so they cannot be probed.
	if w := f.do("GET", "/v1/nope", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("unknown route without auth: %d", w.Code)
	}
	if w := f.do("POST", "/v1/echo", "Bearer "+f.token, `{}`); w.Code != http.StatusOK {
		t.Errorf("valid token: status %d %s", w.Code, w.Body)
	}
	if w := f.do("POST", "/v1/echo", "bearer "+f.token, `{}`); w.Code != http.StatusOK {
		t.Errorf("lower-case scheme: status %d", w.Code)
	}
}

func TestHealthWithoutAuth(t *testing.T) {
	f := newFixture(t, 0)
	w := f.do("GET", "/v1/health", "", "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"status":"ok"}` {
		t.Fatalf("health: %d %q", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	if w := f.do("POST", "/v1/health", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("POST health without auth: %d", w.Code)
	}
}

func TestBodyLimit(t *testing.T) {
	f := newFixture(t, 16)
	big := strings.Repeat("x", 17)
	if w := f.do("POST", "/v1/echo", "Bearer "+f.token, big); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("declared length: %d %s", w.Code, w.Body)
	}
	// Without a declared length the limit applies while reading.
	req := httptest.NewRequest("POST", "/v1/echo", strings.NewReader(big))
	req.ContentLength = -1
	req.Header.Set("Authorization", "Bearer "+f.token)
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("streamed: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w := f.do("POST", "/v1/echo", "Bearer "+f.token, strings.Repeat("x", 16)); w.Code != http.StatusOK {
		t.Errorf("at limit: %d", w.Code)
	}
}

func TestDefaultMaxBody(t *testing.T) {
	s := NewServer(Config{}, nil, nil, slog.New(slog.DiscardHandler))
	if s.cfg.MaxBody != 4<<20 {
		t.Fatalf("MaxBody %d", s.cfg.MaxBody)
	}
}

func TestAuditRowHasNoBody(t *testing.T) {
	f := newFixture(t, 0)
	f.do("POST", "/v1/echo?q="+marker, "Bearer "+f.token, `{"m":"`+marker+`"}`)
	f.do("POST", "/v1/echo", "Bearer wrong", `{"m":"`+marker+`"}`)
	f.do("GET", "/v1/health", "", "")
	f.srv.FlushAudit(context.Background())
	if len(f.audit.entries) != 2 {
		t.Fatalf("audit entries: %d, want 2 (health is not audited)", len(f.audit.entries))
	}
	ok, refused := f.audit.entries[0], f.audit.entries[1]
	if ok.TokenID != f.tokID || ok.Method != "POST" || ok.Path != "/v1/echo" || ok.Status != 200 || ok.Time.IsZero() {
		t.Errorf("audit row %+v", ok)
	}
	if refused.TokenID != "" || refused.Status != 401 {
		t.Errorf("refused audit row %+v", refused)
	}
	for _, e := range f.audit.entries {
		if s := fmt.Sprintf("%+v", e); strings.Contains(s, marker) {
			t.Errorf("audit row carries the body or query: %s", s)
		}
	}
}

func TestLogLinesAreJSONWithoutBodies(t *testing.T) {
	f := newFixture(t, 0)
	f.do("POST", "/v1/echo", "Bearer "+f.token, `{"m":"`+marker+`"}`)
	f.do("PUT", "/v1/write", "Bearer "+f.token, `{"m":"`+marker+`"}`)
	f.do("POST", "/v1/echo", "", `{"m":"`+marker+`"}`)
	out := f.logs.String()
	if strings.Contains(out, marker) {
		t.Fatalf("logs carry a body: %s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 { // the 401 is aggregated, not logged per request
		t.Fatalf("want one line per request, got %d: %s", len(lines), out)
	}
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		for _, k := range []string{"method", "path", "status"} {
			if _, ok := m[k]; !ok {
				t.Errorf("log line lacks %q: %s", k, l)
			}
		}
	}
}

func TestIfMatch(t *testing.T) {
	f := newFixture(t, 0)
	auth := "Bearer " + f.token
	cases := []struct {
		name   string
		hdr    []string
		status int
	}{
		{"missing", nil, http.StatusPreconditionRequired},
		{"empty", []string{"If-Match", ""}, http.StatusPreconditionRequired},
		{"stale", []string{"If-Match", `"rev-0"`}, http.StatusPreconditionFailed},
		{"star", []string{"If-Match", "*"}, http.StatusPreconditionFailed},
		{"weak", []string{"If-Match", `W/"rev-1"`}, http.StatusPreconditionFailed},
		{"list", []string{"If-Match", `"rev-1", "rev-0"`}, http.StatusPreconditionFailed},
		{"two headers", []string{"If-Match", `"rev-1"`, "If-Match", `"rev-1"`}, http.StatusPreconditionFailed},
		{"unquoted", []string{"If-Match", "rev-1"}, http.StatusPreconditionFailed},
		{"current", []string{"If-Match", `"rev-1"`}, http.StatusOK},
	}
	for _, c := range cases {
		w := f.do("PUT", "/v1/write", auth, `{}`, c.hdr...)
		if w.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.name, w.Code, c.status)
			continue
		}
		if c.status != http.StatusOK {
			if w.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("%s: content type %q", c.name, w.Header().Get("Content-Type"))
			}
			if m := decodeObject(t, w); m["status"] != float64(c.status) {
				t.Errorf("%s: problem %v", c.name, m)
			}
		}
	}
	if etag("abc") != `"abc"` {
		t.Errorf("etag %q", etag("abc"))
	}
}

func TestWriteProblem(t *testing.T) {
	w := httptest.NewRecorder()
	errs := validate.Errors{{Path: "body.mac", Code: "invalid_mac", Message: "not a MAC"}}
	findings := []model.SemanticFinding{{
		ID: "x", Check: "S-ref-key", Severity: model.SeverityError,
		Path: "zone[example.]", Msg: "key undefined", Source: "secret " + marker,
	}}
	writeProblem(w, http.StatusUnprocessableEntity, "", errs, findings)
	if w.Code != 422 || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if strings.Contains(w.Body.String(), marker) {
		t.Fatalf("problem carries Source: %s", w.Body)
	}
	var p struct {
		Type, Title string
		Status      int
		Errors      []validate.FieldError
		Findings    []map[string]string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Type != "about:blank" || p.Title != "Unprocessable Entity" || p.Status != 422 {
		t.Errorf("header fields %+v", p)
	}
	if len(p.Errors) != 1 || p.Errors[0] != errs[0] {
		t.Errorf("errors %+v", p.Errors)
	}
	want := map[string]string{"check": "S-ref-key", "subject": "zone[example.]", "severity": "error", "message": "key undefined"}
	if len(p.Findings) != 1 || fmt.Sprint(p.Findings[0]) != fmt.Sprint(want) {
		t.Errorf("findings %+v", p.Findings)
	}
}

func TestFailMapsRefusal(t *testing.T) {
	s := NewServer(Config{}, nil, nil, slog.New(slog.DiscardHandler))
	w := httptest.NewRecorder()
	ref := &draft.Refusal{Status: 400, Errors: validate.Errors{{Path: "p", Code: "c", Message: "m"}}}
	s.fail(w, httptest.NewRequest("GET", "/", nil), fmt.Errorf("wrapped: %w", ref))
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"c"`) {
		t.Errorf("refusal: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	s.fail(w, httptest.NewRequest("GET", "/", nil), fmt.Errorf("db broke: %s", marker))
	if w.Code != 500 || strings.Contains(w.Body.String(), marker) {
		t.Errorf("internal: %d %s", w.Code, w.Body)
	}
}

func TestLoadConfig(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	c, err := LoadConfig(nil, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8443" || c.DataDir != "/data" || c.MaxBody != 4<<20 || len(c.TLSHosts) != 0 {
		t.Errorf("defaults %+v", c)
	}
	env["MOORING_LISTEN"] = "127.0.0.1:9443"
	env["MOORING_DATA"] = "/srv/m"
	env["MOORING_TLS_HOSTS"] = "a.example, 10.0.0.1"
	c, err = LoadConfig([]string{"-listen", ":7443"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":7443" || c.DataDir != "/srv/m" || fmt.Sprint(c.TLSHosts) != "[a.example 10.0.0.1]" {
		t.Errorf("env and flags %+v", c)
	}
	c, err = LoadConfig([]string{"-tls-hosts", "b.example"}, getenv)
	if err != nil || fmt.Sprint(c.TLSHosts) != "[b.example]" {
		t.Errorf("tls-hosts flag %+v %v", c, err)
	}
	if _, err := LoadConfig([]string{"-bogus"}, getenv); err == nil {
		t.Error("unknown flag accepted")
	}
}

// TestLoadConfigHelperSettings: the helper's environment names are read,
// and a restart wait longer than the helper's timeout is refused.
func TestLoadConfigHelperSettings(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	c, err := LoadConfig(nil, getenv)
	if err != nil || c.HelperSocket != "" || c.RestartWait != 0 || c.HelperTimeout != 0 {
		t.Fatalf("defaults %+v %v", c, err)
	}
	env["MOORING_HELPER_SOCKET"] = "/run/mooring/helper.sock"
	env["MOORING_RESTART_WAIT_S"] = "45"
	env["MOORING_HELPER_TIMEOUT_S"] = "90"
	env["MOORING_READY_SETTLE_S"] = "3"
	env["MOORING_TARGET_STOP_S"] = "20"
	c, err = LoadConfig(nil, getenv)
	if err != nil || c.HelperSocket != "/run/mooring/helper.sock" || c.RestartWait != 45*time.Second ||
		c.HelperTimeout != 90*time.Second || c.ReadySettle != 3*time.Second || c.TargetStop != 20*time.Second {
		t.Fatalf("set %+v %v", c, err)
	}
	env["MOORING_RESTART_WAIT_S"] = "91"
	if _, err := LoadConfig(nil, getenv); err == nil || !strings.Contains(err.Error(), "MOORING_RESTART_WAIT_S") {
		t.Errorf("wait over the helper timeout accepted: %v", err)
	}
	delete(env, "MOORING_HELPER_TIMEOUT_S") // the helper's default is 60 s
	env["MOORING_RESTART_WAIT_S"] = "61"
	if _, err := LoadConfig(nil, getenv); err == nil {
		t.Error("wait over the default helper timeout accepted")
	}
	env["MOORING_RESTART_WAIT_S"] = "soon"
	if _, err := LoadConfig(nil, getenv); err == nil {
		t.Error("a non-number accepted")
	}
}

func TestLoadConfigProfile(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "MOORING_PROFILE" {
				return v
			}
			return ""
		}
	}
	if _, err := LoadConfig(nil, env("nope")); err == nil || !strings.Contains(err.Error(), "MOORING_PROFILE") {
		t.Errorf("unknown profile: err = %v", err)
	}
	if c, err := LoadConfig(nil, env("")); err != nil || c.Profile != nil {
		t.Errorf("empty: %+v, %v", c.Profile, err)
	}
}

// TestLoadConfigEventsSocket: the events socket is read from its variable.
func TestLoadConfigEventsSocket(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	c, err := LoadConfig(nil, getenv)
	if err != nil || c.HelperEventsSocket != "" {
		t.Fatalf("default %+v %v", c, err)
	}
	env["MOORING_HELPER_EVENTS_SOCKET"] = "/run/mooring/events.sock"
	c, err = LoadConfig(nil, getenv)
	if err != nil || c.HelperEventsSocket != "/run/mooring/events.sock" {
		t.Fatalf("set %+v %v", c, err)
	}
}
