package catalogue

import "strings"

// Section is the DHCP config › Global settings page a setting is shown on (leg 17c1).
type Section string

const (
	SectionServer  Section = "server"  // Server behaviour
	SectionLeases  Section = "leases"  // Leases
	SectionDDNS    Section = "ddns"    // Dynamic DNS
	SectionLogging Section = "logging" // Logging
	SectionOther   Section = "other"   // Other global settings
)

// Sections lists the sections in display order.
func Sections() []Section {
	return []Section{SectionServer, SectionLeases, SectionDDNS, SectionLogging, SectionOther}
}

// sectionSubject removes a leading "allow ", "deny " or "ignore " (with the
// space) from a keyword; "ignore-client-uids" is not a permit and keeps its name.
func sectionSubject(kw string) string {
	for _, p := range []string{"allow ", "deny ", "ignore "} {
		if s, ok := strings.CutPrefix(kw, p); ok {
			return s
		}
	}
	return kw
}

// Section is the section of the entry's subject; unlisted subjects are Other.
func (e *Entry) Section() Section {
	if s, ok := sectionOf[sectionSubject(e.Keyword)]; ok {
		return s
	}
	return SectionOther
}

// Section is DDNS for the fqdn option space, else Other.
func (o *Option) Section() Section {
	if o.Space == "fqdn" {
		return SectionDDNS
	}
	return SectionOther
}

var sectionOf = map[string]Section{
	"authoritative":                    SectionServer,
	"local-address":                    SectionServer,
	"local-port":                       SectionServer,
	"remote-port":                      SectionServer,
	"limited-broadcast-address":        SectionServer,
	"omapi-key":                        SectionServer,
	"omapi-port":                       SectionServer,
	"pid-file-name":                    SectionServer,
	"server-id-check":                  SectionServer,
	"server-name":                      SectionServer,
	"next-server":                      SectionServer,
	"filename":                         SectionServer,
	"check-secs-byte-order":            SectionServer,
	"delayed-ack":                      SectionServer,
	"max-ack-delay":                    SectionServer,
	"always-broadcast":                 SectionServer,
	"always-reply-rfc1048":             SectionServer,
	"echo-client-id":                   SectionServer,
	"boot-unknown-clients":             SectionServer,
	"allow-booting":                    SectionServer,
	"allow-bootp":                      SectionServer,
	"booting":                          SectionServer,
	"bootp":                            SectionServer,
	"min-secs":                         SectionServer,
	"use-lease-addr-for-default-route": SectionServer,
	"site-option-space":                SectionServer,
	"vendor-option-space":              SectionServer,
	"stash-agent-options":              SectionServer,
	"leasequery":                       SectionServer,
	"unknown-clients":                  SectionServer,
	"known-clients":                    SectionServer,
	"unknown clients":                  SectionServer,
	"known clients":                    SectionServer,
	"all clients":                      SectionServer,
	"authenticated clients":            SectionServer,
	"unauthenticated clients":          SectionServer,
	"members of":                       SectionServer,
	"after":                            SectionServer,
	"dynamic-bootp":                    SectionServer,
	"dynamic bootp clients":            SectionServer,
	"abandon-lease-time":               SectionLeases,
	"adaptive-lease-time-threshold":    SectionLeases,
	"default-lease-time":               SectionLeases,
	"max-lease-time":                   SectionLeases,
	"min-lease-time":                   SectionLeases,
	"dynamic-bootp-lease-cutoff":       SectionLeases,
	"dynamic-bootp-lease-length":       SectionLeases,
	"lease-file-name":                  SectionLeases,
	"dont-use-fsync":                   SectionLeases,
	"infinite-is-reserved":             SectionLeases,
	"one-lease-per-client":             SectionLeases,
	"ping-check":                       SectionLeases,
	"ping-cltt-secs":                   SectionLeases,
	"ping-timeout":                     SectionLeases,
	"ping-timeout-ms":                  SectionLeases,
	"get-lease-hostnames":              SectionLeases,
	"use-host-decl-names":              SectionLeases,
	"ignore-client-uids":               SectionLeases,
	"dhcp-cache-threshold":             SectionLeases,
	"declines":                         SectionLeases,
	"duplicates":                       SectionLeases,
	"ddns-domainname":                  SectionDDNS,
	"ddns-dual-stack-mixed-mode":       SectionDDNS,
	"ddns-guard-id-must-match":         SectionDDNS,
	"ddns-hostname":                    SectionDDNS,
	"ddns-local-address4":              SectionDDNS,
	"ddns-other-guard-is-dynamic":      SectionDDNS,
	"ddns-rev-domainname":              SectionDDNS,
	"ddns-ttl":                         SectionDDNS,
	"ddns-update-style":                SectionDDNS,
	"ddns-updates":                     SectionDDNS,
	"do-forward-updates":               SectionDDNS,
	"do-reverse-updates":               SectionDDNS,
	"update-conflict-detection":        SectionDDNS,
	"update-optimization":              SectionDDNS,
	"update-static-leases":             SectionDDNS,
	"client-updates":                   SectionDDNS,
	"fqdn-reply":                       SectionDDNS,
	"log-facility":                     SectionLogging,
	"log-threshold-high":               SectionLogging,
	"log-threshold-low":                SectionLogging,
}
