package helperproto

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// fakeState is one answer of the fake's GET /containers/{id}/json.
type fakeState struct {
	Running, Restarting bool
	RestartCount        int
	StartedAt           string // State.StartedAt; "" leaves it out
	FinishedAt          string
	ExitCode            int
}

// fakeEngine is a Docker Engine API stand-in on a temp Unix socket.
type fakeEngine struct {
	socket string

	mu       sync.Mutex
	calls    []string // "METHOD path"
	execCmd  []string
	execOut  []byte // written as one stderr frame
	execStd  []byte // written as one stdout frame; nil means "stdout line\n"
	restartQ []string
	// restartDelay makes a restart take that long; a request cancelled
	// meanwhile is abandoned like a cut stop/start, never counted done.
	restartDelay time.Duration
	restartDone  int
	exitCode     int
	states       []fakeState // consumed in order, the last repeats
	logs         string      // stderr returned by /logs
	logFrames    []string    // when set, returned by /logs instead, one stderr frame each
	logsSince    []string
	logsTS       []string      // each /logs request's timestamps parameter
	logDelay     time.Duration // a pause after each of logFrames
	logHang      bool          // /logs sends no headers until the request ends
	logsFollow   []string      // each /logs request's follow parameter
	containerID  string        // inspect's Id
	eventsQ      []url.Values  // each /events request's query
	eventsOut    string        // body of /events
}

func newFakeEngine(t *testing.T) *fakeEngine {
	t.Helper()
	f := &fakeEngine{socket: filepath.Join(t.TempDir(), "d.sock"), states: []fakeState{{Running: true}}}
	l, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1.43/containers/{id}/exec", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Cmd                        []string
			AttachStdout, AttachStderr bool
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.AttachStdout || !body.AttachStderr {
			http.Error(w, `{"message":"bad exec body"}`, 400)
			return
		}
		f.mu.Lock()
		f.execCmd = body.Cmd
		f.mu.Unlock()
		w.WriteHeader(201)
		io.WriteString(w, `{"Id":"e1"}`)
	})
	mux.HandleFunc("POST /v1.43/exec/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
		w.WriteHeader(200)
		f.mu.Lock()
		out, std := f.execOut, f.execStd
		f.mu.Unlock()
		if std == nil {
			std = []byte("stdout line\n")
		}
		writeFrame(w, 1, std)
		writeFrame(w, 2, out)
	})
	mux.HandleFunc("GET /v1.43/exec/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"Running": false, "ExitCode": f.exitCode})
	})
	mux.HandleFunc("POST /v1.43/containers/{id}/restart", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.restartQ = append(f.restartQ, r.URL.RawQuery)
		delay := f.restartDelay
		f.mu.Unlock()
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		f.mu.Lock()
		f.restartDone++
		f.mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /v1.43/containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		s := f.states[0]
		if len(f.states) > 1 {
			f.states = f.states[1:]
		}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{
			"Id":           f.containerID,
			"RestartCount": s.RestartCount,
			"State":        map[string]any{"Running": s.Running, "Restarting": s.Restarting, "StartedAt": s.StartedAt, "FinishedAt": s.FinishedAt, "ExitCode": s.ExitCode},
		})
	})
	mux.HandleFunc("GET /v1.43/containers/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.logsSince = append(f.logsSince, r.URL.Query().Get("since"))
		f.logsTS = append(f.logsTS, r.URL.Query().Get("timestamps"))
		f.logsFollow = append(f.logsFollow, r.URL.Query().Get("follow"))
		logs, frames := f.logs, f.logFrames
		f.mu.Unlock()
		if r.URL.Query().Get("stdout") != "1" || r.URL.Query().Get("stderr") != "1" {
			http.Error(w, "need stdout and stderr", 400)
			return
		}
		if f.logHang {
			<-r.Context().Done()
			return
		}
		if frames != nil {
			f.mu.Lock()
			delay := f.logDelay
			f.mu.Unlock()
			for _, fr := range frames {
				writeFrame(w, 2, []byte(fr))
				w.(http.Flusher).Flush()
				select {
				case <-time.After(delay):
				case <-r.Context().Done():
					return
				}
			}
			return
		}
		writeFrame(w, 2, []byte(logs))
	})
	mux.HandleFunc("GET /v1.43/events", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.eventsQ = append(f.eventsQ, r.URL.Query())
		out := f.eventsOut
		f.mu.Unlock()
		io.WriteString(w, out)
	})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return f
}

func writeFrame(w io.Writer, stream byte, p []byte) {
	var h [8]byte
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(p)))
	w.Write(h[:])
	w.Write(p)
}

func (f *fakeEngine) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// newTestServer returns a Server for container "dhcp" backed by f.
func newTestServer(f *fakeEngine) *Server {
	return &Server{
		Docker:  NewDocker(f.socket),
		Target:  "dhcp",
		ConfDir: "/config",
		Marker:  "Server starting service.",
		Timeout: 5 * time.Second,
		Poll:    10 * time.Millisecond,
		Settle:  20 * time.Millisecond,
		// 10 s after the status tests' start: inside the ready window
		Now:     func() time.Time { return time.Date(2026, 12, 4, 10, 0, 10, 0, time.UTC) },
		PeerUID: os.Getuid(),
		PeerGID: os.Getgid(),
		Log:     slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
}
