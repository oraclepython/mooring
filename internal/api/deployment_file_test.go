package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/store"
)

func shaOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func masked(s string) string { return deploy.Mask(s, deploy.Secrets([]byte(s))) }

// addRow records an applied deployment of the draft's base that started age
// ago; change alters it first.
func (d *depFixture) addRow(t *testing.T, age time.Duration, change func(*store.Deployment)) store.Deployment {
	t.Helper()
	start := time.Now().UTC().Add(-age)
	row := store.Deployment{RevisionID: d.draftNow(t).BaseID, Status: store.DeploymentApplied, RenderedSHA256: "aa",
		Started: start, Finished: start}
	if change != nil {
		change(&row)
	}
	row, err := d.srv.store.DeploymentCreate(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// giveBackup names row's backup and writes text as its config folder copy.
func (d *depFixture) giveBackup(t *testing.T, row store.Deployment, text string) store.Deployment {
	t.Helper()
	row.Backup = "dhcpd.conf.mooring-" + row.Started.Format("20060102T150405Z") + "-" + row.ID[len(row.ID)-8:]
	if err := d.srv.store.DeploymentUpdate(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.dir, row.Backup), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return row
}

func (d *depFixture) get(path string) (int, string) {
	w := d.do("GET", path, d.authHdr(), "")
	return w.Code, w.Body.String()
}

// file is GET .../file of id, which must answer 200.
func (d *depFixture) file(t *testing.T, id string) (string, bool) {
	t.Helper()
	code, b := d.get("/v1/deployments/" + id + "/file")
	var out struct {
		Text  string
		Exact bool
	}
	if code != 200 || json.Unmarshal([]byte(b), &out) != nil {
		t.Fatalf("file: %d %s", code, b)
	}
	return out.Text, out.Exact
}

type diffAnswer struct {
	Against       string
	Lines         []diffLine
	Added         int
	Removed       int
	SecretChanged bool `json:"secret_changed"`
	Exact         bool
	body          string
}

// changes are the answer's '-' and '+' lines, each as op and trimmed text.
func (a diffAnswer) changes() string {
	var out []string
	for _, l := range a.Lines {
		if l.Op != " " {
			out = append(out, l.Op+strings.TrimSpace(l.Text))
		}
	}
	return strings.Join(out, "|")
}

func (d *depFixture) diff(t *testing.T, id, query string) diffAnswer {
	t.Helper()
	code, b := d.get("/v1/deployments/" + id + "/diff" + query)
	var out diffAnswer
	if code != 200 || json.Unmarshal([]byte(b), &out) != nil || out.Lines == nil {
		t.Fatalf("diff: %d %s", code, b)
	}
	out.body = b
	return out
}

// refusedGet requires path to answer status with code and message.
func (d *depFixture) refusedGet(t *testing.T, path string, status int, code, message string) string {
	t.Helper()
	got, b := d.get(path)
	if got != status || code != "" && (problemCode(t, b) != code || !strings.Contains(b, message)) {
		t.Errorf("%s: %d %s, want %d %s %q", path, got, b, status, code, message)
	}
	return b
}

func TestDeploymentFileByRendering(t *testing.T) {
	d := newDepFixture(t)
	id, _ := d.deployChange(t, d.tag, "first.example")
	text, exact := d.file(t, id)
	if !exact || text != masked(d.liveNow(t)) || strings.Contains(text, fixtureSecret) {
		t.Errorf("exact %v, text %q", exact, text)
	}
}

func TestDeploymentFileByNextBackup(t *testing.T) {
	d := newDepFixture(t)
	const installed = "# as installed\nauthoritative;\n"
	row := d.addRow(t, 3*time.Hour, func(r *store.Deployment) { r.RenderedSHA256 = shaOf(installed) })
	d.addRow(t, 2*time.Hour, nil) // no backup: passed over
	d.giveBackup(t, d.addRow(t, time.Hour, nil), installed)
	if text, exact := d.file(t, row.ID); !exact || text != installed {
		t.Errorf("exact %v, text %q", exact, text)
	}
}

func TestDeploymentFileByLive(t *testing.T) {
	d := newDepFixture(t)
	d.handEdit(t)
	row := d.addRow(t, time.Hour, func(r *store.Deployment) { r.RenderedSHA256 = shaOf(d.liveNow(t)) })
	if text, exact := d.file(t, row.ID); !exact || text != masked(d.liveNow(t)) {
		t.Errorf("exact %v, text %q", exact, text)
	}
}

func TestDeploymentFileNotExact(t *testing.T) {
	d := newDepFixture(t)
	old := d.addRow(t, 2*time.Hour, nil)
	d.giveBackup(t, d.addRow(t, time.Hour, nil), "# not it\n")
	text, exact := d.file(t, old.ID)
	if exact || text != masked(string(d.old)) {
		t.Errorf("exact %v, text %q", exact, text)
	}
	if a := d.diff(t, old.ID, "?against=live"); a.Exact {
		t.Error("diff says exact")
	}
	gone := d.addRow(t, time.Hour, func(r *store.Deployment) { r.RevisionID = "nope" })
	const msg = "The file of this deployment cannot be shown: its configuration cannot be written again and no backup holds it."
	d.refusedGet(t, "/v1/deployments/"+gone.ID+"/file", 409, "file_unavailable", msg)
	d.refusedGet(t, "/v1/deployments/"+gone.ID+"/diff?against=live", 409, "file_unavailable", msg)
}

func TestDeploymentFileRefusals(t *testing.T) {
	d := newDepFixture(t)
	row := d.addRow(t, time.Hour, nil)
	for _, p := range []string{"/file", "/diff"} {
		d.refusedGet(t, "/v1/deployments/nope"+p, 404, "", "")
		if w := d.do("GET", "/v1/deployments/"+row.ID+p, "", ""); w.Code != 401 {
			t.Errorf("%s without a token: %d", p, w.Code)
		}
	}
	d.refusedGet(t, "/v1/deployments/"+row.ID+"/diff?against=next", 400, "invalid_against", "against must be before or live")
	d.refusedGet(t, "/v1/deployments/"+row.ID+"/diff?against=", 400, "invalid_against", "against must be before or live")
	d.srv.cfg.LiveFile = ""
	for _, p := range []string{"/file", "/diff"} {
		d.refusedGet(t, "/v1/deployments/"+row.ID+p, 404, "no_live_file", "no live file")
	}
}

func TestDeploymentDiffBefore(t *testing.T) {
	d := newDepFixture(t)
	_, tag := d.deployChange(t, d.tag, "first.example")
	id, _ := d.deployChange(t, tag, "second.example")
	for _, q := range []string{"", "?against=before"} {
		a := d.diff(t, id, q)
		want := `+option domain-name "second.example";|-option domain-name "first.example";`
		if a.Against != "before" || a.Added != 1 || a.Removed != 1 || a.SecretChanged || !a.Exact || a.changes() != want {
			t.Errorf("%q: %+d %+d %v %v %q", q, a.Added, a.Removed, a.SecretChanged, a.Exact, a.changes())
		}
		if n := strings.Count(masked(d.liveNow(t)), "\n"); len(a.Lines) != n+1 {
			t.Errorf("%q: %d lines, want %d", q, len(a.Lines), n+1)
		}
	}
}

func TestDeploymentDiffNoBackup(t *testing.T) {
	d := newDepFixture(t)
	diffOf := func(id string) string { return "/v1/deployments/" + id + "/diff" }
	rec := d.addRow(t, time.Hour, func(r *store.Deployment) { r.RecordOnly = true })
	d.refusedGet(t, diffOf(rec.ID), 409, "no_backup", "This deployment changed no file: it only recorded the configuration.")
	none := d.addRow(t, time.Hour, nil)
	const missing = "There is no backup of the file before this deployment, so there is nothing to compare."
	d.refusedGet(t, diffOf(none.ID), 409, "no_backup", missing)

	const unreadable = "The backup of the file before this deployment cannot be read."
	link := d.giveBackup(t, d.addRow(t, time.Hour, nil), "x\n")
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("TARGET-TEXT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d.dir, link.Backup)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	b := d.refusedGet(t, diffOf(link.ID), 409, "no_backup", unreadable)
	_, file := d.get("/v1/deployments/" + link.ID + "/file")
	if strings.Contains(b+file+d.logs.String(), "TARGET-TEXT") {
		t.Error("the link was followed")
	}
	if log := d.logs.String(); !strings.Contains(log, `"level":"WARN"`) || !strings.Contains(log, link.ID) || strings.Contains(log, d.dir) {
		t.Errorf("log %s", log)
	}

	foreign := d.addRow(t, time.Hour, nil)
	foreign.Backup = "../x"
	if err := d.srv.store.DeploymentUpdate(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	d.refusedGet(t, diffOf(foreign.ID), 409, "no_backup", unreadable)
}

func TestDeploymentDiffLive(t *testing.T) {
	d := newDepFixture(t)
	id, _ := d.deployChange(t, d.tag, "first.example")
	if a := d.diff(t, id, "?against=live"); a.Against != "live" || a.changes() != "" || a.Added+a.Removed != 0 || a.SecretChanged || !a.Exact {
		t.Errorf("equal files: %+v %q", a.Added+a.Removed, a.changes())
	}
	d.handEdit(t)
	if a := d.diff(t, id, "?against=live"); a.changes() != `-option domain-name "hand.example";` || a.Removed != 1 || a.Added != 0 {
		t.Errorf("hand edit: %q", a.changes())
	}
	d.setLive(t, d.liveNow(t)+"garbage {\n")
	if a := d.diff(t, id, "?against=live"); !strings.HasSuffix(a.changes(), "|-garbage {") {
		t.Errorf("unparseable: %q", a.changes())
	}
	if err := os.Remove(d.path); err != nil {
		t.Fatal(err)
	}
	d.refusedGet(t, "/v1/deployments/"+id+"/diff?against=live", 503, "live_unreadable", "the live file does not exist")
	if _, b := d.get("/v1/deployments/" + id + "/diff?against=live"); strings.Contains(b, d.dir) {
		t.Errorf("a path in %s", b)
	}
}

func TestDeploymentDiffSecrets(t *testing.T) {
	d := newDepFixture(t)
	id, _ := d.deployChange(t, d.tag, "first.example")
	installed := d.liveNow(t)
	if !strings.Contains(installed, "secret "+fixtureSecret) && !strings.Contains(installed, `secret "`+fixtureSecret) {
		t.Fatal("the fixture's secret is not after its keyword")
	}
	live := func(s string) diffAnswer {
		t.Helper()
		d.setLive(t, s)
		a := d.diff(t, id, "?against=live")
		_, file := d.get("/v1/deployments/" + id + "/file")
		for _, secret := range []string{fixtureSecret, fakeSecretA, fakeSecretB} {
			if strings.Contains(a.body+file+d.logs.String(), secret) {
				t.Errorf("a secret in %s", a.body)
			}
		}
		return a
	}
	other := strings.Replace(installed, fixtureSecret, fakeSecretA, 1)
	if a := live(other); a.changes() != "" || !a.SecretChanged {
		t.Errorf("other secret: %v %q", a.SecretChanged, a.changes())
	}
	nextLine := func(s string) string { return strings.Replace(s, "secret ", "secret\n", 1) }
	if a := live(nextLine(other)); !a.SecretChanged {
		t.Error("secret on the next line: not changed")
	}
	if a := live(nextLine(installed)); a.SecretChanged {
		t.Error("same secret on the next line: changed")
	}
	if a := live(other + "garbage {\n"); !a.SecretChanged {
		t.Error("unparseable: not changed")
	}
	if a := live(other + "option domain-name \"x;\n"); !a.SecretChanged {
		t.Error("does not lex: not changed")
	}
	live(strings.Replace(other, "secret ", "secret # new\n", 1) + "option domain-name \"x;\n")
	// a key without its keyword, known from the installed file or the draft only
	live(strings.Replace(installed, fixtureSecret, fakeSecretA, 1) + "# was " + fixtureSecret + "\n")
	unquoted, quoted := "secret "+fixtureSecret+";", "secret \""+fixtureSecret+"\";"
	requoted := strings.NewReplacer(unquoted, quoted, quoted, unquoted).Replace(installed)
	if requoted == installed {
		t.Fatal("setup: nothing requoted")
	}
	if a := live(requoted); a.SecretChanged {
		t.Error("only the quotes differ: changed")
	}
	if a := live(installed + "key extra {\n algorithm hmac-md5;\n secret " + fakeSecretB + ";\n};\n"); a.SecretChanged || a.Removed != 4 {
		t.Errorf("added key: %v %q", a.SecretChanged, a.changes())
	}
}

func TestDeploymentNeighbours(t *testing.T) {
	d := newDepFixture(t)
	check := func(id, older, newer string) {
		t.Helper()
		m := body(t, d.do("GET", "/v1/deployments/"+id, d.authHdr(), ""), 200)
		for k, want := range map[string]string{"older": older, "newer": newer} {
			if got, ok := m[k]; want == "" && ok || want != "" && got != want {
				t.Errorf("%s: %s = %v, want %q", id, k, got, want)
			}
		}
	}
	only := d.addRow(t, 3*time.Hour, nil)
	check(only.ID, "", "")
	at := time.Now().UTC().Add(-2 * time.Hour)
	same := func(r *store.Deployment) { r.Started = at }
	a, b := d.addRow(t, 0, same), d.addRow(t, 0, same)
	lo, hi := min(a.ID, b.ID), max(a.ID, b.ID)
	check(only.ID, "", lo)
	check(lo, only.ID, hi)
	check(hi, lo, "")
	if _, list := d.get("/v1/deployments"); strings.Contains(list, `"older"`) || strings.Contains(list, `"newer"`) {
		t.Errorf("list: %s", list)
	}
}

func TestDeploymentFileWithoutHelper(t *testing.T) {
	d := newDepFixture(t)
	id, _ := d.deployChange(t, d.tag, "first.example")
	d.srv.helper = nil
	if _, exact := d.file(t, id); !exact {
		t.Error("not exact")
	}
	d.diff(t, id, "")
	d.diff(t, id, "?against=live")
}
