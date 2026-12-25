// Command mooring-api runs the Mooring API server and manages its bearer
// token.
//
// Usage:
//
//	mooring-api serve [-listen addr] [-data dir] [-tls-hosts h1,h2]
//	mooring-api token create [-data dir] [-scope leases]
//	mooring-api token list [-data dir]
//	mooring-api token delete [-data dir] ID
//	mooring-api render [-data dir] [-out path]
//	mooring-api healthcheck [-listen addr]
//	mooring-api version
//
// render writes the installable dhcpd.conf, the draft head rendered and
// self-checked, to <data>/staged/dhcpd.conf (or -out), mode 0600 in a 0700
// directory, atomically. It is the one place the TSIG secret is written.
// stdout gets the path and then "sha256:<hex>", never content; the log on
// stderr carries neither. An empty store is an error.
//
// Settings fall back to MOORING_LISTEN, MOORING_DATA and MOORING_TLS_HOSTS,
// then to ":8443" and "/data". serve logs JSON to stdout, including the
// listen address and the certificate fingerprint for clients to pin.
// token create prints the new token, once, as the only line on stdout; its
// log goes to stderr. token list prints one line per token, its ID,
// creation time (RFC 3339) and scope (full, or leases), never a hash.
// token create -scope leases makes a token that may only call PUT /v1/leases
// (it gets no web session). Rotate by creating a new token and
// deleting the old one. serve warns at startup when no token exists, refuses
// to start when the data directory is not writable or another serve holds
// its exclusive lock <data>/serve.lock (token and render do not take it),
// and warns when its mode is wider than 700. healthcheck requests GET /api/v1/health on 127.0.0.1 at the port
// of the listen setting (certificate not verified, 2 s timeout) and exits 0 on
// 200, else 1 with one line on stderr; a container HEALTHCHECK runs it. version
// prints the build version, "dev" unless set with -ldflags "-X main.version=".
//
// On SIGTERM serve stops accepting requests; a running deployment or
// restore, also one a request already accepted starts within the first
// 10 s, may finish within its worst-case budget (logged as a WARN), other
// requests get 10 s.
package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/api"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	_ "github.com/oraclepython/mooring/internal/conf/semantic" // registers the import analyzer
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/dhcpsub"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/driftwatch"
	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/filewatch"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/logsub"
	_ "github.com/oraclepython/mooring/internal/profile/ns10" // registers the ns10 site profile
	"github.com/oraclepython/mooring/internal/store"
)

const usage = "usage: mooring-api serve [flags] | mooring-api token create [flags] [-scope leases] | mooring-api token list [flags] | mooring-api token delete [flags] ID | mooring-api render [-data dir] [-out path] | mooring-api dns-probe [-data dir] | mooring-api healthcheck [-listen addr] | mooring-api version"

// shutdownGrace is how long a stop waits for requests other than a
// running deployment.
var shutdownGrace = 10 * time.Second

// An operation is kept operationKeep, checked every pruneEvery; durableStop
// bounds the stop of each part of DBOS.
const (
	operationKeep = 30 * 24 * time.Hour
	pruneEvery    = 24 * time.Hour
	durableStop   = 10 * time.Second
)

// engineCheckAfter is how long after the start the one check for work left
// over in DBOS runs: recovery has had its time by then.
var engineCheckAfter = 2 * time.Minute

// version is the build version, set with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mooring-api:", err)
		os.Exit(1)
	}
}

