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

// liveEqual reads GET /v1/live and reports whether base and head equal the
// live file and, when rendered is set, whether the live bytes also equal the
// rendered head.
func (e *e2eEnv) liveEqual(rendered bool) (bool, string) {
	e.t.Helper()
	code, _, b := e.call("GET", "/v1/live", "", "")
	var v struct {
		Base          *struct{ Equal bool } `json:"base"`
		Head          *struct{ Equal bool } `json:"head"`
		RenderedEqual *bool                 `json:"rendered_equal"`
	}
	if code != 200 || json.Unmarshal(b, &v) != nil {
		return false, fmt.Sprintf("GET /v1/live = %d %s", code, e.scrub(string(b)))
	}
	ok := v.Base != nil && v.Base.Equal && v.Head != nil && v.Head.Equal && v.RenderedEqual != nil
	if rendered {
		ok = ok && *v.RenderedEqual
	}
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

// TestEndToEnd runs compose.yml's mooring-api beside a local isc-dhcpd
// container on a bridge network and walks the README's first import and
// supervised workflow with the README's own commands: render, dhcpd -t in a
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

	// 1. Both containers running, mooring-api healthy.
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

	// 2. Token via `docker compose run --rm` prints one token line.
	so := e.mustCompose("run", "--rm", "-T", "mooring-api", "token", "create")
	lines := strings.Split(strings.TrimSpace(so), "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) == "" || strings.ContainsAny(strings.TrimSpace(lines[0]), " \t") {
		t.Fatalf("step 2: token create printed %d lines, want one token line", len(lines))
	}
	e.token = strings.TrimSpace(lines[0])

	// 3. First import, then GET /v1/live: base and head equal. A hand-written
	// file is not Mooring's rendering byte for byte, so rendered_equal only
	// becomes true once a rendered file is installed (step 5).
	sum0, mode0 := e.liveState()
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("step 3: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	if ok, body := e.liveEqual(false); !ok {
		t.Fatalf("step 3: live base/head not equal after import: %s", body)
	}
	if sum, mode := e.liveState(); sum != sum0 || mode != mode0 {
		t.Fatalf("step 6: import changed the live file (sha %s→%s, mode %o→%o)", sum0, sum, mode0, mode)
	}

	// 4. Draft change, render, dhcpd -t, install, restart.
	_, h, _ := e.call("GET", "/v1/draft", "", "")
	if code, _, b := e.call("POST", "/v1/reservations", h.Get("ETag"),
		`{"name":"e2e-host","mac":"02:00:00:00:e2:01","fixed_addresses":["192.168.30.201"]}`); code != 201 {
		t.Fatalf("step 4: add reservation = %d %s", code, e.scrub(string(b)))
	}
	so = e.mustCompose("exec", "-T", "mooring-api", "/mooring-api", "render")
	rl := strings.Split(strings.TrimSpace(so), "\n")
	if len(rl) != 2 || rl[0] != "/data/staged/dhcpd.conf" || !strings.HasPrefix(rl[1], "sha256:") {
		t.Fatalf("step 4: render printed %q", e.scrub(so))
	}
	renderHex := strings.TrimPrefix(rl[1], "sha256:")
	staged := filepath.Join(e.dataDir, "staged", "dhcpd.conf")

	// README §8.4: dhcpd -t in a throwaway container from the running image.
	img := e.sh(root, `docker inspect -f '{{.Image}}' `+e2eDhcpd)
	check := exec.Command("docker", "run", "--rm", "--network", "none", "--read-only", "--user", "1000:1000",
		"-v", e.configDir+":/config:ro", "-v", staged+":/config/dhcpd.conf:ro",
		"--entrypoint", "dhcpd", img, "-t", "-4", "-cf", "/config/dhcpd.conf")
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("step 4: dhcpd -t --user 1000:1000 on the staged file: %v\n%s", err, e.scrub(string(out)))
	}

	// README §8.5: backup, install, sha256 compare, atomic rename (as the host
	// user; chown only when root).
	owner := ""
	if os.Geteuid() == 0 {
		owner = "-o 1000 -g 1000 "
	}
	e.sh(e.configDir, `cp -p dhcpd.conf "dhcpd.conf.bak-$(date +%Y%m%dT%H%M%S)"`)
	e.sh(e.configDir, `install `+owner+`-m "$(stat -c %a dhcpd.conf)" `+staged+` dhcpd.conf.new`)
	newSum := strings.Fields(e.sh(e.configDir, `sha256sum dhcpd.conf.new`))[0]
	if newSum != renderHex {
		t.Fatalf("step 4: installed sha256 %s != render's %s", newSum, renderHex)
	}
	e.sh(e.configDir, `mv dhcpd.conf.new dhcpd.conf`)
	if _, mode := e.liveState(); mode != e2eLiveMode {
		t.Fatalf("step 4: install changed the live mode to %o", mode)
	}

	// README §8.6: restart and check it is still running after 10 s.
	e.sh(root, `docker restart `+e2eDhcpd+` >/dev/null`)
	time.Sleep(10 * time.Second)
	status := e.sh(root, `docker ps --filter name=`+e2eDhcpd+` --format '{{.Status}}'`)
	running, _ := docker(t, "inspect", "-f", "{{.State.Running}} {{.State.Restarting}}", e2eDhcpd)
	if !strings.HasPrefix(status, "Up") || running != "true false" {
		logs, _ := docker(t, "logs", "--tail", "50", e2eDhcpd)
		t.Fatalf("step 4: isc-dhcpd not running 10 s after restart (%q, %q)\n%s", status, running, e.scrub(logs))
	}

	// 5. Adopt with the ETag read via HEAD; then all equal and draft empty.
	sum1, mode1 := e.liveState()
	_, h, _ = e.call("HEAD", "/v1/draft", "", "")
	etag := h.Get("ETag")
	if etag == "" {
		t.Fatal("step 5: HEAD /v1/draft has no ETag")
	}
	if code, _, b := e.call("POST", "/v1/live/adopt", etag, ""); code != 200 || !bytes.Contains(b, []byte(`"changed":true`)) {
		t.Fatalf("step 5: adopt = %d %s", code, e.scrub(string(b)))
	}
	if ok, body := e.liveEqual(true); !ok {
		t.Fatalf("step 5: live not all equal after adopt: %s", body)
	}
	_, _, b := e.call("GET", "/v1/draft", "", "")
	var d struct {
		Changes []json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(b, &d); err != nil || len(d.Changes) != 0 {
		t.Fatalf("step 5: draft not empty after adopt: %s", e.scrub(string(b)))
	}

	// 6. /config is mounted read-only; adopt left the live file alone.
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
			if m.RW {
				t.Error("step 6: /config is mounted RW")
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
