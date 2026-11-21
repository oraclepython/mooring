package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureCertGeneratesAndReuses(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	cert, fp, err := EnsureCert(dir, []string{"api.example", "192.0.2.7"})
	if err != nil {
		t.Fatal(err)
	}
	leaf := cert.Leaf
	if leaf == nil {
		t.Fatal("no leaf")
	}
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Fatalf("key %T, want ECDSA P-256", leaf.PublicKey)
	}
	if d := leaf.NotAfter.Sub(leaf.NotBefore); d != 825*24*time.Hour {
		t.Errorf("validity %v, want 825 days", d)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "api.example" || len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "192.0.2.7" {
		t.Errorf("SANs %v %v", leaf.DNSNames, leaf.IPAddresses)
	}
	sum := sha256.Sum256(leaf.Raw)
	if fp != hex.EncodeToString(sum[:]) {
		t.Errorf("fingerprint %q is not the SHA-256 of the certificate", fp)
	}
	fi, err := os.Stat(filepath.Join(dir, keyFile))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode %v, want 0600", fi.Mode().Perm())
	}
	// A second start reuses the certificate, even with other host names.
	_, fp2, err := EnsureCert(dir, []string{"other.example"})
	if err != nil {
		t.Fatal(err)
	}
	if fp2 != fp {
		t.Errorf("fingerprint changed on second start: %s -> %s", fp, fp2)
	}
}

func TestEnsureCertRefusesHalfPair(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := EnsureCert(dir, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, certFile)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := EnsureCert(dir, nil); err == nil {
		t.Fatal("key without certificate was silently replaced")
	}
}

func TestEnsureCertDefaultHost(t *testing.T) {
	cert, _, err := EnsureCert(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cert.Leaf.DNSNames) != 1 || cert.Leaf.DNSNames[0] != "localhost" {
		t.Errorf("default SANs %v", cert.Leaf.DNSNames)
	}
}

func TestCheckCertWarns(t *testing.T) {
	dir := t.TempDir()
	cert, _, err := EnsureCert(dir, []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	if w := CheckCert(dir, cert, []string{"a.example"}, time.Now()); len(w) != 0 {
		t.Errorf("clean cert warned: %v", w)
	}
	if err := os.Chmod(filepath.Join(dir, keyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	w := CheckCert(dir, cert, []string{"b.example"}, cert.Leaf.NotAfter.Add(-24*time.Hour))
	if len(w) != 3 {
		t.Errorf("want SAN, expiry and mode warnings, got %v", w)
	}
	fi, _ := os.Stat(filepath.Join(dir, keyFile))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode not fixed: %v", fi.Mode().Perm())
	}
	if w := CheckCert(dir, cert, nil, cert.Leaf.NotAfter.Add(time.Hour)); len(w) != 1 || !strings.Contains(w[0], "expired") {
		t.Errorf("expired: %v", w)
	}
}
