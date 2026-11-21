package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// The certificate and key files in the data directory.
const (
	certFile = "tls.crt"
	keyFile  = "tls.key"
)

// certValidity is the self-signed certificate's lifetime.
const certValidity = 825 * 24 * time.Hour

// EnsureCert returns the server certificate kept in dir and its fingerprint:
// the lowercase hex SHA-256 of the certificate's DER encoding, which clients
// pin. On first start it generates a self-signed ECDSA P-256 certificate
// valid for 825 days with hosts (DNS names or IP addresses; "localhost" if
// none) as subject alternative names, writing the key with mode 0600. Later
// starts reuse the stored pair, whatever hosts says, so the fingerprint stays
// stable. A key without a certificate or the reverse is an error, never
// silently replaced.
func EnsureCert(dir string, hosts []string) (tls.Certificate, string, error) {
	certPath, keyPath := filepath.Join(dir, certFile), filepath.Join(dir, keyFile)
	haveCert, err := exists(certPath)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	haveKey, err := exists(keyPath)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	switch {
	case haveCert && haveKey:
	case haveCert || haveKey:
		return tls.Certificate{}, "", fmt.Errorf("tls: only one of %s and %s exists in %s; remove both to generate a new certificate", certFile, keyFile, dir)
	default:
		if err := generateCert(dir, certPath, keyPath, hosts); err != nil {
			return tls.Certificate{}, "", err
		}
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("tls: %w", err)
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return cert, hex.EncodeToString(sum[:]), nil
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func generateCert(dir, certPath, keyPath string, hosts []string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	notBefore := time.Now().Add(-time.Hour).Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "mooring-api"},
		NotBefore:             notBefore,
		NotAfter:              notBefore.Add(certValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if len(hosts) == 0 {
		hosts = []string{"localhost"}
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	// The key is written first: a crash between the two leaves a half pair,
	// which EnsureCert reports rather than replaces.
	if err := writeAtomic(dir, keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})); err != nil {
		return err
	}
	return writeAtomic(dir, certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// writeAtomic writes data to path with mode 0600 through a temporary file
// in dir and a rename.
func writeAtomic(dir, path string, data []byte) error {
	f, err := os.CreateTemp(dir, ".tls-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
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

// expiryWarning is how close to expiry CheckCert starts warning.
const expiryWarning = 30 * 24 * time.Hour

// CheckCert returns warnings, never errors, about the certificate pair kept
// in dir at time now: its subject alternative names differ from hosts
// (skipped when hosts is empty), it has expired or expires within 30 days,
// or the key file's mode is looser than 0600, which CheckCert then tightens.
// The caller logs them; none blocks the start, since changing the
// certificate changes the fingerprint clients pin.
func CheckCert(dir string, cert tls.Certificate, hosts []string, now time.Time) []string {
	var warns []string
	leaf := cert.Leaf
	if leaf == nil {
		var err error
		if leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return []string{"certificate cannot be parsed"}
		}
	}
	if len(hosts) > 0 {
		want := map[string]bool{}
		for _, h := range hosts {
			want[h] = true
		}
		var have []string
		have = append(have, leaf.DNSNames...)
		for _, ip := range leaf.IPAddresses {
			have = append(have, ip.String())
		}
		same := len(have) == len(want)
		for _, h := range have {
			same = same && want[h]
		}
		if !same {
			warns = append(warns, fmt.Sprintf("certificate names %v differ from TLS hosts %v; remove %s and %s to regenerate (the fingerprint changes)", have, hosts, certFile, keyFile))
		}
	}
	switch {
	case !now.Before(leaf.NotAfter):
		warns = append(warns, "certificate expired at "+leaf.NotAfter.UTC().Format(time.RFC3339))
	case leaf.NotAfter.Sub(now) < expiryWarning:
		warns = append(warns, "certificate expires at "+leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	keyPath := filepath.Join(dir, keyFile)
	if fi, err := os.Stat(keyPath); err != nil {
		warns = append(warns, "key file cannot be checked")
	} else if fi.Mode().Perm()&^0o600 != 0 {
		msg := fmt.Sprintf("key file mode was %v, set to 0600", fi.Mode().Perm())
		if err := os.Chmod(keyPath, 0o600); err != nil {
			msg = fmt.Sprintf("key file mode is %v and could not be set to 0600", fi.Mode().Perm())
		}
		warns = append(warns, msg)
	}
	return warns
}
