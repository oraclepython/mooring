package e2e

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// TestEndToEndV1Gone shows the real container answers 410 api_moved on the
// bare /v1 prefix, serves /api/v1, and passes its own container health check.
func TestEndToEndV1Gone(t *testing.T) {
	if os.Getenv("MOORING_E2E") != "1" {
		t.Skip("set MOORING_E2E=1 to run the Docker end-to-end tests")
	}
	e, _, _, _ := startE2E(t, e2eFixture(t), e2eDeployMode)
	// e.call moves /v1 under /api, so ask for the bare path directly.
	resp, err := e.client.Get(e.base + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 410 || !bytes.Contains(b, []byte("api_moved")) {
		t.Fatalf("GET /v1/health = %d %s, want 410 api_moved", resp.StatusCode, e.scrub(string(b)))
	}
	if code, _, b := e.call("GET", "/api/v1/health", "", ""); code != 200 {
		t.Fatalf("GET /api/v1/health = %d %s", code, e.scrub(string(b)))
	}
	health, _ := docker(t, "inspect", "-f", "{{.State.Health.Status}}", e.containerID("mooring-api"))
	if strings.TrimSpace(health) != "healthy" {
		t.Fatalf("mooring-api container health = %q, want healthy", health)
	}
}
