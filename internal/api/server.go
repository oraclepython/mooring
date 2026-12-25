// Package api is Mooring's HTTP server: routing on a net/http ServeMux,
// bearer authentication, the request body limit, the audit log, JSON request
// logging and RFC 9457 problem responses. Resource handlers are registered on
// a Server with Handle or HandleFunc and get every middleware applied.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/dhcpsub"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/logsub"
	"github.com/oraclepython/mooring/internal/profile"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
	"github.com/oraclepython/mooring/internal/webui"
)

// DefaultMaxBody is the request body limit when Config.MaxBody is not set.
const DefaultMaxBody int64 = 4 << 20

// leaseSnapshotMaxBody is the body limit of PUT /v1/leases alone: a snapshot
// carries every lease with its statements (about 1.5 KB each), which a busy
// server's 4 MiB default would refuse for good. The other routes keep MaxBody.
const leaseSnapshotMaxBody int64 = 32 << 20

// bodyLimit is the request body limit of r.
func (s *Server) bodyLimit(r *http.Request) int64 {
	if r.Method == http.MethodPut && r.URL.Path == "/v1/leases" {
		return max(s.cfg.MaxBody, leaseSnapshotMaxBody)
	}
	return s.cfg.MaxBody
}

// healthPath is the one route served without authentication.
const healthPath = "/v1/health"

var legacyV1Tests bool // set by TestMain: the package's tests keep their /v1 paths

// Config is the server's settings.
type Config struct {
	// Listen is the TCP address to listen on.
	Listen string
	// DataDir holds the database and the TLS certificate and key.
	DataDir string
	// TLSHosts are the certificate's subject alternative names (DNS names
	// or IP addresses), used only when the certificate is first generated.
	TLSHosts []string
	// MaxBody is the request body limit in bytes; 0 means DefaultMaxBody.
	MaxBody int64
	// LiveFile is the path of the live dhcpd.conf. Empty means
	// the live endpoints answer 404 no_live_file.
	LiveFile string
	// HelperSocket is the helper's Unix socket (MOORING_HELPER_SOCKET).
	// Empty means no helper: deployments and validate answer 503
	// helper_unavailable.
	HelperSocket string
	// HelperEventsSocket is the helper's events socket
	// (MOORING_HELPER_EVENTS_SOCKET). Empty means the subscriber is off.
	HelperEventsSocket string
	// RestartWait is how long a deployment waits for dhcpd's start marker
	// (MOORING_RESTART_WAIT_S); 0 means deploy.DefaultRestartWait.
	RestartWait time.Duration
	// HelperTimeout, ReadySettle and TargetStop mirror the helper's
	// MOORING_HELPER_TIMEOUT_S, MOORING_READY_SETTLE_S and
	// MOORING_TARGET_STOP_S; 0 means the helper's default. They size the
	// API's contexts and the write deadline of POST /v1/deployments.
	HelperTimeout, ReadySettle, TargetStop time.Duration
	// AuditRetentionDays (MOORING_AUDIT_RETENTION_DAYS, default 365) is how
	// long audit rows are kept; 0 keeps them all. See Server.RunAudit.
	AuditRetentionDays int
	// LeaseHistoryDays (MOORING_LEASE_HISTORY_DAYS, default 90) is how long
	// ended leases are kept; 0 keeps them all.
	LeaseHistoryDays int
	// HistoryDays (MOORING_HISTORY_DAYS, default 180, 30..3650) is how long the change history is kept (design §13 #14).
	HistoryDays int
	// DNSWrites (MOORING_DNS_WRITES on|off, default off) lets the DNS runner write; DNSSweepHours
	// (MOORING_DNS_SWEEP_HOURS, 1..168, default 24) is the safety-net sweep interval; DNSPort
	// (MOORING_DNS_PORT, 1..65535, default 53) is the zone primaries' port.
	DNSWrites bool
	// LegacyV1 (MOORING_LEGACY_V1=1) keeps /v1 as an alias of /api/v1 (rollback only; leg 17e).
	LegacyV1      bool
	DNSSweepHours int
	DNSPort       int
	// LeasesDebounceMs (MOORING_LEASES_DEBOUNCE_MS, 100..60000, default 2000) and LeasesSafetyNetS
	// (MOORING_LEASES_SAFETY_NET_S, 30..3600, default 300) are the leases service's timing; PUT /v1/leases hands them back.
	LeasesDebounceMs, LeasesSafetyNetS int
	// DriftSafetyPoll (MOORING_DRIFT_SAFETY_POLL on|off, default on, and
	// MOORING_DRIFT_SAFETY_POLL_S, default 60, accepted 60 to 120) is how
	// often the drift watcher re-checks the live file besides inotify; 0 is
	// off.
	DriftSafetyPoll time.Duration
	// DriftSafetyPollSeconds is MOORING_DRIFT_SAFETY_POLL_S (or 60), kept also when the poll is off.
	DriftSafetyPollSeconds int
	// LeasesSocket is the read-now socket of mooring-leases
	// (MOORING_LEASES_SOCKET, default DefaultLeasesSocket); LeasesWait is
	// how long POST /v1/leases/sync waits for it (0: 10 s).
	LeasesSocket string
	LeasesWait   time.Duration
	// Profile is the enabled site profile (MOORING_PROFILE, -profile); nil:
	// none.
	Profile profile.Profile
	// AllowedOrigins are origins besides the request's own that
	// cookie-authenticated writes and the login may come from
	// (MOORING_ALLOWED_ORIGINS, comma-separated, e.g.
	// https://mooring.example.org).
	AllowedOrigins []string
	// TrustedProxies are TCP peers whose X-Forwarded-For, -Proto and -Host
	// are believed (MOORING_TRUSTED_PROXIES, comma-separated CIDRs or
	// single addresses).
	TrustedProxies []netip.Prefix
	// EnvSet holds the names of the Mooring-setting variables that were set;
	// their values are the settings' initial values (leg 17c2).
	EnvSet map[string]bool
}

