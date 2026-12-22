package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func (f *fixture) authHdr() string { return "Bearer " + f.token }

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
	if empty, _ := f.audit.Store.Empty(t.Context()); !empty {
		t.Fatal("a refused import stored a revision")
	}
	if w := f.do("GET", "/v1/draft", auth, ""); w.Code != 404 {
		t.Fatalf("draft before import: %d", w.Code)
	}
}

const changedSecret = "Q2hhbmdlZFNlY3JldFZhbHVlMTIz"

// changeKeySecret sets the first global key's secret through the pipeline and
// returns the new head ID.
func changeKeySecret(t *testing.T, f *fixture, head string) string {
	t.Helper()
	res, err := f.srv.pipeline.Apply(t.Context(), draft.ETag(head),
		draft.ChangeDesc{Method: "PATCH", Path: "/v1/keys/x", Summary: "key secret"},
		func(m *model.Model) error {
			for _, it := range m.Global.Body {
				if k, ok := it.(*model.Key); ok {
					for _, ki := range k.Body {
						if p, ok := ki.(*model.Param); ok && p.Name == "secret" {
							p.Args = []model.Value{model.Secret(changedSecret)}
							return nil
						}
					}
				}
			}
			t.Fatal("no key secret in fixture")
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	return res.Draft.HeadID
}

func TestSecretSweep(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	auth := "Bearer " + f.token
	src := readFixture(t)
	// The live file holds a key secret the base does not.
	livePath := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(livePath, []byte(strings.Replace(src, fixtureSecret, fakeSecretA, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	f.srv.cfg.LiveFile = livePath
	var bodies []string
	add := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
		}
		bodies = append(bodies, w.Body.String())
	}
	add(f.do("POST", "/v1/import", auth, strings.Replace(src, fixtureSecret, model.Redacted, 1)), 400)
	add(f.do("POST", "/v1/import", auth, "key k { secret "+fixtureSecret+"; } }"), 422)
	w := f.do("POST", "/v1/import", auth, src)
	add(w, 201)
	head := w.Header().Get("ETag")
	head = head[1 : len(head)-1]
	rid := head
	head = changeKeySecret(t, f, head)
	// Every key and zone route, refusals included, and a rotation through
	// the API (fakeSecretA, then back to changedSecret).
	f.srv.RegisterKeysZones()
	f.srv.RegisterBatch()
	write := func(method, path, body string, want int) {
		t.Helper()
		w := f.do(method, f.at(t, path), auth, f.at(t, body), "If-Match", draft.ETag(head))
		add(w, want)
		if want < 300 {
			head = strings.Trim(w.Header().Get("ETag"), `"`)
		}
	}
	write("POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":"`+fakeSecretB+`"}`, 201)
	write("POST", "/v1/keys", `{"name":"k2","algorithm":"hmac-sha256","secret":"`+fakeSecretB+`"}`, 409)
	write("POST", "/v1/keys", `{"name":"k3","algorithm":"nope","secret":"`+fakeSecretB+`"}`, 400)
	write("PATCH", "/v1/keys/{key:rndc-key}", `{"secret":"`+fakeSecretA+`"}`, 200)
	write("PATCH", "/v1/keys/{key:rndc-key}", `{"algorithm":"hmac-sha512"}`, 200)
	write("PATCH", "/v1/keys/{key:rndc-key}", `{"secret":"[REDACTED]"}`, 400)
	write("POST", "/v1/zones", `{"name":"new.example.","primary":["192.168.10.10"],"key":"{key:k2}"}`, 201)
	write("PATCH", "/v1/zones/{zone:new.example.}", `{"secondary":["192.168.10.11"]}`, 200)
	write("PATCH", "/v1/zones/{zone:new.example.}", `{"key":"{none:key}"}`, 422)
	write("DELETE", "/v1/keys/{key:k2}", "", 409)
	write("POST", "/v1/draft/batch", `{"operations":[{"method":"PATCH","path":"/v1/keys/{key:rndc-key}","body":{"secret":"`+fakeSecretB+`"}},
		{"method":"DELETE","path":"/v1/zones/{zone:new.example.}"},{"method":"DELETE","path":"/v1/keys/{key:k2}"}]}`, 200)
	write("PATCH", "/v1/keys/{key:rndc-key}", `{"secret":"`+changedSecret+`"}`, 200)
	// Subnet, pool and option-definition writes: their answers carry the
	// draft's secret-changed effect, which must not leak the secret either.
	f.srv.RegisterSubnets()
	f.srv.RegisterOptionDefs()
	for _, wr := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/v1/subnets", `{"id":"` + sn35 + `","network":"192.168.35.0/24"}`, 201},
		{"POST", "/v1/pools", `{"subnet":"` + sn35 + `","ranges":[{"low":"192.168.35.10","high":"192.168.35.20"}]}`, 201},
		{"POST", "/v1/option-definitions", `{"name":"other-code","code":225,"format":"text"}`, 201},
	} {
		write(wr.method, wr.path, wr.body, wr.want)
		if !strings.Contains(bodies[len(bodies)-1], "secret-changed") {
			t.Errorf("%s %s: no secret-changed effect: %s", wr.method, wr.path, bodies[len(bodies)-1])
		}
	}
	// Shared-network routes answer without the draft's secrets too.
	f.srv.RegisterSharedNetworks()
	const sweepID = "shared-network=01a24152-7c3e-7a10-9f2b-5d8e1c0a5eed"
	write("POST", "/v1/shared-networks", `{"name":"sweep"}`, 422)
	write("PUT", "/v1/shared-networks/"+model.NewID(model.KindSharedNetwork)+"/options/routers", `{"value":"10.0.0.1"}`, 404)
	write("POST", "/v1/draft/batch", `{"operations":[{"method":"POST","path":"/v1/shared-networks","body":{"id":"`+sweepID+`","name":"sweep"}},`+
		`{"method":"POST","path":"/v1/subnets","body":{"network":"192.168.36.0/24","parent":"`+sweepID+`"}}]}`, 200)
	write("PUT", "/v1/shared-networks/"+sweepID+"/options/routers", `{"value":"192.168.36.1"}`, 200)
	// Group routes too.
	f.srv.RegisterGroups()
	write("POST", "/v1/groups", `{"name":"sweep","statements":[{"text":"default-lease-time 60"}]}`, 201)
	write("PUT", "/v1/groups/{group:sweep}/options/routers", `{"value":"10.0.0.1"}`, 200)
	write("DELETE", "/v1/groups/{none:group}", "", 404)
	// Class and subclass routes too.
	f.srv.RegisterClasses()
	write("POST", "/v1/classes", `{"name":"sweep","statements":[{"text":"match if option vendor-class-identifier = \"x\""}]}`, 201)
	write("POST", "/v1/subclasses", `{"class":"{class:sweep}","data":"\"k\""}`, 201)
	write("PUT", `/v1/subclasses/{subclass:sweep/"k"}/options/routers`, `{"value":"10.0.0.1"}`, 200)
	write("POST", "/v1/classes/{class:sweep}/statements", `{"statement":"match if 1 + \"a\""}`, 422)
	write("DELETE", "/v1/classes/{none:class}", "", 404)
	// Failover peer routes too.
	f.srv.RegisterFailoverPeers()
	sweepPeer := model.NewID(model.KindFailoverPeer)
	write("POST", "/v1/failover-peers", `{"name":"sweep","statements":[{"text":"secondary"},{"text":"peer address 10.0.0.2"}]}`, 422) // S-peer-unused
	write("POST", "/v1/draft/batch", `{"operations":[{"method":"POST","path":"/v1/failover-peers","body":{"id":"`+sweepPeer+`","name":"sweep","statements":[{"text":"secondary"},{"text":"peer address 10.0.0.2"}]}},`+
		`{"method":"POST","path":"/v1/pools","body":{"subnet":"{subnet:192.168.35.0_24}","ranges":[{"low":"192.168.35.30","high":"192.168.35.40"}],"failover_peer":"`+sweepPeer+`"}}]}`, 200)
	write("PATCH", "/v1/failover-peers/{failover-peer:sweep}", `{"statements":[{"text":"port abc"}]}`, 422)
	write("DELETE", "/v1/failover-peers/{none:failover-peer}", "", 404)
	// Comment routes: anchors in a key name a statement by keyword only.
	f.srv.RegisterComments()
	f.srv.RegisterDeployments(nil)
	write("POST", "/v1/comments", `{"anchor":"statement:{key:rndc-key}/secret","position":"inline","text":"# rotated"}`, 201)
	write("POST", "/v1/comments", `{"anchor":"{key:rndc-key}","position":"section","text":"# x"}`, 422)
	write("POST", "/v1/comments", `{"anchor":"{key:rndc-key}","position":"before","text":"no hash"}`, 400)
	// Block routes too (leg 7b).
	f.srv.RegisterBlocks()
	write("POST", "/v1/global/blocks", `{"id":"if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa","kind":"if","expr":{"call":"known"},"body":[{"text":"default-lease-time 60"}]}`, 201)
	write("POST", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa/blocks", `{"kind":"switch","expr":{"option":"host-name"},"cases":[{"value":{"string":"[REDACTED]"}}]}`, 400)
	write("PATCH", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa", `{"elsifs":[{"expr":{"text":"option host-name = \"x\""}}]}`, 200)
	write("PATCH", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa", `{"expr":{"op":"and","left":{"call":"known"},"right":{"number":1}}}`, 422)
	write("POST", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa/blocks", `{"id":"switch=01a24152-7c3e-7a10-9f2b-5d8e1c0abbbb","kind":"switch","expr":{"option":"host-name"},"cases":[{"value":{"string":"k"}}],"default":{"body":[{"text":"break"}]}}`, 201)
	write("DELETE", "/v1/blocks/b-nope", "", 404)
	exported := len(bodies)
	for _, p := range []string{
		"/v1/export", "/v1/export?view=deployed", "/v1/revisions", "/v1/revisions/" + rid, "/v1/revisions/" + head,
		"/v1/draft", "/v1/draft/diff", "/v1/shared-networks", "/v1/shared-networks/{shared-network:sweep}", "/v1/shared-networks/{shared-network:sweep}/subnets", "/v1/groups", "/v1/groups/{group:sweep}", "/v1/classes", "/v1/classes/{class:sweep}", "/v1/subclasses?class={class:sweep}", `/v1/subclasses/{subclass:sweep/"k"}`, "/v1/failover-peers", "/v1/failover-peers/{failover-peer:sweep}", "/v1/keys", "/v1/keys/{key:rndc-key}", "/v1/zones", "/v1/zones/{zone:wifi.example.net.}",
		"/v1/comments", "/v1/comments?anchor={key:rndc-key}", "/v1/global/blocks", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa/elsif/0", "/v1/blocks/if=01a24152-7c3e-7a10-9f2b-5d8e1c0aaaaa/blocks", "/v1/blocks/switch=01a24152-7c3e-7a10-9f2b-5d8e1c0abbbb/cases/0", "/v1/blocks/switch=01a24152-7c3e-7a10-9f2b-5d8e1c0abbbb/default", "/v1/live", "/v1/drift", "/v1/deployments",
	} {
		add(f.do("GET", f.at(t, p), auth, ""), 200)
	}
	add(f.do("DELETE", "/v1/draft", auth, "", "If-Match", draft.ETag(head)), 200)
	for _, e := range f.audit.entries {
		b, _ := json.Marshal(e)
		bodies = append(bodies, string(b))
	}
	bodies = append(bodies, f.logs.String())
	for i, b := range bodies {
		if strings.Contains(b, fixtureSecret) || strings.Contains(b, changedSecret) || strings.Contains(b, fakeSecretA) || strings.Contains(b, fakeSecretB) {
			t.Fatalf("body %d holds a secret", i)
		}
	}
	if !strings.Contains(bodies[exported], model.Redacted) {
		t.Fatal("export shows no mask")
	}
}

func TestSecretOnlyChangeVisible(t *testing.T) {
	f, _ := importFixture(t)
	auth := "Bearer " + f.token
	d := decodeObject(t, f.do("GET", "/v1/draft", auth, ""))
	changeKeySecret(t, f, d["head"].(string))
	w := f.do("GET", "/v1/draft/diff", auth, "")
	sem := decodeObject(t, w)["semantic"].([]any)
	n := 0
	for _, c := range sem {
		if c.(map[string]any)["kind"] == "secret-changed" {
			n++
		}
	}
	if n != 1 || len(sem) != 1 {
		t.Fatalf("semantic: %v", sem)
	}
	if !strings.Contains(w.Body.String(), "/secret") {
		t.Fatal("no secret path")
	}
	dv := f.do("GET", "/v1/draft", auth, "").Body.String()
	if !strings.Contains(dv, "secret-changed") {
		t.Fatalf("effects miss the change: %s", dv)
	}
	if strings.Contains(w.Body.String()+dv, changedSecret) || strings.Contains(w.Body.String()+dv, fixtureSecret) {
		t.Fatal("secret shown")
	}
}

func TestMaskedSecretDetection(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	auth := "Bearer " + f.token
	// a comment holding the mask is not a masked secret
	w := f.do("POST", "/v1/import", auth, "# [REDACTED]\nkey k { } }")
	if w.Code != 422 {
		t.Fatalf("comment: %d", w.Code)
	}
	w = f.do("POST", "/v1/import", auth, `key k { algorithm hmac-sha256; secret "[REDACTED]"; }`)
	if w.Code != 400 {
		t.Fatalf("quoted: %d", w.Code)
	}
}

func TestImportContentTypes(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	auth := "Bearer " + f.token
	w := f.do("POST", "/v1/import", auth, "x", "Content-Type", "application/x-www-form-urlencoded")
	if w.Code != 415 || !strings.Contains(w.Body.String(), "--data-binary") {
		t.Fatalf("form: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("POST", "/v1/import", auth, "x", "Content-Type", "application/xml"); w.Code != 415 {
		t.Fatalf("xml: %d", w.Code)
	}
	for _, ct := range []string{"application/octet-stream", "text/plain; charset=utf-8", ""} {
		hdr := []string{}
		if ct != "" {
			hdr = []string{"Content-Type", ct}
		}
		if w := f.do("POST", "/v1/import", auth, "nonsense {{{", hdr...); w.Code != 422 {
			t.Fatalf("%q: %d", ct, w.Code)
		}
	}
}

func TestDiffLogsFindings(t *testing.T) {
	f, _ := importFixture(t)
	f.logs.Reset()
	d := decodeObject(t, f.do("GET", "/v1/draft", f.authHdr(), ""))
	nPre := len(d["pre_existing"].([]any))
	nWarn := len(d["warnings"].([]any))
	f.logs.Reset()
	f.do("GET", "/v1/draft/diff", f.authHdr(), "")
	logs := f.logs.String()
	if got := strings.Count(logs, `"msg":"pre-existing finding"`); got != nPre {
		t.Fatalf("pre-existing logs %d want %d", got, nPre)
	}
	if got := strings.Count(logs, `"msg":"finding"`); got != nWarn {
		t.Fatalf("warning logs %d want %d", got, nWarn)
	}
}

func TestDraftResetAndDiff(t *testing.T) {
	f, _ := importFixture(t)
	auth := "Bearer " + f.token
	d := decodeObject(t, f.do("GET", "/v1/draft", auth, ""))
	base := d["head"].(string)
	if len(d["changes"].([]any)) != 0 || d["base"] != base {
		t.Fatalf("fresh draft: %v", d)
	}
	head := changeKeySecret(t, f, base)
	d = decodeObject(t, f.do("GET", "/v1/draft", auth, ""))
	if len(d["changes"].([]any)) != 1 || d["head"] != head || d["base"] != base {
		t.Fatalf("draft after write: %v", d)
	}
	if got := f.srv.pipeline.CachedIDs(); len(got) < 2 {
		t.Fatalf("cache before reset: %v", got)
	}
	if w := f.do("DELETE", "/v1/draft", auth, ""); w.Code != 428 {
		t.Fatalf("no if-match: %d", w.Code)
	}
	if w := f.do("DELETE", "/v1/draft", auth, "", "If-Match", draft.ETag(base)); w.Code != 412 {
		t.Fatalf("stale: %d", w.Code)
	}
	r := f.do("DELETE", "/v1/draft", auth, "", "If-Match", draft.ETag(head))
	if r.Code != 200 {
		t.Fatalf("reset: %d %s", r.Code, r.Body.String())
	}
	after := decodeObject(t, r)
	if after["head"] != base || after["base"] != base || len(after["changes"].([]any)) != 0 {
		t.Fatalf("reset result: %v", after)
	}
	if r.Header().Get("ETag") != draft.ETag(base) {
		t.Fatal("ETag is not the base")
	}
	if got := f.srv.pipeline.CachedIDs(); len(got) != 1 || got[0] != base {
		t.Fatalf("cache after reset: %v", got)
	}
	d = decodeObject(t, f.do("GET", "/v1/draft", auth, ""))
	if d["head"] != base || len(d["changes"].([]any)) != 0 {
		t.Fatalf("stored draft after reset: %v", d)
	}
}

func TestRevisionNotFound(t *testing.T) {
	f, _ := importFixture(t)
	if w := f.do("GET", "/v1/revisions/nope", "Bearer "+f.token, ""); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
}

// TestImportJSON pins D1: {"config": "<text>"} as application/json imports
// like the text body, and a malformed JSON body is a 400, not a 422.
func TestImportJSON(t *testing.T) {
	src := "subnet 192.0.2.0 netmask 255.255.255.0 {\n}\n"
	body, _ := json.Marshal(map[string]string{"config": src})
	f := newFixture(t, 0)
	f.srv.RegisterRead()
	w := f.do("POST", "/v1/import", f.authHdr(), string(body), "Content-Type", "application/json; charset=utf-8")
	if w.Code != 201 || w.Header().Get("ETag") == "" {
		t.Fatalf("json import: %d %s", w.Code, w.Body.String())
	}
	for name, b := range map[string]string{
		"not json":      "subnet {",
		"no config":     `{}`,
		"unknown field": `{"config":"","extra":1}`,
		"wrong type":    `{"config":5}`,
		"masked":        `{"config":"key k { algorithm hmac-sha256; secret \"[REDACTED]\"; }"}`,
	} {
		h := newFixture(t, 0)
		h.srv.RegisterRead()
		if w := h.do("POST", "/v1/import", h.authHdr(), b, "Content-Type", "application/json"); w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	h := newFixture(t, 0)
	h.srv.RegisterRead()
	if w := h.do("POST", "/v1/import", h.authHdr(), `{"config":"nonsense {{{"}`, "Content-Type", "application/json"); w.Code != 422 {
		t.Errorf("bad config: %d", w.Code)
	}
}