// run dispatches the subcommand in args until ctx is done.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	switch {
	case len(args) >= 1 && args[0] == "serve":
		return serve(ctx, args[1:], getenv, stdout)
	case len(args) == 1 && args[0] == "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case len(args) >= 1 && args[0] == "healthcheck":
		return healthcheck(ctx, args[1:], getenv)
	case len(args) >= 1 && args[0] == "dns-probe":
		return dnsProbe(ctx, args[1:], getenv, stdout)
	case len(args) >= 1 && args[0] == "render":
		return renderStaged(ctx, args[1:], getenv, stdout, stderr)
	case len(args) >= 2 && args[0] == "token" && args[1] == "create":
		return tokenCreate(ctx, args[2:], getenv, stdout, stderr)
	case len(args) >= 2 && args[0] == "token" && args[1] == "list":
		return tokenList(ctx, args[2:], getenv, stdout)
	case len(args) >= 3 && args[0] == "token" && args[1] == "delete" && !strings.HasPrefix(args[len(args)-1], "-"):
		return tokenDelete(ctx, args[2:len(args)-1], args[len(args)-1], getenv, stderr)
	}
	return errors.New(usage)
}

// takeScope removes the -scope flag (-scope v, -scope=v, also with --) from
// args and returns its value; only "leases" is accepted.
func takeScope(args []string) (scope string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := strings.TrimPrefix(args[i], "-")
		a = strings.TrimPrefix(a, "-")
		switch {
		case !strings.HasPrefix(args[i], "-"):
		case a == "scope" && i+1 < len(args):
			scope = args[i+1]
			i++
			continue
		case strings.HasPrefix(a, "scope="):
			scope = strings.TrimPrefix(a, "scope=")
			continue
		case a == "scope":
			return "", nil, errors.New(`-scope must be "leases"`)
		}
		rest = append(rest, args[i])
	}
	if scope != "" && scope != "leases" {
		return "", nil, errors.New(`-scope must be "leases"`)
	}
	return scope, rest, nil
}

func tokenCreate(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	scope, args, err := takeScope(args)
	if err != nil {
		return err
	}
	cfg, err := api.LoadConfig(args, getenv)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	id, tok, err := st.TokenCreateScoped(ctx, scope)
	if err != nil {
		return err
	}
	slog.New(slog.NewJSONHandler(stderr, nil)).Info("token created", "token_id", id)
	_, err = fmt.Fprintln(stdout, tok)
	return err
}

// renderStaged renders the draft head through render.SelfCheck, so a
// defective render is never written, and writes it atomically (temp file in
// the same directory, then rename) with mode 0600.
func renderStaged(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	data := "/data"
	if v := getenv("MOORING_DATA"); v != "" {
		data = v
	}
	var out string
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&data, "data", data, "data directory (MOORING_DATA)")
	fs.StringVar(&out, "out", "", "output path (default <data>/staged/dhcpd.conf)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("unexpected argument " + fs.Arg(0))
	}
	if out == "" {
		out = filepath.Join(data, "staged", "dhcpd.conf")
	}
	st, err := store.Open(ctx, data)
	if err != nil {
		return err
	}
	defer st.Close()
	d, err := st.Draft(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("nothing imported: import a dhcpd.conf first")
	}
	if err != nil {
		return err
	}
	rev, err := st.Revision(ctx, d.HeadID)
	if err != nil {
		return err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		return fmt.Errorf("decode head: %w", err)
	}
	b, err := render.SelfCheck(m)
	if err != nil {
		return fmt.Errorf("render head: %w", err)
	}
	if err := writeAtomic(out, b); err != nil {
		return err
	}
	sum := "sha256:" + hex.EncodeToString(sha256Of(b))
	slog.New(slog.NewJSONHandler(stderr, nil)).Info("rendered", "path", out, "sha256", sum, "bytes", len(b))
	_, err = fmt.Fprintf(stdout, "%s\n%s\n", out, sum)
	return err
}

func sha256Of(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

// writeAtomic writes b to path with mode 0600, creating the parent with
// mode 0700: a temp file in the same directory, synced, then renamed.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".render-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after a successful rename
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// openStore loads the settings from args and opens the store.
func openStore(ctx context.Context, args []string, getenv func(string) string) (*store.SQLite, error) {
	cfg, err := api.LoadConfig(args, getenv)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, cfg.DataDir)
}

