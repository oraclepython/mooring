// Package dhcpevent turns dhcpd log messages into events: small records
// (type, time, IP, MAC, name, masked log line) that Mooring's helper
// publishes so the API learns of leases, DDNS changes and dhcpd's health
// without polling.
//
// The message formats are those of dhcpd 4.4.3-P1, the build ns10 runs.
// They were verified with strings(1) on /usr/sbin/dhcpd of
// dhcpdtest.Image on 2026-12-10 and against the anonymised ns10 log in
// testdata. The log_info format strings (server/dhcp.c, server/ddns.c,
// server/confpars.c):
//
//	DHCPACK on <ip> to <mac> [(<name>)] via <iface>
//	DHCPACK to <ip> (<mac>) via <iface>                     (DHCPINFORM)
//	DHCPRELEASE of <ip> from <mac> [(<name>)] via <iface> ([not ]found)
//	DHCPDECLINE of <ip> from <mac> [(<name>)] via <iface>: <rest>
//	Abandoning IP address <ip>: <reason>
//	<prefix>: network <net>: no free leases
//	<prefix>: peer holds all free leases
//	Added new forward map from <name> to <ip>
//	Added reverse map from <ptr> to <name>
//	Removed forward map from <name> to <ip>
//	Removed reverse map on <ptr>
//	Configuration file errors encountered -- exiting
//
// where <prefix> is "DHCPDISCOVER from <mac> [(<name>)] via <iface>". The
// "peer holds all free leases" form carries no network name, unlike the
// task table's guess; both forms are accepted. DDNS failures are matched
// by helperproto.IsDDNSFailure.
package dhcpevent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// Event types.
const (
	DHCPAck      = "dhcpack"
	DHCPRelease  = "dhcprelease"
	Decline      = "decline"
	Abandoned    = "abandoned"
	NoFreeLeases = "no-free-leases"
	DDNSUpdate   = "ddns-update"
	DDNSFailure  = "ddns-failure"
	Started      = "dhcpd-started"
	ConfigError  = "dhcpd-config-error"
	Died         = "dhcpd-died"
	Gap          = "gap"
	StreamHung   = "stream-hung" // a stream had stopped delivering and was reopened
)

// Event sources.
const (
	SourceLog       = "log"
	SourceDocker    = "docker"
	SourcePublisher = "publisher"
)

// Event is one thing that happened at dhcpd.
type Event struct {
	Seq    uint64          `json:"seq,omitempty"`
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Time   time.Time       `json:"time"` // UTC
	Source string          `json:"source"`
	IP     string          `json:"ip,omitempty"`
	MAC    string          `json:"mac,omitempty"`
	Name   string          `json:"name,omitempty"` // client name in parens, or DNS name
	Line   string          `json:"line,omitempty"` // masked, cut to 512 bytes
	Detail json.RawMessage `json:"detail,omitempty"`
}

// ID returns "<t.UTC() RFC3339Nano>-<first 16 hex chars of sha256(raw)>".
func ID(t time.Time, raw string) string {
	h := sha256.Sum256([]byte(raw))
	return t.UTC().Format(time.RFC3339Nano) + "-" + hex.EncodeToString(h[:])[:16]
}

const (
	ipRE   = `(\d{1,3}(?:\.\d{1,3}){3})`
	macRE  = `([0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5})`
	nameRE = `(?: \((.*?)\))?`
)

