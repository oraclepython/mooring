package semantic

import (
	"net/netip"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// HostPlace, SubnetPlace and RangePlace locate items for site profiles: Path is the display
// path, ID the baseline-stable key used in finding IDs (walk's visit id).
type HostPlace struct {
	Path, ID string
	Host     *model.Host
}

// SubnetPlace locates a subnet; see HostPlace.
type SubnetPlace struct {
	Path, ID string
	Subnet   *model.Subnet
}

// RangePlace locates a range statement; High == Low for a one-address
// range. Pools' and subnets' ranges alike are listed.
type RangePlace struct {
	Path, ID  string
	Low, High netip.Addr
}

// SharedNetworkPlace locates a shared network; see HostPlace.
type SharedNetworkPlace struct {
	Path, ID string
	Network  *model.SharedNetwork
}

// Places lists the subnets, ranges, hosts and shared networks of m in file
// order.
func Places(m *model.Model) (subnets []SubnetPlace, ranges []RangePlace, hosts []HostPlace, networks []SharedNetworkPlace) {
	walk(m, func(v *visit) {
		switch it := v.it.(type) {
		case *model.Subnet:
			subnets = append(subnets, SubnetPlace{v.path, v.id, it})
		case *model.Range:
			hi := it.Low
			if it.High.IsValid() {
				hi = it.High
			}
			ranges = append(ranges, RangePlace{v.path, v.id, it.Low, hi})
		case *model.Host:
			hosts = append(hosts, HostPlace{v.path, v.id, it})
		case *model.SharedNetwork:
			networks = append(networks, SharedNetworkPlace{v.path, v.id, it})
		}
	}, func(*visit) {})
	return
}
