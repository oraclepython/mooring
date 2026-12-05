package model

import "net/netip"

func u32(a netip.Addr) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// InSubnet reports whether the IPv4 address a lies inside subnet s.
func InSubnet(a netip.Addr, s *Subnet) bool {
	return a.Is4() && s.Network.Is4() && s.Netmask.Is4() && u32(a)&u32(s.Netmask) == u32(s.Network)
}

// Broadcast is the broadcast address of subnet s.
func Broadcast(s *Subnet) netip.Addr {
	v := u32(s.Network) | ^u32(s.Netmask)
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}
