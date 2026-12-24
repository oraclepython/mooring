package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// byHand is the command block of the guide under the heading that starts with
// "**<step>. ", for this stack instead of ns10.
func (e *e2eEnv) byHand(root, step string) string {
	e.t.Helper()
	b, err := os.ReadFile("../README.md")
	if err != nil {
		e.t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(b), "\n**"+step+". ")
	_, rest, ok2 := strings.Cut(rest, "\n\n    ( set -eu\n")
	body, _, ok3 := strings.Cut(rest, " )\n\n")
	if !ok || !ok2 || !ok3 {
		e.t.Fatalf("step %s not found in the guide", step)
	}
	deploy, err := filepath.Abs("..")
	if err != nil {
		e.t.Fatal(err)
	}
	compose := "docker compose -p " + e2eProject + " --project-directory " + deploy + " --env-file " + e.envFile +
		" -f " + deploy + "/compose.yml -f " + deploy + "/e2e/compose.e2e.yaml"
	return "( set -eu\n" + strings.NewReplacer(
		"/dockerdata/data/isc-dhcp/config", e.configDir,
		"/dockerdata/mooring", root,
		"docker compose", compose,
		"isc-dhcpd", e2eDhcpd,
	).Replace(body) + " )"
}

// run runs a block as an operator does: pasted into a shell without -e.
func (e *e2eEnv) run(copyDir, block string) (string, error) {
	out, err := exec.Command("bash", "-c", "C='"+copyDir+"'\n"+block).CombinedOutput()
	return e.scrub(string(out)), err
}

