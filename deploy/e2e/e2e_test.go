package e2e

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// Fixed values of the end-to-end project. The dhcpd container name stands in
// for ns10's isc-dhcpd in the README's commands.
const (
	e2eProject  = "mooring-e2e"
	e2eDhcpd    = "mooring-e2e-isc-dhcpd"
	e2eSubnet   = "subnet 172.31.250.0 netmask 255.255.255.0 { }\n"
	e2eSecret   = "TW9vcmluZ1Rlc3RTZWNyZXROb3RSZWFs" // ns10-anon.conf's sample TSIG secret
	e2eLiveMode = 0o644
)

// e2eEnv is one running end-to-end project: its env file, host folders,
// base URL and token.
type e2eEnv struct {
	t         *testing.T
	envFile   string
	configDir string
	dataDir   string
	base      string
	token     string
	client    *http.Client
}

// scrub removes the token and the fixture secret from text before it reaches
// test output.
func (e *e2eEnv) scrub(s string) string {
	s = strings.ReplaceAll(s, e2eSecret, "[SECRET]")
	if e.token != "" {
		s = strings.ReplaceAll(s, e.token, "[TOKEN]")
	}
	return s
}

// compose runs docker compose for the e2e project from deploy/ (the project
// directory, as /dockerdata/mooring on ns10) and returns stdout and stderr.
func (e *e2eEnv) compose(args ...string) (string, string, error) {
	e.t.Helper()
	full := append([]string{"compose", "-p", e2eProject, "--env-file", e.envFile,
		"-f", "compose.yml", "-f", "e2e/compose.e2e.yaml"}, args...)
	cmd := exec.Command("docker", full...)
	cmd.Dir = ".."
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	return so.String(), se.String(), err
}

// mustCompose is compose that fails the test on error.
func (e *e2eEnv) mustCompose(args ...string) string {
	e.t.Helper()
	so, se, err := e.compose(args...)
	if err != nil {
		e.t.Fatalf("docker compose %v: %v\n%s\n%s", args, err, e.scrub(so), e.scrub(se))
	}
	return so
}

// sh runs a bash script on the host in dir, as the operator would on ns10.
func (e *e2eEnv) sh(dir, script string) string {
	e.t.Helper()
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("host script failed: %v\n%s\n%s", err, script, e.scrub(string(out)))
	}
	return strings.TrimSpace(string(out))
}

// apiPath moves a /v1 path under /api: the API answers 410 on bare /v1.
func apiPath(path string) string {
	if strings.HasPrefix(path, "/v1") {
		return "/api" + path
	}
	return path
}

// call sends an authorised request and returns status, headers and body.
func (e *e2eEnv) call(method, path, ifMatch, body string) (int, http.Header, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+apiPath(path), strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

// liveIs reads GET /v1/live and reports whether base.equal, head.equal and
// rendered_equal are exactly the wanted values, with the body for messages.
func (e *e2eEnv) liveIs(base, head, rendered bool) (bool, string) {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/live", "", "")
	var v struct {
		Base          *struct{ Equal bool } `json:"base"`
		Head          *struct{ Equal bool } `json:"head"`
		RenderedEqual *bool                 `json:"rendered_equal"`
	}
	if code != 200 || json.Unmarshal(b, &v) != nil || v.Base == nil || v.Head == nil || v.RenderedEqual == nil {
		return false, fmt.Sprintf("GET /v1/live = %d %s", code, e.scrub(string(b)))
	}
	ok := v.Base.Equal == base && v.Head.Equal == head && *v.RenderedEqual == rendered
	return ok, e.scrub(string(b))
}

// liveState returns the live file's SHA-256 and mode as seen from the host.
func (e *e2eEnv) liveState() (string, os.FileMode) {
	e.t.Helper()
	p := filepath.Join(e.configDir, "dhcpd.conf")
	b, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		e.t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), fi.Mode().Perm()
}

// containerID returns the ID of a compose service's container.
func (e *e2eEnv) containerID(service string) string {
	e.t.Helper()
	id := strings.TrimSpace(e.mustCompose("ps", "-a", "-q", service))
	if id == "" {
		e.t.Fatalf("no container for %s", service)
	}
	return id
}

