// Command mooring-leases watches dhcpd.leases in the read-only config
// folder and pushes whole snapshots of it to the Mooring API over TLS with a
// pinned public key and a leases-scoped token (internal/leasewatch). It asks
// the helper's status-only socket whether dhcpd runs and is ready, and serves
// a read-now socket the API connects to. It never writes the file, the
// database or the Docker socket.
//
// Usage:
//
//	mooring-leases          serve
//	mooring-leases version  print the build version
//
// Settings come from the environment only:
//
//	MOORING_LEASES_DIR            folder watched (default /config)
//	MOORING_LEASES_FILE           lease file name (default dhcpd.leases)
//	MOORING_LEASES_API_URL        the API (default https://mooring-api:8443)
//	MOORING_API_PIN               the API certificate's public-key pin, sha256//<base64> or bare base64 (required)
//	MOORING_LEASES_TOKEN          a leases-scoped API token; unset, the service logs once and idles
//	MOORING_HELPER_STATUS_SOCKET  the helper's status socket (default /run/mooring-status/status.sock)
//	MOORING_LEASES_SOCKET         the read-now socket served (default /run/mooring-leases/leases.sock)
//	MOORING_LEASES_DEBOUNCE_MS    100 to 60000 (default 2000)
//	MOORING_LEASES_SAFETY_NET_S   30 to 3600 (default 300)
//
// Logs are JSON on stdout; the token and snapshot contents are never
// logged, only counts.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/leasewatch"
)

// version is the build version, set with -ldflags "-X main.version=...".
var version = "dev"

const usage = "usage: mooring-leases | mooring-leases version"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mooring-leases:", err)
		os.Exit(1)
	}
}

// run serves (no arguments or "serve") or prints the version.
func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case len(args) == 0 || (len(args) == 1 && args[0] == "serve"):
		return serve(ctx, getenv, stdout)
	}
	return errors.New(usage)
}

// config is the service's environment.
type config struct {
	dir, file, apiURL, pin, token, statusSocket, socket string
	debounce, safetyNet                                 time.Duration
}

// loadConfig reads and checks the environment.
func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		dir:          "/config",
		file:         "dhcpd.leases",
		apiURL:       "https://mooring-api:8443",
		token:        getenv("MOORING_LEASES_TOKEN"),
		statusSocket: "/run/mooring-status/status.sock",
		socket:       "/run/mooring-leases/leases.sock",
		debounce:     2 * time.Second,
		safetyNet:    300 * time.Second,
	}
	set := func(name string, dst *string) {
		if v := getenv(name); v != "" {
			*dst = v
		}
	}
	set("MOORING_LEASES_DIR", &c.dir)
	set("MOORING_LEASES_FILE", &c.file)
	set("MOORING_LEASES_API_URL", &c.apiURL)
	set("MOORING_HELPER_STATUS_SOCKET", &c.statusSocket)
	set("MOORING_LEASES_SOCKET", &c.socket)
	num := func(name string, lo, hi int) (int, bool, error) {
		v := getenv(name)
		if v == "" {
			return 0, false, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return 0, false, fmt.Errorf("%s=%q: want %d to %d", name, v, lo, hi)
		}
		return n, true, nil
	}
	if n, ok, err := num("MOORING_LEASES_DEBOUNCE_MS", 100, 60000); err != nil {
		return config{}, err
	} else if ok {
		c.debounce = time.Duration(n) * time.Millisecond
	}
	if n, ok, err := num("MOORING_LEASES_SAFETY_NET_S", 30, 3600); err != nil {
		return config{}, err
	} else if ok {
		c.safetyNet = time.Duration(n) * time.Second
	}
	c.pin = strings.TrimPrefix(getenv("MOORING_API_PIN"), "sha256//")
	if raw, err := base64.StdEncoding.DecodeString(c.pin); err != nil || len(raw) != 32 {
		return config{}, errors.New("MOORING_API_PIN: want sha256//<base64> or bare base64 of a SHA-256 (32 bytes); set it from deploy/README.md section 6")
	}
	switch u, err := url.Parse(c.apiURL); {
	case err != nil || u.Scheme != "https" || u.Host == "":
		return config{}, fmt.Errorf("MOORING_LEASES_API_URL=%q: want an https URL", c.apiURL)
	case !filepath.IsAbs(c.dir) || filepath.Clean(c.dir) != c.dir:
		return config{}, fmt.Errorf("MOORING_LEASES_DIR=%q: want a clean absolute path", c.dir)
	case c.file == "" || c.file != filepath.Base(c.file) || c.file == "." || c.file == "..":
		return config{}, fmt.Errorf("MOORING_LEASES_FILE=%q: want a file name", c.file)
	case !filepath.IsAbs(c.statusSocket):
		return config{}, fmt.Errorf("MOORING_HELPER_STATUS_SOCKET=%q: want an absolute path", c.statusSocket)
	case !filepath.IsAbs(c.socket):
		return config{}, fmt.Errorf("MOORING_LEASES_SOCKET=%q: want an absolute path", c.socket)
	}
	return c, nil
}

// serve runs until ctx is done.
func serve(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	c, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stdout, nil))
	if c.token == "" {
		log.Error("no token configured: the leases mirror is off", "hint", "create a leases token and set MOORING_LEASES_TOKEN in .env.leases")
		<-ctx.Done()
		return nil
	}
	push, err := leasewatch.NewPusher(c.apiURL, c.pin, c.token)
	if err != nil {
		return err
	}
	l, err := listen(c.socket)
	if err != nil {
		return err
	}
	defer l.Close()
	readNow := make(chan leasewatch.ReadNowRequest)
	serveErr := make(chan error, 1)
	go func() { serveErr <- leasewatch.ServeReadNow(ctx, l, readNow) }()
	log.Info("leases service starting", "dir", c.dir, "file", c.file, "api", c.apiURL, "socket", c.socket, "version", version)
	err = leasewatch.Run(ctx, leasewatch.Config{
		Dir:       c.dir,
		File:      c.file,
		Debounce:  c.debounce,
		SafetyNet: c.safetyNet,
		Helper: func(ctx context.Context) (helperproto.TargetStatus, error) {
			resp, err := helperproto.Call(ctx, c.statusSocket, helperproto.Request{Op: helperproto.OpStatus})
			if err != nil {
				return helperproto.TargetStatus{}, err
			}
			if !resp.OK || resp.Status == nil {
				return helperproto.TargetStatus{}, errors.New("helper status: not ok")
			}
			return *resp.Status, nil
		},
		Push: push,
		Log:  log,
	}, readNow)
	l.Close()
	if e := <-serveErr; err == nil {
		err = e
	}
	return err
}

// listen creates the Unix socket at path with mode 0660 (umask 0117 while it
// is created) and the process's GID. A stale socket left by a crash is
// removed first; any other file there is an error.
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
