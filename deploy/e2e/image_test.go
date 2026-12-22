// Package e2e holds the container-level tests of Mooring's deployment files.
// They need Docker and are skipped unless MOORING_E2E=1.
package e2e

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	buildOnce sync.Once
	buildTag  string
	buildID   string
	helperTag string
	helperID  string
	leasesTag string
	leasesID  string
	buildErr  error
	buildOut  string
)

// needDocker skips the test unless the e2e switch is on, and pins the Docker
// context to the local daemon so no test can reach another host.
func needDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("MOORING_E2E") != "1" {
		t.Skip("set MOORING_E2E=1 to run container tests")
	}
	t.Setenv("DOCKER_CONTEXT", "default")
}

// docker runs the docker CLI from the repository root and returns its
// combined output.
func docker(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("docker", args...)
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// image builds the image once per test run through deploy/build.sh and
// returns the mooring-api tag and ID (helperImage returns the helper's). The test tree may be dirty, so the dirty guard is
// switched off here; the script's own guard is exercised separately.
func image(t *testing.T) (tag, id string) {
	t.Helper()
	needDocker(t)
	buildOnce.Do(func() {
		cmd := exec.Command("deploy/build.sh")
		cmd.Dir = "../.."
		cmd.Env = append(os.Environ(), "MOORING_ALLOW_DIRTY=1", "DOCKER_CONTEXT=default")
		out, err := cmd.CombinedOutput()
		buildOut, buildErr = string(out), err
		lines := strings.Split(strings.TrimSpace(buildOut), "\n")
		// Last six lines: api, helper and leases tags, then their IDs.
		if err == nil && len(lines) >= 6 {
			n := len(lines)
			buildTag, helperTag, leasesTag = strings.TrimSpace(lines[n-6]), strings.TrimSpace(lines[n-5]), strings.TrimSpace(lines[n-4])
			buildID, helperID, leasesID = strings.TrimSpace(lines[n-3]), strings.TrimSpace(lines[n-2]), strings.TrimSpace(lines[n-1])
		}
	})
	if buildErr != nil || buildTag == "" || helperTag == "" || leasesTag == "" {
		t.Fatalf("deploy/build.sh failed: %v\n%s", buildErr, buildOut)
	}
	return buildTag, buildID
}

// helperImage returns the mooring-helper tag and ID built with image.
func helperImage(t *testing.T) (tag, id string) {
	t.Helper()
	image(t)
	return helperTag, helperID
}

// leasesImage returns the mooring-leases tag and ID built with image.
func leasesImage(t *testing.T) (tag, id string) {
	t.Helper()
	image(t)
	return leasesTag, leasesID
}

// ctxBuild builds the ctxcheck target from the given context tar on stdin
// and returns the combined output.
func ctxBuild(t *testing.T, tarball []byte) (string, error) {
	t.Helper()
	cmd := exec.Command("docker", "build", "--no-cache", "--progress=plain", "--target", "ctxcheck", "-f", "deploy/Dockerfile", "-")
	cmd.Dir = "../.."
	cmd.Stdin = bytes.NewReader(tarball)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// contextTar returns the tracked-files-only context made by deploy/context.sh.
func contextTar(t *testing.T) []byte {
	t.Helper()
	cmd := exec.Command("deploy/context.sh")
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("context.sh: %v", err)
	}
	return out
}

// TestBuildContextOnlySource proves the tracked-files context passes the
// ctxcheck allow-list.
func TestBuildContextOnlySource(t *testing.T) {
	needDocker(t)
	out, err := ctxBuild(t, contextTar(t))
	if err != nil {
		t.Fatalf("ctxcheck failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "cmd go.mod go.sum internal") {
		t.Fatalf("ctxcheck did not list the four entries:\n%s", out)
	}
}

// TestBuildContextExcludesUntracked puts an untracked canary under internal/
// and shows it never reaches the context, and that ctxcheck rejects a
// forbidden file placed in a context tar directly.
func TestBuildContextExcludesUntracked(t *testing.T) {
	needDocker(t)
	const marker = "MOORING-CANARY-MARKER-7f3a"
	canary := "../../internal/zz-canary.sqlite"
	if err := os.WriteFile(canary, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(canary) })
	tarball := contextTar(t)
	if bytes.Contains(tarball, []byte(marker)) || bytes.Contains(tarball, []byte("zz-canary")) {
		t.Fatal("untracked canary is in the context tar")
	}
	if out, err := ctxBuild(t, tarball); err != nil || strings.Contains(out, "zz-canary") {
		t.Fatalf("ctxcheck: %v\n%s", err, out)
	}

	// Negative case: a forbidden file inside the tar must fail ctxcheck.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tr := tar.NewReader(bytes.NewReader(tarball))
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		data, _ := io.ReadAll(tr)
		tw.WriteHeader(h)
		tw.Write(data)
	}
	tw.WriteHeader(&tar.Header{Name: "internal/evil.sqlite", Mode: 0o600, Size: int64(len(marker))})
	tw.Write([]byte(marker))
	tw.Close()
	out, err := ctxBuild(t, buf.Bytes())
	if err == nil || !strings.Contains(out, "unexpected files in build context") {
		t.Fatalf("ctxcheck accepted a forbidden file (err %v):\n%s", err, out)
	}
}