// freePort returns a currently free TCP port on 127.0.0.1.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// installRendered runs README §9 steps 3–6 from the host: render, dhcpd -t
// in a throwaway container from the running dhcpd's image, the first-install
// layout review when review is set, backup, the owner-preserving install, the
// SHA-256 compare, the atomic rename, and the restart with a running check.
func (e *e2eEnv) installRendered(root, step string, review bool) {
	t := e.t
	t.Helper()
	so := e.mustCompose("exec", "-T", "mooring-api", "/mooring-api", "render")
	rl := strings.Split(strings.TrimSpace(so), "\n")
	if len(rl) != 2 || rl[0] != "/data/staged/dhcpd.conf" || !strings.HasPrefix(rl[1], "sha256:") {
		t.Fatalf("%s: render printed %q", step, e.scrub(so))
	}
	renderHex := strings.TrimPrefix(rl[1], "sha256:")
	staged := filepath.Join(e.dataDir, "staged", "dhcpd.conf")

	// README §9.4: dhcpd -t in a throwaway container from the running image.
	img := e.sh(root, `docker inspect -f '{{.Image}}' `+e2eDhcpd)
	check := exec.Command("docker", "run", "--rm", "--network", "none", "--read-only", "--user", "1000:1000",
		"-v", e.configDir+":/config:ro", "-v", staged+":/config/dhcpd.conf:ro",
		"--entrypoint", "dhcpd", img, "-t", "-4", "-cf", "/config/dhcpd.conf")
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("%s: dhcpd -t --user 1000:1000 on the staged file: %v\n%s", step, err, e.scrub(string(out)))
	}

	// README §7: review the first install's layout change without the
	// secret line (less replaced by the captured output; diff exits 1).
	if review {
		out := e.sh(e.configDir, `diff -u dhcpd.conf `+staged+` | grep -v -i secret || true`)
		if !strings.Contains(out, "+++ ") || strings.Contains(out, e2eSecret) {
			t.Fatalf("%s: layout review: want a diff without the secret, got %d bytes (secret present: %v)",
				step, len(out), strings.Contains(out, e2eSecret))
		}
	}

	// README §9.5, its exact commands: backup, install keeping owner, group
	// and mode, sha256 compare, atomic rename.
	owner0 := e.sh(e.configDir, `stat -c '%u:%g %a' dhcpd.conf`)
	// %N: the two installs can fall within one second, so the backup names
	// need nanoseconds to stay distinct; the README's %S-only stamp is for a
	// human making one install at a time.
	e.sh(e.configDir, `cp -p dhcpd.conf "dhcpd.conf.bak-$(date +%Y%m%dT%H%M%S%N)"`)
	e.sh(e.configDir, `install -o "$(stat -c %u dhcpd.conf)" -g "$(stat -c %g dhcpd.conf)" -m "$(stat -c %a dhcpd.conf)" `+staged+` dhcpd.conf.new`)
	// The README's chained form: the mv runs only when the check passes.
	e.sh(e.configDir, `echo "`+renderHex+`  dhcpd.conf.new" | sha256sum -c - && mv dhcpd.conf.new dhcpd.conf`)
	if owner := e.sh(e.configDir, `stat -c '%u:%g %a' dhcpd.conf`); owner != owner0 {
		t.Fatalf("%s: install changed owner/group/mode %s → %s", step, owner0, owner)
	}

	// README §9.6: record RestartCount, restart, wait 10 s, then inspect by
	// exact name (running, not restarting, same count) and look for the
	// listening lines in the log.
	const inspect = `docker inspect -f '{{.State.Running}} {{.State.Restarting}} {{.RestartCount}}' ` + e2eDhcpd
	before := strings.Fields(e.sh(root, inspect))
	e.sh(root, `docker restart `+e2eDhcpd+` >/dev/null`)
	time.Sleep(10 * time.Second)
	after := strings.Fields(e.sh(root, inspect))
	if len(before) != 3 || len(after) != 3 || after[0] != "true" || after[1] != "false" || after[2] != before[2] {
		logs, _ := docker(t, "logs", "--tail", "50", e2eDhcpd)
		t.Fatalf("%s: isc-dhcpd not stable after restart (before %v, after %v)\n%s", step, before, after, e.scrub(logs))
	}
	if out := e.sh(root, `docker logs --since 1m `+e2eDhcpd+` 2>&1 | grep -E 'Listening on|Sending on'`); out == "" {
		t.Fatalf("%s: no Listening on/Sending on lines in the isc-dhcpd log", step)
	}
}

// adopt reads the draft ETag via HEAD (README §9.7) and adopts, requiring
// 200 with the wanted "changed" value.
func (e *e2eEnv) adopt(step string, changed bool) {
	e.t.Helper()
	_, h, _ := e.call("HEAD", "/v1/draft", "", "")
	etag := h.Get("ETag")
	if etag == "" {
		e.t.Fatalf("%s: HEAD /v1/draft has no ETag", step)
	}
	want := fmt.Sprintf(`"changed":%v`, changed)
	if code, _, b := e.call("POST", "/v1/live/adopt", etag, ""); code != 200 || !bytes.Contains(b, []byte(want)) {
		e.t.Fatalf("%s: adopt = %d %s, want 200 %s", step, code, e.scrub(string(b)), want)
	}
}

