package leasewatch

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oraclepython/mooring/internal/leases"
)

func pinOf(srv *httptest.Server) string {
	sum := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

func TestPusherRightPin(t *testing.T) {
	var gotAuth, gotCT, gotMethod, gotPath string
	var body leases.Snapshot
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCT, gotMethod, gotPath = r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Method, r.URL.Path
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{"sync":{},"counts":{"added":3,"kept":2,"ended":1,"pruned":4}}`))
	}))
	defer srv.Close()
	p, err := NewPusher(srv.URL, pinOf(srv), "tok123")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p(context.Background(), leases.Snapshot{AuthoringByteOrder: "little-endian", Notes: []string{"safety-net"}})
	if err != nil {
		t.Fatal(err)
	}
	if res != (PushResult{Added: 3, Kept: 2, Ended: 1, Pruned: 4}) {
		t.Fatalf("res %+v", res)
	}
	if gotAuth != "Bearer tok123" || gotMethod != "PUT" || gotPath != "/api/v1/leases" || !strings.HasPrefix(gotCT, "application/json") || body.AuthoringByteOrder != "little-endian" {
		t.Fatalf("%q %q %q %q %+v", gotAuth, gotMethod, gotPath, gotCT, body)
	}
}

func TestPusherWrongPin(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	wrong := base64.StdEncoding.EncodeToString(make([]byte, 32))
	p, err := NewPusher(srv.URL, wrong, "tok123")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p(context.Background(), leases.Snapshot{})
	if err == nil || hits.Load() != 0 {
		t.Fatalf("err %v hits %d", err, hits.Load())
	}
	if !strings.Contains(err.Error(), wrong[:8]) || !strings.Contains(err.Error(), pinOf(srv)[:8]) || strings.Contains(err.Error(), "tok123") {
		t.Fatalf("error %q", err)
	}
}

func TestPusherStale409(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(409)
		w.Write([]byte(`{"type":"about:blank","title":"Conflict","status":409,"errors":[{"path":"body","code":"stale_snapshot","message":"a newer snapshot"}]}`))
	}))
	defer srv.Close()
	p, _ := NewPusher(srv.URL, pinOf(srv), "t")
	_, err := p(context.Background(), leases.Snapshot{})
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err %v", err)
	}
}

func TestPusherOtherProblem(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		w.Write([]byte(`{"status":403,"errors":[{"code":"scope_denied"}]}`))
	}))
	defer srv.Close()
	p, _ := NewPusher(srv.URL, pinOf(srv), "t")
	_, err := p(context.Background(), leases.Snapshot{})
	if err == nil || errors.Is(err, ErrStale) || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "scope_denied") {
		t.Fatalf("err %v", err)
	}
}

func TestPusherEmptyPinRefused(t *testing.T) {
	if _, err := NewPusher("https://x", "", "t"); err == nil {
		t.Fatal("empty pin accepted")
	}
}

func TestPusherSettings(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"sync":{},"counts":{"added":1},"settings":{"debounce_ms":700,"safety_net_seconds":90}}`))
	}))
	defer srv.Close()
	p, err := NewPusher(srv.URL, pinOf(srv), "tok")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p(context.Background(), leases.Snapshot{})
	if err != nil || res.Settings == nil || *res.Settings != (PushSettings{DebounceMs: 700, SafetyNetSeconds: 90}) {
		t.Fatalf("%+v %v", res, err)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "settings") {
		t.Fatalf("settings in JSON: %s", b)
	}
}
