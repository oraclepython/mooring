package dhcpevent

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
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

// startDhcpd runs the pinned dhcpd image and removes it after the test.
// MOORING_TEST_LOG_DRIVER picks the container's log driver; empty = default.
func startDhcpd(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("mooring-follow-test-%d", time.Now().UnixNano())
	// Environment assumptions: Docker's bridge network lies inside
	// 172.16.0.0/12 (dhcpd needs a subnet for eth0) and the Engine socket is
	// /var/run/docker.sock; the docker CLI follows DOCKER_CONTEXT=default.
	script := `printf 'default-lease-time 600;\nmax-lease-time 600;\nsubnet 172.16.0.0 netmask 255.240.0.0 {}\n' >/tmp/d.conf; ` +
		`touch /tmp/d.leases; exec dhcpd -4 -f -d -cf /tmp/d.conf -lf /tmp/d.leases eth0`
	args := []string{"run", "-d", "--name", name, "--entrypoint", "sh"}
	if d := os.Getenv("MOORING_TEST_LOG_DRIVER"); d != "" {
		args = append(args, "--log-driver", d)
	}
	out, err := docker(t, append(args, dhcpdtest.Image, "-c", script)...)
	if err != nil {
		t.Fatalf("docker run: %v: %s", err, out)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		exec.CommandContext(c, "docker", "rm", "-f", name).Run()
	})
	return name
}

// TestFollowRealDocker runs the pinned dhcpd image and follows it through a
// start, a restart and a kill.
func TestFollowRealDocker(t *testing.T) {
	if !dhcpdtest.Enabled() {
		t.Skip("MOORING_DHCPD=1 not set")
	}
	name := startDhcpd(t)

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

// frozenRig is a follower of a real dhcpd that reaches Docker through a
// freezeProxy.
type frozenRig struct {
	t     *testing.T
	name  string
	proxy *freezeProxy
	f     *Follower
	sp    *Spool
}

func startFrozenRig(t *testing.T) *frozenRig {
	t.Helper()
	if !dhcpdtest.Enabled() {
		t.Skip("MOORING_DHCPD=1 not set")
	}
	// Registered first, so restored after the follower stopped.
	oldS, oldC := silentAfter, confirmTimeout
	t.Cleanup(func() { silentAfter, confirmTimeout = oldS, oldC })
	silentAfter, confirmTimeout = 3*time.Second, 3*time.Second
	shortWitness(t, time.Second)
	// What a reopened stream finds is about witnessWait old, so the age that
	// proves a hang must be shorter, as 2 s is against 5 s in service.
	oldH := hungProof
	t.Cleanup(func() { hungProof = oldH })
	hungProof = 500 * time.Millisecond
	r := &frozenRig{t: t, name: startDhcpd(t), proxy: startFreezeProxy(t, "/var/run/docker.sock")}
	sp, err := OpenSpool(filepath.Join(t.TempDir(), "spool"), SpoolOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sp.Close() })
	r.sp = sp
	r.f = &Follower{
		Docker: helperproto.NewDocker(r.proxy.path), Target: r.name, Marker: "Server starting service.",
		Spool: sp, CursorPath: filepath.Join(t.TempDir(), "cursor.json"),
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff:    func(int) time.Duration { return 100 * time.Millisecond },
		QuietAfter: 3 * time.Second,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.f.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	r.wait("the no-cursor gap", func() bool { return len(r.events(Gap)) == 1 })
	return r
}

func (r *frozenRig) events(typ string) (out []Event) {
	r.sp.After(0, func(e Event) bool {
		if e.Type == typ {
			out = append(out, e)
		}
		return true
	})
	return out
}

func (r *frozenRig) wait(what string, cond func() bool) {
	r.t.Helper()
	for end := time.Now().Add(time.Minute); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			var got []string
			r.sp.After(0, func(e Event) bool {
				got = append(got, e.Type+" "+string(e.Detail))
				return true
			})
			r.t.Fatalf("timeout waiting for %s; health %+v; events %v", what, r.f.Health(), got)
		}
	}
}

// restart restarts dhcpd and waits for the follower to report its death and
// its new start.
func (r *frozenRig) restart() {
	r.t.Helper()
	died, started := len(r.events(Died)), len(r.events(Started))
	if out, err := docker(r.t, "restart", "-t", "1", r.name); err != nil {
		r.t.Fatalf("restart: %v: %s", err, out)
	}
	r.wait("died and started", func() bool {
		if h := r.f.Health(); h.Stuck {
			r.t.Errorf("stuck: %s", h.Problem)
		}
		return len(r.events(Died)) > died && len(r.events(Started)) > started
	})
}

// oneHung wants exactly one stream-hung event, about stream.
func (r *frozenRig) oneHung(stream string) {
	r.t.Helper()
	r.wait("stream-hung", func() bool { return len(r.events(StreamHung)) > 0 })
	got := r.events(StreamHung)
	if len(got) != 1 || !strings.Contains(string(got[0].Detail), `"stream":"`+stream+`"`) {
		for _, e := range got {
			r.t.Errorf("stream-hung: %s", e.Detail)
		}
		r.t.Fatalf("stream-hung events = %d, want one of stream %s", len(got), stream)
	}
}

func (r *frozenRig) freeze(path string) {
	r.t.Helper()
	if n := r.proxy.freeze(path); n == 0 {
		r.t.Fatalf("no open %s connection to freeze", path)
	}
}

// freezeLog freezes the log follow opened since dhcpd last died. An older one
// may still be open (seen with the journald driver), and the follower is then
// about to close it: freezing that one would freeze nothing that lasts.
func (r *frozenRig) freezeLog() {
	r.t.Helper()
	died := r.events(Died)
	last := died[len(died)-1].Time
	r.wait("a log follow opened since the death", func() bool { return r.proxy.answered("follow=1", last) })
	r.freeze("/logs")
}

func TestRealDockerFrozenLog(t *testing.T) {
	r := startFrozenRig(t)
	r.restart()
	r.freezeLog()
	r.restart()
	r.oneHung("log")
}

func TestRealDockerFrozenEvents(t *testing.T) {
	r := startFrozenRig(t)
	r.restart()
	r.freeze("/events")
	r.restart()
	r.oneHung("docker")
	r.restart() // the reopened stream is followed normally
	r.oneHung("docker")
}

func TestRealDockerNoFreeze(t *testing.T) {
	r := startFrozenRig(t)
	for range 3 {
		r.restart()
	}
	if got := r.events(StreamHung); len(got) != 0 {
		t.Errorf("stream-hung: %s", got[0].Detail)
	}
	if got := r.events(Gap); len(got) != 1 || !strings.Contains(string(got[0].Detail), GapNoCursor) {
		for _, e := range got {
			t.Errorf("gap: %s", e.Detail)
		}
	}
	if h := r.f.Health(); h.Stuck {
		t.Errorf("stuck: %s", h.Problem)
	}
}
