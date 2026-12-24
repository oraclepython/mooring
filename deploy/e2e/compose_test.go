package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy"
)

// examplePin stands in for MOORING_API_PIN, which .env.example leaves empty
// (compose requires it, so the tests supply one unless they drop it).
const examplePin = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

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
	env := append(os.Environ(), "MOORING_API_PIN="+examplePin)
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
	mustBeRWConfig(t, "compose.yml")
	// The read-only root needs a writable /tmp owned by the service user.
	if want := "- /tmp:uid=1000,gid=1000,mode=0700,size=64m"; !strings.Contains(out, want) {
		t.Errorf("rendered config lacks tmpfs %q\n%s", want, out)
	}
}

// TestComposeRequiresVariables checks that compose refuses to render when a
// required variable is unset, naming it.
func TestComposeRequiresVariables(t *testing.T) {
	for _, v := range []string{"MOORING_TLS_HOSTS", "MOORING_BIND", "MOORING_PORT", "MOORING_VERSION", "MOORING_CONFIG_DIR", "MOORING_DATA_DIR", "MOORING_DOCKER_GID", "MOORING_TARGET", "MOORING_API_PIN"} {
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

// composeJSON renders the compose file with the example env file as JSON.
func composeJSON(t *testing.T, file string, drop ...string) (cfgDoc, error) {
	t.Helper()
	needDocker(t)
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", file, "config", "--format", "json")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_API_PIN="+examplePin)
	for _, d := range drop {
		cmd.Env = append(cmd.Env, d+"=")
	}
	var cfg cfgDoc
	out, err := cmd.Output()
	if err != nil {
		return cfg, err
	}
	return cfg, json.Unmarshal(out, &cfg)
}

// cfgDoc is the part of `docker compose config --format json` the tests read.
type cfgDoc struct {
	Services map[string]struct {
		DependsOn map[string]struct {
			Condition string `json:"condition"`
		} `json:"depends_on"`
		User            string            `json:"user"`
		StopGracePeriod string            `json:"stop_grace_period"`
		ReadOnly        bool              `json:"read_only"`
		CapDrop         []string          `json:"cap_drop"`
		GroupAdd        []string          `json:"group_add"`
		NetworkMode     string            `json:"network_mode"`
		Networks        map[string]any    `json:"networks"`
		SecurityOpt     []string          `json:"security_opt"`
		Environment     map[string]string `json:"environment"`
		Command         []string          `json:"command"`
		Ports           []any             `json:"ports"`
		Volumes         []struct {
			Type     string `json:"type"`
			Source   string `json:"source"`
			Target   string `json:"target"`
			ReadOnly bool   `json:"read_only"`
		} `json:"volumes"`
	} `json:"services"`
}

// configVolumes returns the service's volume targets mapped to read_only.
func configVolumes(t *testing.T, file, service string) map[string]bool {
	t.Helper()
	cfg, err := composeJSON(t, file)
	if err != nil {
		t.Fatalf("compose config json: %v", err)
	}
	m := map[string]bool{}
	for _, v := range cfg.Services[service].Volumes {
		m[v.Target] = v.ReadOnly
	}
	return m
}

// mustBeRWConfig fails unless the API's /config is mounted read-write in file.
func mustBeRWConfig(t *testing.T, file string) {
	t.Helper()
	ro, ok := configVolumes(t, file, "mooring-api")["/config"]
	if !ok || ro {
		t.Errorf("API /config mount missing or read-only in %s (present=%v read-only=%v)", file, ok, ro)
	}
}

// TestComposeAPIConfigRW checks the API mounts /config read-write (it installs
// the config), shares helper-run read-only and the socket path with the
// helper, and has no Docker socket.
func TestComposeAPIConfigRW(t *testing.T) {
	mustBeRWConfig(t, "compose.yml")
	cfg, err := composeJSON(t, "compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	api := cfg.Services["mooring-api"]
	for _, v := range api.Volumes {
		if strings.Contains(v.Source, "docker.sock") || strings.Contains(v.Target, "docker.sock") {
			t.Errorf("API mounts the Docker socket: %+v", v)
		}
	}
	vols := configVolumes(t, "compose.yml", "mooring-api")
	if ro, ok := vols["/run/mooring"]; !ok || !ro {
		t.Errorf("API /run/mooring present=%v read-only=%v, want present and read-only (connecting needs no write)", ok, ro)
	}
	if got := api.Environment["MOORING_HELPER_SOCKET"]; got != "/run/mooring/helper.sock" {
		t.Errorf("MOORING_HELPER_SOCKET = %q", got)
	}
}

// TestComposeConfigMountDetectsRO proves the RW check fails when :ro is added,
// using a scratch copy of the compose file in a temporary folder.
func TestComposeConfigMountDetectsRO(t *testing.T) {
	needDocker(t)
	raw, err := os.ReadFile("../compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	const from = "}:/config\n"
	ro := strings.Replace(string(raw), from, "}:/config:ro\n", 1)
	if ro == string(raw) {
		t.Fatal("compose.yml has no API :/config line")
	}
	scratch := filepath.Join(t.TempDir(), "compose.scratch.yml")
	if err := os.WriteFile(scratch, []byte(ro), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := configVolumes(t, scratch, "mooring-api")["/config"]; !ok || !got {
		t.Errorf("scratch copy with :ro: /config present=%v read-only=%v, want present and read-only", ok, got)
	}
}

// TestComposeHelperHardened checks the helper's isolation: no network, read
// only root, no capabilities, no new privileges, user 1000:1000 with the
// docker group added, and only the Docker socket and the shared volume.
func TestComposeHelperHardened(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	h, ok := cfg.Services["mooring-helper"]
	if !ok {
		t.Fatal("no mooring-helper service")
	}
	if h.NetworkMode != "none" || len(h.Networks) != 0 {
		t.Errorf("network_mode=%q networks=%v, want none and no networks", h.NetworkMode, h.Networks)
	}
	if !h.ReadOnly || h.User != "1000:1000" || len(h.CapDrop) != 1 || h.CapDrop[0] != "ALL" {
		t.Errorf("read_only=%v user=%q cap_drop=%v", h.ReadOnly, h.User, h.CapDrop)
	}
	if len(h.SecurityOpt) != 1 || h.SecurityOpt[0] != "no-new-privileges:true" {
		t.Errorf("security_opt = %v", h.SecurityOpt)
	}
	if len(h.GroupAdd) != 1 || h.GroupAdd[0] != "985" {
		t.Errorf("group_add = %v, want [985] (the example MOORING_DOCKER_GID)", h.GroupAdd)
	}
	got := map[string]bool{}
	for _, v := range h.Volumes {
		got[v.Source+" -> "+v.Target] = true
	}
	if len(h.Volumes) != 4 || !got["/var/run/docker.sock -> /var/run/docker.sock"] || !got["helper-state -> /var/lib/mooring-helper"] {
		t.Errorf("helper volumes = %+v, want only docker.sock, helper-run, helper-status and helper-state", h.Volumes)
	}
	for _, v := range h.Volumes {
		if v.Target == "/run/mooring" && (v.Type != "volume" || v.ReadOnly) {
			t.Errorf("helper /run/mooring = %+v, want a read-write named volume", v)
		}
	}
	if len(h.Command) != 1 || h.Command[0] != "run" ||
		h.Environment["MOORING_HELPER_EVENTS_SOCKET"] != "/run/mooring/events.sock" ||
		h.Environment["MOORING_HELPER_STATE_DIR"] != "/var/lib/mooring-helper" {
		t.Errorf("command = %v, environment = %v; want run and the events settings", h.Command, h.Environment)
	}
	if h.Environment["MOORING_TARGET"] != "isc-dhcpd" || h.Environment["MOORING_HELPER_SOCKET"] != "/run/mooring/helper.sock" {
		t.Errorf("environment = %v", h.Environment)
	}
}

// TestComposeRequiresDockerGID checks compose refuses to render without the
// docker GID, and that it works when the GID equals the service user's GID
// (1000, as on ns10) and when it differs.
func TestComposeRequiresDockerGID(t *testing.T) {
	out, err := composeConfig(t, "MOORING_DOCKER_GID")
	if err == nil || !strings.Contains(out, "MOORING_DOCKER_GID") {
		t.Fatalf("compose without MOORING_DOCKER_GID: err=%v\n%s", err, out)
	}
	for _, gid := range []string{"1000", "985"} {
		t.Run(gid, func(t *testing.T) {
			needDocker(t)
			cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", "compose.yml", "config", "--format", "json")
			cmd.Dir = ".."
			cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_DOCKER_GID="+gid)
			raw, err := cmd.Output()
			if err != nil {
				t.Fatalf("compose config: %v", err)
			}
			var cfg cfgDoc
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatal(err)
			}
			if g := cfg.Services["mooring-helper"].GroupAdd; len(g) != 1 || g[0] != gid {
				t.Errorf("group_add = %v, want [%s]", g, gid)
			}
		})
	}
}

// TestComposeStopSecondsOptional checks MOORING_TARGET_STOP_S may be unset or
// empty (Docker's default stop time) and is passed through when set.
func TestComposeStopSecondsOptional(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml", "MOORING_TARGET_STOP_S")
	if err != nil {
		t.Fatalf("compose without MOORING_TARGET_STOP_S: %v", err)
	}
	for _, svc := range []string{"mooring-helper", "mooring-api"} {
		if v, ok := cfg.Services[svc].Environment["MOORING_TARGET_STOP_S"]; !ok || v != "" {
			t.Errorf("%s: unset renders %q (present %v), want empty", svc, v, ok)
		}
	}
	needDocker(t)
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", "compose.yml", "config", "--format", "json")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_TARGET_STOP_S=20")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var set cfgDoc
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	// The API sizes its deployment budget from the same value.
	for _, svc := range []string{"mooring-helper", "mooring-api"} {
		if v := set.Services[svc].Environment["MOORING_TARGET_STOP_S"]; v != "20" {
			t.Errorf("%s: set renders %q, want 20", svc, v)
		}
	}
}

// TestComposeStopGrace checks that docker compose stop waits long enough:
// for the API, the worst-case deployment at the defaults; for the helper,
// its timeout plus settle plus Docker's stop timeout.
func TestComposeStopGrace(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml")
	if err != nil {
		t.Fatalf("compose config json: %v", err)
	}
	for svc, min := range map[string]time.Duration{
		// The drain allows 10 s + the worst case, and a deployment may start
		// up to 10 s after the stop.
		"mooring-api":    (&deploy.SocketHelper{}).WorstCase(0) + 20*time.Second,
		"mooring-helper": deploy.DefaultHelperTimeout + deploy.DefaultSettle + deploy.DefaultStopTimeout,
	} {
		raw := cfg.Services[svc].StopGracePeriod
		got, err := time.ParseDuration(raw)
		if err != nil || got < min {
			t.Errorf("%s: stop_grace_period %q (%v), want at least %v", svc, raw, err, min)
		}
	}
}

// TestComposeAPIDependsOnHelper checks that the API depends on the helper
// (short form, service_started): compose then stops the API first, so its
// drain finishes a deployment while the helper still answers, and starts
// the helper first.
func TestComposeAPIDependsOnHelper(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml")
	if err != nil {
		t.Fatalf("compose config json: %v", err)
	}
	dep, ok := cfg.Services["mooring-api"].DependsOn["mooring-helper"]
	if !ok || dep.Condition != "service_started" || len(cfg.Services["mooring-api"].DependsOn) != 1 {
		t.Errorf("mooring-api depends_on = %+v, want only mooring-helper (service_started)", cfg.Services["mooring-api"].DependsOn)
	}
	if len(cfg.Services["mooring-helper"].DependsOn) != 0 {
		t.Errorf("mooring-helper depends_on = %+v, want none", cfg.Services["mooring-helper"].DependsOn)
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

// TestComposeAuditRetentionOptional checks MOORING_AUDIT_RETENTION_DAYS may
// be unset (the API's default of 365 days) and reaches the API when set in
// the env file; the helper never gets it.
func TestComposeAuditRetentionOptional(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml", "MOORING_AUDIT_RETENTION_DAYS")
	if err != nil {
		t.Fatalf("compose without MOORING_AUDIT_RETENTION_DAYS: %v", err)
	}
	if v, ok := cfg.Services["mooring-api"].Environment["MOORING_AUDIT_RETENTION_DAYS"]; !ok || v != "" {
		t.Errorf("mooring-api: unset renders %q (present %v), want empty", v, ok)
	}
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", "compose.yml", "config", "--format", "json")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_AUDIT_RETENTION_DAYS=30")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var set cfgDoc
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	if v := set.Services["mooring-api"].Environment["MOORING_AUDIT_RETENTION_DAYS"]; v != "30" {
		t.Errorf("mooring-api: set renders %q, want 30", v)
	}
	if _, ok := set.Services["mooring-helper"].Environment["MOORING_AUDIT_RETENTION_DAYS"]; ok {
		t.Error("mooring-helper gets MOORING_AUDIT_RETENTION_DAYS")
	}
}

// TestComposeDriftSafetyPollOptional checks MOORING_DRIFT_SAFETY_POLL and
// MOORING_DRIFT_SAFETY_POLL_S may be unset (the API's defaults) and reach the
// API when set; the helper never gets them.
func TestComposeDriftSafetyPollOptional(t *testing.T) {
	names := []string{"MOORING_DRIFT_SAFETY_POLL", "MOORING_DRIFT_SAFETY_POLL_S"}
	cfg, err := composeJSON(t, "compose.yml", names...)
	if err != nil {
		t.Fatalf("compose without the safety poll settings: %v", err)
	}
	for _, n := range names {
		if v, ok := cfg.Services["mooring-api"].Environment[n]; !ok || v != "" {
			t.Errorf("mooring-api: unset %s renders %q (present %v), want empty", n, v, ok)
		}
	}
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", "compose.yml", "config", "--format", "json")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_DRIFT_SAFETY_POLL=off", "MOORING_DRIFT_SAFETY_POLL_S=90")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var set cfgDoc
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	if v := set.Services["mooring-api"].Environment["MOORING_DRIFT_SAFETY_POLL"]; v != "off" {
		t.Errorf("mooring-api: MOORING_DRIFT_SAFETY_POLL renders %q, want off", v)
	}
	if v := set.Services["mooring-api"].Environment["MOORING_DRIFT_SAFETY_POLL_S"]; v != "90" {
		t.Errorf("mooring-api: MOORING_DRIFT_SAFETY_POLL_S renders %q, want 90", v)
	}
	for _, n := range names {
		if _, ok := set.Services["mooring-helper"].Environment[n]; ok {
			t.Errorf("mooring-helper gets %s", n)
		}
	}
}

// TestStatusSocketVolume checks that only the helper mounts the status-only
// socket volume: the API must not reach it.
func TestStatusSocketVolume(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	has := func(service string) (rw bool, found bool) {
		for _, v := range cfg.Services[service].Volumes {
			if v.Source == "helper-status" && v.Target == "/run/mooring-status" {
				return !v.ReadOnly, true
			}
		}
		return false, false
	}
	if rw, ok := has("mooring-helper"); !ok || !rw {
		t.Errorf("mooring-helper lacks a read-write helper-status mount at /run/mooring-status")
	}
	if _, ok := has("mooring-api"); ok {
		t.Errorf("mooring-api mounts helper-status")
	}
	for _, v := range cfg.Services["mooring-api"].Volumes {
		if strings.Contains(v.Source, "helper-status") || strings.Contains(v.Target, "mooring-status") {
			t.Errorf("mooring-api mounts %s at %s", v.Source, v.Target)
		}
	}
	if got := cfg.Services["mooring-helper"].Environment["MOORING_HELPER_STATUS_SOCKET"]; got != "/run/mooring-status/status.sock" {
		t.Errorf("MOORING_HELPER_STATUS_SOCKET = %q", got)
	}
}

// TestComposeLeases checks the leases service's isolation: the config folder
// and the helper's status volume read-only, nothing of the helper's run
// volume or the Docker socket, no ports; the API reaches its socket
// read-only and does not see the status volume.
func TestComposeLeases(t *testing.T) {
	cfg, err := composeJSON(t, "compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	l, ok := cfg.Services["mooring-leases"]
	if !ok {
		t.Fatal("no mooring-leases service")
	}
	if !l.ReadOnly || l.User != "1000:1000" || len(l.CapDrop) != 1 || l.CapDrop[0] != "ALL" ||
		len(l.SecurityOpt) != 1 || l.SecurityOpt[0] != "no-new-privileges:true" {
		t.Errorf("read_only=%v user=%q cap_drop=%v security_opt=%v", l.ReadOnly, l.User, l.CapDrop, l.SecurityOpt)
	}
	if len(l.Ports) != 0 {
		t.Errorf("ports = %v, want none", l.Ports)
	}
	if l.NetworkMode == "none" {
		t.Error("network_mode none: it must reach mooring-api")
	}
	if _, ok := l.DependsOn["mooring-helper"]; !ok {
		t.Errorf("depends_on = %v, want mooring-helper", l.DependsOn)
	}
	if _, ok := l.DependsOn["mooring-api"]; !ok {
		t.Errorf("depends_on = %v, want mooring-api", l.DependsOn)
	}
	got := map[string]bool{} // target -> read_only
	for _, v := range l.Volumes {
		got[v.Target] = v.ReadOnly
		if v.Source == "helper-run" || strings.Contains(v.Source, "docker.sock") || strings.Contains(v.Target, "docker.sock") {
			t.Errorf("leases mounts %s at %s", v.Source, v.Target)
		}
	}
	if ro, ok := got["/config"]; !ok || !ro {
		t.Errorf("/config present=%v read-only=%v, want present and read-only", ok, ro)
	}
	if ro, ok := got["/run/mooring-status"]; !ok || !ro {
		t.Errorf("/run/mooring-status present=%v read-only=%v, want present and read-only", ok, ro)
	}
	if ro, ok := got["/run/mooring-leases"]; !ok || ro {
		t.Errorf("/run/mooring-leases present=%v read-only=%v, want present and read-write", ok, ro)
	}
	if len(l.Volumes) != 3 {
		t.Errorf("leases volumes = %+v, want exactly three", l.Volumes)
	}
	if l.Environment["MOORING_API_PIN"] != examplePin {
		t.Error("MOORING_API_PIN not passed to mooring-leases")
	}
	api := cfg.Services["mooring-api"]
	var apiLeases bool
	for _, v := range api.Volumes {
		if v.Source == "leases-run" && v.Target == "/run/mooring-leases" && v.ReadOnly {
			apiLeases = true
		}
		if v.Source == "helper-status" {
			t.Error("mooring-api mounts helper-status")
		}
	}
	if !apiLeases {
		t.Error("mooring-api lacks a read-only leases-run mount at /run/mooring-leases")
	}
	if api.Environment["MOORING_LEASES_SOCKET"] != "/run/mooring-leases/leases.sock" {
		t.Errorf("MOORING_LEASES_SOCKET = %q", api.Environment["MOORING_LEASES_SOCKET"])
	}
}

// TestComposeAPIGetsLeasesSettings checks that the leases debounce and safety
// net variables reach the API container (they seed its settings row).
func TestComposeAPIGetsLeasesSettings(t *testing.T) {
	needDocker(t)
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", "compose.yml", "config", "--format", "json")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_LEASES_DEBOUNCE_MS=750", "MOORING_LEASES_SAFETY_NET_S=120")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var set cfgDoc
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	env := set.Services["mooring-api"].Environment
	if env["MOORING_LEASES_DEBOUNCE_MS"] != "750" || env["MOORING_LEASES_SAFETY_NET_S"] != "120" {
		t.Errorf("mooring-api environment: debounce %q, safety net %q", env["MOORING_LEASES_DEBOUNCE_MS"], env["MOORING_LEASES_SAFETY_NET_S"])
	}
}

// TestComposeQuietCheckOptional checks MOORING_HELPER_QUIET_CHECK and
// MOORING_HELPER_QUIET_CHECK_S may be unset (the helper's defaults) and reach
// the helper when set; the API never gets them.
func TestComposeQuietCheckOptional(t *testing.T) {
	names := []string{"MOORING_HELPER_QUIET_CHECK", "MOORING_HELPER_QUIET_CHECK_S"}
	cfg, err := composeJSON(t, "compose.yml", names...)
	if err != nil {
		t.Fatalf("compose without the quiet check settings: %v", err)
	}
	for _, n := range names {
		if v, ok := cfg.Services["mooring-helper"].Environment[n]; !ok || v != "" {
			t.Errorf("mooring-helper: unset %s renders %q (present %v), want empty", n, v, ok)
		}
	}
	cmd := exec.Command("docker", "compose", "--env-file", ".env.example", "-f", "compose.yml", "config", "--format", "json")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "MOORING_API_PIN="+examplePin, "MOORING_HELPER_QUIET_CHECK=off", "MOORING_HELPER_QUIET_CHECK_S=600")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var set cfgDoc
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	if v := set.Services["mooring-helper"].Environment["MOORING_HELPER_QUIET_CHECK"]; v != "off" {
		t.Errorf("mooring-helper: MOORING_HELPER_QUIET_CHECK renders %q, want off", v)
	}
	if v := set.Services["mooring-helper"].Environment["MOORING_HELPER_QUIET_CHECK_S"]; v != "600" {
		t.Errorf("mooring-helper: MOORING_HELPER_QUIET_CHECK_S renders %q, want 600", v)
	}
	for _, n := range names {
		if _, ok := set.Services["mooring-api"].Environment[n]; ok {
			t.Errorf("mooring-api gets %s", n)
		}
	}
}
