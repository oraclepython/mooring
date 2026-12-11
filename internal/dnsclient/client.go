// Package dnsclient talks to ns10's DNS primary over the channel dhcpd itself
// uses: AXFR and RFC 2136 UPDATE, both signed with TSIG. The TSIG secret never
// appears in any error returned from this package.
package dnsclient

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// Key is a TSIG key. Algorithm as dhcpd spells it: "hmac-md5", "hmac-sha256", ...
type Key struct{ Name, Algorithm, Secret string }

// Record: Name and (for PTR) Value fully qualified, lower case, trailing dot;
// A Value a dotted quad. Type is "A" or "PTR".
type Record struct {
	Name, Type, Value string
	TTL               uint32
}

// Client is a DNS client for one zone primary.
type Client struct {
	Server  string // IP address of the zone's primary
	Port    int    // 0 -> 53
	Key     Key
	Timeout time.Duration // 0 -> 10 s
}

// Change is one RFC 2136 UPDATE for Zone, all sections in one message.
type Change struct {
	Zone    string
	Absent  []Record // prereq: name+type has no RRset (RFC 2136 2.4.3, "RRset does not exist")
	Present []Record // prereq: exact RR (name, type, value) exists (2.4.2, value-dependent)
	Delete  []Record // delete exact RR (class NONE)
	Add     []Record // add RR with its TTL
}

var (
	ErrPrereq          = errors.New("dns: update prerequisite failed")
	ErrUnsupported     = errors.New("dns: server does not support this update")
	ErrTransferRefused = errors.New("dns: zone transfer refused")
	ErrUpdateRefused   = errors.New("dns: update refused")
	ErrTSIG            = errors.New("dns: TSIG authentication failed")
)

func fqdn(s string) string { return dns.Fqdn(strings.ToLower(s)) }

var algorithms = map[string]string{
	"hmac-md5":                 dns.HmacMD5,
	"hmac-md5.sig-alg.reg.int": dns.HmacMD5,
	"hmac-sha1":                dns.HmacSHA1,
	"hmac-sha224":              dns.HmacSHA224,
	"hmac-sha256":              dns.HmacSHA256,
	"hmac-sha384":              dns.HmacSHA384,
	"hmac-sha512":              dns.HmacSHA512,
}

func (c *Client) alg() (string, error) {
	a, ok := algorithms[strings.TrimSuffix(strings.ToLower(c.Key.Algorithm), ".")]
	if !ok {
		return "", fmt.Errorf("dnsclient: unsupported TSIG algorithm %q", c.Key.Algorithm)
	}
	return a, nil
}

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 10 * time.Second
}

func (c *Client) addr() string {
	p := c.Port
	if p == 0 {
		p = 53
	}
	return net.JoinHostPort(c.Server, strconv.Itoa(p))
}

func (c *Client) provider() dns.TsigProvider {
	return NewTSIGProvider(c.Key.Name, c.Key.Secret)
}

// NewTSIGProvider is a TSIG provider for one key (base64 secret), which
// signs and verifies hmac-md5 as well as the SHA family.
func NewTSIGProvider(keyName, secret string) dns.TsigProvider {
	return tsigProvider{fqdn(keyName): secret}
}

// tsigProvider maps fqdn key names to base64 secrets. miekg/dns dropped
// hmac-md5, which dhcpd setups commonly use, so the HMAC is done here.
type tsigProvider map[string]string

func (p tsigProvider) Generate(msg []byte, t *dns.TSIG) ([]byte, error) {
	secret, ok := p[strings.ToLower(t.Hdr.Name)]
	if !ok {
		return nil, dns.ErrSecret
	}
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		return nil, dns.ErrSecret
	}
	var h func() hash.Hash
	switch strings.ToLower(dns.CanonicalName(t.Algorithm)) {
	case dns.HmacMD5:
		h = md5.New
	case dns.HmacSHA1:
		h = sha1.New
	case dns.HmacSHA224:
		h = sha256.New224
	case dns.HmacSHA256:
		h = sha256.New
	case dns.HmacSHA384:
		h = sha512.New384
	case dns.HmacSHA512:
		h = sha512.New
	default:
		return nil, dns.ErrKeyAlg
	}
	m := hmac.New(h, raw)
	m.Write(msg)
	return m.Sum(nil), nil
}

func (p tsigProvider) Verify(msg []byte, t *dns.TSIG) error {
	b, err := p.Generate(msg, t)
	if err != nil {
		return err
	}
	mac, err := hex.DecodeString(t.MAC)
	if err != nil {
		return err
	}
	if !hmac.Equal(b, mac) {
		return dns.ErrSig
	}
	return nil
}

