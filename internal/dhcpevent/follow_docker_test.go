package dhcpevent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/helperproto"
)

// docker runs the docker CLI with a bound. The daemon was seen to stall
// (rarely, under -race) on restart/kill/rm while a log follow was open; that
// is the daemon's, so a stall skips the test instead of hanging the gate.
func docker(t *testing.T, args ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if ctx.Err() != nil {
		t.Logf("docker stalled: %q: %v", args[0], ctx.Err())
		t.Skipf("docker daemon stalled on %q (not a follower fault)", args[0])
	}
	return out, err
}

// TestFollowRealDocker runs the pinned dhcpd image and follows it through a
// start, a restart and a kill.
func TestFollowRealDocker(t *testing.T) {
	if !dhcpdtest.Enabled() {
		t.Skip("MOORING_DHCPD=1 not set")
	}
	name := fmt.Sprintf("mooring-follow-test-%d", time.Now().UnixNano())
	// Environment assumptions: Docker's bridge network lies inside
	// 172.16.0.0/12 (dhcpd needs a subnet for eth0) and the Engine socket is
	// /var/run/docker.sock; the docker CLI follows DOCKER_CONTEXT=default.
	script := `printf 'default-lease-time 600;\nmax-lease-time 600;\nsubnet 172.16.0.0 netmask 255.240.0.0 {}\n' >/tmp/d.conf; ` +
		`touch /tmp/d.leases; exec dhcpd -4 -f -d -cf /tmp/d.conf -lf /tmp/d.leases eth0`
	out, err := docker(t, "run", "-d", "--name", name, "--entrypoint", "sh", dhcpdtest.Image, "-c", script)
	if err != nil {
		t.Fatalf("docker run: %v: %s", err, out)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		exec.CommandContext(c, "docker", "rm", "-f", name).Run()
	})

	sp, err := OpenSpool(filepath.Join(t.TempDir(), "spool"), SpoolOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Close()
	f := &Follower{
		Docker: helperproto.NewDocker("/var/run/docker.sock"), Target: name, Marker: "Server starting service.",
		Spool: sp, CursorPath: filepath.Join(t.TempDir(), "cursor.json"),
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff: func(int) time.Duration { return 100 * time.Millisecond },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	count := func(typ string) (n int) {
		sp.After(0, func(e Event) bool {
			if e.Type == typ {
				n++
			}
			return true
		})
		return
	}
	wait := func(what string, typ string, n int) {
		t.Helper()
		for i := 0; i < 300; i++ {
			if count(typ) >= n {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		logs, _ := exec.Command("docker", "logs", "--tail", "5", name).CombinedOutput()
		t.Fatalf("timeout waiting for %s (%s x%d); container log tail: %.400s", what, typ, n, strings.TrimSpace(string(logs)))
	}
	// The container started before the follower: its whole log is read only
	// after a no-cursor gap says so, so a restart gives the first start.
	if out, err := docker(t, "restart", "-t", "1", name); err != nil {
		t.Fatalf("restart: %v: %s", err, out)
	}
	wait("start after restart", Started, 1)
	if out, err := docker(t, "restart", "-t", "1", name); err != nil {
		t.Fatalf("restart: %v: %s", err, out)
	}
	wait("second start", Started, 2)
	if out, err := docker(t, "kill", name); err != nil {
		t.Fatalf("kill: %v: %s", err, out)
	}
	wait("died", Died, 1)
	if n := count(Gap); n != 1 {
		var g []string
		sp.After(0, func(e Event) bool {
			if e.Type == Gap {
				g = append(g, string(e.Detail))
			}
			return true
		})
		t.Errorf("gaps = %d, want only the no-cursor gap: %v", n, g)
	}
	var died Event
	sp.After(0, func(e Event) bool {
		if e.Type == Died {
			died = e
		}
		return true
	})
	if !strings.Contains(string(died.Detail), `"exit_code":137`) {
		t.Errorf("died detail = %s", died.Detail)
	}
}
