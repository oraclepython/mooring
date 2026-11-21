package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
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
	for _, args := range [][]string{nil, {"bogus"}, {"token"}, {"token", "list"}} {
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
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
}
