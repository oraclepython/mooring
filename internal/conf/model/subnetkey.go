package model

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// ParseSubnetKey splits a URL key (SubnetKey's form) into network and
// netmask; ok is false when it is not a subnet key.
func ParseSubnetKey(key string) (network, mask netip.Addr, ok bool) {
	a, b, found := strings.Cut(key, "_")
	network, err := netip.ParseAddr(a)
	if !found || err != nil || !network.Is4() {
		return netip.Addr{}, netip.Addr{}, false
	}
	if n, err := strconv.Atoi(b); err == nil && n >= 0 && n <= 32 && strconv.Itoa(n) == b {
		return network, MaskOf(n), true
	}
	mask, err = netip.ParseAddr(b)
	if err != nil || !mask.Is4() {
		return netip.Addr{}, netip.Addr{}, false
	}
	return network, mask, true
}

// CanonSubnetKey is the canonical spelling of a URL key, or key itself when
// it is not one.
func CanonSubnetKey(key string) string {
	n, m, ok := ParseSubnetKey(key)
	if !ok {
		return key
	}
	return SubnetKey(&Subnet{Network: n, Netmask: m})
}

// MaskOf is the IPv4 netmask of prefix length n.
func MaskOf(n int) netip.Addr {
	return netip.AddrFrom4([4]byte(net.CIDRMask(n, 32)))
}