var (
	reAck      = regexp.MustCompile(`^DHCPACK on ` + ipRE + ` to ` + macRE + nameRE + ` via \S+`)
	reInform   = regexp.MustCompile(`^DHCPACK to ` + ipRE + ` \(` + macRE + `\) via \S+`)
	reRelease  = regexp.MustCompile(`^DHCPRELEASE of ` + ipRE + ` from ` + macRE + nameRE + ` via \S+ \((?:not )?found\)`)
	reDecline  = regexp.MustCompile(`^DHCPDECLINE of ` + ipRE + ` from ` + macRE + nameRE + ` via \S+`)
	reAbandon  = regexp.MustCompile(`^Abandoning IP address ` + ipRE + `:`)
	reNoFree   = regexp.MustCompile(`^DHCPDISCOVER from ` + macRE + nameRE + ` via .*?(?:: network (.+?): no free leases|: (?:network (.+?): )?peer holds all free leases)`)
	reAddFwd   = regexp.MustCompile(`^Added new forward map from (\S+) to ` + ipRE + `$`)
	reAddRev   = regexp.MustCompile(`^Added reverse map from (\S+) to (\S+)$`)
	reRemFwd   = regexp.MustCompile(`^Removed forward map from (\S+) to ` + ipRE + `$`)
	reRemRev   = regexp.MustCompile(`^Removed reverse map on (\S+)$`)
	reFirstIP  = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	reArpaName = regexp.MustCompile(`(?i)\S*in-addr\.arpa\.?`)
	reFwdTo    = regexp.MustCompile(`^(?:Unable to add forward map|Forward map) from \S+ to ` + ipRE)
	// reFailStart anchors the failure text at the start of the message, after
	// the optional "<file>(<line>): " prefix dhcpd's log macros print.
	reFailPrefix = regexp.MustCompile(`^[\w./-]+\(\d+\): `)
	reFailStart  = regexp.MustCompile(`^(?:Unable to add (?:forward|reverse) map from |` +
		`Forward map from |Can't remove reverse map on |` +
		`DDNS: (?:bad zone information|Failed to retry)|` +
		`Failed to properly update internal lease structure with DDNS|` +
		`ddns_update_lease_ptr failed|` +
		`Failed to update (?:internal lease structure|lease database)|` +
		`ddns_(?:update|modify_fwd): |find_zone_(?:start|ns): |` +
		`Unable to perform DDNS update|` +
		`Unable to set resolver from resolv\.conf; |` +
		`dns_client_setservers failed)`)
	reClientVerb = regexp.MustCompile(`^(?:DHCP|BOOTREQUEST|BOOTREPLY|uid lease|reuse_lease)`)
	reClientName = regexp.MustCompile(`\(.*\) via `)
	rePTR        = regexp.MustCompile(`(?i)^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.in-addr\.arpa\.?$`)
	configErrs   = "Configuration file errors encountered"
)

func ptrToIP(ptr string) string {
	m := rePTR.FindStringSubmatch(ptr)
	if m == nil {
		return ""
	}
	return m[4] + "." + m[3] + "." + m[2] + "." + m[1]
}

func op(name string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"op": name})
	return b
}

// Parse turns one dhcpd log message (Docker's timestamp already split off,
// ts is that timestamp) into an event. marker is the start marker
// ("Server starting service." by default, configurable in the helper).
// ok is false for every line that is not an event.
func Parse(ts time.Time, msg, marker string) (Event, bool) {
	raw := msg
	msg = strings.TrimRight(msg, " \t\r\n")
	ev, ok := classify(msg, strings.TrimSpace(marker))
	if !ok {
		return Event{}, false
	}
	if ev.Name == unprintableName {
		ev.Name = ""
	}
	ev.Name = cutName(helperproto.Mask(ev.Name))
	ev.ID = ID(ts, raw)
	ev.Time = ts.UTC()
	ev.Source = SourceLog
	ev.MAC = strings.ToLower(ev.MAC)
	if ev.IP != "" {
		if a, err := netip.ParseAddr(ev.IP); err != nil || !a.Is4() {
			ev.IP = "" // not an IPv4 address (e.g. an octet > 255): keep the event, drop the IP (B-132)
		}
	}
	ev.Line = helperproto.CutLine(helperproto.Mask(msg))
	return ev, true
}