// TestBuildScriptRefusesDirty runs build.sh in a throwaway repository with a
// stub docker on PATH: a modified tracked file is refused unless
// MOORING_ALLOW_DIRTY=1. It needs no daemon.
func TestBuildScriptRefusesDirty(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"build.sh", "context.sh", "Dockerfile"} {
		b, err := os.ReadFile(filepath.Join("..", f))
		if err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(f, ".sh") {
			mode = 0o755
		}
		os.WriteFile(filepath.Join(root, "deploy", f), b, mode)
	}
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644)
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module y\n"), 0o644)

	bin := t.TempDir()
	log := filepath.Join(bin, "calls.log")
	stub := "#!/bin/sh\necho \"$@\" >> " + log + "\n[ \"$1\" = build ] && cat >/dev/null\n[ \"$1\" = image ] && echo sha256:stub\nexit 0\n"
	os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0o755)

	run := func(allow string) (string, string, error) {
		c := exec.Command("deploy/build.sh")
		c.Dir = root
		c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "MOORING_ALLOW_DIRTY="+allow)
		var so, se bytes.Buffer
		c.Stdout, c.Stderr = &so, &se
		err := c.Run()
		return so.String(), se.String(), err
	}
	_, stderr, err := run("")
	if err == nil || !strings.Contains(stderr, "refusing") {
		t.Fatalf("dirty build not refused: %v\n%s", err, stderr)
	}
	if _, statErr := os.Stat(log); statErr == nil {
		t.Fatal("docker was called on a refused build")
	}
	stdout, stderr, err := run("1")
	if err != nil {
		t.Fatalf("allowed dirty build failed: %v\n%s", err, stderr)
	}
	calls, _ := os.ReadFile(log)
	if !strings.Contains(string(calls), "build") || !strings.Contains(string(calls), "VERSION=") {
		t.Errorf("docker build not called with build args: %q", calls)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 6 || !strings.HasPrefix(lines[0], "mooring-api:") || !strings.HasSuffix(lines[0], "-dirty") ||
		!strings.HasPrefix(lines[1], "mooring-helper:") || !strings.HasSuffix(lines[1], "-dirty") ||
		!strings.HasPrefix(lines[2], "mooring-leases:") || !strings.HasSuffix(lines[2], "-dirty") {
		t.Errorf("stdout = %q", stdout)
	}
}

// TestImageVersionAndUser checks the baked version and the non-root user.
func TestImageVersionAndUser(t *testing.T) {
	tag, _ := image(t)
	out, err := docker(t, "run", "--rm", tag, "version")
	if err != nil {
		t.Fatalf("run version: %v\n%s", err, out)
	}
	if want := strings.TrimPrefix(tag, "mooring-api:"); out != want {
		t.Errorf("version = %q, want %q", out, want)
	}
	user, err := docker(t, "image", "inspect", "-f", "{{.Config.User}}", tag)
	if err != nil || user != "1000:1000" {
		t.Errorf("user = %q, %v; want 1000:1000", user, err)
	}
	rev, _ := docker(t, "image", "inspect", "-f", `{{index .Config.Labels "org.opencontainers.image.revision"}}`, tag)
	if rev == "" {
		t.Error("revision label is empty")
	}
}