func (c *Client) sign(m *dns.Msg) error {
	a, err := c.alg()
	if err != nil {
		return err
	}
	m.SetTsig(fqdn(c.Key.Name), a, 300, time.Now().Unix())
	return nil
}

func isTSIGErr(err error) bool {
	return errors.Is(err, dns.ErrSig) || errors.Is(err, dns.ErrAuth) ||
		errors.Is(err, dns.ErrSecret) || errors.Is(err, dns.ErrKeyAlg) || errors.Is(err, dns.ErrTime)
}

// exchange sends m signed, over UDP with TCP fallback on truncation.
func (c *Client) exchange(ctx context.Context, op string, m *dns.Msg) (*dns.Msg, error) {
	var in *dns.Msg
	for _, network := range []string{"udp", "tcp"} {
		// miekg removes the TSIG RR from m on write: sign every attempt, once.
		m.Extra = slices.DeleteFunc(m.Extra, func(rr dns.RR) bool { return rr.Header().Rrtype == dns.TypeTSIG })
		if err := c.sign(m); err != nil {
			return nil, err
		}
		cl := &dns.Client{Net: network, Timeout: c.timeout(), TsigProvider: c.provider()}
		r, _, err := cl.ExchangeContext(ctx, m, c.addr())
		if err != nil {
			if isTSIGErr(err) {
				return nil, fmt.Errorf("%w: %s (%s)", ErrTSIG, err, op)
			}
			return nil, fmt.Errorf("dns %s: %w", op, err)
		}
		in = r
		if !r.Truncated {
			break
		}
	}
	ts := in.IsTsig()
	if ts == nil && in.Rcode == dns.RcodeSuccess {
		return nil, fmt.Errorf("%w: response not signed (%s)", ErrTSIG, op)
	}
	if ts != nil && ts.Error != 0 {
		return nil, fmt.Errorf("%w: %s (%s)", ErrTSIG, dns.RcodeToString[int(ts.Error)], op)
	}
	return in, nil
}

func (c *Client) deadline(ctx context.Context) time.Time {
	d := time.Now().Add(c.timeout())
	if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
		d = cd
	}
	return d
}

// Transfer does an AXFR of zone over TCP and returns its A and PTR records.
func (c *Client) Transfer(ctx context.Context, zone string) ([]Record, error) {
	zone = fqdn(zone)
	a, err := c.alg()
	if err != nil {
		return nil, err
	}
	dl := c.deadline(ctx)
	dctx, cancel := context.WithDeadline(ctx, dl)
	defer cancel()
	var d net.Dialer
	nc, err := d.DialContext(dctx, "tcp", c.addr())
	if err != nil {
		return nil, fmt.Errorf("dns axfr %s: %w", zone, err)
	}
	defer nc.Close()
	nc.SetDeadline(dl)
	stop := context.AfterFunc(dctx, func() { nc.Close() })
	defer stop()

	m := new(dns.Msg)
	m.SetAxfr(zone)
	m.SetTsig(fqdn(c.Key.Name), a, 300, time.Now().Unix())
	t := &dns.Transfer{Conn: &dns.Conn{Conn: nc}, TsigProvider: c.provider(), ReadTimeout: time.Until(dl)}
	ch, err := t.In(m, c.addr())
	if err != nil {
		return nil, xferErr(zone, err)
	}
	var out []Record
	var first error
	for env := range ch {
		if env.Error != nil {
			if first == nil {
				first = env.Error
			}
			continue
		}
		for _, rr := range env.RR {
			if r, ok := toRecord(rr); ok {
				out = append(out, r)
			}
		}
	}
	if first != nil {
		if cerr := dctx.Err(); cerr != nil {
			return nil, fmt.Errorf("dns axfr %s: %w", zone, cerr)
		}
		return nil, xferErr(zone, first)
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		if x.Type != y.Type {
			return x.Type < y.Type
		}
		return x.Value < y.Value
	})
	return out, nil
}

func xferErr(zone string, err error) error {
	if isTSIGErr(err) {
		return fmt.Errorf("%w: %s (axfr %s)", ErrTSIG, err, zone)
	}
	var rc int
	if _, serr := fmt.Sscanf(err.Error(), "dns: bad xfr rcode: %d", &rc); serr == nil {
		if rc >= dns.RcodeBadSig && rc <= dns.RcodeBadTime {
			return fmt.Errorf("%w: %s (axfr %s)", ErrTSIG, dns.RcodeToString[rc], zone)
		}
		return fmt.Errorf("%w: %s (zone %s)", ErrTransferRefused, dns.RcodeToString[rc], zone)
	}
	return fmt.Errorf("dns axfr %s: %w", zone, err)
}

