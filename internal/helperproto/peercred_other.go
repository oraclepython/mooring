//go:build !linux

package helperproto

import (
	"errors"
	"net"
)

// peerCred is supported on Linux only; elsewhere every peer is refused.
func peerCred(net.Conn) (uid, gid uint32, err error) {
	return 0, 0, errors.New("peer credentials need Linux")
}
