package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/unixsock"
)

// newDocker builds the follower's Docker client; tests replace it.
var newDocker = func(path string) dhcpevent.DockerAPI { return helperproto.NewDocker(path) }

// Spool bounds of the publisher (leg 15b-1).
const (
	spoolKeepAge    = 7 * 24 * time.Hour
	spoolKeepMax    = 100000
	spoolSegmentMax = 10000
)

// openSpool opens the publisher's spool. A damaged spool (ErrSpoolCorrupt)
// is moved to spool.corrupt (replacing an older copy), a new spool is
// started and its first event is a spool-corrupt gap (leg 20, B-137).
// An empty spool beside an existing spool.corrupt gets the spool-corrupt gap
// too (an interrupted quarantine).
// Other errors, and a second failure, are returned.
func openSpool(stateDir string, log *slog.Logger) (*dhcpevent.Spool, error) {
	dir := filepath.Join(stateDir, "spool")
	o := dhcpevent.SpoolOptions{KeepAge: spoolKeepAge, KeepMax: spoolKeepMax, SegmentMax: spoolSegmentMax, Log: log}
	sp, err := dhcpevent.OpenSpool(dir, o)
	if err != nil && !errors.Is(err, dhcpevent.ErrSpoolCorrupt) {
		return nil, err
	}
	aside := filepath.Join(stateDir, "spool.corrupt")
	if err == nil {
		if _, serr := os.Stat(aside); serr == nil && sp.Last() == 0 {
			// The publisher moved a damaged spool aside while streaming, or a
			// quarantine was interrupted, before the gap was stored (leg 21, B-182.1).
			log.Warn("new spool beside spool.corrupt; recording the spool-corrupt gap")
			if err := appendCorruptGap(sp); err != nil {
				sp.Close()
				return nil, err
			}
		}
		return sp, nil
	}
	if err := quarantineSpool(stateDir, log, err); err != nil {
		return nil, err
	}
	sp, err = dhcpevent.OpenSpool(dir, o)
	if err != nil {
		return nil, err
	}
	if err := appendCorruptGap(sp); err != nil {
		sp.Close()
		return nil, err
	}
	return sp, nil
}

// appendCorruptGap records in sp that the spool before it was damaged.
func appendCorruptGap(sp *dhcpevent.Spool) error {
	now := time.Now().UTC()
	_, _, err := sp.Append(dhcpevent.GapEvent(now, nil, now, dhcpevent.GapSpoolCorrupt))
	return err
}

// quarantineSpool moves stateDir/spool to spool.corrupt (replacing an older
// copy) and logs cause at Error (leg 20 ruling 6, leg 21 ruling 10). The spool
// must be closed.
func quarantineSpool(stateDir string, log *slog.Logger, cause error) error {
	dir := filepath.Join(stateDir, "spool")
	aside := filepath.Join(stateDir, "spool.corrupt")
	if err := os.RemoveAll(aside); err != nil {
		return fmt.Errorf("%w (and removing the old %s: %v)", cause, aside, err)
	}
	if err := os.Rename(dir, aside); err != nil {
		return fmt.Errorf("%w (and moving it aside: %v)", cause, err)
	}
	log.Error("spool damaged; moved to spool.corrupt and started a new spool", "err", cause.Error())
	return nil
}

// publishEvents follows the target into the spool and serves it on the
// events socket until ctx is done. A follower error is returned (the
// supervisor restarts the process).
func publishEvents(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	c, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stdout, nil))
	sp, err := openSpool(c.stateDir, log)
	if err != nil {
		return err
	}
	defer sp.Close()
	l, err := unixsock.Listen(c.eventsSocket)
	if err != nil {
		return err
	}
	ring := &dhcpevent.LogRing{Size: 500}
	fol := &dhcpevent.Follower{
		Docker:     newDocker(dockerSocket),
		Target:     c.target,
		Marker:     c.marker,
		Spool:      sp,
		CursorPath: filepath.Join(c.stateDir, "cursor.json"),
		Log:        log,
		Lines:      ring,
		QuietAfter: c.quiet,
	}
	srv := &dhcpevent.Server{Spool: sp, Lines: ring, PeerUID: os.Getuid(), PeerGID: os.Getgid(), Log: log, Health: fol.Health}
	quiet := "off"
	if fol.QuietAfter > 0 {
		quiet = fol.QuietAfter.String()
	}
	log.Info("publisher starting", "events_socket", c.eventsSocket, "state_dir", c.stateDir, "target", c.target, "quiet_check", quiet, "version", version)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-sp.Damaged():
			cancel() // the return below moves the spool aside
		case <-ctx.Done():
		}
	}()
	go func() { <-ctx.Done(); l.Close() }()
	serveErr := make(chan error, 1)
	go func() {
		e := srv.Serve(l)
		cancel() // a dead server must not leave a running follower
		serveErr <- e
	}()
	ferr := fol.Run(ctx)
	cancel()
	l.Close()
	if e := <-serveErr; ferr == nil {
		ferr = e
	}
	// Asked of the spool itself, so damage found during a shutdown counts too.
	if derr := sp.DamageErr(); derr != nil {
		if ferr != nil && !errors.Is(ferr, context.Canceled) && !errors.Is(ferr, dhcpevent.ErrSpoolCorrupt) {
			log.Error("publisher stopped with an error beside the spool damage", "err", ferr.Error())
		}
		log.Error("spool damaged while streaming; restarting the publisher to move it aside", "err", derr.Error())
		sp.Close() // idempotent; the deferred Close is then a no-op
		if qerr := quarantineSpool(c.stateDir, log, derr); qerr != nil {
			return fmt.Errorf("spool damaged while streaming: %w (and %v)", derr, qerr)
		}
		return fmt.Errorf("spool damaged while streaming: %w", derr)
	}
	return ferr
}