func classify(msg, marker string) (Event, bool) {
	if m := reAck.FindStringSubmatch(msg); m != nil {
		return Event{Type: DHCPAck, IP: m[1], MAC: m[2], Name: m[3]}, true
	}
	if m := reInform.FindStringSubmatch(msg); m != nil {
		return Event{Type: DHCPAck, IP: m[1], MAC: m[2]}, true
	}
	if m := reRelease.FindStringSubmatch(msg); m != nil {
		return Event{Type: DHCPRelease, IP: m[1], MAC: m[2], Name: m[3]}, true
	}
	if m := reDecline.FindStringSubmatch(msg); m != nil {
		return Event{Type: Decline, IP: m[1], MAC: m[2], Name: m[3]}, true
	}
	if m := reAbandon.FindStringSubmatch(msg); m != nil {
		return Event{Type: Abandoned, IP: m[1]}, true
	}
	if m := reNoFree.FindStringSubmatch(msg); m != nil {
		ev := Event{Type: NoFreeLeases, MAC: m[1], Name: m[2]}
		net := m[3]
		if net == "" {
			net = m[4]
		}
		if net != "" {
			ev.Detail, _ = json.Marshal(map[string]string{"network": net})
		}
		return ev, true
	}
	if m := reAddFwd.FindStringSubmatch(msg); m != nil {
		return Event{Type: DDNSUpdate, Name: m[1], IP: m[2], Detail: op("add-forward")}, true
	}
	if m := reAddRev.FindStringSubmatch(msg); m != nil {
		return Event{Type: DDNSUpdate, Name: m[2], IP: ptrToIP(m[1]), Detail: op("add-reverse")}, true
	}
	if m := reRemFwd.FindStringSubmatch(msg); m != nil {
		return Event{Type: DDNSUpdate, Name: m[1], IP: m[2], Detail: op("remove-forward")}, true
	}
	if m := reRemRev.FindStringSubmatch(msg); m != nil {
		return Event{Type: DDNSUpdate, IP: ptrToIP(m[1]), Detail: op("remove-reverse")}, true
	}
	if isFailure(msg) {
		return Event{Type: DDNSFailure, IP: failureIP(msg)}, true
	}
	if marker != "" && strings.TrimSpace(msg) == marker {
		return Event{Type: Started}, true
	}
	if strings.HasPrefix(msg, configErrs) {
		return Event{Type: ConfigError}, true
	}
	return Event{}, false
}

// unprintableName is what dhcpd logs, as its own text, for a client name with
// unprintable bytes (4.4.3-P1, probed 2026-12-22): not a name.
const unprintableName = "Hostname Unsuitable for Printing"

// maxName caps Event.Name (a DNS name is at most 253 bytes).
const maxName = 253

func cutName(n string) string {
	if len(n) <= maxName {
		return n
	}
	i := maxName
	for i > 0 && n[i]&0xC0 == 0x80 {
		i--
	}
	return n[:i]
}

// isFailure reports a DDNS failure line. Lines that echo a client (DHCP or
// BOOTP verbs, a "(client name) via" part) are refused, and the failure
// text must start the message or follow dhcpd's "<file>(<line>): " prefix,
// so a client name cannot forge a failure.
func isFailure(msg string) bool {
	if reClientVerb.MatchString(msg) || reClientName.MatchString(msg) {
		return false
	}
	rest := reFailPrefix.ReplaceAllString(msg, "")
	return reFailStart.MatchString(rest) && helperproto.IsDDNSFailure(msg)
}

// failureIP picks the address a failure is about: a reverse name decoded,
// else a forward line's "to <ip>", else the first IPv4 outside any
// in-addr.arpa name.
func failureIP(msg string) string {
	rest := reFailPrefix.ReplaceAllString(msg, "")
	if a := reArpaName.FindString(rest); a != "" {
		if ip := ptrToIP(strings.TrimRight(a, ":")); ip != "" {
			return ip
		}
	}
	if m := reFwdTo.FindStringSubmatch(rest); m != nil {
		return m[1]
	}
	return reFirstIP.FindString(reArpaName.ReplaceAllString(rest, ""))
}
