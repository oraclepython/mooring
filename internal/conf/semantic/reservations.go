package semantic

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// Reservation is a host declaration reduced to what the host lifecycle
// needs: identity and fixed IPv4 addresses.
type Reservation struct {
	ID, Name, MAC string
	ClientID      bool
	Addresses     []string
}

// Reservations lists every host of m in declaration order. MAC is
// canonical lower-case with colons ("" if none); Addresses holds dotted
// quads only (host-name fixed addresses are left out).
func Reservations(m *model.Model) []Reservation {
	var out []Reservation
	for _, f := range facts(m) {
		r := Reservation{ID: f.h.ID, Name: f.h.Name, MAC: macString(f.hw), ClientID: f.cid != ""}
		for _, a := range f.addrs {
			if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() && strings.Contains(a, ".") {
				r.Addresses = append(r.Addresses, a)
			}
		}
		out = append(out, r)
	}
	return out
}

func macString(b []byte) string {
	parts := make([]string, len(b))
	for i, x := range b {
		parts[i] = fmt.Sprintf("%02x", x)
	}
	return strings.Join(parts, ":")
}
