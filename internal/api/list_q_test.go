package api

import (
	"strings"
	"testing"
)

// qCase checks ?q= on one list: a match in another case, no match, and q
// with limit=1 (total counts every match).
func qCase(t *testing.T, f *fixture, path, key, hit string, wantIn string, minTotal int) {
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
	if len(m[key].([]any)) != 1 || int(pg["total"].(float64)) < minTotal {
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
	d.deployChange(t, tag, "second.example")
	qCase(t, d.fixture, "/v1/deployments", "deployments", id1, id1, 1)
	m, _ := pageGet(t, d.fixture, "/v1/deployments?q="+id1)
	if got := pageField(t, m, "deployments", "id"); len(got) != 1 || got[0] != id1 {
		t.Errorf("by id: %v", got)
	}
}

func TestRevisionListQ(t *testing.T) {
	d := newDepFixture(t)
	d.deployChange(t, d.tag, "first.example")
	qCase(t, d.fixture, "/v1/revisions", "revisions", "import", "import", 1)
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
	qCase(t, f.fixture, "/v1/watches", "items", "dhcp", "dhcp", 1)
	m, _ := pageGet(t, f.fixture, "/v1/watches?q=AA:BB")
	if len(m["items"].([]any)) != 1 {
		t.Errorf("by target: %v", m)
	}
}
