package helperproto

import "net"

// PeerAllowed reports whether the Unix-socket peer of c runs as selfUID or
// in group sockGID: the same check the helper makes on its own sockets.
// Elsewhere than Linux every peer is refused.
func PeerAllowed(c net.Conn, selfUID, sockGID uint32) bool {
	uid, gid, err := peerCred(c)
	return err == nil && peerAllowed(uid, gid, selfUID, sockGID)
}
