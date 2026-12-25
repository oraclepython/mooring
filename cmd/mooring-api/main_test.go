package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/api"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// syncBuffer is a bytes.Buffer safe for one writer and one reader.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestTokenCreatePrintsOnlyTheToken(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	env := func(string) string { return "" }
	if err := run(context.Background(), []string{"token", "create", "-data", dir}, env, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 1 || lines[0] == "" || strings.ContainsAny(lines[0], " {") {
		t.Fatalf("stdout %q, want only the token", out.String())
	}
	if strings.Contains(errOut.String(), lines[0]) {
		t.Fatal("token repeated on stderr")
	}
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, ok, err := st.TokenCheck(context.Background(), lines[0]); err != nil || !ok {
		t.Fatalf("printed token is not stored: %v %v", ok, err)
	}
}

func TestUsage(t *testing.T) {
	env := func(string) string { return "" }
	for _, args := range [][]string{nil, {"bogus"}, {"token"}, {"token", "bogus"}, {"token", "delete"}} {
		if err := run(context.Background(), args, env, io.Discard, io.Discard); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestServeLogsAddressAndFingerprint(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return ""
	}
	go func() { done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0"}, env, out, io.Discard) }()

	var line struct{ Msg, Addr, Fingerprint string }
	deadline := time.Now().Add(10 * time.Second)
	for line.Addr == "" {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
		for l := range strings.SplitSeq(out.String(), "\n") {
			if strings.Contains(l, `"listening"`) {
				if err := json.Unmarshal([]byte(l), &line); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := client.Get("https://" + line.Addr + "/api/v1/health")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	resp.Body.Close()
	sum := sha256.Sum256(resp.TLS.PeerCertificates[0].Raw)
	if resp.StatusCode != 200 || hex.EncodeToString(sum[:]) != line.Fingerprint {
		t.Errorf("health %d, served fingerprint %x, logged %s", resp.StatusCode, sum, line.Fingerprint)
	}
	if !strings.Contains(out.String(), "no API token; run `mooring-api token create`") {
		t.Errorf("no missing-token warning: %s", out.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
}

func TestWarnNoTokenQuietWithToken(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, _, err := st.TokenCreate(ctx); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := warnNoToken(ctx, st, slog.New(slog.NewJSONHandler(&out, nil))); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("warning with a token stored: %s", out.String())
	}
}

func TestTokenListAndDelete(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	env := func(string) string { return "" }
	var tokOut bytes.Buffer
	for range 2 {
		if err := run(ctx, []string{"token", "create", "-data", dir}, env, &tokOut, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	plains := strings.Fields(tokOut.String())
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	toks, err := st.TokenList(ctx)
	st.Close()
	if err != nil || len(toks) != 2 {
		t.Fatalf("TokenList = %v, %v", toks, err)
	}
	var out, errOut bytes.Buffer
	if err := run(ctx, []string{"token", "list", "-data", dir}, env, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("list output %q, want 2 lines", out.String())
	}
	for i, tk := range toks {
		if f := strings.Fields(lines[i]); len(f) != 3 || f[2] != "full" || f[0] != tk.ID {
			t.Errorf("line %d = %q, want ID, time and scope", i, lines[i])
		} else if _, err := time.Parse(time.RFC3339, f[1]); err != nil {
			t.Errorf("line %d time: %v", i, err)
		}
	}
	all := out.String() + errOut.String()
	for _, p := range plains {
		sum := sha256.Sum256([]byte(p))
		for _, secret := range []string{p, hex.EncodeToString(sum[:]), base64.StdEncoding.EncodeToString(sum[:]), base64.RawURLEncoding.EncodeToString(sum[:])} {
			if strings.Contains(all, secret) {
				t.Fatal("list output holds a token or its hash")
			}
		}
	}
	out.Reset()
	if err := run(ctx, []string{"token", "delete", "-data", dir, toks[0].ID}, env, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"token", "delete", "-data", dir, toks[0].ID}, env, io.Discard, io.Discard); err == nil {
		t.Error("second delete accepted")
	}
	out.Reset()
	if err := run(ctx, []string{"token", "list", "-data", dir}, env, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), toks[0].ID) || !strings.Contains(out.String(), toks[1].ID) {
		t.Errorf("after delete: %q", out.String())
	}
}

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, func(string) string { return "" }, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if out.String() != "dev\n" {
		t.Errorf("version output %q, want %q", out.String(), "dev\n")
	}
}

func TestHealthcheck(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return ""
	}
	go func() { done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0"}, env, out, io.Discard) }()
	var line struct{ Addr string }
	deadline := time.Now().Add(10 * time.Second)
	for line.Addr == "" {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
		for l := range strings.SplitSeq(out.String(), "\n") {
			if strings.Contains(l, `"listening"`) {
				if err := json.Unmarshal([]byte(l), &line); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := run(context.Background(), []string{"healthcheck", "-listen", line.Addr}, env, io.Discard, io.Discard); err != nil {
		t.Errorf("healthcheck against a running server: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
	if err := run(context.Background(), []string{"healthcheck", "-listen", line.Addr}, env, io.Discard, io.Discard); err == nil {
		t.Error("healthcheck against a closed port succeeded")
	}
}

func TestServeWarnsLiveUnreadable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.conf")
	serveWarnsLive(t, missing)
}

func TestServeWarnsLiveEmpty(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.conf")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	serveWarnsLive(t, empty)
}

// serveWarnsLive runs serve with -config missing and checks for one warning
// that names the path.
func serveWarnsLive(t *testing.T, missing string) {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return ""
	}
	go func() {
		done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0", "-config", missing}, env, out, io.Discard)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), `"listening"`) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
	n := 0
	for l := range strings.SplitSeq(out.String(), "\n") {
		if strings.Contains(l, "live file unreadable") && strings.Contains(l, `"WARN"`) {
			n++
			if !strings.Contains(l, missing) {
				t.Errorf("warning does not name the path: %s", l)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d live-file warnings, want 1: %s", n, out.String())
	}
}

const renderFixture = "../../testdata/conf/ns10-anon.conf"

// renderSetup imports the fixture into a fresh data dir through the API,
// patches one change when patch is set, and returns the dir, the API
// handler and its bearer token.
func renderSetup(t *testing.T, patch bool) (string, http.Handler, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_, tok, err := st.TokenCreate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h := api.NewServer(api.Config{MaxBody: api.DefaultMaxBody}, st, &draft.Pipeline{Store: st}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	h.RegisterRead()
	h.RegisterGlobal()
	src, err := os.ReadFile(renderFixture)
	if err != nil {
		t.Fatal(err)
	}
	w := renderDo(h, tok, "POST", "/api/v1/import", string(src), "Content-Type", "text/plain")
	if w.Code != 201 {
		t.Fatalf("import: %d %s", w.Code, w.Body.String())
	}
	if patch {
		w = renderDo(h, tok, "PATCH", "/api/v1/global", `{"options":[{"name":"domain-name","op":"option","value":"rendered.example"}]}`,
			"If-Match", w.Header().Get("ETag"), "Content-Type", "application/json")
		if w.Code != 200 {
			t.Fatalf("patch: %d %s", w.Code, w.Body.String())
		}
	}
	return dir, h, tok
}

func renderDo(h http.Handler, tok, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+tok)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// headBytes is render.Render of the draft head in dir.
func headBytes(t *testing.T, dir string) []byte {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d, err := st.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := st.Revision(ctx, d.HeadID)
	if err != nil {
		t.Fatal(err)
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		t.Fatal(err)
	}
	b, err := render.Render(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRenderWritesHead(t *testing.T) {
	dir, _, _ := renderSetup(t, true)
	var out, errOut bytes.Buffer
	env := func(string) string { return "" }
	if err := run(context.Background(), []string{"render", "-data", dir}, env, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "staged", "dhcpd.conf")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := headBytes(t, dir); !bytes.Equal(got, want) {
		t.Fatal("staged file differs from render.Render of the head")
	}
	if !strings.Contains(string(got), "rendered.example") {
		t.Fatal("staged file lacks the draft change")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(filepath.Dir(path)); fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", fi.Mode().Perm())
	}
	sum := sha256.Sum256(got)
	if want := path + "\nsha256:" + hex.EncodeToString(sum[:]) + "\n"; out.String() != want {
		t.Fatalf("stdout %q, want %q", out.String(), want)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "staged", "*")); len(m) != 1 {
		t.Fatalf("staged dir holds %v, want only the file", m)
	}
}

func TestRenderOutFlag(t *testing.T) {
	dir, _, _ := renderSetup(t, false)
	out := filepath.Join(t.TempDir(), "sub", "x.conf")
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"render", "-data", dir, "-out", out}, func(string) string { return "" }, &stdout, io.Discard); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(out); err != nil || !bytes.Equal(b, headBytes(t, dir)) {
		t.Fatalf("-out file: %v", err)
	}
	if !strings.HasPrefix(stdout.String(), out+"\n") {
		t.Fatalf("stdout %q", stdout.String())
	}
}

// TestRenderThenAdopt is the supervised workflow: render, install by hand
// (here a copy), adopt.
func TestRenderThenAdopt(t *testing.T) {
	dir, _, tok := renderSetup(t, true)
	if err := run(context.Background(), []string{"render", "-data", dir}, func(string) string { return "" }, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "staged", "dhcpd.conf"))
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(live, b, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := api.NewServer(api.Config{MaxBody: api.DefaultMaxBody, LiveFile: live}, st, &draft.Pipeline{Store: st}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	srv.RegisterRead()
	srv.RegisterGlobal()
	d, err := st.Draft(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w := renderDo(srv, tok, "POST", "/api/v1/live/adopt", "", "If-Match", draft.ETag(d.HeadID))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":true`) {
		t.Fatalf("adopt: %d %s", w.Code, w.Body.String())
	}
	w = renderDo(srv, tok, "GET", "/api/v1/draft", "")
	var v struct {
		Changes []json.RawMessage `json:"changes"`
	}
	if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Changes) != 0 {
		t.Fatalf("draft after adopt: %s", w.Body.String())
	}
}

func TestRenderEmptyStore(t *testing.T) {
	dir := t.TempDir()
	err := run(context.Background(), []string{"render", "-data", dir}, func(string) string { return "" }, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "nothing imported") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "staged")); !os.IsNotExist(err) {
		t.Fatalf("staged dir exists: %v", err)
	}
}

func TestRenderNoSecretInOutput(t *testing.T) {
	dir, _, _ := renderSetup(t, false)
	src, _ := os.ReadFile(renderFixture)
	var secret string
	for l := range strings.SplitSeq(string(src), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == "secret" {
			secret = strings.TrimSuffix(f[1], ";")
		}
	}
	if secret == "" {
		t.Fatal("fixture has no secret line")
	}
	var out, errOut bytes.Buffer
	if err := run(context.Background(), []string{"render", "-data", dir}, func(string) string { return "" }, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{out.String(), errOut.String()} {
		if strings.Contains(s, secret) || strings.Contains(s, "secret ") {
			t.Fatalf("output leaks: %q", s)
		}
	}
	if n := strings.Count(out.String(), "\n"); n != 2 {
		t.Fatalf("stdout has %d lines, want 2", n)
	}
}

// TestServeRecoversInterruptedDeployments: at startup the leftovers of an
// interrupted deployment are removed first, then the rows left running are
// marked interrupted, and both counts are logged.
func TestServeRecoversInterruptedDeployments(t *testing.T) {
	ctx := context.Background()
	data, cfg := t.TempDir(), t.TempDir()
	st, err := store.Open(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	row, err := st.DeploymentCreate(ctx, store.Deployment{RevisionID: "r1", Status: store.DeploymentRunning, RenderedSHA256: "aa", Started: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	live := filepath.Join(cfg, "dhcpd.conf")
	leftover := filepath.Join(cfg, ".mooring-test-0123456789abcdef.conf")
	tmp := filepath.Join(cfg, ".mooring-tmp-0123456789abcdef")
	keep := filepath.Join(cfg, ".mooring-test-notmine.conf")
	for p, c := range map[string]string{live: "# live\n", leftover: "key k { secret x; }", tmp: "x", keep: "keep"} {
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return data
		}
		return ""
	}
	go func() {
		done <- run(runCtx, []string{"serve", "-listen", "127.0.0.1:0", "-config", live}, env, out, io.Discard)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), `"listening"`) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
	logs := out.String()
	for _, p := range []string{leftover, tmp} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was not removed", p)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file that is not a leftover was removed: %v", err)
	}
	files := strings.Index(logs, `"startup: leftover deployment files removed"`)
	rows := strings.Index(logs, `"startup: interrupted deployments marked"`)
	if files < 0 || rows < files || !strings.Contains(logs[files:], `"count":2`) || !strings.Contains(logs[rows:], `"count":1`) {
		t.Errorf("startup log: %s", logs)
	}
	st, err = store.Open(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got, err := st.DeploymentGet(ctx, row.ID); err != nil || got.Status != store.DeploymentInterrupted {
		t.Errorf("row %+v, %v", got, err)
	}
}

// TestServeRefusesRestartWaitOverHelperTimeout: the API does not start when
// every wait-ready would be refused.
func TestServeRefusesRestartWaitOverHelperTimeout(t *testing.T) {
	env := func(k string) string {
		switch k {
		case "MOORING_DATA":
			return t.TempDir()
		case "MOORING_RESTART_WAIT_S":
			return "120"
		}
		return ""
	}
	err := run(context.Background(), []string{"serve", "-listen", "127.0.0.1:0"}, env, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "MOORING_RESTART_WAIT_S") {
		t.Fatalf("serve: %v", err)
	}
}

// serveLog runs serve with args and env (MOORING_DATA set to a temp dir)
// until it listens, then stops it and returns its log.
func serveLog(t *testing.T, args []string, env map[string]string) string {
	t.Helper()
	return serveLogIn(t, t.TempDir(), args, env)
}

// serveLogDir is serveLog on the data directory dir.
func serveLogDir(t *testing.T, dir string) string {
	t.Helper()
	return serveLogIn(t, dir, nil, nil)
}

func serveLogIn(t *testing.T, dir string, args []string, env map[string]string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	get := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return env[k]
	}
	go func() {
		done <- run(ctx, append([]string{"serve", "-listen", "127.0.0.1:0"}, args...), get, out, io.Discard)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), `"listening"`) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
	return out.String()
}

// TestServeWarnsNoHelper: a live file without a helper socket is a startup
// warning (every deployment and validate would answer 503); with a socket,
// or without a live file, there is none.
func TestServeWarnsNoHelper(t *testing.T) {
	live := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(live, []byte("authoritative;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	warned := func(log string) bool {
		for l := range strings.SplitSeq(log, "\n") {
			if strings.Contains(l, `"WARN"`) && strings.Contains(l, "MOORING_HELPER_SOCKET") {
				return true
			}
		}
		return false
	}
	if log := serveLog(t, []string{"-config", live}, nil); !warned(log) {
		t.Errorf("no warning without a helper socket: %s", log)
	}
	if log := serveLog(t, []string{"-config", live}, map[string]string{"MOORING_HELPER_SOCKET": "/run/mooring/helper.sock"}); warned(log) {
		t.Errorf("warning with a helper socket: %s", log)
	}
	if log := serveLog(t, nil, nil); warned(log) {
		t.Errorf("warning without a live file: %s", log)
	}
}

// fakeHelper answers helper requests on a Unix socket: test and wait-ready
// at once, restart only after release is closed (restarting is closed when
// the first restart arrives).
func fakeHelper(t *testing.T, restarting, release chan struct{}) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "h.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var once sync.Once
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var req struct{ Op string }
				line, _ := bufio.NewReader(c).ReadBytes('\n')
				json.Unmarshal(line, &req)
				resp := map[string]any{"ok": true, "rc": 0, "output": ""}
				if req.Op == "restart" {
					once.Do(func() { close(restarting) })
					<-release
					resp["time"] = time.Now().UTC().Format(time.RFC3339Nano)
				}
				b, _ := json.Marshal(resp)
				c.Write(append(b, '\n'))
			}()
		}
	}()
	return sock
}

// drainServe is a serve with a changed draft and a fake helper, for the
// tests that stop it during a deployment.
type drainServe struct {
	dir, url, tok, head string
	restarting, release chan struct{}
	client              *http.Client
	out                 *syncBuffer
	stop                context.CancelFunc
	done                chan error
}

// startDrainServe starts it with a shutdownGrace of 200 ms.
func startDrainServe(t *testing.T) drainServe {
	t.Helper()
	g := shutdownGrace
	t.Cleanup(func() { shutdownGrace = g })
	shutdownGrace = 200 * time.Millisecond
	dir, h, tok := renderSetup(t, false)
	live := filepath.Join(t.TempDir(), "dhcpd.conf")
	if err := os.WriteFile(live, headBytes(t, dir), 0o640); err != nil {
		t.Fatal(err)
	}
	w := renderDo(h, tok, "PATCH", "/api/v1/global", `{"options":[{"name":"domain-name","op":"option","value":"drain.example"}]}`,
		"If-Match", renderDo(h, tok, "GET", "/api/v1/global", "").Header().Get("ETag"), "Content-Type", "application/json")
	if w.Code != 200 {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	head := w.Header().Get("ETag")
	restarting, release := make(chan struct{}), make(chan struct{})
	sock := fakeHelper(t, restarting, release)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := map[string]string{"MOORING_DATA": dir, "MOORING_HELPER_SOCKET": sock}
	go func() {
		done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0", "-config", live}, func(k string) string { return env[k] }, out, io.Discard)
	}()
	var line struct{ Addr string }
	for deadline := time.Now().Add(10 * time.Second); line.Addr == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no listen line: %s", out.String())
		}
		for l := range strings.SplitSeq(out.String(), "\n") {
			if strings.Contains(l, `"listening"`) {
				json.Unmarshal([]byte(l), &line)
			}
		}
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	return drainServe{dir: dir, url: "https://" + line.Addr + "/api/v1/deployments", tok: tok, head: head,
		restarting: restarting, release: release, client: client, out: out, stop: cancel, done: done}
}

// deploy posts the deployment, with Prefer when prefer is not empty, and
// sends the answer's status, 0 for a failed request.
func (s drainServe) deploy(prefer string) <-chan int {
	status := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest("POST", s.url, nil)
		req.Header.Set("Authorization", "Bearer "+s.tok)
		req.Header.Set("If-Match", s.head)
		if prefer != "" {
			req.Header.Set("Prefer", prefer)
		}
		resp, err := s.client.Do(req)
		if err != nil {
			status <- 0
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	return status
}

// wantApplied reopens the store: one deployment, applied.
func (s drainServe) wantApplied(t *testing.T) {
	t.Helper()
	st, err := store.Open(context.Background(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	list, err := st.DeploymentList(context.Background())
	if err != nil || len(list) != 1 || list[0].Status != store.DeploymentApplied {
		t.Fatalf("deployments = %+v, %v; want one applied", list, err)
	}
}

// TestServeDrainsDeploymentOnStop: a stop signal during a deployment lets
// it finish and record applied, then serve returns.
func TestServeDrainsDeploymentOnStop(t *testing.T) {
	s := startDrainServe(t)
	status := s.deploy("")
	select {
	case <-s.restarting:
	case <-time.After(10 * time.Second):
		t.Fatalf("no restart: %s", s.out.String())
	}
	s.stop() // the stop signal, mid-restart
	time.Sleep(3 * shutdownGrace)
	select {
	case err := <-s.done:
		t.Fatalf("serve returned during the deployment: %v", err)
	default:
	}
	close(s.release)
	if code := <-status; code != http.StatusCreated {
		t.Fatalf("deployment answered %d: %s", code, s.out.String())
	}
	if err := <-s.done; err != nil {
		t.Fatalf("serve: %v", err)
	}
	if !strings.Contains(s.out.String(), "a deployment is running") {
		t.Errorf("no WARN while waiting: %s", s.out.String())
	}
	s.wantApplied(t)
}

// TestServeDrainsBackgroundDeploymentOnStop: a deployment answered 202 has
// no request in flight; a stop still waits for it to record applied.
func TestServeDrainsBackgroundDeploymentOnStop(t *testing.T) {
	s := startDrainServe(t)
	if code := <-s.deploy("respond-async"); code != http.StatusAccepted {
		t.Fatalf("deployment answered %d: %s", code, s.out.String())
	}
	s.stop() // the stop signal, right after the 202
	go func() {
		<-s.restarting
		time.Sleep(time.Second)
		close(s.release) // the helper answers
	}()
	select {
	case err := <-s.done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("serve did not return: %s", s.out.String())
	}
	s.wantApplied(t)
}

// TestServeRefusesSecondOnSameData: a second serve on a data directory
// in use exits with an error naming the lock file; render and token do
// not take the lock.
func TestServeRefusesSecondOnSameData(t *testing.T) {
	dir := t.TempDir()
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0"}, env, out, io.Discard) }()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), `"listening"`); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
	}
	second, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	err := run(second, []string{"serve", "-listen", "127.0.0.1:0"}, env, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "serve.lock")) {
		t.Errorf("second serve: %v, want a refusal naming serve.lock", err)
	}
	if err := run(context.Background(), []string{"token", "create"}, env, io.Discard, io.Discard); err != nil {
		t.Errorf("token create while serving: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
	// Released on exit: serve starts again.
	if log := serveLogDir(t, dir); !strings.Contains(log, `"listening"`) {
		t.Errorf("serve after the first stopped: %s", log)
	}
}

// blockingShutdown is a Shutdown that returns nil once release is closed,
// or ctx's error when ctx ends first.
func blockingShutdown(release chan struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// TestDrainWaitsForDeploymentStartedAfterStop: a deployment request still
// before Pipeline.Deploy at the stop (Deploying false) that starts within
// the grace gets the whole budget too, not just the grace.
func TestDrainWaitsForDeploymentStartedAfterStop(t *testing.T) {
	var deploying atomic.Bool
	release := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		deploying.Store(true) // the deployment leaves its prepare step
		time.Sleep(500 * time.Millisecond)
		deploying.Store(false)
		close(release)
	}()
	out := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(out, nil))
	if err := drain(blockingShutdown(release), deploying.Load, 200*time.Millisecond, 5*time.Second, log); err != nil {
		t.Fatalf("drain: %v, want the deployment waited for", err)
	}
	if !strings.Contains(out.String(), "a deployment is running") {
		t.Errorf("no WARN while waiting: %s", out.String())
	}
}

// TestDrainBounds: without a deployment drain gives up after the grace;
// with one, after grace plus budget.
func TestDrainBounds(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	for _, tc := range []struct {
		name      string
		deploying bool
		min, max  time.Duration
	}{
		{"idle", false, 150 * time.Millisecond, 400 * time.Millisecond},
		{"deploying", true, 450 * time.Millisecond, 900 * time.Millisecond},
	} {
		start := time.Now()
		err := drain(blockingShutdown(make(chan struct{})), func() bool { return tc.deploying }, 150*time.Millisecond, 300*time.Millisecond, log)
		el := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) || el < tc.min || el > tc.max {
			t.Errorf("%s: drain = %v after %s, want deadline in [%s, %s]", tc.name, err, el, tc.min, tc.max)
		}
	}
}

// stoppedAtOnce is a Shutdown with no request in flight.
func stoppedAtOnce(context.Context) error { return nil }

// TestDrainWaitsForBackgroundDeployment: a deployment with no request in
// flight is waited for, with one WARN.
func TestDrainWaitsForBackgroundDeployment(t *testing.T) {
	out := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(out, nil))
	start := time.Now()
	deploying := func() bool { return time.Since(start) < 300*time.Millisecond }
	if err := drain(stoppedAtOnce, deploying, 100*time.Millisecond, 5*time.Second, log); err != nil {
		t.Fatalf("drain: %v, want the deployment waited for", err)
	}
	if el := time.Since(start); el < 300*time.Millisecond {
		t.Errorf("drain returned after %s, during the deployment", el)
	}
	if n := strings.Count(out.String(), "a deployment is running"); n != 1 {
		t.Errorf("%d WARNs while waiting, want 1: %s", n, out.String())
	}
}

// TestDrainBackgroundBounds: a background deployment that never ends is
// given up after grace plus budget; shutdown's own error wins, after the
// same wait.
func TestDrainBackgroundBounds(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	broken := errors.New("broken listener")
	for _, tc := range []struct {
		name       string
		shut, want error
		text       string
	}{
		{"shutdown nil", nil, context.DeadlineExceeded, "stop: a deployment is still running after 450ms: context deadline exceeded"},
		{"shutdown error", broken, broken, "broken listener"},
	} {
		start := time.Now()
		err := drain(func(context.Context) error { return tc.shut }, func() bool { return true }, 150*time.Millisecond, 300*time.Millisecond, log)
		el := time.Since(start)
		if !errors.Is(err, tc.want) || err.Error() != tc.text || el < 450*time.Millisecond || el > 900*time.Millisecond {
			t.Errorf("%s: drain = %v after %s, want %q in [450ms, 900ms]", tc.name, err, el, tc.text)
		}
	}
}

// TestDrainIdleReturnsAtOnce: without a deployment drain returns as soon as
// shutdown does, not at the next poll.
func TestDrainIdleReturnsAtOnce(t *testing.T) {
	defer func(d time.Duration) { drainPoll = d }(drainPoll)
	drainPoll = 2 * time.Second
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	start := time.Now()
	err := drain(stoppedAtOnce, func() bool { return false }, 5*time.Second, 5*time.Second, log)
	if el := time.Since(start); err != nil || el > time.Second {
		t.Errorf("drain = %v after %s, want nil at once", err, el)
	}
}

// TestStopOperationsWaitsForDeployment: a change set may begin its deployment
// after drain, until the operations have stopped; it is waited for.
func TestStopOperationsWaitsForDeployment(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	var deploying atomic.Bool
	broken := errors.New("not stopped cleanly")
	var ended atomic.Bool
	stop := func() error {
		deploying.Store(true)
		time.AfterFunc(300*time.Millisecond, func() { ended.Store(true); deploying.Store(false) })
		return broken
	}
	if err := stopOperations(stop, deploying.Load, 5*time.Second, log); !errors.Is(err, broken) {
		t.Errorf("stopOperations = %v, want the stop's error", err)
	}
	if !ended.Load() {
		t.Error("returned during the deployment")
	}
}

// fakeAudit is an auditRunner that records when its context ends.
type fakeAudit struct {
	ctx      context.Context
	returned atomic.Bool
}

func (f *fakeAudit) RunAudit(ctx context.Context) {
	f.ctx = ctx
	<-ctx.Done()
	f.returned.Store(true)
}

// TestAuditOutlivesSignal: the audit loop does not end with the signal
// context (startAudit takes none), so the 401s of a drain are still
// counted and flushed; only the returned stop ends it, and waits for its
// final flush.
func TestAuditOutlivesSignal(t *testing.T) {
	f := &fakeAudit{}
	stop := startAudit(f)
	time.Sleep(50 * time.Millisecond)
	if f.ctx == nil || f.ctx.Err() != nil {
		t.Fatal("the audit context ended before stop")
	}
	stop()
	if !f.returned.Load() || f.ctx.Err() == nil {
		t.Error("stop did not end the audit and wait for it")
	}
}

func TestTokenCreateScope(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	env := func(string) string { return "" }
	var out, errOut bytes.Buffer
	if err := run(ctx, []string{"token", "create", "-data", dir, "-scope", "leases"}, env, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	tok := strings.TrimSpace(out.String())
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	id, ok, err := st.TokenCheck(ctx, tok)
	if err != nil || !ok {
		t.Fatalf("check %v %v", ok, err)
	}
	if sc, _ := st.TokenScope(ctx, id); sc != "leases" {
		t.Fatalf("scope %q", sc)
	}
	st.Close()
	out.Reset()
	if err := run(ctx, []string{"token", "list", "-data", dir}, env, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if f := strings.Fields(out.String()); len(f) != 3 || f[2] != "leases" || strings.Contains(out.String(), tok) {
		t.Fatalf("list %q", out.String())
	}
	out.Reset()
	if err := run(ctx, []string{"token", "create", "-data", dir}, env, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	_ = run(ctx, []string{"token", "list", "-data", dir}, env, &out, &errOut)
	if !strings.Contains(out.String(), " full\n") {
		t.Fatalf("list %q", out.String())
	}
}

func TestTokenCreateScopeRefused(t *testing.T) {
	dir := t.TempDir()
	env := func(string) string { return "" }
	for _, a := range [][]string{{"-scope", "admin"}, {"-scope=admin"}, {"-scope"}} {
		var out bytes.Buffer
		err := run(context.Background(), append([]string{"token", "create", "-data", dir}, a...), env, &out, io.Discard)
		if err == nil || err.Error() != `-scope must be "leases"` || out.Len() != 0 {
			t.Fatalf("%v: %v %q", a, err, out.String())
		}
	}
}

// TestNoEventsSocketWarns: without MOORING_HELPER_EVENTS_SOCKET serve warns
// once that the gate stays closed.
func TestNoEventsSocketWarns(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return ""
	}
	go func() {
		done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0"}, env, out, io.Discard)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), `"listening"`) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
	n := 0
	for l := range strings.SplitSeq(out.String(), "\n") {
		if strings.Contains(l, "MOORING_HELPER_EVENTS_SOCKET") && strings.Contains(l, `"WARN"`) &&
			strings.Contains(l, "events-unavailable") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d events-socket warnings, want 1: %s", n, out.String())
	}
}

// statusHelper answers helper status requests on a Unix socket: dhcpd
// running, ready and started after any deployment.
func statusHelper(t *testing.T) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				bufio.NewReader(c).ReadBytes('\n')
				b, _ := json.Marshal(helperproto.Response{OK: true, Status: &helperproto.TargetStatus{Running: true, Ready: true,
					StartedAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}})
				c.Write(append(b, '\n'))
			}()
		}
	}()
	return sock
}

// TestGateFollowsRestart: through the real wiring, a restart closes the
// gate with its own reason and its end opens it again.
func TestGateFollowsRestart(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := api.Config{HelperSocket: statusHelper(t), HelperEventsSocket: filepath.Join(t.TempDir(), "e.sock")}
	pipe := &draft.Pipeline{Store: st, Log: log}
	hub := events.NewHub()
	handler := api.NewServer(cfg, st, pipe, log)
	handler.SetHub(hub)
	bg := &bgTasks{}
	t.Cleanup(bg.stop)
	g, _ := wireEvents(ctx, cfg, st, pipe, hub, handler, log, bg)
	g.Connected(ctx, time.Now())
	if s := g.State(); !s.Open {
		t.Fatalf("before the restart: %+v", s)
	}
	started, release := make(chan struct{}, 1), make(chan struct{})
	run, err := pipe.BeginRestart(ctx, &deploy.Deployer{Helper: &deploytest.Helper{RestartStarted: started, RestartRelease: release}})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if s := g.State(); s.Open || s.Reason != dhcpgate.Restarting {
		t.Errorf("during the restart: %+v", s)
	}
	// dhcpd logs its start before the restart ends: the re-check keeps the reason.
	g.Event(ctx, dhcpevent.Event{Type: dhcpevent.Started, Time: time.Now()})
	if s := g.State(); s.Open || s.Reason != dhcpgate.Restarting {
		t.Errorf("after dhcpd-started, still restarting: %+v", s)
	}
	close(release)
	if _, err := run.WaitRestart(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !g.State().Open; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after the restart: %+v", g.State())
		}
	}
}

// TestBgTasksStopWaits: stop waits for a running task and refuses new ones.
func TestBgTasksStopWaits(t *testing.T) {
	var b bgTasks
	release := make(chan struct{})
	var finished atomic.Bool
	b.run(func() { <-release; finished.Store(true) })
	stopped := make(chan struct{})
	go func() { b.stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("stop returned while a task ran")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-stopped
	if !finished.Load() {
		t.Error("task did not finish before stop returned")
	}
	ran := false
	b.run(func() { ran = true })
	b.stop()
	if ran {
		t.Error("task started after stop")
	}
}

// TestServeStopsWhenDurableStartFails: a failing durable start ends serve,
// with its message, before it listens.
func TestServeStopsWhenDurableStartFails(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	// DBOS's table name, taken by a table it cannot use.
	_, err = st.DB().Exec("CREATE TABLE workflow_status (other TEXT)")
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out := &syncBuffer{}
	err = run(ctx, []string{"serve", "-listen", "127.0.0.1:0", "-data", dir}, func(string) string { return "" }, out, io.Discard)
	if err == nil || !strings.HasPrefix(err.Error(), "durable operations: ") {
		t.Errorf("err %v", err)
	}
	if strings.Contains(out.String(), `"listening"`) {
		t.Errorf("it listened: %s", out.String())
	}
}

// TestServeBatchIsDurable: a served instance saves a batch as a DBOS
// workflow with the operation's id.
func TestServeBatchIsDurable(t *testing.T) {
	dir, _, tok := renderSetup(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0", "-data", dir}, func(string) string { return "" }, out, io.Discard)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()
	var line struct{ Addr string }
	deadline := time.Now().Add(10 * time.Second)
	for line.Addr == "" {
		if time.Now().After(deadline) {
			t.Fatalf("no listen line: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
		for l := range strings.SplitSeq(out.String(), "\n") {
			if strings.Contains(l, `"listening"`) {
				if err := json.Unmarshal([]byte(l), &line); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	call := func(method, path, body, ifMatch string) *http.Response {
		req, err := http.NewRequestWithContext(t.Context(), method, "https://"+line.Addr+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	tag := call("GET", "/api/v1/global", "", "").Header.Get("ETag")
	resp := call("POST", "/api/v1/draft/batch",
		`{"operations":[{"method":"PUT","path":"/v1/global/options/domain-name","body":{"value":"\"b.example\""}}]}`, tag)
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("batch: %d %s", resp.StatusCode, b)
	}
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var workflows, matching int
	if err := st.DB().QueryRow(`SELECT count(*), count(o.id) FROM workflow_status w
		LEFT JOIN operations o ON o.id = w.workflow_uuid`).Scan(&workflows, &matching); err != nil {
		t.Fatal(err)
	}
	if workflows != 1 || matching != 1 {
		t.Errorf("%d workflows, %d with an operation's id", workflows, matching)
	}
}
