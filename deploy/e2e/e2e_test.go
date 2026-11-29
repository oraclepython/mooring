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
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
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

// call sends an authorised request and returns status, headers and body.
func (e *e2eEnv) call(method, path, ifMatch, body string) (int, http.Header, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.base+path, strings.NewReader(body))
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

// installRendered runs README §8 steps 3–6 from the host: render, dhcpd -t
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

	// README §8.4: dhcpd -t in a throwaway container from the running image.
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

	// README §8.5, its exact commands: backup, install keeping owner, group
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

	// README §8.6: record RestartCount, restart, wait 10 s, then inspect by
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

// adopt reads the draft ETag via HEAD (README §8.7) and adopts, requiring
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

// TestEndToEnd runs compose.yml's mooring-api beside a local isc-dhcpd
// container on a bridge network and walks the README's first import and
// supervised workflow with the README's own commands, first with an empty
// draft (the layout-only first install), then with a change: render, dhcpd -t in a
// throwaway container, backup and install, the SHA-256 compare, the atomic
// rename, the restart, and adopt. It never touches ns10.
func TestEndToEnd(t *testing.T) {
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
	fixture, err := os.ReadFile("../../testdata/conf/ns10-anon.conf")
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(e.configDir, "dhcpd.conf")
	if err := os.WriteFile(live, append(fixture, []byte("\n"+e2eSubnet)...), e2eLiveMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(live, e2eLiveMode); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	e.base = "https://127.0.0.1:" + strconv.Itoa(port)
	e.envFile = filepath.Join(root, "env")
	env := strings.Join([]string{
		"MOORING_VERSION=" + strings.TrimPrefix(tag, "mooring-api:"),
		"MOORING_CONFIG_DIR=" + e.configDir,
		"MOORING_DATA_DIR=" + e.dataDir,
		"MOORING_BIND=127.0.0.1",
		"MOORING_PORT=" + strconv.Itoa(port),
		"MOORING_TLS_HOSTS=127.0.0.1",
		"MOORING_DOCKER_GID=" + dockerGID(t),
		"MOORING_TARGET=" + e2eDhcpd,
		"MOORING_E2E_DHCPD_IMAGE=" + dhcpdtest.Image,
		"MOORING_E2E_DHCPD_NAME=" + e2eDhcpd,
	}, "\n") + "\n"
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

	// 4. Draft change, then render, dhcpd -t, install, restart (README §8).
	_, h, _ := e.call("GET", "/v1/draft", "", "")
	if code, _, b := e.call("POST", "/v1/reservations", h.Get("ETag"),
		`{"name":"e2e-host","mac":"02:00:00:00:e2:01","fixed_addresses":["192.168.30.201"]}`); code != 201 {
		t.Fatalf("step 4: add reservation = %d %s", code, e.scrub(string(b)))
	}
	if ok, body := e.liveIs(true, false, false); !ok {
		t.Fatalf("step 4: live before the install: %s", body)
	}
	e.installRendered(root, "step 4", false)
	// README §8.7 pre-adopt check: the live file is the rendered head.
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