// TestHelperImage checks the helper image: user 1000, no shell, a working
// version command that matches the tag, and a writable /run/mooring.
func TestHelperImage(t *testing.T) {
	tag, _ := helperImage(t)
	out, err := docker(t, "run", "--rm", tag, "version")
	if err != nil {
		t.Fatalf("run version: %v\n%s", err, out)
	}
	if want := strings.TrimPrefix(tag, "mooring-helper:"); out != want {
		t.Errorf("version = %q, want %q", out, want)
	}
	// No mode: usage on stderr and exit 2 (--entrypoint drops the image's CMD).
	cmd := exec.Command("docker", "run", "--rm", "--entrypoint", "/mooring-helper", tag)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	var ee *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(stderr.String(), "usage: mooring-helper") {
		t.Errorf("no-arg helper: %v, stderr %q; want exit 2 with usage", err, stderr.String())
	}
	user, err := docker(t, "image", "inspect", "-f", "{{.Config.User}}", tag)
	if err != nil || user != "1000:1000" {
		t.Errorf("user = %q, %v; want 1000:1000", user, err)
	}
	if hc, _ := docker(t, "image", "inspect", "-f", "{{.Config.Healthcheck.Test}}", tag); !strings.Contains(hc, "healthcheck") {
		t.Errorf("healthcheck = %q", hc)
	}
	if out, err := docker(t, "run", "--rm", "--entrypoint", "/bin/sh", tag); err == nil {
		t.Errorf("shell ran in the helper image:\n%s", out)
	}
	// A fresh named volume takes /run/mooring's ownership from the image, so
	// the helper can create its socket there under a read-only root.
	vol := "mooring-e2e-helper-run"
	docker(t, "volume", "rm", "-f", vol)
	t.Cleanup(func() { docker(t, "volume", "rm", "-f", vol) })
	vol2 := "mooring-e2e-helper-status"
	docker(t, "volume", "rm", "-f", vol2)
	t.Cleanup(func() { docker(t, "volume", "rm", "-f", vol2) })
	vol3 := "mooring-e2e-helper-state"
	docker(t, "volume", "rm", "-f", vol3)
	t.Cleanup(func() { docker(t, "volume", "rm", "-f", vol3) })
	name := "mooring-e2e-helper-sock"
	docker(t, "rm", "-f", name)
	if out, err := docker(t, "run", "-d", "--name", name, "--network", "none", "--read-only", "--cap-drop", "ALL",
		"-v", vol+":/run/mooring", "-v", vol2+":/run/mooring-status", "-v", vol3+":/var/lib/mooring-helper", "-e", "MOORING_TARGET=none-such", tag); err != nil {
		t.Fatalf("run helper: %v\n%s", err, out)
	}
	t.Cleanup(func() { docker(t, "rm", "-f", name) })
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		logs, _ := docker(t, "logs", name)
		if strings.Contains(logs, "helper listening") {
			break
		}
		if running, _ := docker(t, "inspect", "-f", "{{.State.Running}}", name); running != "true" {
			t.Fatalf("helper exited:\n%s", logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if logs, _ := docker(t, "logs", name); !strings.Contains(logs, "helper listening") {
		t.Fatalf("helper never listened under a read-only root:\n%s", logs)
	}
	if label, _ := docker(t, "image", "inspect", "-f", `{{index .Config.Labels "org.opencontainers.image.title"}}`, tag); label != "mooring-helper" {
		t.Errorf("title label = %q", label)
	}
}

// TestHelperUnhealthyWithoutState runs the helper without its state volume:
// under a read-only root the publisher cannot keep its spool, so the
// container stays up and reports unhealthy (B-136).
func TestHelperUnhealthyWithoutState(t *testing.T) {
	tag, _ := helperImage(t)
	name := "mooring-e2e-helper-nostate"
	vol, vol2 := name+"-run", name+"-status"
	docker(t, "rm", "-f", name)
	for _, v := range []string{vol, vol2} {
		docker(t, "volume", "rm", "-f", v)
		t.Cleanup(func() { docker(t, "volume", "rm", "-f", v) })
	}
	if out, err := docker(t, "run", "-d", "--name", name, "--network", "none", "--read-only", "--cap-drop", "ALL",
		"-v", vol+":/run/mooring", "-v", vol2+":/run/mooring-status", "-e", "MOORING_TARGET=none-such", tag); err != nil {
		t.Fatalf("run helper: %v\n%s", err, out)
	}
	// Registered after the volumes', so it runs first and frees them.
	t.Cleanup(func() { docker(t, "rm", "-f", name) })
	check := func() (string, error) { return docker(t, "exec", name, "/mooring-helper", "healthcheck") }
	var out string
	var err error
	for stop := time.Now().Add(20 * time.Second); ; time.Sleep(time.Second) {
		out, err = check()
		if (err != nil && strings.Contains(out, "unhealthy")) || time.Now().After(stop) {
			break
		}
	}
	for try := 1; try <= 2; try++ {
		if err == nil || !strings.Contains(out, "unhealthy") {
			logs, _ := docker(t, "logs", name)
			t.Fatalf("healthcheck %d: err %v, output %q; want a failure saying unhealthy\n%s", try, err, out, logs)
		}
		if try == 1 {
			time.Sleep(3 * time.Second)
			out, err = check()
		}
	}
	if running, _ := docker(t, "inspect", "-f", "{{.State.Running}}", name); running != "true" {
		logs, _ := docker(t, "logs", name)
		t.Fatalf("helper exited:\n%s", logs)
	}
}

// TestLeasesImage checks the leases image: user 1000, no shell, a version
// command that matches the tag, its labels and no healthcheck.
func TestLeasesImage(t *testing.T) {
	tag, _ := leasesImage(t)
	out, err := docker(t, "run", "--rm", tag, "version")
	if err != nil {
		t.Fatalf("run version: %v\n%s", err, out)
	}
	if want := strings.TrimPrefix(tag, "mooring-leases:"); out != want {
		t.Errorf("version = %q, want %q", out, want)
	}
	user, err := docker(t, "image", "inspect", "-f", "{{.Config.User}}", tag)
	if err != nil || user != "1000:1000" {
		t.Errorf("user = %q, %v; want 1000:1000", user, err)
	}
	if out, err := docker(t, "run", "--rm", "--entrypoint", "/bin/sh", tag); err == nil {
		t.Errorf("shell ran in the leases image:\n%s", out)
	}
	if label, _ := docker(t, "image", "inspect", "-f", `{{index .Config.Labels "org.opencontainers.image.title"}}`, tag); label != "mooring-leases" {
		t.Errorf("title label = %q", label)
	}
	if rev, _ := docker(t, "image", "inspect", "-f", `{{index .Config.Labels "org.opencontainers.image.revision"}}`, tag); rev == "" {
		t.Error("revision label is empty")
	}
	if hc, _ := docker(t, "image", "inspect", "-f", "{{.Config.Healthcheck}}", tag); hc != "<nil>" {
		t.Errorf("healthcheck = %q, want none", hc)
	}
}

// TestImageNoShell checks the image has no shell.
func TestImageNoShell(t *testing.T) {
	tag, _ := image(t)
	if out, err := docker(t, "run", "--rm", "--entrypoint", "/bin/sh", tag); err == nil {
		t.Fatalf("shell ran in the image:\n%s", out)
	}
}

// TestImageServesHealth runs the hardened container and waits for healthy.
func TestImageServesHealth(t *testing.T) {
	tag, _ := image(t)
	name := "mooring-e2e-health"
	docker(t, "rm", "-f", name)
	out, err := docker(t, "run", "-d", "--name", name, "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true",
		"--tmpfs", "/data:uid=1000,gid=1000,mode=0700", tag)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	t.Cleanup(func() { docker(t, "rm", "-f", name) })
	deadline := time.Now().Add(30 * time.Second)
	state := ""
	for time.Now().Before(deadline) {
		state, _ = docker(t, "inspect", "-f", "{{.State.Health.Status}}", name)
		if state == "healthy" {
			return
		}
		time.Sleep(time.Second)
	}
	logs, _ := docker(t, "logs", name)
	t.Fatalf("not healthy in 30s (state %q)\n%s", state, logs)
}
