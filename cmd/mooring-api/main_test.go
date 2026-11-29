package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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
	resp, err := client.Get("https://" + line.Addr + "/v1/health")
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
		if f := strings.Fields(lines[i]); len(f) != 2 || f[0] != tk.ID {
			t.Errorf("line %d = %q, want ID and time", i, lines[i])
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
		if strings.Contains(l, "live file") && strings.Contains(l, `"WARN"`) {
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
