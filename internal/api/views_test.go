package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	_ "github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
)

const fixturePath = "../../testdata/conf/ns10-anon.conf"

// fixtureSecret is the anonymised fixture's key secret.
const fixtureSecret = "TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs"

func readFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func importFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	src := readFixture(t)
	w := f.do("POST", "/v1/import", "Bearer "+f.token, src, "Content-Type", "text/plain")
	if w.Code != http.StatusCreated {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	return f, src
}

func TestAcceptanceImportExport(t *testing.T) {
	f, src := importFixture(t)
	auth := "Bearer " + f.token
	if w := f.do("POST", "/v1/import", auth, src); w.Code != http.StatusConflict {
		t.Fatalf("second import: %d", w.Code)
	}
	w := f.do("GET", "/v1/export", auth, "")
	if w.Code != 200 || w.Header().Get("ETag") == "" {
		t.Fatalf("export: %d", w.Code)
	}
	var got model.Model
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	orig, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	mo, err := orig.Masked()
	if err != nil {
		t.Fatal(err)
	}
	ch, err := equiv.Diff(mo, &got)
	if err != nil || len(ch) != 0 {
		t.Fatalf("diff: %v %v", ch, err)
	}
	// the deployed view of a fresh import is the same revision
	w2 := f.do("GET", "/v1/export?view=deployed", auth, "")
	if w2.Body.String() != w.Body.String() {
		t.Fatal("deployed view differs")
	}
}

func TestDdnsTxtWarnings(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	src := readFixture(t)
	w := f.do("POST", "/v1/import", "Bearer "+f.token, src)
	body := decodeObject(t, w)
	warns, _ := body["warnings"].([]any)
	want := 0
	for l := range strings.Lines(src) {
		if strings.HasPrefix(strings.TrimSpace(l), "ddns-txt") {
			want++
		}
	}
	if want == 0 || len(warns) != want {
		t.Fatalf("warnings %d, ddns-txt lines %d", len(warns), want)
	}
	if n, _ := body["verbatim_count"].(float64); int(n) < want {
		t.Fatalf("verbatim_count %v", body["verbatim_count"])
	}
}

func TestImportRefusals(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	auth := "Bearer " + f.token
	masked := strings.Replace(readFixture(t), fixtureSecret, model.Redacted, 1)
	if w := f.do("POST", "/v1/import", auth, masked); w.Code != 400 {
		t.Fatalf("masked: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("POST", "/v1/import", auth, "subnet 10.0.0.0 netmask 255.255.255.0 { range 192.168.0.1 192.168.0.9; }"); w.Code != 422 {
		t.Fatalf("dhcpd-refused: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("POST", "/v1/import", auth, "nonsense {{{"); w.Code != 422 {
		t.Fatalf("syntax: %d", w.Code)
	}
	if w := f.do("POST", "/v1/import", auth, "x", "Content-Type", "application/json"); w.Code != 415 {
		t.Fatalf("type: %d", w.Code)
	}
	if empty, _ := f.audit.Store.Empty(t.Context()); !empty {
		t.Fatal("a refused import stored a revision")
	}
	if w := f.do("GET", "/v1/draft", auth, ""); w.Code != 404 {
		t.Fatalf("draft before import: %d", w.Code)
	}
}

func TestSecretSweep(t *testing.T) {
	f, _ := importFixture(t)
	auth := "Bearer " + f.token
	var rid string
	w := f.do("GET", "/v1/revisions", auth, "")
	rid = decodeObject(t, w)["revisions"].([]any)[0].(map[string]any)["id"].(string)
	bodies := []string{w.Body.String()}
	for _, p := range []string{
		"/v1/export", "/v1/export?view=deployed", "/v1/revisions/" + rid,
		"/v1/draft", "/v1/draft/diff",
	} {
		w := f.do("GET", p, auth, "")
		if w.Code != 200 {
			t.Fatalf("%s: %d", p, w.Code)
		}
		bodies = append(bodies, w.Body.String())
	}
	bodies = append(bodies, f.logs.String())
	for i, b := range bodies {
		if strings.Contains(b, fixtureSecret) {
			t.Fatalf("body %d holds the secret", i)
		}
	}
	if !strings.Contains(bodies[1], model.Redacted) {
		t.Fatal("export shows no mask")
	}
}

func TestDraftResetAndDiff(t *testing.T) {
	f, _ := importFixture(t)
	auth := "Bearer " + f.token
	d := decodeObject(t, f.do("GET", "/v1/draft", auth, ""))
	head := d["head"].(string)
	if len(d["changes"].([]any)) != 0 || d["base"] != head {
		t.Fatalf("fresh draft: %v", d)
	}
	// one pipeline write that changes the head
	_, err := f.srv.pipeline.Apply(t.Context(), draft.ETag(head),
		draft.ChangeDesc{Method: "PATCH", Path: "/v1/x", Summary: "test"},
		func(m *model.Model) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	w := f.do("GET", "/v1/draft", auth, "")
	d = decodeObject(t, w)
	if len(d["changes"].([]any)) != 1 || d["head"] == head {
		t.Fatalf("draft after write: %v", d)
	}
	if w := f.do("GET", "/v1/draft/diff", auth, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"semantic"`) {
		t.Fatalf("diff: %d", w.Code)
	}
	if w := f.do("DELETE", "/v1/draft", auth, ""); w.Code != 428 {
		t.Fatalf("no if-match: %d", w.Code)
	}
	if w := f.do("DELETE", "/v1/draft", auth, "", "If-Match", draft.ETag(head)); w.Code != 412 {
		t.Fatalf("stale: %d", w.Code)
	}
	w = f.do("DELETE", "/v1/draft", auth, "", "If-Match", w.Header().Get("ETag"))
	_ = w
	cur := decodeObject(t, f.do("GET", "/v1/draft", auth, ""))
	r := f.do("DELETE", "/v1/draft", auth, "", "If-Match", `"`+cur["head"].(string)+`"`)
	if r.Code != 200 {
		t.Fatalf("reset: %d %s", r.Code, r.Body.String())
	}
	after := decodeObject(t, r)
	if after["head"] != head || len(after["changes"].([]any)) != 0 {
		t.Fatalf("reset result: %v", after)
	}
}

func TestRevisionNotFound(t *testing.T) {
	f, _ := importFixture(t)
	if w := f.do("GET", "/v1/revisions/nope", "Bearer "+f.token, ""); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
}