// TestPreservedByHandEndToEnd runs the guide's steps by hand for a preserved
// copy (deploy/README.md, "Preserved copies", A, B and C), first with a wrong
// folder and a damaged copy: those must change nothing.
func TestPreservedByHandEndToEnd(t *testing.T) {
	if os.Getenv("MOORING_E2E") != "1" {
		t.Skip("set MOORING_E2E=1 to run the Docker end-to-end tests")
	}
	// A lease outside every pool would be dropped by dhcpd.
	fixture := bytes.Replace(e2eFixture(t), []byte(e2eSubnet),
		[]byte("subnet 172.31.250.0 netmask 255.255.255.0 {\n  range 172.31.250.50 172.31.250.99;\n}\n"), 1)
	e, root, _, _ := startE2E(t, fixture, e2eDeployMode)
	if code, _, b := e.call("POST", "/v1/import/live", "", ""); code != 201 {
		t.Fatalf("setup: POST /v1/import/live = %d %s", code, e.scrub(string(b)))
	}
	live, leases := filepath.Join(e.configDir, "dhcpd.conf"), filepath.Join(e.configDir, "dhcpd.leases")
	db := filepath.Join(e.dataDir, "mooring.db")
	mustDocker := func(args ...string) string {
		t.Helper()
		out, err := docker(t, args...)
		if err != nil {
			t.Fatalf("docker %v: %v %s", args, err, e.scrub(out))
		}
		return out
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	glob := func(pattern string) []string {
		t.Helper()
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	up := func(when string) {
		t.Helper()
		for stop := time.Now().Add(60 * time.Second); ; time.Sleep(time.Second) {
			api, _ := docker(t, "inspect", "-f", "{{.State.Health.Status}}", e.containerID("mooring-api"))
			dhcpd, _ := docker(t, "inspect", "-f", "{{.State.Running}} {{.State.Restarting}}", e2eDhcpd)
			if api == "healthy" && dhcpd == "true false" {
				return
			}
			if time.Now().After(stop) {
				t.Fatalf("%s: mooring-api %q, dhcpd %q", when, api, dhcpd)
			}
		}
	}
	preserve := func(note string) (string, string) {
		t.Helper()
		code, _, b := e.call("POST", "/v1/preserved", "", `{"note":"`+note+`"}`)
		var v struct {
			ID           string `json:"id"`
			Intact       bool   `json:"intact"`
			LeasesAbsent bool   `json:"leases_absent"`
		}
		if code != 201 || json.Unmarshal(b, &v) != nil || !v.Intact || v.LeasesAbsent {
			t.Fatalf("POST /v1/preserved = %d %s", code, e.scrub(string(b)))
		}
		return v.ID, filepath.Join(e.dataDir, "preserved", v.ID)
	}

	// A lease that is active for years, so dhcpd keeps it.
	const lease = "lease 172.31.250.77 {\n  starts 1 2026/01/05 00:00:00;\n  ends 1 2035/01/01 00:00:00;\n" +
		"  binding state active;\n  hardware ethernet 02:00:00:00:00:77;\n}\n"
	mustDocker("stop", e2eDhcpd)
	if err := os.WriteFile(leases, []byte(lease), 0o644); err != nil {
		t.Fatal(err)
	}
	mustDocker("start", e2eDhcpd)
	up("setup")
	first, firstDir := preserve("first")
	if !strings.Contains(read(filepath.Join(firstDir, "dhcpd.leases")), "lease 172.31.250.77 {") {
		t.Fatal("setup: the copy does not hold the lease")
	}

	// A wrong folder and a damaged copy: every block refuses before it acts.
	damaged := filepath.Join(t.TempDir(), "damaged")
	if out, err := exec.Command("cp", "-r", firstDir, damaged).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(damaged, "dhcpd.conf"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	started := func() string {
		return mustDocker("inspect", "-f", "{{.State.Running}} {{.State.StartedAt}}", e2eDhcpd, e.containerID("mooring-api"))
	}
	before, conf := started(), read(live)
	for _, step := range []string{"A", "B", "C"} {
		for _, dir := range []string{"", filepath.Join(root, "none"), damaged} {
			if out, err := e.run(dir, e.byHand(root, step)); err == nil {
				t.Errorf("step %s ran with the copy %q:\n%s", step, dir, out)
			}
		}
	}
	if started() != before || read(live) != conf || len(glob(e.configDir+"/*.bak-*")) != 0 || len(glob(e.dataDir+"/db.old-*")) != 0 {
		t.Fatal("a refused step changed something")
	}

	// C: the copy's dhcpd.conf replaces a file edited by hand, which is kept.
	edited := conf + "# edited\n"
	e.renameOver([]byte(edited))
	if out, err := e.run(firstDir, e.byHand(root, "C")); err != nil {
		t.Fatalf("step C: %v\n%s", err, out)
	}
	if read(live) != conf {
		t.Error("step C: the live file is not the copy's")
	}
	if b := glob(live + ".bak-*"); len(b) != 1 || read(b[0]) != edited {
		t.Errorf("step C: backups %v", b)
	}
	if fi, err := os.Stat(live); err != nil || fi.Mode().Perm() != e2eDeployMode {
		t.Errorf("step C: mode %v %v", fi.Mode(), err)
	}
	mustDocker("restart", e2eDhcpd)
	up("step C")

	// A: the lease is back after the current file was lost.
	mustDocker("stop", e2eDhcpd)
	if err := os.WriteFile(leases, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	mustDocker("start", e2eDhcpd)
	up("leases lost")
	if strings.Contains(read(leases), "172.31.250.77") {
		t.Fatal("setup: the lease is not lost")
	}
	out, err := e.run(firstDir, e.byHand(root, "A"))
	if err != nil || strings.Contains(strings.ToLower(out), "corrupt") {
		t.Fatalf("step A: %v\n%s", err, out)
	}
	up("step A")
	if !strings.Contains(read(leases), "lease 172.31.250.77 {") {
		t.Error("step A: the lease is not back")
	}
	if len(glob(leases+".bak-*")) != 1 {
		t.Error("step A: no backup of the current leases")
	}

	// B: Mooring's database is damaged; the first copy's one works, and both
	// copies are listed, the later one too.
	second, _ := preserve("second")
	e.mustCompose("stop", "mooring-api")
	if err := os.WriteFile(db, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := e.run(firstDir, e.byHand(root, "B")); err != nil {
		t.Fatalf("step B: %v\n%s", err, out)
	}
	up("step B")
	if old := glob(e.dataDir + "/db.old-*/mooring.db"); len(old) != 1 || read(old[0]) != "not a database" {
		t.Errorf("step B: the old database is not kept: %v", old)
	}
	code, _, b := e.call("GET", "/v1/preserved", "", "") // the token is in the copy's database
	var list struct {
		Preserved []struct {
			ID     string `json:"id"`
			Intact bool   `json:"intact"`
		} `json:"preserved"`
	}
	if code != 200 || json.Unmarshal(b, &list) != nil || len(list.Preserved) != 2 {
		t.Fatalf("step B: GET /v1/preserved = %d %s", code, e.scrub(string(b)))
	}
	for i, id := range []string{second, first} {
		if p := list.Preserved[i]; p.ID != id || !p.Intact {
			t.Errorf("step B: copy %d is %+v, want %s intact", i, p, id)
		}
	}
	if code, _, b := e.call("GET", "/v1/drift", "", ""); code != 200 || !strings.Contains(strings.ReplaceAll(string(b), " ", ""), `"drift":false`) {
		t.Errorf("step B: drift = %d %s", code, e.scrub(string(b)))
	}
}