func toRecord(rr dns.RR) (Record, bool) {
	h := rr.Header()
	switch v := rr.(type) {
	case *dns.A:
		return Record{Name: fqdn(h.Name), Type: "A", Value: v.A.String(), TTL: h.Ttl}, true
	case *dns.PTR:
		return Record{Name: fqdn(h.Name), Type: "PTR", Value: fqdn(v.Ptr), TTL: h.Ttl}, true
	}
	return Record{}, false
}

func qtype(typ string) (uint16, error) {
	switch strings.ToUpper(typ) {
	case "A":
		return dns.TypeA, nil
	case "PTR":
		return dns.TypePTR, nil
	}
	return 0, fmt.Errorf("dnsclient: unsupported record type %q", typ)
}

// Query returns the A or PTR records of name. NXDOMAIN or no data gives an
// empty slice and a nil error.
func (c *Client) Query(ctx context.Context, name, typ string) ([]Record, error) {
	name = fqdn(name)
	qt, err := qtype(typ)
	if err != nil {
		return nil, err
	}
	m := new(dns.Msg)
	m.SetQuestion(name, qt)
	in, err := c.exchange(ctx, "query "+name, m)
	if err != nil {
		return nil, err
	}
	switch in.Rcode {
	case dns.RcodeSuccess, dns.RcodeNameError:
	default:
		return nil, fmt.Errorf("dns query %s: %s", name, dns.RcodeToString[in.Rcode])
	}
	out := []Record{}
	for _, rr := range in.Answer {
		if r, ok := toRecord(rr); ok && r.Type == strings.ToUpper(typ) {
			out = append(out, r)
		}
	}
	return out, nil
}

func toRR(r Record, ttl uint32) (dns.RR, error) {
	name := fqdn(r.Name)
	switch strings.ToUpper(r.Type) {
	case "A":
		ip := net.ParseIP(r.Value).To4()
		if ip == nil {
			return nil, fmt.Errorf("dnsclient: bad A value %q for %s", r.Value, name)
		}
		return &dns.A{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: ttl}, A: ip}, nil
	case "PTR":
		return &dns.PTR{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: ttl}, Ptr: fqdn(r.Value)}, nil
	}
	return nil, fmt.Errorf("dnsclient: unsupported record type %q", r.Type)
}

func toRRs(rs []Record, withTTL bool) ([]dns.RR, error) {
	var out []dns.RR
	for _, r := range rs {
		ttl := uint32(0)
		if withTTL {
			ttl = r.TTL
		}
		rr, err := toRR(r, ttl)
		if err != nil {
			return nil, err
		}
		out = append(out, rr)
	}
	return out, nil
}

// Update sends one RFC 2136 UPDATE.
func (c *Client) Update(ctx context.Context, ch Change) error {
	zone := fqdn(ch.Zone)
	absent, err := toRRs(ch.Absent, false)
	if err != nil {
		return err
	}
	present, err := toRRs(ch.Present, false)
	if err != nil {
		return err
	}
	del, err := toRRs(ch.Delete, false)
	if err != nil {
		return err
	}
	add, err := toRRs(ch.Add, true)
	if err != nil {
		return err
	}
	m := new(dns.Msg)
	m.SetUpdate(zone)
	m.RRsetNotUsed(absent)
	m.Used(present)
	m.Remove(del)
	m.Insert(add)
	in, err := c.exchange(ctx, "update "+zone, m)
	if err != nil {
		return err
	}
	rc := in.Rcode
	switch rc {
	case dns.RcodeSuccess:
		return nil
	case dns.RcodeYXDomain, dns.RcodeYXRrset, dns.RcodeNameError, dns.RcodeNXRrset:
		return fmt.Errorf("%w: %s (zone %s)", ErrPrereq, dns.RcodeToString[rc], zone)
	case dns.RcodeNotImplemented, dns.RcodeFormatError:
		return fmt.Errorf("%w: %s (zone %s)", ErrUnsupported, dns.RcodeToString[rc], zone)
	case dns.RcodeBadSig, dns.RcodeBadKey, dns.RcodeBadTime:
		return fmt.Errorf("%w: %s (zone %s)", ErrTSIG, dns.RcodeToString[rc], zone)
	default:
		return fmt.Errorf("%w: %s (zone %s)", ErrUpdateRefused, dns.RcodeToString[rc], zone)
	}
}