func tokenList(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	st, err := openStore(ctx, args, getenv)
	if err != nil {
		return err
	}
	defer st.Close()
	toks, err := st.TokenList(ctx)
	if err != nil {
		return err
	}
	for _, t := range toks {
		scope := t.Scope
		if scope == "" {
			scope = "full"
		}
		if _, err := fmt.Fprintln(stdout, t.ID, t.CreatedAt.UTC().Format(time.RFC3339), scope); err != nil {
			return err
		}
	}
	return nil
}

func tokenDelete(ctx context.Context, args []string, id string, getenv func(string) string, stderr io.Writer) error {
	st, err := openStore(ctx, args, getenv)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.TokenDelete(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errors.New("no token " + id)
		}
		return err
	}
	slog.New(slog.NewJSONHandler(stderr, nil)).Info("token deleted", "token_id", id)
	return nil
}

// warnNoToken logs a warning when the store holds no bearer token: every
// request but the health check would be refused.
func warnNoToken(ctx context.Context, st store.Store, log *slog.Logger) error {
	toks, err := st.TokenList(ctx)
	if err != nil {
		return err
	}
	if len(toks) == 0 {
		log.Warn("no API token; run `mooring-api token create`")
	}
	return nil
}

// healthcheck requests the health route on the loopback address at the port
// of the listen setting, without verifying the self-signed certificate.
func healthcheck(ctx context.Context, args []string, getenv func(string) string) error {
	cfg, err := api.LoadConfig(args, getenv)
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", cfg.Listen, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort("127.0.0.1", port)+"/api/v1/health", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // loopback probe of our own self-signed certificate
		DisableKeepAlives: true,
	}}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: status %d", resp.StatusCode)
	}
	return nil
}

// recoverInterrupted runs at startup, in this order: remove the test and
// temp files an interrupted deployment left in the live file's folder, then
// mark the deployments left running as interrupted. Both log their counts.
// A folder that cannot be cleaned is a warning (a read-only mount is
// legitimate before the 8b upgrade); a store failure stops the start.
func recoverInterrupted(ctx context.Context, cfg api.Config, st store.Store, log *slog.Logger) error {
	if cfg.LiveFile != "" {
		dir := filepath.Dir(cfg.LiveFile)
		n, err := deploy.CleanLeftovers(dir, log)
		if err != nil {
			log.Warn("leftover files of an interrupted deployment could not be cleaned", "dir", dir, "error", err.Error())
		}
		log.Info("startup: leftover deployment files removed", "dir", dir, "count", n)
	}
	n, err := deploy.MarkInterrupted(ctx, st, log)
	if err != nil {
		return fmt.Errorf("mark interrupted deployments: %w", err)
	}
	log.Info("startup: interrupted deployments marked", "count", n)
	return nil
}

// auditRunner is what startAudit runs (api.Server).
type auditRunner interface {
	RunAudit(ctx context.Context)
}

// startAudit runs r.RunAudit on a context of its own and returns the stop:
// it ends the audit, which flushes, and waits for that. The context does
// not end with the signal, so requests counted during a drain are written.
func startAudit(r auditRunner) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.RunAudit(ctx); close(done) }()
	return func() { cancel(); <-done }
}

// drainPoll is how often a stop checks for a deployment while it drains.
var drainPoll = 50 * time.Millisecond

// drain is the stop: shutdown stops accepting at once and waits for the
// requests in flight, for grace. A deployment (also a restore or a dhcpd
// restart) may run with no request in flight, after Prefer: respond-async,
// so drain returns only once shutdown has returned and deploying is false.
// It polls deploying: once one runs (also one that started after the stop,
// from a request still before its prepare step), the wait extends to grace
// plus budget from the stop, so the deployment ends recorded instead of
// interrupted. It returns shutdown's error, or one wrapping
// context.DeadlineExceeded when the wait ran out.
func drain(shutdown func(context.Context) error, deploying func() bool, grace, budget time.Duration, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- shutdown(ctx) }()
	stop := time.Now()
	deadline, extended := stop.Add(grace), false
	returned, shutErr := false, error(nil) // shutdown's result, once it has one
	tick := time.NewTicker(drainPoll)
	defer tick.Stop()
	for {
		busy := deploying()
		if busy && !extended {
			extended, deadline = true, stop.Add(grace+budget)
			log.Warn("stopping: a deployment is running; waiting for it to finish before exiting",
				"budget_s", int(budget/time.Second))
		}
		if returned && !busy {
			return shutErr
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case shutErr = <-done: // sends once
			returned = true
		case <-tick.C:
		}
	}
	waited := deadline.Sub(stop)
	if !returned {
		cancel()
		if err := <-done; err != nil {
			return fmt.Errorf("stop: requests still running after %s: %w", waited, context.DeadlineExceeded)
		}
		if !deploying() {
			return nil
		}
	}
	return cmp.Or(shutErr, fmt.Errorf("stop: a deployment is still running after %s: %w", waited, context.DeadlineExceeded))
}

