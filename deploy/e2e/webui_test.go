package e2e

import (
	"os"
	"os/exec"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// TestEndToEndWebUI drives the web UI with Playwright (Chromium) against the
// e2e stack: log in, edit a global option, diff, test, deploy, deployments,
// theme, log out. It never touches ns10.
func TestEndToEndWebUI(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not on PATH; the web UI end-to-end test needs Node")
	}
	m, _, err := model.FromFile(string(e2eFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	e, _, _, _ := startE2E(t, rendered, e2eDeployMode, "MOORING_TARGET_STOP_S=2")
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("import = %d %s", code, e.scrub(string(b)))
	}

	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("npx", args...)
		cmd.Dir = "../../web"
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("npx %v: %v\n%s", args, err, e.scrub(string(out)))
		}
		t.Logf("npx %v:\n%s", args, e.scrub(string(out)))
	}
	run(nil, "playwright", "install", "chromium")
	run([]string{"MOORING_E2E_URL=" + e.base, "MOORING_E2E_TOKEN=" + e.token, "MOORING_E2E_CONFIG_DIR=" + e.configDir}, "playwright", "test")
}
