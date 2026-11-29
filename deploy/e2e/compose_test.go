package e2e

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// composeConfig runs `docker compose --env-file .env.example config` from the
// deploy directory with the named variables removed from both the environment
// and the env file, and returns the combined output.
func composeConfig(t *testing.T, drop ...string) (string, error) {
	t.Helper()
	needDocker(t)
	raw, err := os.ReadFile("../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	var keep []string
	for _, line := range strings.Split(string(raw), "\n") {
		skip := false
		for _, d := range drop {
			if strings.HasPrefix(line, d+"=") {
				skip = true
			}
		}
		if !skip {
			keep = append(keep, line)
		}
	}
	envFile := t.TempDir() + "/env"
	if err := os.WriteFile(envFile, []byte(strings.Join(keep, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("docker", "compose", "--env-file", envFile, "-f", "compose.yml", "config")
	cmd.Dir = ".."
	env := os.Environ()
	for _, d := range drop {
		env = append(env, d+"=")
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestComposeConfigValid checks that the example env file renders a valid
// project carrying the hardening settings.
func TestComposeConfigValid(t *testing.T) {
	out, err := composeConfig(t)
	if err != nil {
		t.Fatalf("compose config: %v\n%s", err, out)
	}
	for _, want := range []string{"read_only: true", "- ALL", "cap_drop:", "user: 1000:1000", "read_only: true\n", "target: /config", "target: /data", "no-new-privileges:true", "mooring-api:"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered config lacks %q\n%s", want, out)
		}
	}
	i := strings.Index(out, "target: /config")
	if i < 0 || !strings.Contains(out[max(0, i-200):i+60], "read_only: true") {
		t.Errorf("/config mount is not read-only\n%s", out)
	}
}

// TestComposeRequiresVariables checks that compose refuses to render when a
// required variable is unset, naming it.
func TestComposeRequiresVariables(t *testing.T) {
	for _, v := range []string{"MOORING_TLS_HOSTS", "MOORING_BIND", "MOORING_PORT", "MOORING_VERSION", "MOORING_CONFIG_DIR", "MOORING_DATA_DIR"} {
		t.Run(v, func(t *testing.T) {
			out, err := composeConfig(t, v)
			if err == nil {
				t.Fatalf("compose config succeeded without %s\n%s", v, out)
			}
			if !strings.Contains(out, v) {
				t.Errorf("error does not name %s: %s", v, out)
			}
		})
	}
}
