package api

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// idFindingCodes lists the codes of an answer's id_findings, failing when a
// finding lacks a line.
func idFindingCodes(t *testing.T, m map[string]any, noLine ...bool) []string {
	noLine0 := len(noLine) > 0 && noLine[0]
	t.Helper()
	fs, ok := m["id_findings"].([]any)
	if !ok {
		t.Fatalf("no id_findings array: %v", m)
	}
	var out []string
	for _, f := range fs {
		fm := f.(map[string]any)
		if fm["line"] == nil && !noLine0 {
			t.Errorf("finding without line: %v", fm)
		}
		out = append(out, fm["code"].(string))
	}
	return out
}

func TestImportIDFindings(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	h := model.NewID(model.KindHost)
	src := "host a {\n  # mooring-id: host=not-a-uuid\n  hardware ethernet 02:00:00:00:00:01;\n}\n" +
		"host b {\n  # mooring-id: " + h + "\n  hardware ethernet 02:00:00:00:00:02;\n}\n" +
		"host c {\n  # mooring-id: " + h + "\n  hardware ethernet 02:00:00:00:00:03;\n}\n"
	w := f.do("POST", "/v1/import", f.authHdr(), src, "Content-Type", "text/plain")
	if w.Code != 201 {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	m := decodeObject(t, w)
	got := strings.Join(idFindingCodes(t, m), ",")
	if !strings.Contains(got, "W-id-malformed") || !strings.Contains(got, "W-id-duplicate") {
		t.Errorf("codes %s: %s", got, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "not-a-uuid") {
		t.Errorf("comment text in the answer: %s", w.Body.String())
	}
}

func TestReconcileIdentities(t *testing.T) {
	d := newDepFixture(t)
	tag := d.emptyDraft(t)
	d.setLive(t, d.liveNow(t)+reconHost)
	w := d.reconcile(tag)
	m := body(t, w, 201)
	ids, _ := m["identities"].([]any)
	counts := map[string]int{}
	for _, x := range ids {
		xm := x.(map[string]any)
		if xm["id"] == "" || xm["kind"] == "" || xm["subject"] == "" {
			t.Errorf("identity %v", xm)
		}
		counts[xm["outcome"].(string)]++
	}
	if counts["kept"] == 0 || counts["new"]+counts["matched"] == 0 {
		t.Errorf("outcomes %v", counts)
	}
	missing := 0
	for _, c := range idFindingCodes(t, m) {
		if c == "W-id-missing" {
			missing++
		}
	}
	if missing != 1 {
		t.Errorf("W-id-missing %d: %v", missing, m["id_findings"])
	}
}

func TestDriftIDCounts(t *testing.T) {
	d := newDepFixture(t)
	d.emptyDraft(t)
	raw := []byte(d.liveNow(t))
	marked := strings.Count(string(raw), "# mooring-id:")
	if marked == 0 {
		t.Fatal("the rendered base has no markers")
	}
	m := d.drift(t)
	if fs, ok := m["id_findings"].([]any); !ok || len(fs) != 0 {
		t.Errorf("rendered-equal id_findings: %v", m["id_findings"])
	}
	if c, ok := m["id_counts"].(map[string]any); !ok || len(c) != 0 {
		t.Errorf("rendered-equal id_counts: %v", m["id_counts"])
	}
	d.setLive(t, string(render.StripMarkers(raw)))
	m = d.drift(t)
	c, _ := m["id_counts"].(map[string]any)
	if m["drift"] != false || c["W-id-missing"] != float64(marked) {
		t.Errorf("stripped: drift %v counts %v, want %d", m["drift"], c, marked)
	}
	if got := len(idFindingCodes(t, m, true)); got != marked {
		t.Errorf("findings %d, want %d", got, marked)
	}
}