// e2eFixture returns ns10-anon.conf with the e2e subnet (the bridge network
// dhcpd listens on) appended.
func e2eFixture(t *testing.T) []byte {
	t.Helper()
	fixture, err := os.ReadFile("../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	return append(fixture, []byte("\n"+e2eSubnet)...)
}

// startE2E writes liveBytes as the live file with mode, brings up the e2e
// project (compose.yml plus the isc-dhcpd overlay, extraEnv appended to the
// env file), waits for mooring-api to be healthy, dhcpd to run and the
// helper to listen, and creates a token. It returns the environment, its
// root folder and the API and helper container IDs; teardown is registered.
func startE2E(t *testing.T, liveBytes []byte, mode os.FileMode, extraEnv ...string) (*e2eEnv, string, string, string) {
	t.Helper()
	tag, _ := image(t)
	root := t.TempDir()
	e := &e2eEnv{t: t, configDir: filepath.Join(root, "config"), dataDir: filepath.Join(root, "data"),
		client: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}}
	if err := os.Mkdir(e.configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(e.configDir, "dhcpd.conf")
	if err := os.WriteFile(live, liveBytes, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(live, mode); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	e.base = "https://127.0.0.1:" + strconv.Itoa(port)
	e.envFile = filepath.Join(root, "env")
	env := strings.Join(append([]string{
		"MOORING_VERSION=" + strings.TrimPrefix(tag, "mooring-api:"),
		"MOORING_CONFIG_DIR=" + e.configDir,
		"MOORING_DATA_DIR=" + e.dataDir,
		"MOORING_BIND=127.0.0.1",
		"MOORING_PORT=" + strconv.Itoa(port),
		"MOORING_TLS_HOSTS=127.0.0.1",
		"MOORING_DOCKER_GID=" + dockerGID(t),
		"MOORING_TARGET=" + e2eDhcpd,
		"MOORING_API_PIN=" + examplePin,
		"MOORING_E2E_DHCPD_IMAGE=" + dhcpdtest.Image,
		"MOORING_E2E_DHCPD_NAME=" + e2eDhcpd,
	}, extraEnv...), "\n") + "\n"
	if err := os.WriteFile(e.envFile, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, se, err := e.compose("down", "-v", "--remove-orphans"); err != nil {
			t.Errorf("compose down: %v\n%s", err, e.scrub(se))
		}
	})

	// 1. Both containers running, mooring-api healthy. A leftover from an
	// interrupted run would block the fixed dhcpd container name.
	e.mustCompose("down", "-v", "--remove-orphans")
	e.mustCompose("up", "-d")
	apiID := e.containerID("mooring-api")
	deadline := time.Now().Add(60 * time.Second)
	health := ""
	for time.Now().Before(deadline) {
		health, _ = docker(t, "inspect", "-f", "{{.State.Health.Status}}", apiID)
		if health == "healthy" {
			break
		}
		time.Sleep(time.Second)
	}
	if health != "healthy" {
		logs, _ := docker(t, "logs", apiID)
		t.Fatalf("step 1: mooring-api not healthy in 60s (%q)\n%s", health, e.scrub(logs))
	}
	time.Sleep(3 * time.Second) // let dhcpd bind or exit
	if running, _ := docker(t, "inspect", "-f", "{{.State.Running}}", e2eDhcpd); running != "true" {
		logs, _ := docker(t, "logs", "--tail", "30", e2eDhcpd)
		t.Fatalf("step 1: dhcpd cannot run on a bridge network (running=%q); not weakening the step\n%s", running, e.scrub(logs))
	}

	// 1b. The helper runs beside it and has made its socket in helper-run.
	helperID := e.containerID("mooring-helper")
	if running, _ := docker(t, "inspect", "-f", "{{.State.Running}}", helperID); running != "true" {
		logs, _ := docker(t, "logs", helperID)
		t.Fatalf("step 1b: mooring-helper not running\n%s", e.scrub(logs))
	}
	if logs, _ := docker(t, "logs", helperID); !strings.Contains(logs, "helper listening") {
		t.Errorf("step 1b: helper has not logged that it listens:\n%s", e.scrub(logs))
	}

	// 2. Token via `docker compose run --rm` prints one token line.
	so := e.mustCompose("run", "--rm", "-T", "mooring-api", "token", "create")
	lines := strings.Split(strings.TrimSpace(so), "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) == "" || strings.ContainsAny(strings.TrimSpace(lines[0]), " \t") {
		t.Fatalf("step 2: token create printed %d lines, want one token line", len(lines))
	}
	e.token = strings.TrimSpace(lines[0])
	return e, root, apiID, helperID
}

// TestEndToEnd runs compose.yml's mooring-api beside a local isc-dhcpd
// container on a bridge network and walks the README's first import and
// supervised workflow with the README's own commands, first with an empty
// draft (the layout-only first install), then with a change: render, dhcpd -t in a
// throwaway container, backup and install, the SHA-256 compare, the atomic
// rename, the restart, and adopt. It never touches ns10.
func TestEndToEnd(t *testing.T) {
	e, root, apiID, _ := startE2E(t, e2eFixture(t), e2eLiveMode)

	// 3. First import, then GET /v1/live: base and head equal, rendered_equal
	// false (README §7): the hand-written file is not in Mooring's layout.
	sum0, mode0 := e.liveState()
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("step 3: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	if ok, body := e.liveIs(true, true, false); !ok {
		t.Fatalf("step 3: want base and head equal, rendered_equal false after import: %s", body)
	}
	if sum, mode := e.liveState(); sum != sum0 || mode != mode0 {
		t.Fatalf("step 6: import changed the live file (sha %s→%s, mode %o→%o)", sum0, sum, mode0, mode)
	}

	// 3b. README §7: the first install is made with an empty draft, so the
	// layout is the only difference. Adopt then answers changed false (the
	// head already is the base) and rendered_equal stays true from here on.
	// The README's empty-draft checks, verbatim.
	if _, _, b := e.call("GET", "/v1/draft", "", ""); !bytes.Contains(b, []byte(`"changes":[]`)) {
		t.Fatalf("step 3b: draft not empty before the first install: %s", e.scrub(string(b)))
	}
	if _, _, b := e.call("GET", "/v1/draft/diff", "", ""); !bytes.Contains(b, []byte(`"semantic":[]`)) {
		t.Fatalf("step 3b: draft diff not empty before the first install: %s", e.scrub(string(b)))
	}
	e.installRendered(root, "step 3b", true)
	if ok, body := e.liveIs(true, true, true); !ok {
		t.Fatalf("step 3b: pre-adopt check after the first install: %s", body)
	}
	e.adopt("step 3b", false)
	if ok, body := e.liveIs(true, true, true); !ok {
		t.Fatalf("step 3b: live after adopting the first install: %s", body)
	}

	// 4. Draft change, then render, dhcpd -t, install, restart (README §9).
	_, h, _ := e.call("GET", "/v1/draft", "", "")
	if code, _, b := e.call("POST", "/v1/reservations", h.Get("ETag"),
		`{"name":"e2e-host","mac":"02:00:00:00:e2:01","fixed_addresses":["192.168.30.201"]}`); code != 201 {
		t.Fatalf("step 4: add reservation = %d %s", code, e.scrub(string(b)))
	}
	if ok, body := e.liveIs(true, false, false); !ok {
		t.Fatalf("step 4: live before the install: %s", body)
	}
	e.installRendered(root, "step 4", false)
	// README §9.7 pre-adopt check: the live file is the rendered head.
	if ok, body := e.liveIs(false, true, true); !ok {
		t.Fatalf("step 4: pre-adopt check: want base false, head and rendered_equal true: %s", body)
	}

	// 5. Adopt with the ETag read via HEAD; then all equal and draft empty.
	sum1, mode1 := e.liveState()
	e.adopt("step 5", true)
	if ok, body := e.liveIs(true, true, true); !ok {
		t.Fatalf("step 5: live not all equal after adopt: %s", body)
	}
	_, _, b := e.call("GET", "/v1/draft", "", "")
	var d struct {
		Changes []json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(b, &d); err != nil || len(d.Changes) != 0 {
		t.Fatalf("step 5: draft not empty after adopt: %s", e.scrub(string(b)))
	}

	// 6. /config is mounted read-write (the API installs into it); adopt left the live file alone.
	mounts, _ := docker(t, "inspect", "-f", "{{json .Mounts}}", apiID)
	var ms []struct {
		Destination string
		RW          bool
	}
	if err := json.Unmarshal([]byte(mounts), &ms); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range ms {
		if m.Destination == "/config" {
			found = true
			if !m.RW {
				t.Error("step 6: /config is mounted read-only")
			}
		}
	}
	if !found {
		t.Error("step 6: no /config mount")
	}
	if sum, mode := e.liveState(); sum != sum1 || mode != mode1 {
		t.Errorf("step 6: adopt changed the live file (sha %s→%s, mode %o→%o)", sum1, sum, mode1, mode)
	}

	// 7. The logs hold neither the token nor the fixture's TSIG secret.
	so, se, err := e.compose("logs", "--no-color")
	if err != nil {
		t.Fatalf("step 7: compose logs: %v", err)
	}
	logs := so + se
	if strings.Contains(logs, e.token) {
		t.Error("step 7: compose logs contain the token")
	}
	if strings.Contains(logs, e2eSecret) {
		t.Error("step 7: compose logs contain the TSIG secret")
	}
	if !strings.Contains(logs, "mooring-api") || !strings.Contains(logs, "isc-dhcpd") {
		t.Errorf("step 7: logs do not cover both services")
	}
}

// dockerGID returns the group ID that owns the local Docker socket.
func dockerGID(t *testing.T) string {
	t.Helper()
	fi, err := os.Stat("/var/run/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no stat_t for docker.sock")
	}
	return strconv.Itoa(int(st.Gid))
}

// e2eDeployMode is the live file's mode in TestEndToEndDeploy: ns10's 0640,
// so the backup's mode is seen to follow the live file's, not a default.
const e2eDeployMode = 0o640

// configListing returns the config folder's entries, name → mode.
func (e *e2eEnv) configListing() map[string]os.FileMode {
	e.t.Helper()
	ents, err := os.ReadDir(e.configDir)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]os.FileMode{}
	for _, de := range ents {
		fi, err := de.Info()
		if err != nil {
			e.t.Fatal(err)
		}
		out[de.Name()] = fi.Mode().Perm()
	}
	return out
}

