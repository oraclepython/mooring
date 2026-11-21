// Package api is Mooring's HTTP server: routing on a net/http ServeMux,
// bearer authentication, the request body limit, the audit log, JSON request
// logging and RFC 9457 problem responses. Resource handlers are registered on
// a Server with Handle or HandleFunc and get every middleware applied.
package api

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

// DefaultMaxBody is the request body limit when Config.MaxBody is not set.
const DefaultMaxBody int64 = 4 << 20

// healthPath is the one route served without authentication.
const healthPath = "/v1/health"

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
}

// LoadConfig reads the settings from args (flags -listen, -data,
// -tls-hosts), falling back to the MOORING_LISTEN, MOORING_DATA and
// MOORING_TLS_HOSTS variables from getenv, then to the defaults ":8443" and
// "/data". Host lists are comma-separated.
func LoadConfig(args []string, getenv func(string) string) (Config, error) {
	c := Config{Listen: ":8443", DataDir: "/data", MaxBody: DefaultMaxBody}
	if v := getenv("MOORING_LISTEN"); v != "" {
		c.Listen = v
	}
	if v := getenv("MOORING_DATA"); v != "" {
		c.DataDir = v
	}
	c.TLSHosts = splitHosts(getenv("MOORING_TLS_HOSTS"))
	fs := flag.NewFlagSet("mooring-api", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&c.Listen, "listen", c.Listen, "listen address (MOORING_LISTEN)")
	fs.StringVar(&c.DataDir, "data", c.DataDir, "data directory (MOORING_DATA)")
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
	cfg      Config
	store    store.Store
	pipeline *draft.Pipeline
	log      *slog.Logger
	mux      *http.ServeMux
}

// New returns the API handler; see NewServer.
func New(cfg Config, st store.Store, p *draft.Pipeline, log *slog.Logger) http.Handler {
	return NewServer(cfg, st, p, log)
}

// NewServer returns a Server with the health route registered. Resource
// routes are added with Handle or HandleFunc before the server starts.
func NewServer(cfg Config, st store.Store, p *draft.Pipeline, log *slog.Logger) *Server {
	if cfg.MaxBody <= 0 {
		cfg.MaxBody = DefaultMaxBody
	}
	s := &Server{cfg: cfg, store: st, pipeline: p, log: log, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET "+healthPath, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	return s
}

// Handle registers h for a ServeMux pattern such as "GET /v1/global". The
// handler runs behind authentication, the body limit, audit and logging.
// It must not be called once the server is serving.
func (s *Server) Handle(pattern string, h http.Handler) { s.mux.Handle(pattern, h) }

// HandleFunc is Handle for a handler function.
func (s *Server) HandleFunc(pattern string, h http.HandlerFunc) { s.mux.Handle(pattern, h) }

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

// ServeHTTP authenticates, limits the body, dispatches to the route, then
// audits and logs the request. Neither the audit row nor the log line holds
// a body, a query string or a header value.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	public := (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == healthPath
	var tokenID string
	switch {
	case public:
		s.mux.ServeHTTP(sw, r)
	default:
		id, ok, err := s.authenticate(r)
		switch {
		case err != nil:
			s.fail(sw, r, err)
		case !ok:
			sw.Header().Set("WWW-Authenticate", "Bearer")
			writeProblem(sw, http.StatusUnauthorized, "", nil, nil)
		case r.ContentLength > s.cfg.MaxBody:
			tokenID = id
			writeProblem(sw, http.StatusRequestEntityTooLarge, "", nil, nil)
		default:
			tokenID = id
			r.Body = http.MaxBytesReader(sw, r.Body, s.cfg.MaxBody)
			s.mux.ServeHTTP(sw, r)
		}
	}
	if sw.status == 0 {
		sw.status = http.StatusOK
	}
	if !public {
		s.audit(r, start, tokenID, sw.status)
	}
	s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
		"token_id", tokenID, "duration_ms", time.Since(start).Milliseconds())
}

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
