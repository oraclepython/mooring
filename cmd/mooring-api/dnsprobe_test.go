package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsclient/dnstest"
	"github.com/oraclepython/mooring/internal/store"
)

const probeSecret = "cHJvYmUtc2VjcmV0LXByb2JlLXNlY3JldA=="

const probeConf = "ddns-update-style standard;\nkey probe-key { algorithm hmac-sha256; secret \"" + probeSecret + "\"; }\n" +
	"zone a.example. { primary 127.0.0.1; key probe-key; }\nzone b.example. { primary 127.0.0.1; key probe-key; }\n"

// probeSetup imports conf into a fresh data dir and starts a fake holding both zones.
func probeSetup(t *testing.T, conf string) (dir string, srv *dnstest.Server) {
	t.Helper()
	dir = t.TempDir()
	m, _, err := model.FromFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Import(context.Background(), store.Revision{Model: b, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(sum[:]), Summary: "import"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	srv = dnstest.Start(t, "probe-key", probeSecret, "a.example.", "b.example.")
	srv.Add(dnsclient.Record{Name: "h1.a.example.", Type: "A", Value: "192.0.2.1"})
	srv.Add(dnsclient.Record{Name: "h2.a.example.", Type: "A", Value: "192.0.2.2"})
	srv.AddRR("h1.a.example. 300 IN TXT \"x\"")
	return dir, srv
}

func probe(dir string, port string) (string, error) {
	var out bytes.Buffer
	env := func(k string) string {
		switch k {
		case "MOORING_DATA":
			return dir
		case "MOORING_DNS_PORT":
			return port
		}
		return ""
	}
	err := run(context.Background(), []string{"dns-probe"}, env, &out, &out)
	return out.String(), err
}

func TestDNSProbe(t *testing.T) {
	dir, srv := probeSetup(t, probeConf)
	srv.RefuseTransfer("b.example.")
	out, err := probe(dir, strconv.Itoa(srv.Port))
	if err == nil || err.Error() != "dns-probe: 1 of 2 zones failed" {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out, "zone a.example. server 127.0.0.1: ok, 2 A, 0 PTR\n") {
		t.Fatalf("no ok line: %q", out)
	}
	if !strings.Contains(out, "zone b.example. server 127.0.0.1: dns: zone transfer refused") || !strings.Contains(out, "REFUSED") {
		t.Fatalf("no refused line: %q", out)
	}
	if strings.Contains(out, "h1.a.example") || strings.Contains(out, "192.0.2.") {
		t.Fatalf("record printed: %q", out)
	}
}

func TestDNSProbeAllOK(t *testing.T) {
	dir, srv := probeSetup(t, probeConf)
	srv.Add(dnsclient.Record{Name: "1.2.b.example.", Type: "PTR", Value: "h1.a.example."})
	out, err := probe(dir, strconv.Itoa(srv.Port))
	if err != nil || !strings.Contains(out, "zone b.example. server 127.0.0.1: ok, 0 A, 1 PTR\n") {
		t.Fatalf("%v %q", err, out)
	}
}

func TestDNSProbeNoSecret(t *testing.T) {
	dir, srv := probeSetup(t, probeConf)
	srv.RefuseTransfer("a.example.")
	out, err := probe(dir, strconv.Itoa(srv.Port))
	if err == nil || strings.Contains(out+err.Error(), probeSecret) {
		t.Fatalf("%v %q", err, out)
	}
}

func TestDNSProbeBadKey(t *testing.T) {
	dir, srv := probeSetup(t, "key nokey { algorithm hmac-sha256; }\n"+strings.Replace(probeConf, "key probe-key; }\nzone b", "key nokey; }\nzone b", 1))
	out, err := probe(dir, strconv.Itoa(srv.Port))
	if err == nil || !strings.Contains(out, `zone a.example. server 127.0.0.1: key "nokey" has no secret`) {
		t.Fatalf("%v %q", err, out)
	}
}

func TestDNSProbeNoZones(t *testing.T) {
	dir, srv := probeSetup(t, "ddns-update-style standard;\n")
	out, err := probe(dir, strconv.Itoa(srv.Port))
	if err != nil || out != "no zone blocks in the applied config\n" {
		t.Fatalf("%v %q", err, out)
	}
}

func TestDNSProbeBadPort(t *testing.T) {
	dir, _ := probeSetup(t, probeConf)
	for _, p := range []string{"0", "65536", "x"} {
		if _, err := probe(dir, p); err == nil || err.Error() != fmt.Sprintf("MOORING_DNS_PORT must be a whole number from 1 to 65535, got %q", p) {
			t.Errorf("port %q: %v", p, err)
		}
	}
}

func TestDNSProbeUsesApplied(t *testing.T) {
	dir, srv := probeSetup(t, probeConf)
	ctx := context.Background()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.Draft(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := model.FromFile(strings.Replace(probeConf, "zone b.example. { primary 127.0.0.1; key probe-key; }\n", "", 1))
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	if _, err := st.Commit(ctx, d.HeadID, store.Revision{Model: b, ModelVersion: model.ModelVersion, RenderedSHA256: hex.EncodeToString(sum[:])},
		store.Change{Method: "PATCH", Path: "/v1/zones", Summary: "test"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	got, err := probe(dir, strconv.Itoa(srv.Port))
	if err != nil || !strings.Contains(got, "zone b.example. server 127.0.0.1: ok") {
		t.Fatalf("%v %q", err, got)
	}
}
