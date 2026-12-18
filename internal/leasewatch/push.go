package leasewatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/leases"
)

// ErrStale is what a push answered 409 stale_snapshot matches: a newer
// snapshot is already applied, so the push counts as done.
var ErrStale = errors.New("stale snapshot")

// PushError is a non-2xx answer of the API.
type PushError struct {
	Status int
	Code   string // the problem's first error code, "" if none
}

func (e *PushError) Error() string {
	return fmt.Sprintf("PUT /api/v1/leases: status %d, code %q", e.Status, e.Code)
}

// Is makes a 409 stale_snapshot match ErrStale.
func (e *PushError) Is(target error) bool {
	return target == ErrStale && e.Status == http.StatusConflict && e.Code == "stale_snapshot"
}

// NewPusher returns the function that PUTs a snapshot to baseURL. The API's
// certificate is not chained to a CA: its leaf's SubjectPublicKeyInfo
// SHA-256 (base64, as curl's --pinnedpubkey sha256//...) must equal pin.
func NewPusher(baseURL, pin, token string) (func(context.Context, leases.Snapshot) (PushResult, error), error) {
	if pin == "" {
		return nil, errors.New("leases push: the API certificate pin is empty")
	}
	if token == "" {
		return nil, errors.New("leases push: the API token is empty")
	}
	cl := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by the pin check below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no server certificate")
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
			got := base64.StdEncoding.EncodeToString(sum[:])
			if subtle.ConstantTimeCompare([]byte(got), []byte(pin)) != 1 {
				return fmt.Errorf("API certificate pin mismatch: got %.8s, want %.8s (first 8 characters)", got, pin)
			}
			return nil
		},
	}}}
	base := strings.TrimRight(baseURL, "/")
	url := base + "/api/v1/leases"
	if strings.HasSuffix(base, "/api") {
		url = base + "/v1/leases"
	}
	return func(ctx context.Context, s leases.Snapshot) (PushResult, error) {
		body, err := json.Marshal(s)
		if err != nil {
			return PushResult{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
		if err != nil {
			return PushResult{}, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := cl.Do(req)
		if err != nil {
			return PushResult{}, fmt.Errorf("PUT /api/v1/leases: %w", err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			var p struct {
				Errors []struct {
					Code string `json:"code"`
				} `json:"errors"`
			}
			_ = json.Unmarshal(b, &p)
			pe := &PushError{Status: resp.StatusCode}
			if len(p.Errors) > 0 {
				pe.Code = p.Errors[0].Code
			}
			return PushResult{}, pe
		}
		var ans struct {
			Counts struct {
				Added  int `json:"added"`
				Kept   int `json:"kept"`
				Ended  int `json:"ended"`
				Pruned int `json:"pruned"`
			} `json:"counts"`
			Settings *PushSettings `json:"settings"`
		}
		if err := json.Unmarshal(b, &ans); err != nil {
			return PushResult{}, fmt.Errorf("PUT /api/v1/leases: unreadable answer: %w", err)
		}
		c := ans.Counts
		return PushResult{Added: c.Added, Kept: c.Kept, Ended: c.Ended, Pruned: c.Pruned, Settings: ans.Settings}, nil
	}, nil
}
