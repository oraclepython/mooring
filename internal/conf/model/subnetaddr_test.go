package model_test

import (
	"net/netip"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestSubnetAddr(t *testing.T) {
	mk := func(n, mask string) *model.Subnet {
		return &model.Subnet{Network: netip.MustParseAddr(n), Netmask: netip.MustParseAddr(mask)}
	}
	a := netip.MustParseAddr
	s24 := mk("192.168.40.0", "255.255.255.0")
	if !model.InSubnet(a("192.168.40.5"), s24) || model.InSubnet(a("192.168.41.5"), s24) {
		t.Error("/24 InSubnet")
	}
	if got := model.Broadcast(s24); got != a("192.168.40.255") {
		t.Errorf("/24 broadcast %v", got)
	}
	s23 := mk("192.168.40.0", "255.255.254.0")
	if got := model.Broadcast(s23); got != a("192.168.41.255") {
		t.Errorf("/23 broadcast %v", got)
	}
	if !model.InSubnet(a("192.168.41.0"), s23) {
		t.Error("/23 InSubnet")
	}
}