// LoadConfig reads the settings from args (flags -listen, -data,
// -tls-hosts, -config), falling back to the MOORING_LISTEN, MOORING_DATA,
// MOORING_CONFIG and MOORING_TLS_HOSTS variables from getenv, then to the
// defaults ":8443" and "/data". Host lists are comma-separated.
func LoadConfig(args []string, getenv func(string) string) (Config, error) {
	c := Config{Listen: ":8443", DataDir: "/data", MaxBody: DefaultMaxBody, AuditRetentionDays: 365, LeaseHistoryDays: 90, HistoryDays: 180, DNSSweepHours: 24, DNSPort: 53, LeasesDebounceMs: 2000, LeasesSafetyNetS: 300, DriftSafetyPoll: 60 * time.Second}
	for _, n := range []string{"MOORING_RESTART_WAIT_S", "MOORING_HISTORY_DAYS", "MOORING_LEASE_HISTORY_DAYS",
		"MOORING_AUDIT_RETENTION_DAYS", "MOORING_DNS_WRITES", "MOORING_DNS_SWEEP_HOURS", "MOORING_DRIFT_SAFETY_POLL",
		"MOORING_DRIFT_SAFETY_POLL_S", "MOORING_LEASES_DEBOUNCE_MS", "MOORING_LEASES_SAFETY_NET_S"} {
		if getenv(n) != "" {
			if c.EnvSet == nil {
				c.EnvSet = map[string]bool{}
			}
			c.EnvSet[n] = true
		}
	}
	if v := getenv("MOORING_LISTEN"); v != "" {
		c.Listen = v
	}
	if v := getenv("MOORING_DATA"); v != "" {
		c.DataDir = v
	}
	c.LiveFile = getenv("MOORING_CONFIG")
	c.HelperSocket = getenv("MOORING_HELPER_SOCKET")
	c.HelperEventsSocket = getenv("MOORING_HELPER_EVENTS_SOCKET")
	c.LeasesSocket = DefaultLeasesSocket
	if v := getenv("MOORING_LEASES_SOCKET"); v != "" {
		c.LeasesSocket = v
	}
	for _, e := range []struct {
		name string
		dst  *time.Duration
	}{
		{"MOORING_RESTART_WAIT_S", &c.RestartWait}, {"MOORING_HELPER_TIMEOUT_S", &c.HelperTimeout},
		{"MOORING_READY_SETTLE_S", &c.ReadySettle}, {"MOORING_TARGET_STOP_S", &c.TargetStop},
	} {
		if v := getenv(e.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return Config{}, fmt.Errorf("%s must be a whole number of seconds, got %q", e.name, v)
			}
			*e.dst = time.Duration(n) * time.Second
		}
	}
	if v := getenv("MOORING_AUDIT_RETENTION_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return Config{}, fmt.Errorf("MOORING_AUDIT_RETENTION_DAYS must be a whole number of days (0 keeps everything), got %q", v)
		}
		c.AuditRetentionDays = n
	}
	if v := getenv("MOORING_LEASE_HISTORY_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return Config{}, fmt.Errorf("MOORING_LEASE_HISTORY_DAYS must be a whole number of days (0 keeps everything), got %q", v)
		}
		c.LeaseHistoryDays = n
	}
	if v := getenv("MOORING_HISTORY_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 30 || n > 3650 {
			return Config{}, fmt.Errorf("MOORING_HISTORY_DAYS must be a whole number of days from 30 to 3650, got %q", v)
		}
		c.HistoryDays = n
	}
	c.LegacyV1 = getenv("MOORING_LEGACY_V1") == "1"
	switch v := getenv("MOORING_DNS_WRITES"); v {
	case "", "off":
	case "on":
		c.DNSWrites = true
	default:
		return Config{}, fmt.Errorf("MOORING_DNS_WRITES must be on or off, got %q", v)
	}
	if v := getenv("MOORING_DNS_SWEEP_HOURS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 168 {
			return Config{}, fmt.Errorf("MOORING_DNS_SWEEP_HOURS must be a whole number of hours from 1 to 168, got %q", v)
		}
		c.DNSSweepHours = n
	}
	if v := getenv("MOORING_LEASES_DEBOUNCE_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 100 || n > 60000 {
			return Config{}, fmt.Errorf("MOORING_LEASES_DEBOUNCE_MS must be a whole number of milliseconds from 100 to 60000, got %q", v)
		}
		c.LeasesDebounceMs = n
	}
	if v := getenv("MOORING_LEASES_SAFETY_NET_S"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 30 || n > 3600 {
			return Config{}, fmt.Errorf("MOORING_LEASES_SAFETY_NET_S must be a whole number of seconds from 30 to 3600, got %q", v)
		}
		c.LeasesSafetyNetS = n
	}
	if v := getenv("MOORING_DNS_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return Config{}, fmt.Errorf("MOORING_DNS_PORT must be a whole number from 1 to 65535, got %q", v)
		}
		c.DNSPort = n
	}
	poll := time.Duration(60) * time.Second
	if v := getenv("MOORING_DRIFT_SAFETY_POLL_S"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 60 || n > 120 {
			return Config{}, fmt.Errorf("MOORING_DRIFT_SAFETY_POLL_S must be a whole number of seconds from 60 to 120, got %q", v)
		}
		poll = time.Duration(n) * time.Second
	}
	c.DriftSafetyPollSeconds = int(poll / time.Second)
	switch v := getenv("MOORING_DRIFT_SAFETY_POLL"); v {
	case "", "on":
		c.DriftSafetyPoll = poll
	case "off":
		c.DriftSafetyPoll = 0
	default:
		return Config{}, fmt.Errorf("MOORING_DRIFT_SAFETY_POLL must be on or off, got %q", v)
	}
	for _, item := range splitHosts(getenv("MOORING_ALLOWED_ORIGINS")) {
		u, err := url.Parse(item)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return Config{}, fmt.Errorf("MOORING_ALLOWED_ORIGINS: %q is not an origin like https://host[:port]", item)
		}
		c.AllowedOrigins = append(c.AllowedOrigins, item)
	}
	for _, item := range splitHosts(getenv("MOORING_TRUSTED_PROXIES")) {
		p, err := netip.ParsePrefix(item)
		if err != nil {
			a, aerr := netip.ParseAddr(item)
			if aerr != nil {
				return Config{}, fmt.Errorf("MOORING_TRUSTED_PROXIES: %q is not an address or CIDR", item)
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		c.TrustedProxies = append(c.TrustedProxies, p)
	}
	c.TLSHosts = splitHosts(getenv("MOORING_TLS_HOSTS"))
	fs := flag.NewFlagSet("mooring-api", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.Listen, "listen", c.Listen, "listen address (MOORING_LISTEN)")
	fs.StringVar(&c.DataDir, "data", c.DataDir, "data directory (MOORING_DATA)")
	fs.StringVar(&c.LiveFile, "config", c.LiveFile, "live dhcpd.conf (MOORING_CONFIG)")
	name := getenv("MOORING_PROFILE")
	fs.StringVar(&name, "profile", name, "site profile (MOORING_PROFILE)")
	fs.Func("tls-hosts", "comma-separated certificate host names (MOORING_TLS_HOSTS)", func(v string) error {
		c.TLSHosts = splitHosts(v)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, errors.New("unexpected argument " + fs.Arg(0))
	}
	if name != "" {
		p, ok := profile.Lookup(name)
		if !ok {
			return Config{}, fmt.Errorf("unknown MOORING_PROFILE %q", name)
		}
		c.Profile = p
	}
	// Every wait-ready would be refused by the helper otherwise.
	if wait, limit := c.RestartWait, c.HelperTimeout; wait > 0 || limit > 0 {
		if wait == 0 {
			wait = deploy.DefaultRestartWait
		}
		if limit == 0 {
			limit = deploy.DefaultHelperTimeout
		}
		if wait > limit {
			return Config{}, fmt.Errorf("MOORING_RESTART_WAIT_S (%d) exceeds the helper timeout MOORING_HELPER_TIMEOUT_S (%d): every wait-ready would be refused",
				int(wait/time.Second), int(limit/time.Second))
		}
	}
	return c, nil
}

func splitHosts(v string) []string {
	var hosts []string
	for h := range strings.SplitSeq(v, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// Server is the Mooring API handler. Requests other than GET /v1/health
// must carry a valid bearer token, even for routes that do not exist, so
// routes cannot be probed. Every request is logged as one JSON line; every
// request except the health check is written to the audit log.
type Server struct {
	secrets            secretsCache                                    // KnownSecrets (leg 17d)
	dns                DNSRunner                                       // nil: DNS reconciliation off (SetDNS)
	appliedFn          func(ctx context.Context) (*model.Model, error) // nil: the applied revision via the pipeline
	ui                 http.Handler                                    // the embedded web UI, served outside /v1
	cfg                Config
	store              store.Store
	pipeline           *draft.Pipeline
	helper             deploy.Helper // nil: no helper configured
	log                *slog.Logger
	hub                *events.Hub // server events for the GUI stream; may be nil
	streams            streamSet   // open event streams by session (leg 19)
	mux                *http.ServeMux
	routes             []string
	open               openDeployments
	opStore            OperationStore // nil: the store itself (SetOperations)
	dnsOps             dnsOperations
	changes            changeSets
	engine             workflowLister // nil: none (SetEngine)
	started            time.Time      // when this Server was made
	keys               keyLocks       // held while a batch with an Idempotency-Key runs
	historyBackfilling atomic.Bool    // a history backfill is decided and not finished (leg 21)
	writes             []writeRoute   // the core write routes and the profile's

	// auditFailures counts audit rows that could not be written. Known gap:
	// it is exposed nowhere yet (no metrics endpoint), only through
	// AuditFailures and the error log line each failure writes.
	auditFailures atomic.Int64

	// unauth aggregates the unauthenticated requests (see FlushAudit).
	unauth unauthAgg

	// gateState and subStatus are the dhcpd-ready gate and the event
	// subscriber (SetEventSources); nil without an events socket.
	gateState func() dhcpgate.State
	subStatus func() dhcpsub.Status

	// logSrc is the dhcpd log follower (SetLogSource); nil without an events
	// socket. inst is the stored GET /v1/instance answer; instanceDNS is a
	// test seam for the PTR client (nil: the real client).
	logSrc      *logsub.Subscriber
	inst        instanceState
	instanceDNS func(server string, key dnsclient.Key) instanceQuerier
	// loadedReadHook is a test seam: NoteLoadedFile calls it right after it
	// has read the live file (nil: nothing).
	loadedReadHook func()

	// mopts is the current Mooring settings (LoadMooringSettings); nil: not
	// loaded. moptsHooks run after a stored change.
	mopts      atomic.Pointer[mooringState]
	moptsMu    sync.Mutex
	moptsHooks []func(store.MooringSettings)

	// retentionDue signals RunAudit's loop to clean up the deployments;
	// retentionPending is set while a pass is owed (see retentionAfter).
	retentionDue     chan struct{}
	retentionPending atomic.Bool

	// kickFn wakes the lifecycle engine (SetLifecycleKick); nil: no-op.
	kickFn func()
	// leasesNudge serialises the read-now nudges to mooring-leases (leg 16b).
	leasesNudge struct {
		mu                        sync.Mutex
		running, pending, failing bool
	}
	// ops is the ring of asynchronous deployments and restarts; ack the
	// operation waiting for dhcpd's first DHCPACK (leg 17d).
	ops operations
	ack firstAck

	// nowFn is the lifecycle engine's clock; nil: time.Now (tests set it).
	nowFn func() time.Time
	// afterApply is a test seam (lifecycle deletion, after the draft change).
	afterApply func()
	// deployerErr, when set, is what deployer() returns (test seam).
	deployerErr error
	// lcRemove removes host id from m; nil: findHostByID + remove (tests set it).
	lcRemove func(m *model.Model, id string) error

	// noAutoSeed is a test seam: the import and the applied hook do not seed.
	noAutoSeed bool

	// watchBroken is set when the watch record (outages) could not be written:
	// the engine then marks and deletes nothing. Cleared by a successful
	// LifecycleStart only.
	watchBroken atomic.Bool

	// watchReady is set once LifecycleStart has run (whatever its outcome):
	// the engine makes no pass before the mooring-down outage is recorded.
	watchReady atomic.Bool

	// ackLost is set when a DHCPACK could not be recorded (applied model
	// unreadable): automatic deletion holds until a restart (LifecycleStart).
	ackLost atomic.Bool

	// mismatchAt is when ip-mac-mismatch was last raised per "<host id>|<mac>"
	// (in memory: a restart may repeat it once).
	mismatchMu sync.Mutex
	mismatchAt map[string]time.Time

	// leaseMu serialises the writers of the leases table.
	leaseMu sync.Mutex
}

// The audit row and the log line carry at most maxPath bytes of the request
// path; a longer path is cut and ends in pathMarker.
const (
	maxPath    = 256
	pathMarker = "...[truncated]"
)

// capPath returns p cut to maxPath bytes, marked, on a rune boundary.
func capPath(p string) string {
	if len(p) <= maxPath {
		return p
	}
	cut := maxPath - len(pathMarker)
	for cut > 0 && !utf8.RuneStart(p[cut]) {
		cut--
	}
	return p[:cut] + pathMarker
}

// ErrorLog returns a logger for http.Server.ErrorLog that writes a fixed
// warning to l for every message and drops the message text, which may hold
// a panic value, a stack or client input.
func ErrorLog(l *slog.Logger) *log.Logger {
	return log.New(errorLogWriter{l}, "", 0)
}

type errorLogWriter struct{ l *slog.Logger }

func (w errorLogWriter) Write(p []byte) (int, error) {
	w.l.Warn("http server error")
	return len(p), nil
}

// New returns the API handler; see NewServer.
func New(cfg Config, st store.Store, p *draft.Pipeline, log *slog.Logger) http.Handler {
	return NewServer(cfg, st, p, log)
}

// OperationStore stores what a batch writes together with its operation row.
type OperationStore interface {
	CommitOperation(ctx context.Context, keyCut time.Time, expectHead string, rev store.Revision, ch *store.Change, op store.Operation) (store.Draft, error)
}

// SetOperations replaces the store as the place a batch is saved through
// (durable.Operations); call it before serving.
func (s *Server) SetOperations(o OperationStore) { s.opStore = o }

// SetHub gives the server the hub the GUI event stream reads, and announces
// every move of the draft on it (event `draft`); call it before serving.
func (s *Server) SetHub(h *events.Hub) {
	s.hub = h
	if s.store != nil {
		s.store.OnDraftChange(func() {
			h.Publish(events.Event{Name: "draft", Data: map[string]any{}})
			s.draftMoved()
		})
	}
}

// NewServer returns a Server with the health route registered. Resource
// routes are added with Handle or HandleFunc before the server starts.
func NewServer(cfg Config, st store.Store, p *draft.Pipeline, log *slog.Logger) *Server {
	if cfg.MaxBody <= 0 {
		cfg.MaxBody = DefaultMaxBody
	}
	if p != nil && p.CommentPlaces == nil {
		p.CommentPlaces = commentPlaces // refusals name comments by API anchor
	}
	s := &Server{cfg: cfg, store: st, pipeline: p, log: log, mux: http.NewServeMux(), writes: writeTable(cfg.Profile), ui: webui.Handler(),
		started:      time.Now(),
		retentionDue: make(chan struct{}, 1),
		changes:      changeSets{start: uuid.NewV7().String(), moved: make(chan struct{}, 1)}}
	if p != nil {
		p.OnApplied(s.historyHook)
		p.OnApplied(s.dnsApplied)
		p.OnApplied(s.lifecycleApplied)
		p.OnDeployEnd(s.retentionAfter)
		s.hookDeployments(p)
		p.OnDeployEnd(func(kind string) {
			if kind == draft.KindRestart {
				s.LookAgain()
			}
		})
	}
	s.routes = append(s.routes, "GET "+healthPath)
	s.mux.HandleFunc("GET "+healthPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	return s
}

// Handle registers h for a ServeMux pattern such as "GET /v1/global". The
// handler runs behind authentication, the body limit, audit and logging.
// It must not be called once the server is serving.
func (s *Server) Handle(pattern string, h http.Handler) {
	s.routes = append(s.routes, pattern)
	s.mux.Handle(pattern, h)
}

// HandleFunc is Handle for a handler function.
func (s *Server) HandleFunc(pattern string, h http.HandlerFunc) {
	s.routes = append(s.routes, pattern)
	s.mux.HandleFunc(pattern, h)
}

// Routes returns the registered ServeMux patterns ("METHOD /path"), health
// included, in registration order.
func (s *Server) Routes() []string { return append([]string(nil), s.routes...) }

// statusWriter records the status a handler wrote.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// apiPrefixWriter answers a request made under /api/v1: a Location header
// that points into /v1/ is rewritten to /api/v1/, so a client stays on the
// root it used.
type apiPrefixWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *apiPrefixWriter) fix() {
	if w.wrote {
		return
	}
	w.wrote = true
	h := w.Header()
	if l := h.Get("Location"); strings.HasPrefix(l, "/v1/") {
		h.Set("Location", "/api"+l)
	}
}

func (w *apiPrefixWriter) WriteHeader(code int) {
	w.fix()
	w.ResponseWriter.WriteHeader(code)
}

func (w *apiPrefixWriter) Write(b []byte) (int, error) {
	w.fix()
	return w.ResponseWriter.Write(b)
}

// FlushError passes a flush through for the event stream and reports its
// failure; http.ResponseController prefers it to Flush.
func (w *apiPrefixWriter) FlushError() error {
	w.fix()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Flush is FlushError without the error.
func (w *apiPrefixWriter) Flush() { _ = w.FlushError() }

func (w *apiPrefixWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ServeHTTP authenticates, limits the body, dispatches to the route, then
// audits and logs the request. Neither the audit row nor the log line holds
// a body, a query string or a header value.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	viaAPI := false
	if r.URL.Path == "/api/v1" || strings.HasPrefix(r.URL.Path, "/api/v1/") {
		// /api/v1 is the preferred root; it is served exactly as /v1.
		viaAPI = true
		r = r.Clone(r.Context())
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/api")
		w = &apiPrefixWriter{ResponseWriter: w}
		// RawPath keeps the prefix only when it was written plainly; an encoded
		// one ("/api%2Fv1/...") is dropped so routing sees the same path as auth.
		if strings.HasPrefix(r.URL.RawPath, "/api/") {
			r.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, "/api")
		} else {
			r.URL.RawPath = ""
		}
	} else if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeProblem(w, http.StatusNotFound, "", nil, nil)
		return
	} else if (r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/")) && !viaAPI && !s.cfg.LegacyV1 && !legacyV1Tests {
		// Retired in leg 17e: before authentication, not audited, not logged.
		writeProblem(w, http.StatusGone, "", validate.Errors{{Code: "api_moved", Message: "the API moved to /api/v1 (leg 17e); use /api" + r.URL.Path}}, nil)
		return
	}
	if r.URL.Path != "/v1" && !strings.HasPrefix(r.URL.Path, "/v1/") {
		// The embedded web UI: public, not audited, not logged.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeProblem(w, http.StatusMethodNotAllowed, "", nil, nil)
			return
		}
		s.ui.ServeHTTP(w, r)
		return
	}
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	health := (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == healthPath
	login := r.Method == http.MethodPost && r.URL.Path == sessionPath
	public := health || login
	path := capPath(r.URL.Path)
	var tokenID, via string
	var unauth bool
	note := &auditNote{}
	r = r.WithContext(context.WithValue(r.Context(), auditNoteKey{}, note))
	defer func() {
		// A panicking handler is answered with a 500 and still audited and
		// logged; the panic value and stack are never logged.
		if v := recover(); v != nil {
			s.log.Error("handler panicked", "method", r.Method, "path", path)
			if sw.status == 0 {
				writeProblem(sw, http.StatusInternalServerError, "", nil, nil)
			}
			sw.status = http.StatusInternalServerError
		}
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		if login {
			// The one public write: audited when it succeeded, else counted.
			tokenID, via, unauth = note.tokenID, note.via, note.unauth
		}
		if unauth {
			// Counted, not audited or logged per request (see FlushAudit).
			s.noteUnauthenticated(r)
			return
		}
		if !health {
			s.audit(r, start, tokenID, via, path, sw.status, note.liveSHA256)
		}
		s.log.Info("request", "method", r.Method, "path", path, "status", sw.status,
			"token_id", tokenID, "duration_ms", time.Since(start).Milliseconds())
	}()
	if public {
		if login {
			r.Body = http.MaxBytesReader(sw, r.Body, s.cfg.MaxBody)
		}
		s.route(sw, r)
		return
	}
	touch := !(r.Method == http.MethodGet && r.URL.Path == sessionPath)
	id, how, expires, ok, err := s.authenticate(r, touch)
	denied := false
	if ok && err == nil {
		var scope string
		switch scope, err = s.store.TokenScope(r.Context(), id); {
		case errors.Is(err, store.ErrNotFound):
			ok, err = false, nil
		case err == nil:
			denied = !scopeAllows(scope, r.Method, r.URL.Path)
		}
	}
	// CSRF: a cookie is sent by the browser on any cross-site request, so a
	// cookie-authenticated write must carry this server's own Origin.
	csrf := ok && err == nil && how == viaSession && r.Method != http.MethodGet && r.Method != http.MethodHead && !s.originOK(r)
	switch {
	case err != nil:
		s.fail(sw, r, err)
	case !ok:
		unauth = true
		sw.Header().Set("WWW-Authenticate", "Bearer")
		writeProblem(sw, http.StatusUnauthorized, "", nil, nil)
	case denied:
		tokenID, via = id, how
		writeScopeDenied(sw)
	case csrf:
		tokenID, via = id, how
		writeCSRF(sw)
	case r.ContentLength > s.bodyLimit(r):
		tokenID, via = id, how
		writeProblem(sw, http.StatusRequestEntityTooLarge, "", nil, nil)
	default:
		tokenID, via = id, how
		r = r.WithContext(draft.WithActor(context.WithValue(r.Context(), authInfoKey{}, &authInfo{via: how, expires: expires}), id, how))
		r.Body = http.MaxBytesReader(sw, r.Body, s.bodyLimit(r))
		s.route(sw, r)
	}
}

// route dispatches r on the mux. When no pattern matches, the mux's own
// plain-text 404 or 405 is replaced by a problem response (405 keeps the
// Allow header) and its redirects are passed on without a body. A catch-all
// "/" route would hide 405s, as it matches every method.
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	h, pattern := s.mux.Handler(r)
	if pattern != "" {
		s.mux.ServeHTTP(w, r)
		return
	}
	probe := &probeWriter{header: http.Header{}}
	h.ServeHTTP(probe, r)
	switch probe.status {
	case http.StatusMethodNotAllowed:
		w.Header().Set("Allow", probe.header.Get("Allow"))
		writeProblem(w, http.StatusMethodNotAllowed, "", nil, nil)
	case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		w.Header().Set("Location", probe.header.Get("Location"))
		w.WriteHeader(probe.status)
	default:
		writeProblem(w, http.StatusNotFound, "", nil, nil)
	}
}

// probeWriter captures the header and status of the mux's fallback
// handlers and discards their body.
type probeWriter struct {
	header http.Header
	status int
}

func (p *probeWriter) Header() http.Header { return p.header }
func (p *probeWriter) WriteHeader(code int) {
	if p.status == 0 {
		p.status = code
	}
}
func (p *probeWriter) Write(b []byte) (int, error) {
	p.WriteHeader(http.StatusOK)
	return len(b), nil
}

// AuditFailures returns how many audit rows could not be written since the
// server started.
func (s *Server) AuditFailures() int64 { return s.auditFailures.Load() }

// errType names err's type for logging without its text, which may hold a
// value.
func errType(err error) string { return fmt.Sprintf("%T", err) }

// readBody reads the whole request body. A body over the server's limit
// gives an *http.MaxBytesError, which fail maps to 413.
func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	return io.ReadAll(r.Body)
}

// writeJSON writes v as a JSON response with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