// healthcheck succeeds when the status socket accepts and the events socket
// answers a health probe with the follower not stuck. The whole check stays
// inside Docker's 5 s healthcheck timeout.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	c, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", c.statusSocket)
	if err != nil {
		return fmt.Errorf("unhealthy: %w", err)
	}
	conn.Close()
	h, err := dhcpevent.Probe(ctx, c.eventsSocket)
	if err != nil {
		return fmt.Errorf("unhealthy: %w", err)
	}
	if h.Stuck {
		return fmt.Errorf("unhealthy: %s", h.Problem)
	}
	return nil
}

// eventsIdle ends a non-following events run after this long without an event.
var eventsIdle = 2 * time.Second

// eventsCmd prints the events socket's events as JSON lines.
func eventsCmd(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("events", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	after := fs.Uint64("after", 0, "")
	follow := fs.Bool("follow", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	c, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var idle *time.Timer
	var idled atomic.Bool
	if !*follow {
		idle = time.AfterFunc(eventsIdle, func() { idled.Store(true); cancel() })
		defer idle.Stop()
	}
	enc := json.NewEncoder(stdout)
	printed, last := 0, "none"
	err = dhcpevent.Subscribe(sctx, c.eventsSocket, *after, func(e dhcpevent.Event) error {
		if idle != nil {
			idle.Reset(eventsIdle)
		}
		printed++
		if e.Seq != 0 { // a gap has no seq
			last = strconv.FormatUint(e.Seq, 10)
		}
		return enc.Encode(e)
	})
	if errors.Is(err, context.Canceled) && (ctx.Err() != nil || !*follow) {
		if idled.Load() && ctx.Err() == nil {
			fmt.Fprintf(stderr, "events: stopped after %s idle, %d printed, last seq %s (use --follow to keep reading)\n", eventsIdle, printed, last)
		}
		return nil
	}
	return err
}

// Supervisor.

const (
	backoffMin = time.Second
	backoffMax = 60 * time.Second
	backoffRun = 5 * time.Minute // a child that ran this long resets the back-off
)

// proc is a started child.
type proc interface {
	Wait() error
	Signal(os.Signal) error
}

// supervisor runs named children and restarts any that exits.
type supervisor struct {
	start func(name string) (proc, error)
	sleep func(ctx context.Context, d time.Duration) // returns early when ctx is done
	now   func() time.Time
	log   *slog.Logger
}

// run starts every child and returns, after ctx is done, once all have
// exited. ctx's end is forwarded to them as SIGTERM.
func (s *supervisor) run(ctx context.Context, names ...string) {
	var wg sync.WaitGroup
	for _, n := range names {
		wg.Add(1)
		go func() { defer wg.Done(); s.keep(ctx, n) }()
	}
	wg.Wait()
}

func (s *supervisor) keep(ctx context.Context, name string) {
	back := backoffMin
	for ctx.Err() == nil {
		began := s.now()
		p, err := s.start(name)
		if err != nil {
			s.log.Error("child not started", "child", name, "error", err.Error())
		} else {
			exited := make(chan struct{})
			fwd := make(chan struct{})
			go func() {
				defer close(fwd)
				select {
				case <-ctx.Done():
					if err := p.Signal(syscall.SIGTERM); err != nil {
						s.log.Error("signal to child failed", "child", name, "error", err.Error())
					}
				case <-exited:
				}
			}()
			werr := p.Wait()
			close(exited)
			<-fwd
			code := -1
			attrs := []any{"child", name}
			var ee *exec.ExitError
			if werr == nil {
				code = 0
			} else if errors.As(werr, &ee) {
				code = ee.ExitCode()
				if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
					attrs = append(attrs, "signal", ws.Signal().String())
				}
			}
			attrs = append(attrs, "exit_code", code)
			if ctx.Err() != nil {
				s.log.Info("child exited", attrs...)
				return
			}
			s.log.Error("child exited", attrs...)
		}
		if s.now().Sub(began) >= backoffRun {
			back = backoffMin
		}
		s.sleep(ctx, back)
		back = min(back*2, backoffMax)
	}
}

type osProc struct{ cmd *exec.Cmd }

func (p osProc) Wait() error                { return p.cmd.Wait() }
func (p osProc) Signal(sig os.Signal) error { return p.cmd.Process.Signal(sig) }

// superviseSelf runs this binary's serve and publish-events modes.
func superviseSelf(ctx context.Context, stdout io.Writer) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	s := &supervisor{
		start: func(name string) (proc, error) {
			cmd := exec.Command(exe, name)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			return osProc{cmd}, nil
		},
		sleep: func(ctx context.Context, d time.Duration) {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
			}
		},
		now: time.Now,
		log: slog.New(slog.NewJSONHandler(stdout, nil)),
	}
	s.run(ctx, "serve", "publish-events")
	return nil
}
