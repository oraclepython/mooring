package api

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/profile/ns10"
	"github.com/oraclepython/mooring/internal/validate"
)

// stageRangeErrors checks the own values of a staged range step: PUT
// /v1/profile/subnets/{id} (static_range, reservation_range) and PATCH
// /v1/pools/{id} with ranges. m has operations 0..i applied. It returns
// nil for any other op, an unknown entity or an undecodable body.
func stageRangeErrors(m *model.Model, op batchOp, i int) validate.Errors {
	prefix := "operations[" + strconv.Itoa(i) + "]."
	switch {
	case op.Method == "PUT" && strings.HasPrefix(op.Path, "/v1/profile/subnets/"):
		id, err := url.PathUnescape(strings.TrimPrefix(op.Path, "/v1/profile/subnets/"))
		if err != nil || id == "" || strings.Contains(id, "/") {
			return nil
		}
		var body struct {
			Static *string `json:"static_range"`
			Reserv *string `json:"reservation_range"`
		}
		if json.Unmarshal(op.Body, &body) != nil {
			return nil
		}
		var sub *model.Subnet
		for _, sa := range findSubnets(m) {
			if sa.subnet.ID == id {
				sub = sa.subnet
				break
			}
		}
		if sub == nil {
			return nil
		}
		var errs validate.Errors
		for _, f := range []struct {
			key string
			val *string
		}{{"static_range", body.Static}, {"reservation_range", body.Reserv}} {
			if f.val == nil {
				continue
			}
			var first, last netip.Addr
			r, err := ns10.ParseRange(*f.val)
			if err == nil {
				first, last = r.First, r.Last
			}
			if e := rangeError(sub, prefix+f.key, first, last, err == nil, "range must be <first>-<last> (IPv4)"); e != nil {
				errs = append(errs, *e)
			}
		}
		return errs
	case op.Method == "PATCH" && strings.HasPrefix(op.Path, "/v1/pools/"):
		id, err := url.PathUnescape(strings.TrimPrefix(op.Path, "/v1/pools/"))
		if err != nil || id == "" || strings.Contains(id, "/") {
			return nil
		}
		var body struct {
			Ranges *[]struct {
				Low  string `json:"low"`
				High string `json:"high"`
			} `json:"ranges"`
		}
		if json.Unmarshal(op.Body, &body) != nil || body.Ranges == nil {
			return nil
		}
		pa, err := findPoolByID(m, id)
		if err != nil {
			return nil
		}
		var errs validate.Errors
		for k, rg := range *body.Ranges {
			high := rg.High
			if high == "" {
				high = rg.Low
			}
			lo, err1 := netip.ParseAddr(rg.Low)
			hi, err2 := netip.ParseAddr(high)
			ok := err1 == nil && err2 == nil && lo.Is4() && hi.Is4()
			if e := rangeError(pa.sub.subnet, prefix+"ranges["+strconv.Itoa(k)+"]", lo, hi, ok, "low and high must be IPv4 addresses"); e != nil {
				errs = append(errs, *e)
			}
		}
		return errs
	}
	return nil
}

// rangeError applies the range rules to first..last in sub; parsed says
// both ends are IPv4; the first failing rule is returned.
func rangeError(sub *model.Subnet, path string, first, last netip.Addr, parsed bool, unparsed string) *validate.FieldError {
	fail := func(code, msg string) *validate.FieldError {
		return &validate.FieldError{Path: path, Code: code, Message: msg}
	}
	if !parsed {
		return fail("invalid_range", unparsed)
	}
	if last.Compare(first) < 0 {
		return fail("invalid_range", "the range's last address must not be below its first")
	}
	for _, a := range []netip.Addr{first, last} {
		if !model.InSubnet(a, sub) {
			net := sub.Network.String() + " netmask " + sub.Netmask.String()
			if n, ok := prefixLen(sub.Netmask); ok {
				net = sub.Network.String() + "/" + strconv.Itoa(n)
			}
			return fail("range_outside_subnet", a.String()+" lies outside subnet "+net)
		}
	}
	for _, a := range []netip.Addr{first, last} {
		if a == sub.Network {
			return fail("range_network_address", a.String()+" is the subnet's network address")
		}
	}
	for _, a := range []netip.Addr{first, last} {
		if a == model.Broadcast(sub) {
			return fail("range_broadcast_address", a.String()+" is the subnet's broadcast address")
		}
	}
	return nil
}
