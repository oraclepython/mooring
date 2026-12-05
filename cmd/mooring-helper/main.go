// Command mooring-helper is the only Mooring container with the Docker
// socket. It listens on a Unix socket shared with the API and accepts
// exactly four requests (internal/helperproto): test a config file with
// dhcpd -t in the target container, restart the target, wait for the
// target's start marker, and return the target's DDNS failure log lines
// since a time within the last 7 days (only lines matching dhcpd's DDNS
// failure messages, masked, the newest 200 with their count; refused at
// once when another request runs, and scanning for at most 10 s).
//
// Usage:
//
//	mooring-helper          serve
//	mooring-helper version  print the build version
//
// Settings come from the environment only, never from requests:
//
//	MOORING_HELPER_SOCKET     listen socket (default /run/mooring/helper.sock)
//	MOORING_TARGET            dhcpd container name (required)
//	MOORING_TARGET_CONF_DIR   config directory inside the target (default /config)
//	MOORING_START_MARKER      log line that shows dhcpd serves (default "Server starting service.")
//	MOORING_HELPER_TIMEOUT_S  per-request timeout and longest wait-ready (default 60)
//	MOORING_READY_SETTLE_S    wait after the start marker before re-checking the target (default 2)
//	MOORING_TARGET_STOP_S     restart stop timeout, 1 to 300 and below MOORING_HELPER_TIMEOUT_S − 10 (default: unset, Docker's 10 s)
//
// The helper refuses to start when the stop timeout (10 s when unset) plus
// 10 s for the start is not below MOORING_HELPER_TIMEOUT_S. On SIGTERM it
// stops accepting and waits for the requests it runs, so a restart in
// flight completes.
//
// The Docker Engine API is reached at /var/run/docker.sock. The listen
// socket is created mode 0660 with the process's GID, so only that group
// (the API's) can connect; a peer whose SO_PEERCRED shows neither the
// helper's UID nor that GID is refused, and at most 8 connections are open.
// One JSON log line per request goes to stdout: op, ok, rc and duration,
// never output. version prints the build version, "dev" unless set with
// -ldflags "-X main.version=". An empty setting counts as unset.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// version is the build version, set with -ldflags "-X main.version=...".
var version = "dev"

const dockerSocket = "/var/run/docker.sock"

const usage = "usage: mooring-helper | mooring-helper version"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mooring-helper:", err)
		os.Exit(1)
	}
}

// run serves (no arguments) or prints the version.
func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case len(args) == 0:
		return serve(ctx, getenv, stdout)
	}
	return errors.New(usage)
}

// config is the helper's environment.
type config struct {
	socket, statusSocket, target, confDir, marker string
	timeout, settle                               time.Duration
	stopS                                         int
}

// containerName is Docker's container name syntax.
var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// loadConfig reads and checks the helper's environment.
func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		socket:       "/run/mooring/helper.sock",
		statusSocket: "/run/mooring-status/status.sock",
		target:       getenv("MOORING_TARGET"),
		confDir:      "/config",
		marker:       "Server starting service.",
		timeout:      60 * time.Second,
		settle:       2 * time.Second,
	}
	if v := getenv("MOORING_HELPER_SOCKET"); v != "" {
		c.socket = v
	}
	if v := getenv("MOORING_HELPER_STATUS_SOCKET"); v != "" {
		c.statusSocket = v
	}
	if v := getenv("MOORING_TARGET_CONF_DIR"); v != "" {
		c.confDir = v
	}
	if v := getenv("MOORING_START_MARKER"); v != "" {
		c.marker = v
	}
	if v := getenv("MOORING_HELPER_TIMEOUT_S"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3600 {
			return config{}, fmt.Errorf("MOORING_HELPER_TIMEOUT_S=%q: want 1 to 3600 seconds", v)
		}
		c.timeout = time.Duration(n) * time.Second
	}
	if v := getenv("MOORING_READY_SETTLE_S"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 60 {
			return config{}, fmt.Errorf("MOORING_READY_SETTLE_S=%q: want 0 to 60 seconds", v)
		}
		c.settle = time.Duration(n) * time.Second
	}
	if v := getenv("MOORING_TARGET_STOP_S"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 300 {
			return config{}, fmt.Errorf("MOORING_TARGET_STOP_S=%q: want 1 to 300 seconds", v)
		}
		c.stopS = n
	}
	// A restart runs under a fresh Timeout: the stop and the start must fit.
	stop := 10 // Docker's own stop timeout when unset
	if c.stopS > 0 {
		stop = c.stopS
	}
	if time.Duration(stop)*time.Second+helperproto.StartAllowance >= c.timeout {
		return config{}, fmt.Errorf("MOORING_TARGET_STOP_S (%d s, unset = Docker's 10 s) plus %d s to start must stay below MOORING_HELPER_TIMEOUT_S (%d s): a restart could be cut between stop and start",
			stop, int(helperproto.StartAllowance/time.Second), int(c.timeout/time.Second))
	}
	switch {
	case !containerName.MatchString(c.target):
		return config{}, fmt.Errorf("MOORING_TARGET=%q: want a container name", c.target)
	case !filepath.IsAbs(c.confDir) || filepath.Clean(c.confDir) != c.confDir:
		return config{}, fmt.Errorf("MOORING_TARGET_CONF_DIR=%q: want a clean absolute path", c.confDir)
	case strings.TrimSpace(c.marker) == "":
		return config{}, errors.New("MOORING_START_MARKER is blank")
	case !filepath.IsAbs(c.statusSocket):
		return config{}, fmt.Errorf("MOORING_HELPER_STATUS_SOCKET=%q: want an absolute path", c.statusSocket)
	case c.statusSocket == c.socket:
		return config{}, errors.New("MOORING_HELPER_STATUS_SOCKET must differ from MOORING_HELPER_SOCKET")
	case !filepath.IsAbs(c.socket):
		return config{}, fmt.Errorf("MOORING_HELPER_SOCKET=%q: want an absolute path", c.socket)
	}
	return c, nil
}

// serve listens until ctx is done.
func serve(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	c, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stdout, nil))
	l, err := listen(c.socket)
	if err != nil {
		return err
	}
	sl, err := listen(c.statusSocket)
	if err != nil {
		l.Close()
		return err
	}
	srv := &helperproto.Server{
		Docker:  helperproto.NewDocker(dockerSocket),
		Target:  c.target,
		ConfDir: c.confDir,
		Marker:  c.marker,
		Timeout: c.timeout,
		Settle:  c.settle,
		StopS:   c.stopS,
		PeerUID: os.Getuid(),
		PeerGID: os.Getgid(),
		Log:     log,
	}
	log.Info("helper listening", "socket", c.socket, "status_socket", c.statusSocket, "target", c.target, "version", version)
	go func() {
		<-ctx.Done()
		l.Close()
		sl.Close()
	}()
	statusErr := make(chan error, 1)
	go func() { statusErr <- srv.ServeStatus(sl) }()
	err = srv.Serve(l)
	sl.Close()
	if e := <-statusErr; err == nil {
		err = e
	}
	return err
}

// listen creates the Unix socket at path with mode 0660 (umask 0117 while
// it is created, so it is never wider) and the process's GID. A stale
// socket left by a crash is removed first; any other file there is an
// error.
func listen(path string) (net.Listener, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode().Type() != fs.ModeSocket {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	old := syscall.Umask(0o117)
	l, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chown(path, -1, os.Getgid()); err != nil {
		l.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}