// noLeftovers fails when a test or temp file of a deployment is in the
// config folder.
func (e *e2eEnv) noLeftovers(step string) {
	e.t.Helper()
	for name := range e.configListing() {
		if strings.HasPrefix(name, ".mooring-test-") || strings.HasPrefix(name, ".mooring-tmp-") {
			e.t.Errorf("%s: leftover %s in the config folder", step, name)
		}
	}
}

// etag returns the draft head's ETag via HEAD (README §8 step 4).
func (e *e2eEnv) etag(step string) string {
	e.t.Helper()
	_, h, _ := e.call("HEAD", "/v1/draft", "", "")
	tag := h.Get("ETag")
	if tag == "" {
		e.t.Fatalf("%s: HEAD /v1/draft has no ETag", step)
	}
	return tag
}

// e2eDeployment is the body of a 201 from a deployment or a restore.
type e2eDeployment struct {
	ID             string `json:"id"`
	RevisionID     string `json:"revision_id"`
	Status         string `json:"status"`
	RenderedSHA256 string `json:"rendered_sha256"`
	Backup         string `json:"backup"`
}

// deploy posts path with the draft head's ETag, requires 201 applied and
// checks what README §8 promises of a deployment: the live file is the
// rendering, it kept its mode, dhcpd was restarted after the request and
// runs, the backup holds the previous bytes beside the live file with the
// live file's mode and in the data folder's backups (0600), no test or temp
// file is left, the draft is empty and GET /v1/drift is false.
func (e *e2eEnv) deploy(step, path string) e2eDeployment {
	t := e.t
	t.Helper()
	prev, err := os.ReadFile(filepath.Join(e.configDir, "dhcpd.conf"))
	if err != nil {
		t.Fatal(err)
	}
	_, mode0 := e.liveState()
	began := time.Now()
	code, h, b := e.call("POST", path, e.etag(step), "")
	var d e2eDeployment
	if code != 201 || json.Unmarshal(b, &d) != nil || d.Status != "applied" || d.Backup == "" {
		logs, _ := docker(t, "logs", "--tail", "30", e2eDhcpd)
		t.Fatalf("%s: POST %s = %d %s, want 201 applied with a backup\n%s", step, path, code, e.scrub(string(b)), e.scrub(logs))
	}
	if h.Get("ETag") == "" || h.Get("Location") != "/api/v1/deployments/"+d.ID {
		t.Errorf("%s: ETag %q, Location %q", step, h.Get("ETag"), h.Get("Location"))
	}
	sum, mode := e.liveState()
	if sum != d.RenderedSHA256 || mode != mode0 {
		t.Errorf("%s: live sha %s mode %o, want the deployment's %s and mode %o", step, sum, mode, d.RenderedSHA256, mode0)
	}
	// dhcpd was restarted by the deployment and is up on the new file.
	st, _ := docker(t, "inspect", "-f", "{{.State.Running}} {{.State.Restarting}} {{.State.StartedAt}}", e2eDhcpd)
	f := strings.Fields(st)
	var started time.Time
	perr := fmt.Errorf("no StartedAt in %q", st)
	if len(f) == 3 {
		started, perr = time.Parse(time.RFC3339Nano, f[2])
	}
	if perr != nil || f[0] != "true" || f[1] != "false" || started.Before(began.Add(-time.Second)) {
		t.Errorf("%s: isc-dhcpd state %q, want running, not restarting, started after %s", step, st, began.UTC().Format(time.RFC3339))
	}
	if out, err := docker(t, "exec", e2eDhcpd, "sha256sum", "/config/dhcpd.conf"); err != nil || !strings.HasPrefix(out, d.RenderedSHA256) {
		t.Errorf("%s: dhcpd's /config/dhcpd.conf is not the deployed file: %v %q", step, err, out)
	}
	// The backup, beside the live file and in the data folder.
	ls := e.configListing()
	if bm, ok := ls[d.Backup]; !ok || !strings.HasPrefix(d.Backup, "dhcpd.conf.mooring-") || bm != mode0 {
		t.Errorf("%s: backup %q: present %v, mode %o, want dhcpd.conf.mooring-* with mode %o", step, d.Backup, ok, bm, mode0)
	}
	if got, err := os.ReadFile(filepath.Join(e.configDir, d.Backup)); err != nil || !bytes.Equal(got, prev) {
		t.Errorf("%s: backup beside the live file does not hold the previous file (%v)", step, err)
	}
	cp := filepath.Join(e.dataDir, "backups", d.Backup)
	if got, err := os.ReadFile(cp); err != nil || !bytes.Equal(got, prev) {
		t.Errorf("%s: no copy of the backup in the data folder's backups (%v)", step, err)
	} else if fi, _ := os.Stat(cp); fi.Mode().Perm() != 0o600 {
		t.Errorf("%s: data backup mode %o, want 600", step, fi.Mode().Perm())
	}
	e.noLeftovers(step)
	if _, _, b := e.call("GET", "/v1/draft", "", ""); !bytes.Contains(b, []byte(`"changes":[]`)) {
		t.Errorf("%s: draft not empty after the deployment: %s", step, e.scrub(string(b)))
	}
	e.noDrift(step, d.RenderedSHA256)
	return d
}

