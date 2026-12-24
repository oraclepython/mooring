package api

import (
	"slices"
	"strings"
	"testing"
)

// qCase checks ?q= on one list: a match in another case, no match, and q
// with limit=1 (total counts every match, exactly `total`).
func qCase(t *testing.T, f *fixture, path, key, hit string, wantIn string, total int) {
	t.Helper()
	m, code := pageGet(t, f, path+"?q="+strings.ToUpper(hit))
	if code != 200 {
		t.Fatalf("q=%s: %d", hit, code)
	}
	if n := len(m[key].([]any)); n == 0 {
		t.Fatalf("q=%s: no match in %v", strings.ToUpper(hit), m)
	}
	for _, x := range m[key].([]any) {
		if !strings.Contains(strings.ToLower(jsonText(x)), strings.ToLower(wantIn)) {
			t.Errorf("q=%s: %v lacks %s", hit, x, wantIn)
		}
	}
	m, _ = pageGet(t, f, path+"?q=zz-no-such-text-zz")
	if len(m[key].([]any)) != 0 || m["page"].(map[string]any)["total"].(float64) != 0 {
		t.Errorf("no match: %v", m)
	}
	m, _ = pageGet(t, f, path+"?limit=1&q="+hit)
	pg := m["page"].(map[string]any)
	if len(m[key].([]any)) != 1 || int(pg["total"].(float64)) != total {
		t.Errorf("limit=1: %v", m)
	}
}

func jsonText(x any) string {
	m, _ := x.(map[string]any)
	var b strings.Builder
	for _, v := range m {
		if s, ok := v.(string); ok {
			b.WriteString(s + " ")
		}
	}
	return b.String()
}

func TestCommentListQ(t *testing.T) {
	f, _ := commentFixture(t, "")
	qCase(t, f, "/v1/comments", "comments", "comment", "comment", 6)
	m, _ := pageGet(t, f, "/v1/comments?q=COMMENT%203")
	if got := pageField(t, m, "comments", "text"); len(got) != 1 || got[0] != "# comment 3" {
		t.Errorf("comment 3: %v", got)
	}
}

func TestDeploymentListQ(t *testing.T) {
	d := newDepFixture(t)
	id1, tag := d.deployChange(t, d.tag, "first.example")
	id2, _ := d.deployChange(t, tag, "second.example")
	// both deployments are "applied": total 2 under limit=1
	qCase(t, d.fixture, "/v1/deployments", "deployments", "applied", "applied", 2)
	qCase(t, d.fixture, "/v1/deployments", "deployments", id1, id1, 1)
	// whichever order the list has, one of the two ids is not the first entry
	for _, id := range []string{id1, id2} {
		m, _ := pageGet(t, d.fixture, "/v1/deployments?limit=1&q="+id)
		if got := pageField(t, m, "deployments", "id"); len(got) != 1 || got[0] != id {
			t.Errorf("limit=1 by id %s: %v", id, got)
		}
	}
	m, _ := pageGet(t, d.fixture, "/v1/deployments?q="+id1)
	if got := pageField(t, m, "deployments", "id"); len(got) != 1 || got[0] != id1 {
		t.Errorf("by id: %v", got)
	}
	// the window: newest first, total of all, limit null when none was sent
	for _, c := range []struct {
		query  string
		ids    []string
		offset int
		limit  any
	}{
		{"", []string{id2, id1}, 0, nil},
		{"?limit=1&offset=1", []string{id1}, 1, 1.0},
		{"?offset=5", []string{}, 5, nil},
	} {
		m, _ := pageGet(t, d.fixture, "/v1/deployments"+c.query)
		if _, ok := m["deployments"].([]any); !ok {
			t.Fatalf("%q: deployments is not an array: %v", c.query, m)
		}
		if got := pageField(t, m, "deployments", "id"); !slices.Equal(got, c.ids) {
			t.Errorf("%q: ids %v, want %v", c.query, got, c.ids)
		}
		wantPage(t, m, 2, c.offset, c.limit)
	}
}

func TestRevisionListQ(t *testing.T) {
	d := newDepFixture(t)
	d.deployChange(t, d.tag, "first.example")
	// two draft revisions match "draft", one import (the oldest, not the first entry)
	qCase(t, d.fixture, "/v1/revisions", "revisions", "draft", "draft", 2)
	m, _ := pageGet(t, d.fixture, "/v1/revisions?limit=1&q=import")
	if got := pageField(t, m, "revisions", "cause"); len(got) != 1 || got[0] != "import" || m["page"].(map[string]any)["total"].(float64) != 1 {
		t.Errorf("import only: %v", m)
	}
}

func TestWatchListQ(t *testing.T) {
	f, h1, _ := watchFx(t)
	for _, b := range []string{
		`{"type":"decline","target_kind":"host","target":"` + h1 + `"}`,
		`{"type":"dhcprelease","target_kind":"mac","target":"aa:bb:cc:dd:ee:01"}`,
	} {
		if w := f.do("POST", "/v1/watches", f.authHdr(), b); w.Code != 201 {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
	}
	// both ids carry "watch=": total 2 under limit=1
	qCase(t, f.fixture, "/v1/watches", "items", "watch=", "watch=", 2)
	// only the second watch is a dhcp one: a filter after the page would find none
	m, _ := pageGet(t, f.fixture, "/v1/watches?limit=1&q=dhcp")
	if len(m["items"].([]any)) != 1 || m["page"].(map[string]any)["total"].(float64) != 1 {
		t.Errorf("dhcp only: %v", m)
	}
	m, _ = pageGet(t, f.fixture, "/v1/watches?q=AA:BB")
	if len(m["items"].([]any)) != 1 {
		t.Errorf("by target: %v", m)
	}
}
