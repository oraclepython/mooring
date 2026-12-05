// Package leases parses ISC dhcpd's dhcpd.leases journal into objects. It is
// pure: bytes in, values out, no I/O.
package leases

import (
	"net/netip"
	"time"
)

// File is a parsed dhcpd.leases.
type File struct {
	AuthoringByteOrder string    `json:"authoring_byte_order,omitempty"` // "big-endian" | "little-endian"
	LeaseIDFormat      string    `json:"lease_id_format,omitempty"`      // "octal" | "hex"
	ServerDUID         string    `json:"server_duid,omitempty"`          // dhcpd's own DUID, colon-separated lower-case hex
	Leases             []Lease   `json:"leases"`                         // journal applied: last entry per address, sorted by address
	Findings           []Finding `json:"findings"`
	Truncated          bool      `json:"truncated"` // the last top-level entry was cut off and dropped
}

// Lease is one lease entry: every statement of it is its own object.
type Lease struct {
	Address    netip.Addr  `json:"address"`
	Line       int         `json:"line"`       // line of the `lease` keyword of the entry kept
	Statements []Statement `json:"statements"` // in file order
}

// Statement is one statement of a lease.
type Statement struct {
	Kind    string     `json:"kind"`            // time state uid hardware client-hostname flag class set option on ddns-name unknown
	Keyword string     `json:"keyword"`         // the statement's keyword(s), e.g. "binding state"
	Value   string     `json:"value,omitempty"` // normalised value
	Never   bool       `json:"never,omitempty"` // time "never"
	Time    *time.Time `json:"time,omitempty"`  // times, UTC
	Name    string     `json:"name,omitempty"`  // set/option variable name, hardware type, class name
	Events  []string   `json:"events,omitempty"`
	Raw     string     `json:"raw"` // source text, keyword to ';' or '}' inclusive
	Line    int        `json:"line"`
}

// Finding reports something that was not stored or not understood.
type Finding struct {
	Code    string `json:"code"` // "L-unstored" | "L-unknown"
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func (l Lease) find(keyword string) *Statement {
	for i := range l.Statements {
		if l.Statements[i].Keyword == keyword {
			return &l.Statements[i]
		}
	}
	return nil
}

func (l Lease) val(keyword string) string {
	if s := l.find(keyword); s != nil {
		return s.Value
	}
	return ""
}

func (l Lease) tm(keyword string) (time.Time, bool) {
	if s := l.find(keyword); s != nil && s.Time != nil {
		return *s.Time, true
	}
	return time.Time{}, false
}

// State is the binding state, "" if none.
func (l Lease) State() string { return l.val("binding state") }

// NextState is the next binding state, "" if none.
func (l Lease) NextState() string { return l.val("next binding state") }

// Ends returns the end time; never is true for "ends never".
func (l Lease) Ends() (t time.Time, never, ok bool) {
	s := l.find("ends")
	if s == nil {
		return time.Time{}, false, false
	}
	if s.Never {
		return time.Time{}, true, true
	}
	if s.Time == nil {
		return time.Time{}, false, false
	}
	return *s.Time, false, true
}

// Starts returns the start time.
func (l Lease) Starts() (time.Time, bool) { return l.tm("starts") }

// Cltt returns the client last transaction time.
func (l Lease) Cltt() (time.Time, bool) { return l.tm("cltt") }

// UID is the normalised client identifier, "" if none.
func (l Lease) UID() string { return l.val("uid") }

// Hardware is "<type> <mac>" lowercase, "" if none.
func (l Lease) Hardware() string {
	s := l.find("hardware")
	if s == nil {
		return ""
	}
	return s.Name + " " + s.Value
}

// ClientHostname is the client-hostname, "" if none.
func (l Lease) ClientHostname() string { return l.val("client-hostname") }
