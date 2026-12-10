package helperproto

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

// MaxDDNSLines caps the lines one OpDDNSLog returns.
const MaxDDNSLines = 200

// DDNSScanCap is the longest one OpDDNSLog scans the log.
const DDNSScanCap = 10 * time.Second

// DDNSWindow is how far back an OpDDNSLog's since may reach.
const DDNSWindow = 7 * 24 * time.Hour

// maxDDNSLine caps one returned line's length, so MaxDDNSLines lines stay
// under the 1 MiB answer even fully escaped; a longer line is cut and
// ends in cutMarker.
const maxDDNSLine = 512

const cutMarker = "...[cut]"

// ddnsFailure matches the DDNS failure messages of dhcpd 4.4.3-P1, the
// build ns10 runs. Sources: the log_error/log_info format strings of
// server/ddns.c ("Unable to add forward map from %.*s to %s: %s", "Unable
// to add reverse map from %.*s to %.*s: %s", "Forward map from %.*s to %s
// FAILED: %s", "Can't remove reverse map on %.*s: %s", "DDNS: bad zone
// information, repudiating zone %s", "DDNS: Failed to retry after zone
// failure", "Failed to properly update internal lease structure with
// DDNS", "%s(%d): ddns_update_lease_ptr failed. ...", "%s(%d): Failed to
// update internal lease structure ... DDNS ...", "%s(%d): Failed to update
// lease database with DDNS info ...", "ddns_update: ...",
// "ddns_modify_fwd: Invalid state: %d", "Unable to perform DDNS update,
// address family not supported") and common/dns.c ("find_zone_start:
// ...", "find_zone_ns: ...", "dns_client_setservers failed: %d.", "Unable
// to set resolver from resolv.conf; startup continuing but DDNS support
// may be affected: result %d"). Each was verified with strings(1) on
// /usr/sbin/dhcpd of dhcpdtest.Image (isc-dhcpd-4.4.3-P1) on 2026-11-30.
// The DNS result (timed out, REFUSED, NOTAUTH, NOTZONE, SERVFAIL, tsig
// verify failure, BADKEY, ...) is the trailing %s of those lines, so it is
// not matched on its own: a bare "timed out" also ends failover lines.
// The successes ("Added new forward map", "Removed reverse map", ...) do
// not match.
var ddnsFailure = regexp.MustCompile(`Unable to add (?:forward|reverse) map from |` +
	`Forward map from .* FAILED: |` +
	`Can't remove reverse map on |` +
	`DDNS: (?:bad zone information|Failed to retry)|` +
	`Failed to properly update internal lease structure with DDNS|` +
	`\bddns_update_lease_ptr failed|` +
	`Failed to update (?:internal lease structure|lease database)|` +
	`\bddns_(?:update|modify_fwd): |` +
	`\bfind_zone_(?:start|ns): |` +
	`Unable to perform DDNS update|` +
	`DDNS support may be affected|` +
	`\bdns_client_setservers failed`)

// validDDNSSince reports why since is not an acceptable OpDDNSLog since
// at now, or "".
func validDDNSSince(since string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return "ddns-log since must be an RFC 3339 time"
	}
	if t.After(now) {
		return "ddns-log since is in the future"
	}
	if t.Before(now.Add(-DDNSWindow)) {
		return "ddns-log since must be within the last 7 days"
	}
	return ""
}

// handleDDNSLog runs a validated OpDDNSLog. It never queues: when another
// request holds the lock it is refused at once as busy, so a read never
// delays a deployment's test, restart or wait. Its scan is bounded by
// ddnsCap (DDNSScanCap), whatever the caller's deadline.
func (s *Server) handleDDNSLog(start time.Time, req Request) Response {
	if !s.tryAcquire() {
		return s.logged(OpDDNSLog, start, refuse("helper busy: another request runs; ddns-log does not wait"))
	}
	defer s.release()
	if s.stopping.Load() {
		return s.logged(OpDDNSLog, start, refuse("helper stopping"))
	}
	limit := s.ddnsCap
	if limit <= 0 {
		limit = DDNSScanCap
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	since, _ := time.Parse(time.RFC3339Nano, req.Since)
	resp := s.ddnsLog(ctx, since)
	resp.Output = Mask(resp.Output)
	resp.Lines = maskLines(resp.Lines)
	return s.logged(OpDDNSLog, start, resp)
}

// ddnsLog reads the target's log since since and keeps the newest
// MaxDDNSLines lines that match ddnsFailure (a ring, in time order),
// masked and cut, and the count of all matches; nothing else of the log
// leaves the helper. A scan that ctx ends after streaming began returns
// what it found so far, Truncated; one whose request failed first fails.
func (s *Server) ddnsLog(ctx context.Context, since time.Time) Response {
	ring := make([]LogLine, 0, MaxDDNSLines)
	total := 0
	err := s.Docker.LogLines(ctx, s.Target, since, func(l string) bool {
		stamp, text := SplitStamp(l)
		if !ddnsFailure.MatchString(text) {
			return true
		}
		ll := LogLine{Time: stamp, Line: cutLine(Mask(text))}
		if len(ring) < MaxDDNSLines {
			ring = append(ring, ll)
		} else {
			ring[total%MaxDDNSLines] = ll
		}
		total++
		return true
	})
	cut := false
	if err != nil {
		// A request that failed or timed out before streaming began is a
		// failure; only a cap hit after streaming began is partial.
		if ctx.Err() == nil || errors.Is(err, ErrLogRequest) {
			return failed(err)
		}
		cut = true
	}
	lines := ring
	if total > MaxDDNSLines { // oldest kept line is at total%MaxDDNSLines
		k := total % MaxDDNSLines
		lines = append(append(make([]LogLine, 0, MaxDDNSLines), ring[k:]...), ring[:k]...)
	}
	return Response{OK: true, Lines: lines, Total: total, Truncated: cut}
}

// SplitStamp splits Docker's timestamp (timestamps=1) off a log line.
func SplitStamp(l string) (stamp, text string) {
	l = strings.TrimRight(l, "\r\n")
	if t, rest, ok := strings.Cut(l, " "); ok {
		if _, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return t, rest
		}
	}
	return "", l
}

// cutLine cuts l to maxDDNSLine bytes on a rune boundary.
func cutLine(l string) string {
	if len(l) <= maxDDNSLine {
		return l
	}
	n := maxDDNSLine
	for n > 0 && l[n]&0xC0 == 0x80 {
		n--
	}
	return l[:n] + cutMarker
}

// IsDDNSFailure reports whether the dhcpd log message s is one of the DDNS
// failure messages ddnsFailure matches.
func IsDDNSFailure(s string) bool { return ddnsFailure.MatchString(s) }

// CutLine cuts l to the DDNS line limit (512 bytes) on a rune boundary,
// ending a cut line in "...[cut]".
func CutLine(l string) string { return cutLine(l) }
