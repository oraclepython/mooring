package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// composeConfig runs `docker compose --env-file .env.example config` from the
// deploy directory with the named variables removed from both the environment
// and the env file, and returns the combined output.
func composeConfig(t *testing.T, drop ...string) (string, error) {
	t.Helper()
	return composeConfigFile(t, "compose.yml", drop...)
}

// composeConfigFile is composeConfig for the named compose file in deploy/.
func composeConfigFile(t *testing.T, file string, drop ...string) (string, error) {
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
	cmd := exec.Command("docker", "compose", "--env-file", envFile, "-f", file, "config")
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
	for _, want := range []string{"read_only: true", "- ALL", "cap_drop:", "user: 1000:1000", "target: /config", "target: /data", "no-new-privileges:true", "mooring-api:"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered config lacks %q\n%s", want, out)
		}
	}
	mustBeReadOnlyConfig(t, "compose.yml")
	// The read-only root needs a writable /tmp owned by the service user.
	if want := "- /tmp:uid=1000,gid=1000,mode=0700,size=64m"; !strings.Contains(out, want) {
		t.Errorf("rendered config lacks tmpfs %q\n%s", want, out)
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

// configVolumes renders the named compose file as JSON and returns the
// service's volumes keyed by target.
func configVolumes(t *testing.T, file string) map[string]bool {
	t.Helper()
	needDocker(t)
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", file, "config", "--format", "json")
	cmd.Dir = ".."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("compose config json: %v", err)
	}
	var cfg struct {
		Services map[string]struct {
			Volumes []struct {
				Target   string `json:"target"`
				ReadOnly bool   `json:"read_only"`
			} `json:"volumes"`
		} `json:"services"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, v := range cfg.Services["mooring-api"].Volumes {
		m[v.Target] = v.ReadOnly
	}
	return m
}

// mustBeReadOnlyConfig fails unless /config is mounted read-only in file.
func mustBeReadOnlyConfig(t *testing.T, file string) {
	t.Helper()
	ro, ok := configVolumes(t, file)["/config"]
	if !ok || !ro {
		t.Errorf("/config mount missing or not read-only in %s", file)
	}
}

// TestComposeConfigMountReadOnlyDetectsRW proves the check fails when :ro is
// removed, using a scratch copy of the compose file in a temporary folder.
func TestComposeConfigMountReadOnlyDetectsRW(t *testing.T) {
	needDocker(t)
	raw, err := os.ReadFile("../compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	rw := strings.Replace(string(raw), ":/config:ro", ":/config", 1)
	if rw == string(raw) {
		t.Fatal("compose.yml has no :/config:ro")
	}
	scratch := filepath.Join(t.TempDir(), "compose.scratch.yml")
	if err := os.WriteFile(scratch, []byte(rw), 0o600); err != nil {
		t.Fatal(err)
	}
	if ro, ok := configVolumes(t, scratch)["/config"]; !ok || ro {
		t.Errorf("scratch copy without :ro: /config present=%v read-only=%v, want present and RW", ok, ro)
	}
}

// TestDeployEnvIgnored checks that a real deploy/.env can never be committed.
func TestDeployEnvIgnored(t *testing.T) {
	cmd := exec.Command("git", "check-ignore", "-q", "deploy/.env")
	cmd.Dir = "../.."
	if err := cmd.Run(); err != nil {
		t.Errorf("deploy/.env is not git-ignored: %v", err)
	}
}
