package api

import (
	"strings"
	"testing"
)

// TestNS10AddressOutsideSubnets (issue #171): with the ns10 profile an
// address in no declared subnet is refused with a finding that names it, on
// every way in; it used to answer a bare 500. Nothing changes.
func TestNS10AddressOutsideSubnets(t *testing.T) {
	const subnets = "(192.168.10.0/24, 192.168.30.0/24, 192.168.40.0/24)"
	const post = `{"name":"newtv","mac":"02:00:00:00:00:97","fixed_addresses":["192.168.3.25"]}`
	for _, c := range []struct{ name, method, path, body, addr string }{
		{"create", "POST", "/v1/reservations", post, "192.168.3.25"},
		{"create, second address", "POST", "/v1/reservations", `{"name":"newtv","mac":"02:00:00:00:00:97","fixed_addresses":["192.168.30.97","192.168.3.25"]}`, "192.168.3.25"},
		{"edit", "PATCH", "/v1/reservations/{host:p}", `{"fixed_addresses":["192.168.3.25"]}`, "192.168.3.25"},
		{"batch", "POST", "/v1/draft/batch", `{"operations":[{"method":"POST","path":"/v1/reservations","body":` + post + `}]}`, "192.168.3.25"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, tag := ns10Fixture(t)
			code, _, body := f.jsonOf(t, c.method, f.at(t, c.path), c.body, tag)
			want := "fixed address " + c.addr + " is in none of the declared subnets " + subnets
			if code != 422 || !strings.Contains(body, "S-host-outside") || !strings.Contains(body, want) {
				t.Errorf("%d %s", code, body)
			}
			if now := f.etagNow(t); now != tag {
				t.Errorf("the refusal changed the draft: %s, was %s", now, tag)
			}
		})
	}
}

// TestNS10SubnetDeleteStrandsHosts: a subnet whose reservations would be
// left outside every subnet is not deleted.
func TestNS10SubnetDeleteStrandsHosts(t *testing.T) {
	f, tag := ns10Fixture(t)
	code, _, body := f.jsonOf(t, "DELETE", f.at(t, "/v1/subnets/{subnet:192.168.40.0_24}"), "", tag)
	if code < 400 || code >= 500 {
		t.Errorf("%d %s", code, body)
	}
	t.Logf("%d %s", code, body)
	if now := f.etagNow(t); now != tag {
		t.Errorf("the refusal changed the draft: %s, was %s", now, tag)
	}
}
