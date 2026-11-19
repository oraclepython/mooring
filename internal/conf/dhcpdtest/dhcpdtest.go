// Package dhcpdtest runs the real ISC dhcpd 4.4.3-P1 in syntax-check mode
// (dhcpd -t) over a directory of config files, so tests can confirm that
// fixtures and generated output are accepted by the same build ns10 runs.
package dhcpdtest

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Image is the pinned Docker image holding the dhcpd build ns10 runs.
const Image = "wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4"

// loop checks every /c/*.conf and prints "<base> <exit code>". dhcpd's own
// output is discarded because fixtures may hold sample secrets.
const loop = `for f in /c/*.conf; do dhcpd -t -4 -q -cf "$f" >/dev/null 2>&1; echo "$(basename "$f") $?"; done`

// Enabled reports whether the real-dhcpd tests were requested
// (MOORING_DHCPD=1).
func Enabled() bool { return os.Getenv("MOORING_DHCPD") == "1" }

// Verify runs dhcpd -t on each *.conf file in dir inside a network-less,
// read-only container and returns file base name -> dhcpd accepted (exit 0).
// DOCKER_CONTEXT and the rest of the environment are inherited. dhcpd output
// is never returned.
func Verify(dir string) (map[string]bool, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("docker", "run", "--rm", "--network", "none", "--read-only",
		"-v", abs+":/c:ro", "--entrypoint", "sh", Image, "-c", loop)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("docker run: %w", err)
	}
	res := map[string]bool{}
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		name, rc, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(rc)
		if err != nil {
			return nil, fmt.Errorf("unexpected harness line %q", sc.Text())
		}
		res[name] = n == 0
	}
	return res, sc.Err()
}