// noDrift requires GET /v1/drift to answer drift false with both SHA-256s
// equal to want.
func (e *e2eEnv) noDrift(step, want string) {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/drift", "", "")
	var v struct {
		Drift          *bool  `json:"drift"`
		LiveSHA256     string `json:"live_sha256"`
		DeployedSHA256 string `json:"deployed_sha256"`
	}
	if code != 200 || json.Unmarshal(b, &v) != nil || v.Drift == nil || *v.Drift ||
		v.LiveSHA256 != want || v.DeployedSHA256 != want {
		e.t.Errorf("%s: GET /v1/drift = %d %s, want drift false with both sha256 %s", step, code, e.scrub(string(b)), want)
	}
}

// addReservation adds a reservation to the draft.
func (e *e2eEnv) addReservation(step, name, mac, addr string) {
	e.t.Helper()
	body := fmt.Sprintf(`{"name":%q,"mac":%q,"fixed_addresses":[%q]}`, name, mac, addr)
	if code, _, b := e.call("POST", "/v1/reservations", e.etag(step), body); code != 201 {
		e.t.Fatalf("%s: add reservation = %d %s", step, code, e.scrub(string(b)))
	}
}

// TestEndToEndDeploy runs compose.yml's mooring-api and mooring-helper
// beside a local isc-dhcpd and walks README §8 and §8a through the API:
// validate, deploy (twice), the drift refusal, and the restore of the first
// deployment, checking the live folder, the backups, dhcpd's state and the
// logs at each step. The live file starts as Mooring's rendering of the
// fixture (as after README §7's first install). MOORING_TARGET_STOP_S=2
// keeps the restarts short. It never touches ns10.
//
// The dhcpd_test_failed case is not driven here: probing the pinned image
// found no construct that the API's checks (L1–L3, the semantic layer)
// accept and dhcpd -t refuses, so it stays covered by the internal/deploy,
// internal/draft and internal/api tests with a fake helper.
func TestEndToEndDeploy(t *testing.T) {
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, helperID := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2")

	// 1. The helper's mounts are exactly the Docker socket, helper-run, helper-status and helper-state.
	mounts, _ := docker(t, "inspect", "-f", "{{json .Mounts}}", helperID)
	var ms []struct {
		Type, Name, Source, Destination string
	}
	if err := json.Unmarshal([]byte(mounts), &ms); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, mt := range ms {
		src := mt.Source
		if mt.Type == "volume" {
			src = mt.Name
		}
		got[mt.Destination] = mt.Type + ":" + src
	}
	if len(got) != 4 || got["/var/run/docker.sock"] != "bind:/var/run/docker.sock" ||
		got["/run/mooring"] != "volume:"+e2eProject+"_helper-run" ||
		got["/run/mooring-status"] != "volume:"+e2eProject+"_helper-status" ||
		got["/var/lib/mooring-helper"] != "volume:"+e2eProject+"_helper-state" {
		t.Errorf("step 1: helper mounts %v, want exactly docker.sock, helper-run, helper-status and helper-state", got)
	}
	// The API's helper-run is read-only; steps 3 to 7 show it still
	// connects to the helper's socket.
	apiMounts, _ := docker(t, "inspect", "-f", "{{json .Mounts}}", e.containerID("mooring-api"))
	var ams []struct {
		Destination string
		RW          bool
	}
	if err := json.Unmarshal([]byte(apiMounts), &ams); err != nil {
		t.Fatal(err)
	}
	apiRO := false
	for _, m := range ams {
		if m.Destination == "/run/mooring" {
			apiRO = !m.RW
		}
	}
	if !apiRO {
		t.Errorf("step 1: API mounts %+v, want /run/mooring read-only", ams)
	}

	// 2. Import; the live file is the rendering, so nothing drifts.
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("step 2: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	if ok, body := e.liveIs(true, true, true); !ok {
		t.Fatalf("step 2: want all equal after importing the rendered file: %s", body)
	}
	sum0, _ := e.liveState()
	e.noDrift("step 2", sum0)

	// 3. An empty draft validates (README §10 step 7) and is not deployed.
	if code, _, b := e.call("POST", "/v1/draft/validate", "", ""); code != 200 || !bytes.Contains(b, []byte(`"ok":true`)) {
		t.Fatalf("step 3: validate the empty draft = %d %s, want 200 ok true", code, e.scrub(string(b)))
	}
	ls0 := e.configListing()
	if code, _, b := e.call("POST", "/v1/deployments", e.etag("step 3"), ""); code != 409 || !bytes.Contains(b, []byte(`"empty_draft"`)) {
		t.Errorf("step 3: deploy an empty draft = %d %s, want 409 empty_draft", code, e.scrub(string(b)))
	}

	// 4. Add a reservation, validate (nothing installed), deploy.
	e.addReservation("step 4", "e2e-host", "02:00:00:00:e2:01", "192.168.30.201")
	if code, _, b := e.call("POST", "/v1/draft/validate", "", ""); code != 200 || !bytes.Contains(b, []byte(`"ok":true`)) {
		t.Fatalf("step 4: validate = %d %s, want 200 ok true", code, e.scrub(string(b)))
	}
	if ls := e.configListing(); fmt.Sprint(ls) != fmt.Sprint(ls0) {
		t.Errorf("step 4: validate changed the config folder: %v → %v", ls0, ls)
	}
	if s, _ := e.liveState(); s != sum0 {
		t.Error("step 4: validate changed the live file")
	}
	d1 := e.deploy("step 4", "/v1/deployments")

	// 5. A second change, deployed.
	e.addReservation("step 5", "e2e-host2", "02:00:00:00:e2:02", "192.168.30.202")
	d2 := e.deploy("step 5", "/v1/deployments")
	if d2.RenderedSHA256 == d1.RenderedSHA256 {
		t.Fatal("step 5: the second deployment rendered the same file")
	}

	// 5b. The deployments wrote a mooring-id marker inside every host block;
	// drift reports no id findings. Stripping one host's marker is not drift,
	// but GET /v1/drift counts it as W-id-missing.
	livePath := filepath.Join(e.configDir, "dhcpd.conf")
	withMarkers, err := os.ReadFile(livePath)
	if err != nil {
		t.Fatal(err)
	}
	hostBlocks := regexp.MustCompile(`(?m)^[ \t]*host\s+\S+\s*\{[ \t]*$`).FindAll(withMarkers, -1)
	markedHosts := regexp.MustCompile(`(?m)^[ \t]*host\s+\S+\s*\{[ \t]*\n[ \t]*# mooring-id: host=`).FindAll(withMarkers, -1)
	if len(hostBlocks) == 0 || len(markedHosts) != len(hostBlocks) {
		t.Errorf("step 5b: %d host blocks, %d with a marker line inside, want all", len(hostBlocks), len(markedHosts))
	}
	driftIDs := func(step string, wantMissing int) {
		t.Helper()
		code, _, b := e.call("GET", "/v1/drift", "", "")
		var v struct {
			Drift      *bool            `json:"drift"`
			IDFindings []map[string]any `json:"id_findings"`
			IDCounts   map[string]int   `json:"id_counts"`
		}
		if code != 200 || json.Unmarshal(b, &v) != nil || v.Drift == nil || *v.Drift || len(v.IDFindings) != wantMissing || v.IDCounts["W-id-missing"] != wantMissing {
			t.Errorf("%s: GET /v1/drift = %d %s, want drift false and %d W-id-missing", step, code, e.scrub(string(b)), wantMissing)
		}
	}
	driftIDs("step 5b", 0)
	stripped := regexp.MustCompile(`(?m)^([ \t]*host\s+e2e-host\s*\{[ \t]*\n)[ \t]*# mooring-id: host=[^\n]*\n`).ReplaceAll(withMarkers, []byte("$1"))
	if bytes.Equal(stripped, withMarkers) {
		t.Fatal("step 5b: the e2e-host block has no marker to strip")
	}
	if err := os.WriteFile(livePath, stripped, e2eDeployMode); err != nil {
		t.Fatal(err)
	}
	driftIDs("step 5b (one marker stripped)", 1)
	if err := os.WriteFile(livePath, withMarkers, e2eDeployMode); err != nil {
		t.Fatal(err)
	}

	// 6. A hand edit is drift: GET /v1/drift says so, a restore is refused
	// with 409 drift and leaves the folder alone. Then the edit is undone.
	live := filepath.Join(e.configDir, "dhcpd.conf")
	good, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, append(append([]byte{}, good...), "# hand edit\n"...), e2eDeployMode); err != nil {
		t.Fatal(err)
	}
	if code, _, b := e.call("GET", "/v1/drift", "", ""); code != 200 || !bytes.Contains(b, []byte(`"drift":true`)) {
		t.Errorf("step 6: GET /v1/drift after a hand edit = %d %s, want drift true", code, e.scrub(string(b)))
	}
	ls6 := e.configListing()
	sum6, _ := e.liveState()
	if code, _, b := e.call("POST", "/v1/deployments/"+d1.ID+"/restore", e.etag("step 6"), ""); code != 409 || !bytes.Contains(b, []byte(`"drift"`)) {
		t.Errorf("step 6: restore while drifted = %d %s, want 409 drift", code, e.scrub(string(b)))
	}
	if s, _ := e.liveState(); s != sum6 || fmt.Sprint(e.configListing()) != fmt.Sprint(ls6) {
		t.Error("step 6: the refused restore changed the config folder")
	}
	if err := os.WriteFile(live, good, e2eDeployMode); err != nil {
		t.Fatal(err)
	}
	e.noDrift("step 6", d2.RenderedSHA256)

	// 7. Restore the first deployment: the live file is its rendering again,
	// and a new revision with cause rollback is the base.
	r := e.deploy("step 7", "/v1/deployments/"+d1.ID+"/restore")
	if r.RenderedSHA256 != d1.RenderedSHA256 || r.RevisionID != d1.RevisionID {
		t.Errorf("step 7: restore rendered %s of %s, want the first deployment's %s of %s",
			r.RenderedSHA256, r.RevisionID, d1.RenderedSHA256, d1.RevisionID)
	}
	_, _, b := e.call("GET", "/v1/revisions", "", "")
	var revs struct {
		Revisions []struct {
			Cause string `json:"cause"`
		} `json:"revisions"`
	}
	if err := json.Unmarshal(b, &revs); err != nil || !strings.Contains(fmt.Sprint(revs.Revisions), "rollback") {
		t.Errorf("step 7: no rollback revision in GET /v1/revisions: %s", e.scrub(string(b)))
	}
	if code, _, b := e.call("GET", "/v1/deployments", "", ""); code != 200 || bytes.Count(b, []byte(`"status":"applied"`)) != 3 {
		t.Errorf("step 7: GET /v1/deployments = %d %s, want three applied", code, e.scrub(string(b)))
	}

	// 8. The logs hold neither the token nor the fixture's TSIG secret.
	so, se, err := e.compose("logs", "--no-color")
	if err != nil {
		t.Fatalf("step 8: compose logs: %v", err)
	}
	logs := so + se
	if strings.Contains(logs, e.token) || strings.Contains(logs, e2eSecret) {
		t.Errorf("step 8: logs contain the token (%v) or the TSIG secret (%v)",
			strings.Contains(logs, e.token), strings.Contains(logs, e2eSecret))
	}
	if !strings.Contains(logs, "mooring-helper") {
		t.Error("step 8: logs do not cover the helper")
	}
}