// stopOperations stops the durable operations and then waits for a deployment
// one of them began after drain: a change set needs no request to begin its own.
func stopOperations(stop func() error, deploying func() bool, budget time.Duration, log *slog.Logger) error {
	err := stop()
	return errors.Join(err, drain(func(context.Context) error { return nil }, deploying, shutdownGrace, budget, log))
}

func serve(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cfg, err := api.LoadConfig(args, getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stdout, nil))
	warns, err := api.CheckDataDir(cfg.DataDir)
	if err != nil {
		return err
	}
	for _, w := range warns {
		log.Warn(w)
	}
	lock, err := lockDataDir(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if cfg.LiveFile != "" {
		if _, err := api.ReadLiveFile(cfg); err != nil {
			log.Warn("live file unreadable: " + err.Error())
		}
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := warnNoToken(ctx, st, log); err != nil {
		return err
	}
	cert, fingerprint, err := api.EnsureCert(cfg.DataDir, cfg.TLSHosts)
	if err != nil {
		return err
	}
	for _, w := range api.CheckCert(cfg.DataDir, cert, cfg.TLSHosts, time.Now()) {
		log.Warn("tls: " + w)
	}
	if err := recoverInterrupted(ctx, cfg, st, log); err != nil {
		return err
	}
	// Recovered operations call handler, which is set before follow is closed.
	// Change sets and deployments wait longer, for changeSets: they deploy, or
	// look for the end of a deployment.
	var handler *api.Server
	follow := make(chan struct{})
	changeSets := make(chan struct{})
	ops, err := durable.Start(ctx, durable.Config{DB: st.DB(), Log: log,
		Follow: map[string]durable.Follow{durable.KindHostDNS: {Ready: follow,
			Wait: func(c context.Context, id string) error { return handler.DNSRecordsWait(c, id) },
			Close: func(c context.Context, tx store.SQLTx, id string) error {
				return handler.DNSRecordsClose(c, tx, id)
			},
			Closed: func(id string) { handler.DNSRecordsClosed(id) }},
			durable.KindChangeSet: {Ready: changeSets,
				Wait: func(c context.Context, id string) error { return handler.ChangeSetWait(c, id) },
				Close: func(c context.Context, tx store.SQLTx, id string) error {
					return handler.ChangeSetClose(c, tx, id)
				},
				Closed: func(id string) { handler.ChangeSetClosed(id) }},
			durable.KindDeployment: {Ready: changeSets,
				Wait: func(c context.Context, id string) error { return handler.DeploymentWait(c, id) },
				Close: func(c context.Context, tx store.SQLTx, id string) error {
					return handler.DeploymentClose(c, tx, id)
				}}},
		Abandoned: func(c context.Context, tx store.SQLTx, id string) error {
			return st.CancelOperationIn(c, tx, store.Operation{ID: id, Kind: store.OperationBatch, CreatedAt: time.Now()})
		}})
	if err != nil {
		return fmt.Errorf("durable operations: %w", err)
	}
	// Deferred here: it runs after the requests and background tasks ended
	// and before the store closes.
	// Set once the pipeline is. The budget is read at the stop: a setting changes it.
	deploying, budget := func() bool { return false }, func() time.Duration { return 0 }
	defer func() {
		if err := stopOperations(func() error { return ops.Stop(durableStop) }, deploying, budget(), log); err != nil {
			log.Warn("durable operations did not stop cleanly", "err", err)
		}
	}()
	open, err := st.OperationsRunning(ctx, store.OperationDNSRecords)
	if err != nil {
		return err
	}
	if len(open) > 0 {
		log.Info("dns operations still open", "count", len(open))
	}
	var helper deploy.Helper // nil without a socket: deployments answer 503
	if cfg.LiveFile != "" && cfg.HelperSocket == "" {
		log.Warn("no helper socket configured (MOORING_HELPER_SOCKET): deployments, restores and validate answer 503 helper_unavailable",
			"config", cfg.LiveFile)
	}
	if cfg.HelperSocket != "" {
		helper = &deploy.SocketHelper{Socket: cfg.HelperSocket, HelperTimeout: cfg.HelperTimeout,
			Settle: cfg.ReadySettle, StopTimeout: cfg.TargetStop}
	}
	pipe := &draft.Pipeline{Store: st, Profile: cfg.Profile, Log: log}
	hub := events.NewHub()
	handler = api.NewServer(cfg, st, pipe, log)
	handler.SetHub(hub)
	handler.SetOperations(durable.Operations{Runner: ops, Store: st})
	handler.SetDeploymentOps(durable.Operations{Runner: ops, Store: st})
	handler.SetEngine(ops)
	handler.SetStop(ctx)
	// Before anything serves or deploys: what an earlier process left open.
	if err := pipe.LoadOpen(ctx); err != nil {
		return err
	}
	handler.RegisterRead()
	handler.RegisterGlobal()
	handler.RegisterReservations()
	handler.RegisterSubnets()
	handler.RegisterSharedNetworks()
	handler.RegisterGroups()
	handler.RegisterClasses()
	handler.RegisterFailoverPeers()
	handler.RegisterOptionDefs()
	handler.RegisterCatalogue()
	handler.RegisterImpact()
	handler.RegisterKeysZones()
	handler.RegisterComments()
	handler.RegisterBlocks()
	handler.RegisterBatch()
	handler.RegisterProfile()
	handler.RegisterDeployments(helper)
	handler.RegisterPreserved()
	handler.RegisterLeases()
	handler.RegisterExport()
	handler.RegisterDhcpEvents()
	handler.RegisterHistory()
	handler.RegisterDNS()
	handler.RegisterLifecycleSettings()
	handler.RegisterMooringSettings()
	handler.RegisterWatches()
	handler.RegisterLifecycle()
	handler.RegisterSession()
	handler.RegisterOpenAPI()
	if err := handler.LoadMooringSettings(ctx); err != nil {
		return err
	}
	// Not tied to the signal context: the audit runs through the drain, so
	// its final flush (on stop, after drain returns) includes the 401s of
	// the drain.
	var bg bgTasks
	var gate *dhcpgate.Gate
	runner := &dnsrec.Runner{Store: st, Writes: func() bool { return handler.Mooring().DNSWrites }, Port: cfg.DNSPort, Hub: hub, Log: log,
		Applied: func(c context.Context) (*model.Model, error) {
			d, err := st.Draft(c)
			if err != nil {
				return nil, err
			}
			am, _, err := pipe.Revision(c, d.BaseID)
			return am, err
		},
		Settings: st.LifecycleSettingsGet,
		Exclude:  handler.StaleHosts,
		GateOpen: func() bool { return gate != nil && gate.State().Open }}
	handler.SetDNS(runner)
	handler.SetTransitions(ops, st)
	runner.Ended = handler.DNSJobEnded
	close(follow) // before the DNS worker and the engine run
	engine := handler.NewLifecycleEngine()
	handler.SetLifecycleKick(engine.Kick)
	// Ends the DNS worker, the loops and the looks.
	dnsCtx, cancelDNS := context.WithCancel(ctx)
	// A look waits for changeSets: by then every hook is registered.
	handler.SetLook(func() {
		bg.run(func() {
			select {
			case <-changeSets:
				handler.Relook(dnsCtx)
			case <-dnsCtx.Done():
			}
		})
	})
	var sub *dhcpsub.Subscriber
	gate, sub = wireEvents(ctx, cfg, st, pipe, hub, handler, log, &bg)
	if gate == nil {
		log.Warn("dns: no dhcpd gate (no events socket); DNS jobs wait")
	}
	ms := handler.Mooring()
	log.Info("dns reconciliation", "writes", map[bool]string{true: "on", false: "off"}[ms.DNSWrites],
		"sweep_hours", ms.DNSSweepHours, "port", cfg.DNSPort)
	// Stopped before bg.stop waits for it (defers run last-in first).
	bg.run(func() { runner.Run(dnsCtx) })
	enqueueSweep := func() {
		c, cancel := context.WithTimeout(dnsCtx, 5*time.Second)
		defer cancel()
		if _, err := runner.Enqueue(c, dnsrec.JobSweep, "", "", time.Now()); err != nil && dnsCtx.Err() == nil {
			log.Warn("dns: enqueue sweep", "err", err)
		}
	}
	bg.run(enqueueSweep)
	bg.run(func() { pruneLoop(dnsCtx, ops, st, log) })
	// Ends what the draft has answered for the change sets that need attention.
	bg.run(func() { handler.RunChangeSets(dnsCtx) })
	// A change of dns_sweep_hours restarts the timer at once: the hook signals
	// the loop (never blocking), nothing is polled.
	sweepChanged := make(chan struct{}, 1)
	handler.OnMooringSettings(func(store.MooringSettings) {
		select {
		case sweepChanged <- struct{}{}:
		default:
		}
	})
	bg.run(func() {
		every := func() time.Duration { return time.Duration(handler.Mooring().DNSSweepHours) * time.Hour }
		tick := time.NewTicker(every())
		defer tick.Stop()
		for {
			select {
			case <-dnsCtx.Done():
				return
			case <-tick.C:
				enqueueSweep()
			case <-sweepChanged:
				tick.Reset(every())
			}
		}
	})
	// The watch record is read before the start-time retention prunes it.
	if err := handler.StartWatch(ctx); err != nil {
		log.Error("lifecycle start failed", "err", err)
	}
	if err := handler.LifecycleSeed(ctx); err != nil {
		log.Error("lifecycle seeding failed", "err", err)
	}
	// The engine starts after the watch record is read (no pass before the mooring-down outage).
	// Before the lifecycle engine starts, so no automatic deployment races it (leg 21).
	if cerr := handler.HistoryCheckUnrecorded(ctx); cerr != nil {
		log.Error("change history check failed", "err", deploy.Mask(cerr.Error(), nil))
	}
	bg.run(func() { engine.Run(dnsCtx) })
	if sub != nil {
		// Its own context, stopped and waited for on every return path; the
		// defer runs before the store's Close (registered earlier).
		subCtx, cancelSub := context.WithCancel(ctx)
		subDone := make(chan struct{})
		go func() {
			defer close(subDone)
			if err := sub.Run(subCtx); err != nil && subCtx.Err() == nil {
				log.Error("dhcp events subscriber stopped", "err", err)
			}
		}()
		defer func() { cancelSub(); <-subDone; bg.stop() }()
	} else {
		defer bg.stop()
	}
	defer cancelDNS()
	if cfg.HelperEventsSocket != "" {
		// The dhcpd log follower (GET /v1/log); stopped before bg.stop waits for it.
		logSub := &logsub.Subscriber{Socket: cfg.HelperEventsSocket, Hub: hub, Log: log,
			Mask: func(l string) string { return deploy.Mask(helperproto.Mask(l), handler.KnownSecrets()) }}
		handler.SetLogSource(logSub)
		logCtx, cancelLog := context.WithCancel(ctx)
		bg.run(func() { logSub.Run(logCtx) })
		defer cancelLog()
	}
	// The instance's name (GET /v1/instance): once now and after each applied revision.
	pipe.OnApplied(func(context.Context, draft.Applied) error {
		bg.run(func() { handler.ResolveInstance(ctx) })
		return nil
	})
	bg.run(func() { handler.ResolveInstance(ctx) })
	if cfg.HelperEventsSocket != "" {
		// dhcpd may have started while the API was down.
		bg.run(func() { handler.NoteLoadedFile(ctx) })
	}
	if cfg.LiveFile != "" {
		checker := &driftwatch.Checker{Store: st, Pipeline: pipe, Hub: hub, Log: log,
			Path: cfg.LiveFile, ReadLive: func() ([]byte, error) { return api.ReadLiveFile(cfg) }}
		checker.HookDeployEnd(ctx)
		if gate != nil {
			// A goroutine: OnRecord runs under the checker's lock, and the
			// drift check never waits on the gate.
			checker.OnRecord = func(store.DriftEvent) { bg.run(func() { recheck(ctx, gate) }) }
		}
		poll := func(v store.MooringSettings) time.Duration {
			if !v.DriftSafetyPoll {
				return 0
			}
			return time.Duration(v.DriftSafetyPollSeconds) * time.Second
		}
		// Cap 1, newest wins: the hook drains a pending value, then sends.
		pollReset := make(chan time.Duration, 1)
		handler.OnMooringSettings(func(v store.MooringSettings) {
			select {
			case <-pollReset:
			default:
			}
			select {
			case pollReset <- poll(v):
			default:
			}
		})
		go func() {
			err := driftwatch.Start(ctx, checker, filepath.Dir(cfg.LiveFile), filepath.Base(cfg.LiveFile),
				filewatch.Options{SafetyPoll: poll(handler.Mooring()), Reset: pollReset, Log: log})
			if err != nil && ctx.Err() == nil {
				log.Error("drift watch stopped; deployments still check for drift", "err", err)
			}
		}()
	}
	stopAudit := startAudit(handler)
	defer stopAudit() // flushes the 401 aggregate before the store closes
	srv := &http.Server{
		Handler:           handler,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          api.ErrorLog(log),
	}
	// Shutdown does not cancel request contexts: end the event streams.
	srv.RegisterOnShutdown(hub.Close)
	// Decided before serving, so the cutoff precedes every change the hook records.
	backfill, err := handler.HistoryBackfill(ctx)
	if err != nil {
		log.Error("change history backfill not started", "err", deploy.Mask(err.Error(), nil))
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	if backfill != nil {
		bg.run(func() {
			if err := backfill(ctx); err != nil {
				if ctx.Err() != nil {
					log.Info("change history backfill stopped")
					return
				}
				log.Error("change history backfill failed", "err", deploy.Mask(err.Error(), nil))
			}
		})
	}
	deploying, budget = pipe.Running, handler.DeployBudget
	close(changeSets) // everything a change set uses is wired, the helper included
	// Once: what recovery and the change sets left over is told of.
	bg.run(func() {
		select {
		case <-time.After(engineCheckAfter):
			handler.CheckEngine(dnsCtx)
		case <-dnsCtx.Done():
		}
	})
	if pipe.Unresolved() != "" {
		handler.LookAgain()
	}
	log.Info("listening", "addr", ln.Addr().String(), "fingerprint", fingerprint)
	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	if err := drain(srv.Shutdown, deploying, shutdownGrace, budget(), log); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}

// pruneLoop deletes the operations older than operationKeep, once now and
// then every pruneEvery until ctx is done.
func pruneLoop(ctx context.Context, ops *durable.Runner, st store.Store, log *slog.Logger) {
	tick := time.NewTicker(pruneEvery)
	defer tick.Stop()
	for {
		before := time.Now().Add(-operationKeep)
		records, errRecords := ops.Prune(ctx, before)
		rows, errRows := st.OperationPrune(ctx, before)
		if err := errors.Join(errRecords, errRows); err != nil && ctx.Err() == nil {
			log.Warn("operations not pruned", "err", err)
		}
		if records > 0 || rows > 0 {
			log.Info("operations pruned", "operations", rows, "workflows", records)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// bgTasks tracks short background goroutines so shutdown can wait for them
// before the store closes; once stopped it starts no more.
type bgTasks struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
}

func (b *bgTasks) run(f func()) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.wg.Add(1)
	b.mu.Unlock()
	go func() { defer b.wg.Done(); f() }()
}

func (b *bgTasks) stop() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.wg.Wait()
}

// recheck runs one gate check bounded at 5 s.
func recheck(ctx context.Context, g *dhcpgate.Gate) {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	g.Recheck(c)
}

// lookingGate is the gate as the subscriber sees it: a connecting events
// stream also has an open deployment looked at again.
type lookingGate struct {
	*dhcpgate.Gate
	look func()
}

// Connected implements dhcpsub.Gate.
func (g lookingGate) Connected(ctx context.Context, at time.Time) {
	g.Gate.Connected(ctx, at)
	g.look()
}

// wireEvents builds the dhcpd-ready gate and the events subscriber, hooks
// the gate to deployments, and hands both to the API. Without an events
// socket it warns, the gate stays closed (events-unavailable) and the
// returned gate and subscriber are nil.
func wireEvents(ctx context.Context, cfg api.Config, st store.Store, pipe *draft.Pipeline, hub *events.Hub,
	handler *api.Server, log *slog.Logger, bg *bgTasks) (*dhcpgate.Gate, *dhcpsub.Subscriber) {
	if cfg.HelperEventsSocket == "" {
		log.Warn("no events socket configured (MOORING_HELPER_EVENTS_SOCKET): the dhcpd gate stays closed (events-unavailable)")
		handler.SetEventSources(nil, nil)
		return nil, nil
	}
	g := dhcpgate.New(dhcpgate.Inputs{
		Status: func(c context.Context) (*helperproto.TargetStatus, error) {
			if cfg.HelperSocket == "" {
				return nil, errors.New("no helper socket")
			}
			c, cancel := context.WithTimeout(c, 3*time.Second)
			defer cancel()
			resp, err := helperproto.Call(c, cfg.HelperSocket, helperproto.Request{Op: helperproto.OpStatus})
			if err != nil {
				return nil, err
			}
			if resp.Status == nil {
				return nil, errors.New("helper returned no status")
			}
			return resp.Status, nil
		},
		DriftKind: func(c context.Context) (store.DriftKind, bool, error) {
			ev, err := st.DriftCurrent(c)
			if errors.Is(err, store.ErrNotFound) {
				return "", false, nil
			}
			if err != nil {
				return "", false, err
			}
			return ev.Kind, true, nil
		},
		LastDeployment: func(c context.Context) (store.Deployment, bool, error) {
			return st.DeploymentLatestApplied(c)
		},
		// Also while a deployment waits for an answer: the base may not be what
		// dhcpd serves, and DNS jobs go by the base.
		Deploying:  func() bool { return pipe.Deploying() || pipe.Unresolved() != "" },
		Restarting: pipe.Restarting,
		OnChange:   handler.GateChanged,
		Log:        log,
	})
	pipe.OnDeployStart(g.DeployStarted)
	pipe.OnDeployEnd(func(string) { bg.run(func() { recheck(ctx, g) }) })
	sub := &dhcpsub.Subscriber{Socket: cfg.HelperEventsSocket, Store: st, Gate: lookingGate{g, handler.LookAgain}, Hub: hub, Log: log, OnEvent: func(e dhcpevent.Event) {
		handler.LifecycleEvent(e)
		handler.DNSEvent(e)
		handler.LeasesEvent(e)
		handler.DhcpdEvent(e)
		handler.FirstAckEvent(e)
		handler.StreamHungEvent(e)
	}}
	handler.SetEventSources(g, sub)
	return g, sub
}
