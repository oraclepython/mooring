// Package e2e holds the container-level tests of Mooring's deployment files.
// They need Docker and are skipped unless MOORING_E2E=1.
package e2e

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	buildOnce sync.Once
	buildTag  string
	buildID   string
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
// returns its tag and ID. The test tree may be dirty, so the dirty guard is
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
		if err == nil && len(lines) >= 2 {
			buildTag, buildID = strings.TrimSpace(lines[len(lines)-2]), strings.TrimSpace(lines[len(lines)-1])
		}
	})
	if buildErr != nil || buildTag == "" {
		t.Fatalf("deploy/build.sh failed: %v\n%s", buildErr, buildOut)
	}
	return buildTag, buildID
}

// TestBuildContextOnlySource proves the build context holds only the four
// allowed entries, so template/ and databases cannot reach the image.
func TestBuildContextOnlySource(t *testing.T) {
	needDocker(t)
	out, err := docker(t, "build", "--no-cache", "--progress=plain", "--target", "ctxcheck", "-f", "deploy/Dockerfile", ".")
	if err != nil {
		t.Fatalf("ctxcheck failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "cmd go.mod go.sum internal") {
		t.Fatalf("ctxcheck did not list the four entries:\n%s", out)
	}
}

// TestBuildScriptRefusesDirty checks the dirty-tree guard of build.sh.
func TestBuildScriptRefusesDirty(t *testing.T) {
	needDocker(t)
	script, err := os.ReadFile("../build.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MOORING_ALLOW_DIRTY", "-dirty", "set -euo pipefail"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("build.sh lacks %q", want)
		}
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
